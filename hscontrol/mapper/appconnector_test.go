package mapper

import (
	"encoding/json"
	"testing"

	policyv2 "github.com/juanfont/headscale/hscontrol/policy/v2"
	"github.com/juanfont/headscale/hscontrol/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/tailcfg"
	"tailscale.com/types/appctype"
	"tailscale.com/types/dnstype"
	"tailscale.com/types/views"
)

func appConnectorCapMap(t *testing.T, attrs ...appctype.AppConnectorAttr) tailcfg.NodeCapMap {
	t.Helper()

	raws := make([]tailcfg.RawMessage, 0, len(attrs))

	for _, a := range attrs {
		b, err := json.Marshal(a)
		require.NoError(t, err)

		raws = append(raws, tailcfg.RawMessage(b))
	}

	return tailcfg.NodeCapMap{policyv2.AppConnectorsCap: raws}
}

// connectorNode returns an online node advertising as an app connector with
// its peerapi on port4 and port6.
func connectorNode(id types.NodeID, v4, v6 string, port4, port6 uint16, tags ...string) *types.Node {
	return &types.Node{
		ID:       id,
		IPv4:     iap(v4),
		IPv6:     iap(v6),
		Tags:     tags,
		IsOnline: new(true),
		Hostinfo: &tailcfg.Hostinfo{
			AppConnector: "true",
			Services: []tailcfg.Service{
				{Proto: tailcfg.PeerAPI4, Port: port4},
				{Proto: tailcfg.PeerAPI6, Port: port6},
			},
		},
	}
}

func TestAddAppConnectorRoutes(t *testing.T) {
	t.Parallel()

	client := (&types.Node{
		ID:       1,
		IPv4:     iap("100.64.0.1"),
		IPv6:     iap("fd7a:115c:a1e0::1"),
		Hostinfo: &tailcfg.Hostinfo{},
	}).View()

	pad := connectorNode(4, "100.64.0.4", "fd7a:115c:a1e0::4", 37067, 40203, "tag:pad")
	home := connectorNode(5, "100.64.0.5", "fd7a:115c:a1e0::5", 41000, 41001, "tag:home")

	offline := connectorNode(6, "100.64.0.6", "fd7a:115c:a1e0::6", 42000, 42001, "tag:pad")
	offline.IsOnline = new(false)

	notAdvertising := connectorNode(7, "100.64.0.7", "fd7a:115c:a1e0::7", 43000, 43001, "tag:pad")
	notAdvertising.Hostinfo.AppConnector = ""

	noPeerAPI := connectorNode(8, "100.64.0.8", "fd7a:115c:a1e0::8", 0, 0, "tag:pad")

	peers := views.SliceOf([]types.NodeView{
		pad.View(), home.View(), offline.View(), notAdvertising.View(), noPeerAPI.View(),
	})

	padURL := "http://100.64.0.4:37067/dns-query"
	homeURL := "http://100.64.0.5:41000/dns-query"

	tests := []struct {
		name  string
		attrs []appctype.AppConnectorAttr
		have  map[string][]*dnstype.Resolver
		want  map[string][]*dnstype.Resolver
	}{
		{
			name: "domains of a tagged connector",
			attrs: []appctype.AppConnectorAttr{{
				Connectors: []string{"tag:pad"},
				Domains:    []string{"*.claude.ai", "claude.ai", "Gemini.Google.com."},
			}},
			want: map[string][]*dnstype.Resolver{
				"claude.ai":         {{Addr: padURL}},
				"gemini.google.com": {{Addr: padURL}},
			},
		},
		{
			name: "every connector serving a domain, for failover",
			attrs: []appctype.AppConnectorAttr{{
				Connectors: []string{"*"},
				Domains:    []string{"copilot.com"},
			}},
			want: map[string][]*dnstype.Resolver{
				"copilot.com": {{Addr: padURL}, {Addr: homeURL}},
			},
		},
		{
			name: "two configurations on different connectors",
			attrs: []appctype.AppConnectorAttr{
				{Connectors: []string{"tag:pad"}, Domains: []string{"claude.ai"}},
				{Connectors: []string{"tag:home"}, Domains: []string{"netflix.com"}},
			},
			want: map[string][]*dnstype.Resolver{
				"claude.ai":   {{Addr: padURL}},
				"netflix.com": {{Addr: homeURL}},
			},
		},
		{
			name: "no usable connector leaves the name to normal DNS",
			attrs: []appctype.AppConnectorAttr{{
				Connectors: []string{"tag:nowhere"},
				Domains:    []string{"claude.ai"},
			}},
			want: nil,
		},
		{
			name: "routes only configuration adds no DNS route",
			attrs: []appctype.AppConnectorAttr{{
				Connectors: []string{"tag:pad"},
			}},
			want: nil,
		},
		{
			name: "existing split DNS for the domain is kept",
			attrs: []appctype.AppConnectorAttr{{
				Connectors: []string{"tag:pad"},
				Domains:    []string{"claude.ai"},
			}},
			have: map[string][]*dnstype.Resolver{"claude.ai": {{Addr: "1.1.1.1"}}},
			want: map[string][]*dnstype.Resolver{
				"claude.ai": {{Addr: "1.1.1.1"}, {Addr: padURL}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := withAppConnectorRoutes(&tailcfg.DNSConfig{Routes: tt.have}, client,
				appConnectorCapMap(t, tt.attrs...), peers)
			assert.Equal(t, tt.want, cfg.Routes)
		})
	}
}

// TestAddAppConnectorRoutesSkipsOwnConfiguration verifies that a connector
// does not route the domains it serves itself: its client answers them from
// its own resolver, and a route to another connector would leave it unable
// to learn them.
func TestAddAppConnectorRoutesSkipsOwnConfiguration(t *testing.T) {
	t.Parallel()

	self := connectorNode(4, "100.64.0.4", "fd7a:115c:a1e0::4", 37067, 40203)
	other := connectorNode(5, "100.64.0.5", "fd7a:115c:a1e0::5", 41000, 41001)
	peers := views.SliceOf([]types.NodeView{other.View()})

	capMap := appConnectorCapMap(t, appctype.AppConnectorAttr{
		Connectors: []string{"*"},
		Domains:    []string{"claude.ai"},
	})

	cfg := withAppConnectorRoutes(&tailcfg.DNSConfig{}, self.View(), capMap, peers)
	assert.Empty(t, cfg.Routes)

	// Not advertising, the same node is an ordinary client.
	self.Hostinfo.AppConnector = ""
	cfg = withAppConnectorRoutes(cfg, self.View(), capMap, peers)
	assert.Equal(t,
		map[string][]*dnstype.Resolver{"claude.ai": {{Addr: "http://100.64.0.5:41000/dns-query"}}},
		cfg.Routes,
	)
}

// TestPeerAPIDNSURL verifies the address family choice, which follows the
// client's: IPv4 when both ends have it, else IPv6.
func TestPeerAPIDNSURL(t *testing.T) {
	t.Parallel()

	connector := connectorNode(4, "100.64.0.4", "fd7a:115c:a1e0::4", 37067, 40203).View()
	dual := (&types.Node{IPv4: iap("100.64.0.1"), IPv6: iap("fd7a:115c:a1e0::1")}).View()
	v6only := (&types.Node{IPv6: iap("fd7a:115c:a1e0::1")}).View()

	assert.Equal(t, "http://100.64.0.4:37067/dns-query", peerAPIDNSURL(dual, connector))
	assert.Equal(t, "http://[fd7a:115c:a1e0::4]:40203/dns-query", peerAPIDNSURL(v6only, connector))

	noV4Port := connectorNode(4, "100.64.0.4", "fd7a:115c:a1e0::4", 0, 40203).View()
	assert.Equal(t, "http://[fd7a:115c:a1e0::4]:40203/dns-query", peerAPIDNSURL(dual, noV4Port))

	assert.Empty(t, peerAPIDNSURL(dual, (&types.Node{IPv4: iap("100.64.0.9")}).View()), "no Hostinfo")
}

// TestWithAppConnectorRoutesWithoutDNSConfig verifies that a server with no
// DNS settings, which sends no DNS configuration, still sends the routes to a
// node with app connectors, and an empty configuration when there is no
// route: a nil one would leave the client holding the last routes.
func TestWithAppConnectorRoutesWithoutDNSConfig(t *testing.T) {
	t.Parallel()

	client := (&types.Node{ID: 1, IPv4: iap("100.64.0.1"), Hostinfo: &tailcfg.Hostinfo{}}).View()
	connector := connectorNode(4, "100.64.0.4", "fd7a:115c:a1e0::4", 37067, 40203)
	peers := views.SliceOf([]types.NodeView{connector.View()})

	cfg := withAppConnectorRoutes(nil, client, appConnectorCapMap(t, appctype.AppConnectorAttr{
		Connectors: []string{"*"},
		Domains:    []string{"claude.ai"},
	}), peers)
	require.NotNil(t, cfg)
	assert.Equal(t,
		map[string][]*dnstype.Resolver{"claude.ai": {{Addr: "http://100.64.0.4:37067/dns-query"}}},
		cfg.Routes,
	)

	cfg = withAppConnectorRoutes(nil, client, appConnectorCapMap(t, appctype.AppConnectorAttr{
		Connectors: []string{"tag:nowhere"},
		Domains:    []string{"claude.ai"},
	}), peers)
	require.NotNil(t, cfg)
	assert.Empty(t, cfg.Routes)

	assert.Nil(t, withAppConnectorRoutes(nil, client, nil, peers), "no app connectors, no change")
}
