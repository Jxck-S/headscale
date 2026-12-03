package servertest_test

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/juanfont/headscale/hscontrol/servertest"
	"github.com/juanfont/headscale/hscontrol/types"
	"github.com/stretchr/testify/require"
	"tailscale.com/tailcfg"
	"tailscale.com/types/netmap"
)

// connectorHostinfo is the Hostinfo of a node after
// `tailscale set --advertise-connector`, with its peerapi on port.
func connectorHostinfo(advertise bool, port uint16) *tailcfg.Hostinfo {
	hi := &tailcfg.Hostinfo{
		Hostname:     "connector",
		BackendLogID: "servertest-appc-connector",
		Services:     []tailcfg.Service{{Proto: tailcfg.PeerAPI4, Port: port}},
	}
	if advertise {
		hi.AppConnector.Set(true)
	}

	return hi
}

// claudeRoute returns the resolvers nm routes claude.ai to.
func claudeRoute(nm *netmap.NetworkMap) []string {
	if nm == nil {
		return nil
	}

	var addrs []string
	for _, r := range nm.DNS.Routes["claude.ai"] {
		addrs = append(addrs, r.Addr)
	}

	return addrs
}

// hasAppConnectorDNSRule reports whether nm's filter lets src reach
// 0.0.0.0:53, which the connector's client checks before it answers a peer's
// DNS query.
func hasAppConnectorDNSRule(nm *netmap.NetworkMap, src string) bool {
	if nm == nil {
		return false
	}

	for _, r := range nm.PacketFilterRules.All() {
		if !slices.Contains(r.SrcIPs, src) {
			continue
		}

		for _, d := range r.DstPorts {
			if d.IP == "0.0.0.0/32" && d.Ports.First == 53 {
				return true
			}
		}
	}

	return false
}

// TestAppConnectorDNS covers the server's part of app connectors end to
// end: a client the nodeAttrs target selects routes the domains to the
// connector's peerapi while the connector advertises and is online, and the
// connector's filter lets that client send the queries.
func TestAppConnectorDNS(t *testing.T) {
	t.Parallel()

	srv := servertest.NewServer(t)
	user := srv.CreateUser(t, "appc-user")

	connector := servertest.NewClient(t, srv, "connector",
		servertest.WithUser(user),
		servertest.WithTags("tag:connector"),
		servertest.WithHostinfo(connectorHostinfo(true, 37067)))
	client := servertest.NewClient(t, srv, "laptop", servertest.WithUser(user))

	connector.WaitForPeers(t, 1, 10*time.Second)
	client.WaitForPeers(t, 1, 10*time.Second)

	changed, err := srv.State().SetPolicy([]byte(`{
		"tagOwners": {"tag:connector": ["appc-user@"]},
		"acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}],
		"nodeAttrs": [{
			"target": ["*"],
			"app": {
				"tailscale.com/app-connectors": [{
					"name": "claude",
					"connectors": ["tag:connector"],
					"domains": ["*.claude.ai"]
				}]
			}
		}]
	}`))
	require.NoError(t, err)
	require.True(t, changed)

	changes, err := srv.State().ReloadPolicy()
	require.NoError(t, err)
	srv.App.Change(changes...)

	connectorIP := connector.Netmap().GetAddresses().At(0).Addr()
	clientIP := client.Netmap().GetAddresses().At(0)
	want := "http://" + net.JoinHostPort(connectorIP.String(), "37067") + "/dns-query"

	client.WaitForCondition(t, "claude.ai routed to the connector", 10*time.Second,
		func(nm *netmap.NetworkMap) bool {
			return slices.Equal(claudeRoute(nm), []string{want})
		})

	connector.WaitForCondition(t, "connector lets the client query it", 10*time.Second,
		func(nm *netmap.NetworkMap) bool {
			return hasAppConnectorDNSRule(nm, clientIP.String())
		})

	// The connector routes none of its own domains elsewhere.
	require.Empty(t, claudeRoute(connector.Netmap()))

	// Stopping --advertise-connector drops the route: the domain resolves
	// as any other name instead of being sent to a peer that will not
	// answer.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	require.NoError(t, connector.Restart(ctx, connectorHostinfo(false, 37067)))

	client.WaitForCondition(t, "route dropped when the connector stops advertising",
		10*time.Second, func(nm *netmap.NetworkMap) bool {
			return len(claudeRoute(nm)) == 0
		})

	// Advertising again on a new peerapi port brings the route back there.
	require.NoError(t, connector.Restart(ctx, connectorHostinfo(true, 41000)))

	want = "http://" + net.JoinHostPort(connectorIP.String(), "41000") + "/dns-query"

	client.WaitForCondition(t, "route follows the new peerapi port", 10*time.Second,
		func(nm *netmap.NetworkMap) bool {
			return slices.Equal(claudeRoute(nm), []string{want})
		})

	// A connector going offline drops the route too. The poll handler
	// waits out a grace period before it marks the node offline.
	connector.Disconnect(t)

	client.WaitForCondition(t, "route dropped when the connector goes offline",
		30*time.Second, func(nm *netmap.NetworkMap) bool {
			return len(claudeRoute(nm)) == 0
		})
}

// TestAppConnectorDNSRelogin verifies that a connector that stops
// advertising while logging in again, which stores the new Hostinfo with
// the registration rather than a MapRequest, still takes its route away.
func TestAppConnectorDNSRelogin(t *testing.T) {
	t.Parallel()

	srv := servertest.NewServer(t)
	user := srv.CreateUser(t, "appc-relogin")
	key := srv.CreateTaggedPreAuthKey(t, types.UserID(user.ID), []string{"tag:connector"})

	connector := servertest.NewClient(t, srv, "connector",
		servertest.WithUser(user),
		servertest.WithAuthKey(key),
		servertest.WithHostinfo(connectorHostinfo(true, 37067)))
	client := servertest.NewClient(t, srv, "laptop", servertest.WithUser(user))

	connector.WaitForPeers(t, 1, 10*time.Second)
	client.WaitForPeers(t, 1, 10*time.Second)

	changed, err := srv.State().SetPolicy([]byte(`{
		"tagOwners": {"tag:connector": ["appc-relogin@"]},
		"acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}],
		"nodeAttrs": [{
			"target": ["*"],
			"app": {"tailscale.com/app-connectors": [
				{"connectors": ["tag:connector"], "domains": ["claude.ai"]}
			]}
		}]
	}`))
	require.NoError(t, err)
	require.True(t, changed)

	changes, err := srv.State().ReloadPolicy()
	require.NoError(t, err)
	srv.App.Change(changes...)

	client.WaitForCondition(t, "claude.ai routed to the connector", 10*time.Second,
		func(nm *netmap.NetworkMap) bool { return len(claudeRoute(nm)) == 1 })

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	require.NoError(t, connector.Relogin(ctx, key, true, connectorHostinfo(false, 37067)))

	client.WaitForCondition(t, "route dropped after a relogin without advertising",
		10*time.Second, func(nm *netmap.NetworkMap) bool {
			return len(claudeRoute(nm)) == 0
		})
}
