package v2

import (
	"net/netip"
	"slices"

	"github.com/juanfont/headscale/hscontrol/types"
	"tailscale.com/tailcfg"
	"tailscale.com/types/appctype"
)

// App connectors are configured through the [AppConnectorsCap] node
// capability (see [Policy.compileNodeAttrs]). The client of a node running
// `tailscale set --advertise-connector` reads the capability, answers DNS
// queries for its domains over the peerapi and advertises the addresses it
// sees as routes. Two things are left to the control server: telling the
// other nodes to send those queries to the connector (the mapper's DNS
// routes) and allowing them to (the rule from
// [PolicyManager.appConnectorDNSRuleLocked]).

// appConnectorDNSDsts are the destinations a connector's client checks
// before it answers a peer's DNS query: the peer must be allowed to reach
// "the internet" on port 53, which the client probes as 0.0.0.0 for IPv4
// peers and 2000:: for IPv6 peers (tailscale.com/ipn/ipnlocal, peerapi.go).
var appConnectorDNSDsts = []tailcfg.NetPortRange{
	{IP: "0.0.0.0/32", Ports: tailcfg.PortRange{First: 53, Last: 53}},
	{IP: "2000::/128", Ports: tailcfg.PortRange{First: 53, Last: 53}},
}

// AppConnectors returns the app connector configurations in capMap.
// Payloads that do not decode are skipped; policy load does not validate
// them, as on Tailscale SaaS.
func AppConnectors(capMap tailcfg.NodeCapMap) []appctype.AppConnectorAttr {
	if len(capMap[AppConnectorsCap]) == 0 {
		return nil
	}

	var out []appctype.AppConnectorAttr

	for _, raw := range capMap[AppConnectorsCap] {
		attrs, err := tailcfg.UnmarshalNodeCapJSON[appctype.AppConnectorAttr](
			tailcfg.NodeCapMap{AppConnectorsCap: {raw}}, AppConnectorsCap,
		)
		if err != nil {
			continue
		}

		out = append(out, attrs...)
	}

	return out
}

// IsAppConnector reports whether node advertises itself as an app connector.
func IsAppConnector(node types.NodeView) bool {
	if !node.Valid() {
		return false
	}

	hi := node.Hostinfo()

	return hi.Valid() && hi.AppConnector().EqualBool(true)
}

// ServesAppConnector reports whether node is one of the connectors attr
// names, by the rule the client applies to itself: "*" or one of its tags.
func ServesAppConnector(attr appctype.AppConnectorAttr, node types.NodeView) bool {
	for _, c := range attr.Connectors {
		if c == "*" || node.HasTag(c) {
			return true
		}
	}

	return false
}

// appConnectorDNSRuleLocked returns the rule that lets nodes configured to
// use connector send it DNS queries, or nil when connector is not an
// advertising app connector or no other node uses it.
//
// A client answers peers owned by its own user without this check; the
// rule covers everyone else, notably clients of a tagged connector.
func (pm *PolicyManager) appConnectorDNSRuleLocked(
	connector types.NodeView,
) *tailcfg.FilterRule {
	if !IsAppConnector(connector) {
		return nil
	}

	var srcs []netip.Addr

	for id, capMap := range pm.nodeAttrsMap {
		if id == connector.ID() {
			continue
		}

		node, ok := pm.nodesByID[id]
		if !ok {
			continue
		}

		if slices.ContainsFunc(AppConnectors(capMap), func(a appctype.AppConnectorAttr) bool {
			return len(a.Domains) > 0 && ServesAppConnector(a, connector)
		}) {
			srcs = append(srcs, node.IPs()...)
		}
	}

	if len(srcs) == 0 {
		return nil
	}

	slices.SortFunc(srcs, netip.Addr.Compare)

	srcIPs := make([]string, 0, len(srcs))
	for _, ip := range slices.Compact(srcs) {
		srcIPs = append(srcIPs, netip.PrefixFrom(ip, ip.BitLen()).String())
	}

	return &tailcfg.FilterRule{
		SrcIPs:   srcIPs,
		DstPorts: slices.Clone(appConnectorDNSDsts),
	}
}
