# Policy

Headscale implements a large portion of Tailscale's [policy
features](https://tailscale.com/docs/features/tailnet-policy-file), most notably access control based on
[ACLs](https://tailscale.com/docs/features/access-control/acls) and
[Grants](https://tailscale.com/docs/features/access-control/grants) or [Tailscale
SSH](https://tailscale.com/docs/features/tailscale-ssh). See [limitations](#limitations) to learn about missing features
and notable implementation differences between Headscale and Tailscale.

Headscale uses the same [huJSON](https://github.com/tailscale/hujson) based file format as Tailscale. By default, no
policy is loaded which means that Headscale allows all traffic between nodes. To start using a policy file[^1], specify
its path in the `policy.path` key in the [configuration file](configuration.md).

Headscale needs to be reloaded to pick up changes to the policy file. Either reload Headscale via its systemd service
(`sudo systemctl reload headscale`) or by sending a SIGHUP signal (`sudo kill -HUP $(pidof headscale)`) to the main
process. Headscale logs the result of policy processing after each reload.

Please have a look at Tailscale's policy related documentation to learn more:

- [Tailscale policy file](https://tailscale.com/docs/features/tailnet-policy-file): A description of supported sections
  within the policy file along with links to syntax references for each section.
- [ACLs](https://tailscale.com/docs/features/access-control/acls): How to configure access control using ACLs.
- [Grants](https://tailscale.com/docs/features/access-control/grants): Introduction to Grants with links to [syntax
  reference](https://tailscale.com/docs/reference/syntax/grants),
  [examples](https://tailscale.com/docs/reference/examples/grants) and a [migration guide from ACLs to
  Grants](https://tailscale.com/docs/reference/migrate-acls-grants).

## Getting started

Headscale supports both [ACLs](https://tailscale.com/docs/features/access-control/acls) and
[Grants](https://tailscale.com/docs/features/access-control/grants) to write an access control policy. We recommend the
use of Grants since ACLs are considered legacy and will not receive new features by Tailscale.

### Allow All

If you define a policy file but completely omit the `"acls"` or `"grants"` section, Headscale will default to an [allow
all](https://tailscale.com/docs/reference/examples/acls#allow-all-default-acl) policy. This means all devices connected
to your tailnet will be able to communicate freely with each other.

```json title="policy.json"
{}
```

### Deny All

To [prevent all communication within your tailnet](https://tailscale.com/docs/reference/examples/acls#deny-all), you can
include an empty array for the `"grants"` section in your policy file.

```json title="policy.json"
{
  "grants": []
}
```

### More examples

- See our documentation on [subnet routers](routes.md#subnet-router) and [exit nodes](routes.md#exit-node) to learn how
  to restrict their use or how to automatically approve them.
- The Tailscale documentation provides a large collection of configuration examples:
    - [ACL examples](https://tailscale.com/docs/reference/examples/acls)
    - [Grants examples](https://tailscale.com/docs/reference/examples/grants)
    - [SSH configuration](https://tailscale.com/docs/features/tailscale-ssh#configure-tailscale-ssh)
    - [Define a tag](https://tailscale.com/docs/features/tags#define-a-tag)

______________________________________________________________________

## Limitations

- [Device postures](https://tailscale.com/docs/features/device-posture) and the related sections such as `postures` or
  `srcPosture` aren't supported.
- [IP sets](https://tailscale.com/docs/features/tailnet-policy-file/ip-sets) aren't supported.
- A subset of [Autogroups](#autogroups) are available.

## Refused policies

Headscale refuses some policies Tailscale's hosted service refuses too. A refused policy is never served:

- a policy that is stored when Headscale starts, in `policy.mode: file` and `database` alike, stops startup, with the
  validation error in the log. Correct the document, then start Headscale again; in database mode, the
  [FAQ's recovery steps](../about/faq.md#my-policy-is-stored-in-the-database-and-headscale-refuses-to-start-due-to-an-invalid-policy-how-can-i-recover)
  store a corrected policy while the server will not start;
- a reload that reads one, by SIGHUP in either mode, logs the error and keeps the policy in force, and the API and
  `headscale policy set` refuse to store one, so the running policy never changes to a refused document.

The refusals, each with the error Headscale logs:

- `user:*@domain` names every user of an email domain, and only as a source or destination of a rule. As a tag owner
  it is refused with `only tag:name, group:name, role autogroups, or user@domain are allowed`, as a group member with
  `invalid group member type`: list the users.
- A grant with `via` steers traffic through the nodes carrying its tags. Its `dst` accepts only prefixes, hosts and
  `autogroup:internet`; anything else is refused with `cannot use via with non-IP dsts`. A prefix that overlaps the
  Tailscale address ranges, except the 4via6 range, is refused with `cannot use via with tailscale IPs`. Write the
  prefix the router serves, or `autogroup:internet`.

## Autogroups

Headscale supports several [Autogroups](https://tailscale.com/docs/reference/targets-and-selectors#autogroups) that
automatically include users, destinations, or devices with specific properties. Autogroups provide a convenient way to
write policy rules without manually listing individual users or devices.

### [`autogroup:internet`](https://tailscale.com/docs/reference/targets-and-selectors#autogroupinternet)

Allows access to the internet through [exit nodes](routes.md#exit-node). Can only be used in policy destinations.

```json title="policy.json"
{
  "grants": [
    {
      "src": ["alice@"],
      "dst": ["autogroup:internet"],
      "ip": ["*"]
    }
  ]
}
```

### [`autogroup:member`](https://tailscale.com/docs/reference/targets-and-selectors#autogrouprole)

Includes all [personal (untagged) devices](registration.md/#identity-model).

```json title="policy.json"
{
  "grants": [
    {
      "src": ["autogroup:member"],
      "dst": ["tag:prod-app-servers"],
      "ip": ["80,443"]
    }
  ]
}
```

### [`autogroup:tagged`](https://tailscale.com/docs/reference/targets-and-selectors#autogrouptagged)

Includes all devices that [have at least one tag](registration.md/#identity-model).

```json title="policy.json"
{
  "grants": [
    {
      "src": ["autogroup:tagged"],
      "dst": ["tag:monitoring"],
      "ip": ["9090"]
    }
  ]
}
```

### [`autogroup:self`](https://tailscale.com/docs/reference/targets-and-selectors#autogroupself)

Includes devices where the same user is authenticated on both the source and destination. Does not include tagged
devices. Can only be used in policy destinations.

```json title="policy.json"
{
  "grants": [
    {
      "src": ["autogroup:member"],
      "dst": ["autogroup:self"],
      "ip": ["*"]
    }
  ]
}
```

!!! warning "The current implementation of `autogroup:self` is inefficient"

    Using `autogroup:self` may cause performance degradation on the Headscale coordinator server in large deployments,
    as filter rules must be compiled per-node rather than globally and the current implementation is not very efficient.

    If you experience performance issues, consider using more specific policy rules or limiting the use of
    `autogroup:self`.

    ```json title="policy.json"
    {
      "grants": [
        // The following rules allow internal users to communicate with their
        // own nodes in case autogroup:self is causing performance issues.
        {
          "src": ["boss@"],
          "dst": ["boss@"],
          "ip": ["*"]
        },
        {
          "src": ["dev1@"],
          "dst": ["dev1@"],
          "ip": ["*"]
        },
        {
          "src": ["intern1@"],
          "dst": ["intern1@"],
          "ip": ["*"]
        }
      ]
    }
    ```

### [`autogroup:nonroot`](https://tailscale.com/docs/reference/targets-and-selectors#other-built-in-targets)

Used in Tailscale SSH rules to allow access to any user except root. Can only be used in the `users` field of SSH rules.

```json title="policy.json"
{
  "ssh": [
    {
      "action": "accept",
      "src": ["autogroup:member"],
      "dst": ["autogroup:self"],
      "users": ["autogroup:nonroot"]
    }
  ]
}
```

### [`autogroup:danger-all`](https://tailscale.com/docs/reference/targets-and-selectors#autogroupdanger-all)

This autogroup resolves to all IP addresses (`0.0.0.0/0` and `::/0`) which also includes all IP addresses outside the
standard Tailscale IP ranges. This autogroup can only be used as source.

## Node Attributes

[Node attributes](https://tailscale.com/docs/reference/syntax/policy-file#node-attributes) allow for device-specific
configuration and attributes. At least the following node attributes are currently supported by Headscale[^2]:

- `drive:access`, `drive:share`: [Taildrive support](https://tailscale.com/docs/features/taildrive).
- `suggest-exit-node`, `suggest-exit-node-ui`: [Automatic exit node selection](routes.md#automatic-exit-node-selection).
- `nextdns:<profile>`, `nextdns:no-device-info`: [NextDNS integration](https://tailscale.com/docs/integrations/nextdns).
  Be sure to set NextDNS as global resolver in the [configuration](configuration.md).
- `magicdns-aaaa`: Respond to AAAA queries on the local [MagicDNS](https://tailscale.com/docs/features/magicdns)
  resolver at 100.100.100.100.
- `disable-ipv4`: Selectively disable IPv4 for specific nodes. This may be useful to work around [CGNat
  conflicts](https://tailscale.com/docs/reference/troubleshooting/network-configuration/cgnat-conflicts).
- `randomize-client-port`: Allocate a [random port for WireGuard
  traffic](https://tailscale.com/docs/reference/syntax/policy-file#randomizeclientport) instead of the static default
  port 41641.
- `disable-captive-portal-detection`: [Disable automatic captive portal
  detection](https://tailscale.com/docs/integrations/captive-portals#disable-captive-portal-detection).
- `ssh-behavior-v1`: Run Tailscale SSH sessions on a Linux node without `su`, PAM or a login environment, so `ssh -tt`
  keeps job control but `~/.profile` is not read. Tailscale's own control plane sets it on every node; Headscale leaves
  it off.

```json title="policy.json"
{
  "nodeAttrs": [
    {
      // Enable MagicDNS AAAA records for all nodes
      "target": ["*"]
      "attr": ["magicdns-aaaa"]
    }
  ]
}
```

The `attr` field above carries key-only capabilities. A `nodeAttrs` entry may instead (or additionally) carry an `app`
field for *valued* capabilities — a capability name mapped to a list of JSON payloads, matching Tailscale's `app` field.
Headscale passes these payloads through unmodified. [App Connectors](#app-connectors) are delivered this way via the
`tailscale.com/app-connectors` capability.

Capability names in the `tailscale.com` domain are only accepted when Headscale implements what the capability promises;
`tailscale.com/app-connectors` is currently the only one. Names in your own domain, such as `example.com/app/my-cap`,
always pass through.

## Network-wide policy options

The following options are applied for the entire tailnet. Consider [node attributes](#node-attributes) for a more
fine-grained configuration instead.

- `randomizeClientPort`: Allocate a [random port for WireGuard
  traffic](https://tailscale.com/docs/reference/syntax/policy-file#randomizeclientport) instead of the static default
  port 41641.

```json title="policy.json"
{
  // Use a random WireGuard port for the entire tailnet
  "randomizeClientPort": true
}
```

- `derpMap`: Add custom DERP regions or remove regions from the DERP map, like a
  [Tailscale policy file](https://tailscale.com/docs/reference/derp-servers/custom-derp-servers). See
  [DERP](derp.md#customize-the-derp-map-in-the-policy) for the rules.

```json title="policy.json"
{
  // Do not use the New York DERP region
  "derpMap": {
    "Regions": {
      "1": null
    }
  }
}
```

[^1]: Headscale also allows to store the policy in the database. This is typically only required in case a [web
    interface](integration/web-ui.md) is used.

[^2]: Other key-only node attributes can be used as well. Find them in the client source code with `grep -E ' Cap ' tailcfg/nodecap/nodecap.go` or by using [GitHub code search (requires
    login)](https://github.com/search?q=repo%3Atailscale%2Ftailscale+language%3Ago+path%3Atailcfg%2Fnodecap%2Fnodecap.go+%2F+Cap+%2F&type=code).

## App Connectors

Headscale supports [App Connectors](https://tailscale.com/kb/1281/app-connectors), which route traffic for specific
domains through designated connector nodes. This is useful for reaching internal applications or services that are only
reachable from certain nodes in your tailnet.

App connectors are configured exactly as they are in Tailscale: through the [`app`](#node-attributes) field of a
`nodeAttrs` entry, using the `tailscale.com/app-connectors` capability. The `target` selects the nodes that receive the
configuration: the connectors and the nodes that use them. A connector node must also be started with
`tailscale set --advertise-connector`.

```json title="policy.json"
{
  "tagOwners": {
    "tag:connector": ["admin@"]
  },
  "nodeAttrs": [
    {
      "target": ["*"],
      "app": {
        "tailscale.com/app-connectors": [
          {
            "name": "Internal Apps",
            "connectors": ["tag:connector"],
            "domains": ["internal.example.com", "*.corp.example.com"],
            "routes": ["10.0.0.0/8"]
          }
        ]
      }
    }
  ]
}
```

### Configuration fields

The objects under `tailscale.com/app-connectors` use Tailscale's [app connector
attribute](https://tailscale.com/kb/1281/app-connectors) format. Headscale passes them through unmodified to the targeted
nodes and reads `connectors` and `domains` to route the other targeted nodes' DNS queries (see [How it
works](#how-it-works)).

| Field | Required | Description |
|-------|----------|-------------|
| `name` | No | A human-readable name for this collection of domains. |
| `connectors` | Yes | A list of tags (e.g. `tag:connector`) or `*` that identifies which nodes serve as connectors for these domains: an advertising node with one of the tags, or any advertising node for `*`. |
| `domains` | Yes | Domain names to route through the connector. Supports wildcards like `*.example.com`. |
| `routes` | No | Optional IP prefixes to advertise as routes, in addition to routes discovered dynamically from DNS. |

### Auto-approving routes

App connectors work as dynamic subnet routers under the hood. When a connector resolves DNS for a configured domain, it
advertises the resulting IP addresses as subnet routes. For these routes to take effect automatically, configure
`autoApprovers` to approve routes from the connector nodes:

```json title="policy.json"
{
  "autoApprovers": {
    "routes": {
      "0.0.0.0/0": ["tag:connector"],
      "::/0": ["tag:connector"]
    }
  }
}
```

Without `autoApprovers`, each dynamically discovered route requires manual approval.

### How it works

1. Declare the app connector configuration in a `nodeAttrs` entry whose `target` selects the connector nodes and the
   nodes that should use them.
2. Configure `autoApprovers` to auto-approve routes from your connector tags.
3. Start the connector node with `tailscale set --advertise-connector`. It receives the domain configuration via the
   `tailscale.com/app-connectors` capability.
4. Headscale sends every other targeted node a DNS route for each configured domain to the connector's DNS-over-HTTPS
   endpoint on its peer API (`http://<connector address>:<port>/dns-query`). Both `example.com` and `*.example.com`
   route the name and all names below it. When several connectors serve a domain, the route lists each of them.
5. The connector answers those queries and advertises the addresses it sees as routes. Traffic for those addresses is
   then routed through the connector.

A domain gets a DNS route only while one of its connectors is online, visible to the node and advertising
(`--advertise-connector`); otherwise it resolves like any other name. A connector does not route the domains it serves
itself. Nodes that use a connector must accept the DNS configuration from Headscale (`--accept-dns`, the default).

A connector answers DNS queries only from nodes that may reach "the internet" on port 53. Headscale adds that rule to
the connector's packet filter for the targeted nodes; no ACL entry is needed for it.

### Choosing which nodes use a connector

The `target` decides which nodes send their DNS queries for the domains to the connector. Which nodes use the routes
the connector advertises is decided by the policy, as for any subnet router: a node gets a route only if an ACL or grant
lets it reach it. To turn a connector on for some nodes only, give the routes to those nodes and keep the other rules
from covering them. Note that a `*` source includes every approved route, so `{"src": ["*"], "dst": ["*:*"]}` hands
the connector's routes to every node.

### Example: multiple connectors

```json title="policy.json"
{
  "tagOwners": {
    "tag:web-connector": ["admin@"],
    "tag:db-connector": ["admin@"]
  },
  "groups": {
    "group:dba": ["alice@"]
  },
  "nodeAttrs": [
    {
      "target": ["tag:web-connector", "autogroup:member"],
      "app": {
        "tailscale.com/app-connectors": [
          {
            "name": "Web Applications",
            "connectors": ["tag:web-connector"],
            "domains": ["*.internal.example.com", "dashboard.corp.example.com"]
          }
        ]
      }
    },
    {
      "target": ["tag:db-connector", "group:dba"],
      "app": {
        "tailscale.com/app-connectors": [
          {
            "name": "Database Access",
            "connectors": ["tag:db-connector"],
            "domains": ["db.internal.example.com"],
            "routes": ["10.20.30.0/24"]
          }
        ]
      }
    }
  ]
}
```

[^1]: Headscale also allows to store the policy in the database. This is typically only required in case a [web
    interface](integration/web-ui.md) is used.

[^2]: Other key-only node attributes can be used as well. Find them in the client source code with `grep -E '^\s+NodeAttr\w+' tailcfg/tailcfg.go` or by using [GitHub code search (requires
    login)](https://github.com/search?q=repo%3Atailscale%2Ftailscale%20language%3Ago%20path%3Atailcfg%2Ftailcfg.go%20symbol%3A%2FNodeAttr%5Cw%2B%2F&type=code).
