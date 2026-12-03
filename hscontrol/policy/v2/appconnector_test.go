package v2

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/juanfont/headscale/hscontrol/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/tailcfg"
	"tailscale.com/tailcfg/nodecap"
	"tailscale.com/types/appctype"
)

// decodeAppConnectorAttrs decodes the app-connectors payloads on a node's
// CapMap into the real Tailscale [appctype.AppConnectorAttr]. Decoding through
// the upstream type (rather than a Headscale duplicate) asserts that the
// values Headscale passes through are wire-compatible with what a Tailscale
// client reads.
func decodeAppConnectorAttrs(t *testing.T, capMap tailcfg.NodeCapMap) []appctype.AppConnectorAttr {
	t.Helper()

	raws, ok := capMap[AppConnectorsCap]
	if !ok {
		return nil
	}

	attrs := make([]appctype.AppConnectorAttr, 0, len(raws))

	for _, raw := range raws {
		var attr appctype.AppConnectorAttr

		require.NoError(t, json.Unmarshal([]byte(raw), &attr))
		attrs = append(attrs, attr)
	}

	return attrs
}

// TestAppConnectorViaNodeAttrs verifies that app connector configuration
// declared in nodeAttrs "app" lands in the CapMap of every node the target
// selects, and only those nodes. It reuses the shared nodeAttrs fixtures
// (node 3 = tag:server, node 4 = tag:client, nodes 1-2 = untagged).
func TestAppConnectorViaNodeAttrs(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := nodeAttrsTestNodes(users)

	policy := `{
		"tagOwners": {` + nodeAttrsTagOwners + `},
		"nodeAttrs": [{
			"target": ["tag:server"],
			"app": {
				"tailscale.com/app-connectors": [
					{
						"name": "Internal Apps",
						"connectors": ["tag:server"],
						"domains": ["internal.example.com", "*.corp.example.com"]
					},
					{
						"name": "VPN Apps",
						"connectors": ["tag:server"],
						"domains": ["vpn.example.com"],
						"routes": ["10.0.0.0/8"]
					}
				]
			}
		}]
	}`

	pm, err := NewPolicyManager([]byte(policy), users, nodes.ViewSlice())
	require.NoError(t, err)

	// The targeted node (tag:server, ID 3) receives both configs.
	attrs := decodeAppConnectorAttrs(t, pm.NodeCapMap(3))
	require.Len(t, attrs, 2)

	domains := make([]string, 0, len(attrs))
	for _, a := range attrs {
		domains = append(domains, a.Domains...)
	}

	assert.ElementsMatch(t,
		[]string{"internal.example.com", "*.corp.example.com", "vpn.example.com"},
		domains,
	)

	// The "routes" field round-trips through the upstream type.
	var withRoutes *appctype.AppConnectorAttr

	for i := range attrs {
		if attrs[i].Name == "VPN Apps" {
			withRoutes = &attrs[i]
		}
	}

	require.NotNil(t, withRoutes)
	assert.Equal(t,
		[]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		withRoutes.Routes,
	)

	// Nodes the target does not select get no app-connectors capability.
	assert.Nil(t, decodeAppConnectorAttrs(t, pm.NodeCapMap(1)), "untagged node")
	assert.Nil(t, decodeAppConnectorAttrs(t, pm.NodeCapMap(4)), "tag:client node")
}

// TestAppConnectorWildcardTarget verifies that a wildcard target delivers the
// app-connectors capability to every node, mirroring Tailscale's "*" target.
func TestAppConnectorWildcardTarget(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := nodeAttrsTestNodes(users)

	policy := `{
		"tagOwners": {` + nodeAttrsTagOwners + `},
		"nodeAttrs": [{
			"target": ["*"],
			"app": {
				"tailscale.com/app-connectors": [
					{"name": "All", "connectors": ["*"], "domains": ["*.example.com"]}
				]
			}
		}]
	}`

	pm, err := NewPolicyManager([]byte(policy), users, nodes.ViewSlice())
	require.NoError(t, err)

	for _, id := range []types.NodeID{1, 2, 3, 4, 5} {
		attrs := decodeAppConnectorAttrs(t, pm.NodeCapMap(id))
		require.Lenf(t, attrs, 1, "node %d", id)
		assert.Equal(t, []string{"*.example.com"}, attrs[0].Domains)
	}
}

// TestAppConnectorChangeTracking proves that app connector caps delivered via
// nodeAttrs.app participate in NodesWithChangedCapMap — the drain that drives
// per-node change.SelfUpdate on policy reload (hscontrol/state/state.go). This
// is why app connectors no longer need a PolicyChange{IncludeSelf:true}
// broadcast: a node whose app config changes is reported here and gets a
// targeted self-update through the same path as every other nodeAttrs cap.
func TestAppConnectorChangeTracking(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := nodeAttrsTestNodes(users)

	// Start with no nodeAttrs at all.
	base := `{"tagOwners": {` + nodeAttrsTagOwners + `}}`

	pm, err := NewPolicyManager([]byte(base), users, nodes.ViewSlice())
	require.NoError(t, err)

	require.Empty(t, pm.NodesWithChangedCapMap(),
		"no nodeAttrs means no node has a CapMap")

	// Add an app connector targeting tag:server (node 3 only).
	withConnector := `{
		"tagOwners": {` + nodeAttrsTagOwners + `},
		"nodeAttrs": [{
			"target": ["tag:server"],
			"app": {
				"tailscale.com/app-connectors": [
					{"name": "Internal", "connectors": ["tag:server"], "domains": ["internal.example.com"]}
				]
			}
		}]
	}`

	changed, err := pm.SetPolicy([]byte(withConnector))
	require.NoError(t, err)
	require.True(t, changed)

	delta := pm.NodesWithChangedCapMap()
	slices.Sort(delta)
	assert.Equal(t, []types.NodeID{3}, delta,
		"only the targeted node's app-connectors cap appeared")

	assert.Empty(t, pm.NodesWithChangedCapMap(),
		"NodesWithChangedCapMap drains on read")
}

func TestValidateNodeCapabilityName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cap     nodecap.Cap
		wantErr error
	}{
		{name: "app connectors allowed", cap: AppConnectorsCap, wantErr: nil},
		{name: "custom domain allowed", cap: "example.com/app/foo", wantErr: nil},
		{name: "non-allowlisted tailscale cap rejected", cap: "tailscale.com/app-nope", wantErr: ErrNodeAttrAppCapUnsupported},
		{name: "url scheme rejected", cap: "https://tailscale.com/app-connectors", wantErr: ErrCapNameInvalidForm},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateNodeCapabilityName(tt.cap)
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}

// TestAppConnectorUnsupportedCapRejected proves the allowlist is enforced at
// policy load, not just by the helper: an unsupported tailscale.com capability
// keeps the whole policy from loading, so no node ever receives a payload
// headscale cannot back.
func TestAppConnectorUnsupportedCapRejected(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := nodeAttrsTestNodes(users)

	policy := `{
		"tagOwners": {` + nodeAttrsTagOwners + `},
		"nodeAttrs": [{
			"target": ["tag:server"],
			"app": {
				"tailscale.com/cap/funnel": [{"name": "nope"}]
			}
		}]
	}`

	_, err := NewPolicyManager([]byte(policy), users, nodes.ViewSlice())
	require.ErrorIs(t, err, ErrNodeAttrAppCapUnsupported)
}

// appConnectorTestNodes returns the nodeAttrs fixtures with node 3
// (tag:server) advertising as an app connector.
func appConnectorTestNodes(users types.Users) types.Nodes {
	nodes := nodeAttrsTestNodes(users)
	for _, n := range nodes {
		if n.ID == 3 {
			n.Hostinfo = &tailcfg.Hostinfo{AppConnector: "true"}
		}
	}

	return nodes
}

// TestAppConnectorDNSRule verifies the filter rule that lets the nodes using
// a connector send it DNS queries over its peerapi: the client probes
// 0.0.0.0:53 (2000::53 for IPv6) before it answers a peer it does not share
// a user with, so without the rule a tagged connector refuses its clients.
func TestAppConnectorDNSRule(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := appConnectorTestNodes(users)

	policy := `{
		"tagOwners": {` + nodeAttrsTagOwners + `},
		"acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}],
		"nodeAttrs": [{
			"target": ["alice@example.com", "tag:server"],
			"app": {
				"tailscale.com/app-connectors": [{
					"name": "claude",
					"connectors": ["tag:server"],
					"domains": ["*.claude.ai"]
				}]
			}
		}]
	}`

	pm, err := NewPolicyManager([]byte(policy), users, nodes.ViewSlice())
	require.NoError(t, err)

	want := tailcfg.FilterRule{
		// alice's laptop (node 1); not the connector itself, not bob, who
		// is not targeted.
		SrcIPs:   []string{"100.64.0.1/32", "fd7a:115c:a1e0::1/128"},
		DstPorts: appConnectorDNSDsts,
	}

	rules, err := pm.FilterForNode(nodes[2].View())
	require.NoError(t, err)
	assert.Contains(t, rules, want, "the connector gets the DNS rule")

	for _, id := range []int{0, 1, 3} {
		rules, err := pm.FilterForNode(nodes[id].View())
		require.NoError(t, err)
		assert.NotContains(t, rules, want, "node %d is no connector", nodes[id].ID)
	}

	// Without --advertise-connector the node is no connector, whatever the
	// policy says: its client would refuse the queries anyway.
	nodes[2].Hostinfo = &tailcfg.Hostinfo{}
	rules, err = pm.FilterForNode(nodes[2].View())
	require.NoError(t, err)
	assert.NotContains(t, rules, want)
}

// TestAppConnectorDNSRuleNoClients verifies that a connector no other node
// uses gets no DNS rule, and that a configuration without domains (routes
// only) needs none.
func TestAppConnectorDNSRuleNoClients(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := appConnectorTestNodes(users)

	for name, policy := range map[string]string{
		"only the connector is targeted": `{
			"tagOwners": {` + nodeAttrsTagOwners + `},
			"nodeAttrs": [{"target": ["tag:server"], "app": {"tailscale.com/app-connectors": [
				{"connectors": ["tag:server"], "domains": ["example.com"]}]}}]
		}`,
		"routes only": `{
			"tagOwners": {` + nodeAttrsTagOwners + `},
			"nodeAttrs": [{"target": ["*"], "app": {"tailscale.com/app-connectors": [
				{"connectors": ["tag:server"], "routes": ["10.0.0.0/8"]}]}}]
		}`,
		"another connector": `{
			"tagOwners": {` + nodeAttrsTagOwners + `},
			"nodeAttrs": [{"target": ["*"], "app": {"tailscale.com/app-connectors": [
				{"connectors": ["tag:prod"], "domains": ["example.com"]}]}}]
		}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pm, err := NewPolicyManager([]byte(policy), users, nodes.ViewSlice())
			require.NoError(t, err)

			pm.mu.RLock()
			defer pm.mu.RUnlock()

			assert.Nil(t, pm.appConnectorDNSRuleLocked(nodes[2].View()))
		})
	}
}

// TestAppConnectorNeedsPeerRecompute verifies that an advertising connector
// coming online or going offline recomputes its peers, whose DNS routes
// follow it.
func TestAppConnectorNeedsPeerRecompute(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := appConnectorTestNodes(users)

	pm, err := NewPolicyManager([]byte(`{}`), users, nodes.ViewSlice())
	require.NoError(t, err)

	assert.True(t, pm.NodeNeedsPeerRecompute(nodes[2].View()))
	assert.False(t, pm.NodeNeedsPeerRecompute(nodes[0].View()))
}

// TestServesAppConnector verifies the connector match, which must agree
// with the client's own (tailscale.com/ipn/ipnlocal,
// reconfigAppConnectorLocked): "*" or one of the node's tags.
func TestServesAppConnector(t *testing.T) {
	t.Parallel()

	users := nodeAttrsTestUsers()
	nodes := nodeAttrsTestNodes(users)
	server, alice := nodes[2].View(), nodes[0].View()

	tests := []struct {
		connectors []string
		server     bool
		alice      bool
	}{
		{connectors: []string{"*"}, server: true, alice: true},
		{connectors: []string{"tag:server"}, server: true, alice: false},
		{connectors: []string{"tag:prod", "tag:server"}, server: true, alice: false},
		{connectors: []string{"tag:prod"}, server: false, alice: false},
		{connectors: nil, server: false, alice: false},
	}

	for _, tt := range tests {
		attr := appctype.AppConnectorAttr{Connectors: tt.connectors}
		assert.Equal(t, tt.server, ServesAppConnector(attr, server), "%v server", tt.connectors)
		assert.Equal(t, tt.alice, ServesAppConnector(attr, alice), "%v alice", tt.connectors)
	}
}
