package mapper

import (
	"net/netip"
	"slices"
	"strings"

	policyv2 "github.com/juanfont/headscale/hscontrol/policy/v2"
	"github.com/juanfont/headscale/hscontrol/types"
	"tailscale.com/tailcfg"
	"tailscale.com/types/dnstype"
	"tailscale.com/types/views"
)

// withAppConnectorRoutes returns dnsConfig with routes that send the domains of node's app connectors to the
// connectors' DNS-over-HTTPS endpoint on their peerapi
// (http://<ip>:<port>/dns-query). The connector answers the query and
// learns the addresses it returns; that is how it discovers routes.
//
// A domain gets no route while none of its connectors is usable: online,
// a peer of node and advertising its peerapi. It then resolves as any
// other name instead of failing. A node never routes the domains of a
// connector configuration it serves itself, which would loop its own
// lookups back to it.
func withAppConnectorRoutes(
	dnsConfig *tailcfg.DNSConfig,
	node types.NodeView,
	capMap tailcfg.NodeCapMap,
	peers views.Slice[types.NodeView],
) *tailcfg.DNSConfig {
	attrs := policyv2.AppConnectors(capMap)
	if len(attrs) == 0 {
		return dnsConfig
	}

	// Headscale without DNS settings sends no configuration, which a
	// client reads as "unchanged": it would keep a route to a connector
	// that has gone. Send one, empty or not, so routes can also go away.
	if dnsConfig == nil {
		dnsConfig = &tailcfg.DNSConfig{}
	}

	selfIsConnector := policyv2.IsAppConnector(node)

	for _, attr := range attrs {
		if selfIsConnector && policyv2.ServesAppConnector(attr, node) {
			continue
		}

		var resolvers []*dnstype.Resolver

		for _, peer := range peers.All() {
			if !peer.Online() || !policyv2.IsAppConnector(peer) ||
				!policyv2.ServesAppConnector(attr, peer) {
				continue
			}

			if url := peerAPIDNSURL(node, peer); url != "" {
				resolvers = append(resolvers, &dnstype.Resolver{Addr: url})
			}
		}

		if len(resolvers) == 0 {
			continue
		}

		for _, domain := range attr.Domains {
			// A route covers the name and everything below it, which is
			// what both "example.com" and "*.example.com" ask for.
			suffix := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(domain), "*."), ".")
			if suffix == "" {
				continue
			}

			if dnsConfig.Routes == nil {
				dnsConfig.Routes = make(map[string][]*dnstype.Resolver)
			}

			for _, r := range resolvers {
				if !slices.ContainsFunc(dnsConfig.Routes[suffix], func(have *dnstype.Resolver) bool {
					return have.Addr == r.Addr
				}) {
					dnsConfig.Routes[suffix] = append(dnsConfig.Routes[suffix], r)
				}
			}
		}
	}

	return dnsConfig
}

// peerAPIDNSURL returns the peerapi DNS endpoint of peer that node can
// reach, choosing the address family as the client does for exit node DNS
// (tailscale.com/ipn/ipnlocal, peerAPIBase): IPv4 when both have it.
func peerAPIDNSURL(node, peer types.NodeView) string {
	hi := peer.Hostinfo()
	if !hi.Valid() {
		return ""
	}

	var port4, port6 uint16

	for _, s := range hi.Services().All() {
		switch s.Proto { //nolint:exhaustive // only the peerapi ports matter
		case tailcfg.PeerAPI4:
			port4 = s.Port
		case tailcfg.PeerAPI6:
			port6 = s.Port
		}
	}

	var ap netip.AddrPort

	switch {
	case node.IPv4().Valid() && peer.IPv4().Valid() && port4 != 0:
		ap = netip.AddrPortFrom(peer.IPv4().Get(), port4)
	case node.IPv6().Valid() && peer.IPv6().Valid() && port6 != 0:
		ap = netip.AddrPortFrom(peer.IPv6().Get(), port6)
	default:
		return ""
	}

	return "http://" + ap.String() + "/dns-query"
}

// hasAppConnectors reports whether capMap configures any app connector,
// so callers can skip listing peers otherwise.
func hasAppConnectors(capMap tailcfg.NodeCapMap) bool {
	return len(capMap[policyv2.AppConnectorsCap]) > 0
}
