# Design

## Goals

- Manage Hetzner Robot resources as code: **only what makes sense in IaC** (declarative,
  long-lived state). One-off imperative operations are out of the main scope.
- Full server lifecycle — order, rename, OS reinstall, cancel, import — with explicit opt-in
  for anything that costs money or destroys data.
- Testable without real servers: a stateful fake API validated against our own OpenAPI spec.
- What the Robot web interface does, through the API only: Terraform never connects to the
  servers it manages.

## Stack

| Concern | Choice |
|---|---|
| Language | Go (latest stable) |
| Provider SDK | `terraform-plugin-framework` (protocol v6), Terraform and OpenTofu |
| Tests | `terraform-plugin-testing`, `httptest` |
| Spec validation | `kin-openapi` |
| Docs | `tfplugindocs` |
| Build | `docker buildx bake` (multi-stage `Dockerfile`) |
| Release | `goreleaser` inside the buildx pipeline, GPG-signed, Terraform Registry |

## Repository layout

```
main.go
api/                      hand-written OpenAPI spec of the endpoints we use, its validator
internal/client/          Robot API client, one file per API domain
internal/fake/            stateful in-memory fake of the Robot API
internal/provider/        provider, resources, data sources (one file per resource + its test)
examples/                 examples consumed by tfplugindocs
docs/                     generated documentation (do not edit by hand)
Dockerfile, docker-bake.hcl, .golangci.yml
```

## Robot API facts that shape the design

Source: <https://robot.hetzner.com/doc/webservice/en.html> (HTML only, no OpenAPI).
The Rust crate [`hrobot`](https://docs.rs/crate/hrobot/latest) keeps an errata of places where
the docs differ from reality — consult it when writing the spec.

- Base URL `https://robot-ws.your-server.de`, HTTP Basic Auth (webservice user).
- Requests: `application/x-www-form-urlencoded`; arrays as `key[]=a&key[]=b`.
- Responses: JSON wrapped in an envelope: `{"key": {...}}`, lists as `[{"key": {...}}, ...]`.
  Exception: vSwitch endpoints return bare objects, and updating a vSwitch returns nothing.
- **An empty list is a `404`**, e.g. `GET /server` → `SERVER_NOT_FOUND "No server found"`,
  `GET /key` → `NOT_FOUND "No keys found"`; only `GET /vswitch` answers `[]`.
- Success: `200`, `201` on create, `202` on applying a firewall configuration.
- Errors: `{"error": {"status", "code", "message"}}`; `400 INVALID_INPUT` adds `missing` / `invalid`.
- **Rate limit → `403 RATE_LIMIT_EXCEEDED`** with `max_requests` and `interval` (not `429`;
  the docs say `max_request`).
  Limits are per endpoint and low (e.g. `GET /server` 200/h, `POST /reset` 50/h, orders 20/day).
- **`401` is never retried**: 3 failed logins block the client IP for 10 minutes.
- `503` during maintenance.
- vSwitch server status is `processing` in reality (the docs say `in process`).
- vSwitches, checked on a test account (2026-12-05), differ from the docs: creating answers
  `200`, updating `201` with no body, either of `name` and `vlan` may be sent alone. A change
  of name or VLAN locks the vSwitch for about 15 seconds, visible only as
  `409 VSWITCH_IN_PROCESS` to the next write; creating does not. `vlan` is checked against
  4000–4091 only: two vSwitches may share one. Cancelled `now`, a vSwitch is gone at once
  (`404`).
- Servers are addressed by **server number**; addressing by IP is deprecated.
- Firewalls, checked on an account with 91 servers (2026-12-07): every one was active, with
  `whitelist_hos`, without `filter_ipv6`, and with rules named `Allow all` that accept anything
  (two incoming, one outgoing): what Robot sets up, as the account has no templates. According
  to the docs, `DELETE` answers with `rules: {}`.
- Firewall writes, checked on one server (2026-12-30), its configuration restored afterwards:
  a `POST` keeps the rules of a direction it leaves out, and an empty `rules[input]=` or
  `rules[output]=` clears them. An address comes back as `1.2.3.4/32`; a subnet with host bits
  (`203.0.113.5/24`) is a `400 INVALID_INPUT`. Port ranges and lists (`1000-2000`, `80,443`)
  and flags (`syn&ack`) come back as sent. An active firewall without outgoing rules discards
  every outgoing packet, answers included: the server answered neither ping nor TCP.
- Reverse DNS, checked on the same account (2026-12-07): every main IPv4 address has an entry,
  most with the PTR Hetzner sets up, `static.D.C.B.A.clients.your-server.de` (the address
  reversed), some with an older form joining the octets by dashes (their order not checked);
  IPv6 addresses have entries only where set. PTRs come lower case, without a trailing dot,
  IPv6 addresses compressed. One entry was once returned with an empty PTR, but not on the next read. What `DELETE`
  leaves for a main address is not documented.
- `GET /boot/{n}/linux/last` reports the last installation done by Robot (`POST /boot/{n}/linux`
  or the Linux tab of the web interface): `dist`, `active` and the SSH host key fingerprints of
  the installed system, without a date. An image installed with the order, or by `installimage`
  from the rescue system, leaves no record: `404 NOT_FOUND` (checked on an account with 91
  servers, 2026-12-04). A record of 2026-12-02 was still there, host keys included, on
  2026-12-28; how much longer it is kept is not known.
- Deprecated and therefore out of scope: Storage Box (moved to the Hetzner Console API),
  `POST /ip/{ip}` and `POST /subnet/{ip}` traffic warnings (removed on 2027-01-12).

### Client rules

- Domain methods are one-liners over generic helpers that unwrap the envelope by key
  (empty key = bare object) and turn a list `404` into an empty list.
- Forms are built as `url.Values` by hand (no struct-tag encoder).
- One error type carrying status, code, message, `missing` / `invalid` and rate limit data;
  non-JSON error bodies (e.g. a maintenance page) become the same type with a truncated body.

| Situation | Behaviour |
|---|---|
| `401` | never retried; see the auth gate below |
| `403 RATE_LIMIT_EXCEEDED`, `503` | retried for any method (the request was not processed) |
| network error / timeout | retried for `GET` only: a repeated `POST` could order a second server |
| context cancelled | stop immediately |

- **Auth gate.** Terraform runs 10 operations in parallel, and 3 failed logins block the IP.
  The first request of a client goes alone while the others wait for it; after a `401` every
  further request fails fast without reaching the API, so a wrong password costs exactly one
  failed login per run. Only a success or a `4xx` other than `401`/`403` proves the credentials:
  a rate limit or a maintenance page may come from in front of the authentication.
- **Orders.** Robot answers `401` to every `/order/...` request, catalogs included, until
  ordering is enabled in Robot (Administration → Settings → Web Service Settings → Ordering).
  Before its first order request a client proves the credentials with `GET /key`; a `401` from
  `/order/...` then means ordering is disabled, says so, and does not close the auth gate.
- **Retries.** A rate limit, a `503`, and a transport error of a `GET` (a write may have
  arrived) are retried. The API tells the limit and window but not when the window frees up:
  the waits are 5, 10, 20 and 40 seconds and then what is left of **2 minutes** in total (a
  constant), then the last error, naming the limit and the endpoint for a rate limit.
- Per-request HTTP timeout 60 s; `User-Agent: terraform-provider-hrobot/<version>`.
- Debug logging via `tflog`: method, path, status, duration. Bodies and credentials are never logged.
- Minimise calls: list once and cache per provider run where an endpoint has a tight limit
  (notably `GET /server`, see Servers → Reading servers).
- Async operations (`in process` states) are polled with configurable timeouts.

## Testing strategy

- `api/openapi.yaml` (OpenAPI 3.1: Robot returns `null` almost everywhere) is the source of truth
  for the fake. It is embedded by the `api` package and grows endpoint by endpoint.
- Every request the fake receives and every response it returns is validated against the spec
  (`kin-openapi`), so the fake cannot silently drift:
  - an invalid request is a client bug: the fake answers like Robot (`400 INVALID_INPUT`) and
    reports a violation that fails the test;
  - an invalid response is a fake bug: reported as a violation.
- Robot forms are PHP-style (`key[]=a`, `rules[input][0][name]=ssh`), which `kin-openapi` cannot
  decode; the `api` package registers its own decoder, so the spec describes request bodies as
  plain nested objects (`authorized_key: [string]`, `rules: {input: [...]}`). The validator and the
  decoder live in `api`: the fake and the smoke proxy both use them.
- The fake is stateful (in-memory) so that acceptance tests exercise real CRUD sequences.
  Async transitions (`in process` → `ready`) advance by the number of reads, not by timers.
  Each API domain keeps its own state: no generic store has been needed.
- No fault injection in the fake until an acceptance test needs it: client unit tests cover
  rate limits and maintenance.
- Acceptance tests run Terraform (pinned, copied from the official `hashicorp/terraform` image
  and passed as `TF_ACC_TERRAFORM_PATH`) against the provider in-process:
  - **against the fake** via `resource.UnitTest`: always, without `TF_ACC`, each test with its
    own fake instance, so tests run in parallel;
  - **against the real API** with the standard `TF_ACC=1`: the same scenario is run again for
    resources marked safe (SSH keys, vSwitches). One scenario, two backends — no separate
    smoke tests. Resources not safe to write (servers, firewalls, reverse DNS) are tested
    against the fake; a read-only test checks their endpoints on the real API against the spec.
- Server orders are never placed for real. The order request is checked by a client test that
  sends it with `test=true` through the validating proxy (in `smoke` only, never in
  `smoke-readonly`); Terraform cannot run it, since no server is ever delivered.
- Accounts with ordering disabled (production accounts usually are) answer 401 on the order
  endpoints: the real API tests that read them skip there.
- Real API runs go through a local validating proxy (the same validator as the fake) in front of
  `robot-ws.your-server.de`, so real requests and responses are checked against the spec and the
  spec cannot drift from reality. Provider and client code stay unaware of it.
- Wrong credentials: every Terraform command in a test starts a new provider and thus a new
  client, so the client's auth gate does not protect a test run. A single credentials check runs
  once per test binary (`GET /key`); after a `401` all real API tests fail without contacting the
  API. `TF_ACC=1` without credentials is an error, not a silent skip.
- `docker buildx bake smoke` runs the real API tests with the credentials passed as build
  secrets (never stored in image layers) and with the build cache disabled for that stage.
- OpenTofu is tested closer to the release.

## Provider configuration

| Attribute | Env var | Notes |
|---|---|---|
| `username` | `HROBOT_USERNAME` | webservice user |
| `password` | `HROBOT_PASSWORD` | sensitive |
| `endpoint` | `HROBOT_ENDPOINT` | default `https://robot-ws.your-server.de`; used by tests |

### Safety switches

Destructive or paid operations require an explicit environment variable. Without it the
provider fails **at plan time** with a clear error, never in the middle of an apply; only a
change of the one-shot `dist`, `boot` and `install_count` is ignored with a warning instead,
where the state has a value to keep (see OS and boot).

| Env var | Allows | Why |
|---|---|---|
| `HROBOT_ALLOW_SERVER_ORDER=true` | ordering a server (create, replace) | costs money |
| `HROBOT_ALLOW_SERVER_CANCEL=true` | cancelling a server (destroy, replace) | destroys the server |
| `HROBOT_ALLOW_SERVER_REINSTALL=true` | installing a `dist` on an existing server (a new one, or again by `install_count`), apart from the installation that completes an order | wipes the disks |
| `HROBOT_ALLOW_SERVER_RESET=true` | changing `boot` (rescue on or off, then a reset) | interrupts the server |
| `HROBOT_ALLOW_IP_CANCEL=true` | removing `primary_ipv4` from `addons` | the address is gone for good |

Import, reads and non-destructive updates (e.g. server name) never require a switch.
To stop managing a server without cancelling it, use a `removed` block with
`lifecycle { destroy = false }` or `terraform state rm`.

## Scope

| Resource | Data sources | API |
|---|---|---|
| `hrobot_ssh_key` | `hrobot_ssh_key`, `hrobot_ssh_keys` | `/key` |
| `hrobot_server` | `hrobot_server`, `hrobot_servers`, `hrobot_server_products` | `/server`, `/order/server`, `/boot/{n}/linux`, `/boot/{n}/rescue`, `/reset`, `/ip/{ip}/cancellation` |
| `hrobot_auction_server` | — | `/order/server_market`, the rest as above |
| `hrobot_vswitch` | `hrobot_vswitch` | `/vswitch` |
| `hrobot_firewall` | — | `/firewall/{n}` |
| `hrobot_rdns` | — | `/rdns/{ip}` |

`hrobot_vswitch` lists its member servers inline (`servers`), there is no separate attachment
resource. `hrobot_firewall` keeps its rules inline; reuse goes through Terraform locals / modules.

Out of scope: anything the Robot web interface does not offer, and of what it offers:
monitoring (absent from the API), Wake-on-LAN, VNC and Windows installations, traffic
statistics, Storage Box, traffic warnings. Installing beyond a Hetzner image (`installimage`,
cloud-init) is left to configuration management, started from the rescue system.

## SSH keys: `hrobot_ssh_key`

```hcl
resource "hrobot_ssh_key" "me" {
  name       = "me"                              # in-place rename
  public_key = file("~/.ssh/id_ed25519.pub")     # replace
}
```

- Attributes: `name`, `public_key`, computed `fingerprint` (the import ID). `type`, `size`,
  `created_at` are not exposed: nothing in a configuration needs them.
- `public_key` accepts one key in OpenSSH format and is compared by the key itself: the comment
  and whitespace are ignored, so a `.pub` file and Robot's copy of it never show a diff.
  The key is sent to Robot without the comment.
- `fingerprint` (MD5, `aa:bb:...`, as Robot computes it) is calculated from `public_key` at plan
  time, so resources referring to the key see the real value in the plan.
- Create checks `GET /key/{fingerprint}` first and fails with an import hint if the key is
  already in Robot: adopting it silently would let `destroy` delete a key Terraform never created.
  If the `POST` fails without an answer from the API, the key is looked up again and, when found,
  taken into state (it did not exist before the request).
- Data sources: `hrobot_ssh_key` by exactly one of `fingerprint` or `name` (several keys with the
  same name are an error), `hrobot_ssh_keys` lists all keys.
- Safe for the real API: tests generate a throwaway key named `tf-acc-...`.

## Servers: `hrobot_server` and `hrobot_auction_server`

The central and most dangerous resources. They share reading, renaming, cancellation, import and
OS installation; they differ only in how the server is ordered.

| | `hrobot_server` | `hrobot_auction_server` |
|---|---|---|
| Order | `POST /order/server/transaction` | `POST /order/server_market/transaction` |
| `product_id` | product variant, e.g. `AX42-1` (see `hrobot_server_products`) | Server AuctionID (integer), copied from the auction page |
| Order parameters | `product_id`, `location`, `addons`, `authorized_keys` | `product_id`, `addons`, `authorized_keys` |
| `dist` | installed after delivery (see OS and boot) | the same |
| Import | the server's product is a variant of `product_id` | the server's product is `Server Auction` |
| Billing | — | hourly with a monthly cap |

### Reading servers

`GET /server` and `GET /server/{n}` share a limit of 200 requests per hour, while Terraform
reads every server of a configuration on each plan. All server reads therefore use one
`GET /server` per provider process: concurrent reads wait for the same request, and every write
to a server drops the cache. The list has everything the provider exposes, so `GET /server/{n}`
(which adds only availability flags) is not used. Contrary to the docs, the list also carries
`linked_storagebox` (checked on an account with 90 servers).

| Attribute | Robot field | Notes |
|---|---|---|
| `server_number` | `server_number` | the ID; vSwitch, firewall and rDNS take it as is |
| `name` | `server_name` | not unique, so servers are looked up by number only |
| `product` | `product` | |
| `datacenter` | `dc` | e.g. `FSN1-DC14` |
| `ipv4_address` | `server_ip` | null for IPv6-only servers |
| `ipv6_network` | `server_ipv6_net` | |
| `ips` | `ip` | single IPs, the main one included; Robot sends `null` for none |
| `subnets` | `subnet` | `{ip, mask}`; Robot sends `null` for none |
| `status` | `status` | `ready` or an installation state (documented as `in process`) |
| `cancelled` | `cancelled` | |

Not exposed: `traffic`, `paid_until`, availability flags, `linked_storagebox` (the only Storage
Box still served by Robot, the free BX10, cannot be created through the API).

Data sources: `hrobot_server` by `server_number`, `hrobot_servers` lists all servers.

### Products

`hrobot_server_products` lists the standard products for ordering (`GET /order/server/product`)
as a map by product ID: `name`, `description`, `traffic`, `dists` (installable images, also used
to check `dist`), `locations`, `addons` (`id`, `name`, `min`, `max`). Prices are not exposed:
nothing in a configuration depends on them.

- Product IDs are variants that differ only in their description: `AX42-1`, `AX42-2`,
  `Dell PowerEdge™ R470 DX154-1`. A server reports the product name instead (`AX42` in
  `GET /server`), so `product_id` cannot be recovered on import.
- Auction lots are given by their ID, copied from the auction page; there is no auction data
  source and no automatic selection. The catalog lists only the rescue system for every lot, and
  an order with a `dist` is refused (`INVALID_INPUT`, invalid `dist`; checked with a test order on
  2026-12-02): lots are delivered in the rescue system, and an image is installed afterwards.
- The auction catalog of the API (`GET /order/server_market/product`) matches the public page
  <https://www.hetzner.com/sb/> (its feed `live_data_sb.json`): same lot IDs, same net prices
  (checked 2026-11-27 on a test account, 69 lots). The Robot web interface shows fewer lots at
  higher prices; the API is not affected by that.
- An auction `product_id` missing from the catalog only warns at plan time: the catalog of
  another account might differ, and a sold lot fails the order anyway.
- Orders are sent one at a time, standard and auction ones under the same lock, even when
  Terraform creates several servers in parallel (the Robot web interface mixes up lots when
  several are ordered at once; the API behaviour with parallel orders is unknown). See
  Attribute semantics for what the lock covers.

### Lifecycle

| Operation | API | Switch |
|---|---|---|
| Create | order → poll `GET .../transaction/{id}` until `ready` → install `dist`, if set | ORDER |
| Read | the cached `GET /server` list | — |
| Rename | `POST /server/{n}` (`server_name`) | — |
| OS install, boot | see OS and boot | REINSTALL, RESET |
| IPv4 cancellation | `POST /ip/{ip}/cancellation` (`now`) | IP_CANCEL |
| Delete | `POST /server/{n}/cancellation` | CANCEL |
| Import | the cached `GET /server` list | — |

### Attribute semantics

| Attribute | On change |
|---|---|
| `product_id`, `location` | `hrobot_server`: **replace** (cancel + order; for `location` only when it names another location than the server is in); `hrobot_auction_server`: order-only, ignored after create with a warning (the lot is gone once bought; another server is another resource) |
| `name` | in-place rename |
| `authorized_keys`, `dist`, `boot`, `install_count` | one-shot: used by the action they belong to (see OS and boot) |
| `addons` | chosen on order; afterwards only removing `primary_ipv4` (IPv4 cancellation) |
| `cancellation_date` (default `now`), `reserve_location` (default `false`) | used on destroy only |
| `server_number`, `ipv4_address`, `ipv6_network`, `ips`, `subnets`, `datacenter`, `status`, `cancelled`, `transaction_id`, `host_key_fingerprints` | computed |

Ordering:

- **An accepted order is a created resource.** Create waits for `ready` up to the create timeout
  (`timeouts` block, default 2 hours; delivery takes from minutes to days). If the timeout runs
  out or the apply is interrupted, the resource stays in state with its `transaction_id`,
  `status = "in process"` and no `server_number`, and create ends with a warning, not an error:
  an error would taint the resource, and the next apply would cancel it and order again.
  - Reads check the transaction until the server is ready, then fill in the server attributes.
    A transaction cancelled by Hetzner removes the resource from state.
  - Resources that need `server_number` in the same apply fail; the next apply creates them.
  - An undelivered order cannot be destroyed: Robot has no API to cancel a transaction.
- Orders are sent one at a time per provider process: a lock covers the order `POST` and its
  reconciliation (seconds), not the delivery, so servers ordered together are delivered in
  parallel. Two concurrent orders for the same product would make reconciliation ambiguous.
- An order `POST` that fails with a network error is never retried. The provider reconciles via
  the transaction list of its kind (`/order/server/transaction` or
  `/order/server_market/transaction`) instead, listed right before the request (no clock
  comparison): exactly one new transaction for the same product (location and addons) → adopt
  it and keep waiting; none → a plain error, the next apply orders again; several (another
  process ordered at the same time) → an error listing the transaction IDs. The order
  `comment` cannot be used as a marker: a comment sends the order to manual processing.
- `addons` are empty by default, as in Robot: **without `primary_ipv4` the server has no IPv4
  address**. The provider never adds a paid addon by itself; the documentation says so up front.
  `addons` is a list, not a set: a product may need an addon more than once (`min` and `max` in
  the catalog; e.g. `primary_ipv4` exactly twice), and Robot checks the counts.

Addons after the order:

- The web interface changes no addons of an existing server, and neither does the API, with
  one exception: the main IPv4 address can be cancelled (`/ip/{ip}/cancellation`).
  Removing `primary_ipv4` from `addons` therefore cancels it, at once; any other change of
  `addons`, adding `primary_ipv4` back included, fails at plan time. Products that need an IPv4
  address (Dell, Mac Mini) are expected to refuse the cancellation; Robot's error is reported.
- Whether a server keeps `primary_ipv4` is read back: an address cancelled outside Terraform
  drops it from `addons` in state, and the configuration has to follow, since adding it back
  fails.
- Ordering a main IPv4 for a server without one is not known to be possible: Robot offers
  `additional_ipv4`, subnets and failover IPs to a server with an IPv4 address
  (`GET /order/server_addon/{n}/product`), and every server checked had one.

Import:

- `product_id`, `location` and `addons` cannot be read back exactly (a server reports `AX52`,
  not the variant `AX52-1`), so they are null after import. The first plan takes them from the
  configuration as an in-place update that only records them, without an API call and without
  replacing the server, provided they match the server: `product_id` is a variant of the
  server's product, `location` starts the `datacenter` (`FSN1` for `FSN1-DC14`) and `addons`
  lists `primary_ipv4` exactly when the server has an IPv4 address. A mismatch fails the plan:
  the wrong server was imported.
- `hrobot_auction_server` imports only servers whose product is `Server Auction`, the same
  check refuses them for `hrobot_server`. Its `product_id` cannot be checked (the server does
  not report its lot) and is taken from the configuration as is.
- A cancelled server cannot be imported: withdraw the cancellation in Robot first.
- `location` replaces the server only when it names another location than the server is in:
  setting the current one (`FSN1` for `FSN1-DC14`) or removing it only updates the state.

Cancellation:

- Destroy reads `GET /server/{n}/cancellation` first. `cancellation_date` defaults to `now`; a
  date before `earliest_cancellation_date` fails with a clear error naming that date.
- `reserve_location` is sent as configured when Robot offers a reservation, otherwise `false`
  (as the API requires); `true` without a reservation offer is an error.
- A server already cancelled is not cancelled again: destroy only removes it from state.
- A server cancelled outside Terraform warns at plan time; once it is gone from the server list,
  the resource leaves the state. Withdrawing a cancellation is not supported.

### OS and boot

The provider does what the Robot web interface does with a server: install an image of Hetzner
(`dist`) and boot the server normally or into the rescue system. Anything beyond — own
partitioning with `installimage`, cloud-init, configuration — belongs to configuration
management such as Ansible, started from the rescue system. Terraform talks to the Robot API
only, never to the servers: a CI runner has a different address on every run, and a server may
have no public IPv4 at all.

```hcl
resource "hrobot_server" "app1" {
  product_id      = "AX42-1"
  location        = "FSN1"
  addons          = ["primary_ipv4"]
  name            = "app1"
  authorized_keys = [hrobot_ssh_key.me.fingerprint]
  dist            = "Ubuntu 24.04 LTS base" # null: delivered in the rescue system
  boot            = "normal"                # normal with a dist, rescue without one; later either
}
```

- `authorized_keys` (**required**): fingerprints of keys stored in Robot, given to every system
  an action brings up — the delivered one, an installation, the rescue system. Robot accepts no
  order without a key or a root password, and the provider never sends a password.
- `dist`: an image of `hrobot_server_products` (`dists`), installed after delivery (see
  Installation after an order). Null leaves the server in the rescue system Robot delivers it
  in. `"Rescue system"` itself is refused at plan time: that is `boot = "rescue"`.
- `boot`: `normal` (rescue off, then a reset) or `rescue` (rescue on with `authorized_keys`, then
  a reset). The reset is `hw`, the reset button of the web interface.
- `install_count` (default `0`): raising it installs `dist` again, for reinstalling the same
  image as the web interface can; lowering it fails at plan time, so that rolling back a
  configuration never reinstalls by accident.
- `host_key_fingerprints` (computed): the SSH host key fingerprints of the system Robot
  installed last (`GET /boot/{n}/linux/last`), by key type as Robot reports them (`RSA`,
  `ECDSA`, `ED25519` → SHA256 in base64, without the `SHA256:` prefix of `ssh-keygen -l`).
  Robot reports no public keys, so configuration management scans the keys and checks them
  against these before trusting the first connection. Null where Robot reports none: a server
  Terraform has not installed. A system installed by `installimage`, or given new host keys,
  is not seen by Robot; configuration management finds out when the keys do not match.

These attributes are **one-shot**, like the parameters of an order: they are used by the
action they belong to, and the state records the values of the last action Terraform performed.
Robot cannot report whether a server runs its OS or the rescue system — only whether the rescue
system is armed for the next boot — nor what is on its disks, so reads keep them, with one
exception: an installation done by Robot (see Installation seen by reads).

| Change against the state | Without the switch | With the switch |
|---|---|---|
| `dist`, or a higher `install_count` | ignored, with a warning | REINSTALL: `POST /boot/{n}/linux` → reset → `boot = "normal"` |
| `boot` | ignored, with a warning | RESET: `POST` / `DELETE /boot/{n}/rescue` → reset |
| only `authorized_keys` | ignored: recorded by the next action | — |

- After an order `boot` is `normal` with a `dist` and `rescue` without one; a `boot` in the
  configuration that says otherwise fails at plan time.
- Removing an attribute from the configuration keeps its value in state and does nothing
  (except for an outstanding installation, see Installation after an order).
- An undelivered order ignores changes, with a warning, until the server is delivered.
- On a delivered server `dist` is not checked at plan time (except `"Rescue system"`): Robot
  refuses an unknown image in `POST /boot/{n}/linux`, before anything is reset. The language is
  always `en`, the only one Robot offers.
- Before arming an installation or the rescue system, whatever is armed is disarmed
  (`DELETE /boot/{n}/linux`, `/rescue`), so a repeated action and jobs left in the web interface
  do not get in the way.
- After import `dist`, `boot` and `host_key_fingerprints` are null: Terraform did nothing yet.
  The first value set is a change like any other (a `dist` reinstalls, a `boot` resets), under
  the same switches; `authorized_keys` is taken from the configuration.
- A change cannot be ignored where the state has no value to keep instead — `dist` or `boot`
  after import, `dist` after an order without one: Terraform accepts no plan that drops a
  configured value for a null. Without its switch such a change fails the plan.
- A new `dist` together with `boot = "rescue"` fails at plan time: an installation boots its OS.
- An action is done when Robot reports the job taken (`active` is `false` again on
  `/boot/{n}/linux` or `/boot/{n}/rescue`): the server has booted it. An installation then goes
  on by itself, as after the web interface; its `host_key_fingerprints` are read from
  `GET /boot/{n}/linux/last`. Waiting is limited by the `update` timeout (30 minutes by
  default, polled every 30 seconds); on timeout the action fails and the state keeps its
  previous values, so the next apply repeats it.
- A server whose reset types (`GET /reset/{n}`) lack `hw` fails the plan of an action.
- The root password is never set: actions always pass keys, and a password in an answer of
  Robot is never stored.

#### Installation after an order

Orders never carry a `dist`: auction orders refuse one, and installing after delivery the same
way for both resources gives `host_key_fingerprints` to every server Terraform installs. Create
orders, waits for delivery and installs `dist`, if set, as REINSTALL does, all within the
create timeout. ORDER covers this installation, REINSTALL is not needed.

- `dist` is checked at plan time, since Robot would refuse it only once the server is bought:
  against the `dists` of the product for `hrobot_server`, against the images of the standard
  catalog for `hrobot_auction_server` (its own catalog lists only the rescue system).
- When create cannot install — the delivery outlasts the create timeout, the job is not taken
  in time, Robot refuses — it ends with a warning, not an error: an error would taint the
  server, and the next apply would cancel it. The state keeps `dist` and `boot` of the
  configuration (Terraform accepts no other result for configured values) and marks the
  installation as outstanding in private state.
- While it is outstanding, every plan of a delivered server shows an update that installs
  `dist`, without REINSTALL: it completes the order.
- Whoever installed the server otherwise in between (`installimage` is not seen by Robot)
  removes `dist` from the configuration: the state then records `dist = null` and
  `boot = "rescue"`, what Terraform did, and the mark is dropped. A `dist` set later is a
  reinstallation under REINSTALL.

#### Installation seen by reads

Reads call `GET /boot/{n}/linux/last` for servers with a `dist` in state — the ones Terraform
installed or is to install — one request each (`/boot` allows 500 per hour):

- `404`, or an installation not yet taken (`active = true`): nothing changes.
- An installation taken with other host keys than the state has: Robot installed the server
  outside Terraform (the web interface, another tool). The state takes its `dist` and
  `host_key_fingerprints`, with `boot = "normal"`, and the plan warns.
- While an installation is outstanding, any installation taken completes the order; the plan
  warns only if it is another image than `dist`.
- Fingerprints missing in state for the image in state are filled in, and nothing else
  changes: Robot reported them late for Terraform's own installation.

## vSwitch: `hrobot_vswitch`

```hcl
resource "hrobot_vswitch" "lan" {
  name    = "lan"                               # in place
  vlan    = 4000                                # in place, 4000–4091
  servers = [hrobot_server.app.server_number]   # in place
}
```

- Attributes: `name`, `vlan`, `servers` (a set of server numbers, empty when left out: the
  resource owns the membership), computed `id` (the import ID), `cancelled`, `subnets` and
  `cloud_networks`. Subnets are ordered for a vSwitch and cloud networks are coupled in the
  Hetzner Console: both are read only.
- Changing `vlan` cuts the servers off each other until their VLAN interfaces are
  reconfigured, but loses nothing: it is applied in place without a safety switch. Robot
  checks the uniqueness of VLANs only where it matters, for a server in two vSwitches
  (`VSWITCH_VLAN_NOT_UNIQUE`); the plan does not.
- An update sends only what changed of `name` and `vlan`; subnets, cloud networks and
  `cancelled` are left to the next read.
- Servers join and leave with one request each, then apply polls `GET /vswitch/{id}` until no
  server is `processing`, within the create or update timeout. A planned server Robot has not
  connected then (`failed`, or gone) fails the apply; the state keeps the membership Robot
  reports, or, if it cannot be read, the one before.
- A read counts a `ready` or `processing` server as a member; a `failed` one, or one gone from
  the vSwitch (e.g. cancelled), is not, so the next plan adds it again.
- A server number unknown at plan time is fine; a null one (a server ordered but not delivered
  yet) fails the plan with that explanation.
- A write refused with `VSWITCH_IN_PROCESS` is repeated after the poll interval until the
  timeout.
- Destroy cancels the vSwitch `now`: it is free, a later date is of no use. A vSwitch
  cancelled outside Terraform (at a later date) is kept in state with a warning; destroying it
  leaves it to Robot, with a warning too.
- If creating fails without an answer from the API, the error says so: names and VLANs are
  not unique, so the vSwitch cannot be told apart from others, and is to be imported if it
  was created.
- Data source `hrobot_vswitch` by exactly one of `id` or `name` (several vSwitches with the
  same name are an error).
- Safe for the real API: the scenario runs there too, without servers (the test account has
  none).

## Firewall: `hrobot_firewall`

```hcl
resource "hrobot_firewall" "app" {
  server_number    = hrobot_server.app.server_number   # replace
  status           = "active"                          # or disabled
  filter_ipv6      = false
  hetzner_services = true                              # whitelist_hos

  input = [
    { name = "ssh", ip_version = "ipv4", src_ip = "203.0.113.0/24", protocol = "tcp", dst_port = "22", action = "accept" },
  ]
  output = [{ name = "all", action = "accept" }]
}
```

- The firewall of a server always exists: the resource manages its configuration.
  `status` defaults to `active`, `filter_ipv6` to false, `hetzner_services` to true (as Robot
  sets them up), `input` and `output` to no rules. Rules apply top down, at most 10 per
  direction; only `action` is required.
- The plan fails what Robot refuses or ignores: addresses without `ip_version = "ipv4"`, a
  protocol without `ip_version`, `icmp` for IPv6 (ICMPv6 always passes), `tcp_flags` without
  `tcp`, ports with a protocol other than `tcp` or `udp`, subnets with host bits, malformed
  addresses, ports and flags.
- Apply sends the whole configuration in one `POST`, a direction without rules as an empty
  `rules[direction]=`, then polls `GET /firewall/{n}` until the status is no longer
  `in process`, within the timeout; `FIREWALL_IN_PROCESS` is repeated as for vSwitches. Once Robot accepts the configuration, the state takes the plan, also when
  waiting fails: Robot applies it anyway (a create is then tainted). How Robot echoes
  addresses and ports is left to the next read. Reads, too, wait out a change in process.
- Create replaces a configuration that filters nothing: only rules that accept anything (or no
  rules at all while disabled: an active firewall discards a direction without rules), and no
  `filter_ipv6`. Anything else was set up outside Terraform: create fails with an import hint,
  so that destroy never clears what Terraform did not set.
- Reads compare addresses as prefixes (`1.2.3.4` is `1.2.3.4/32`) and keep the configured
  form; an empty rule name is null.
- Destroy clears the configuration (`DELETE`): the server is no longer filtered. The docs do not
  say which status Robot leaves; if it stays active, destroy disables it, as it would discard
  everything without rules. A server that is gone takes its firewall out of state.
- Import by server number. Templates (`template_id`) are not supported: Robot copies a template
  into the rules and forgets it. `port` and `server_ip` are not exposed.
- Tested against the fake only; the read-only run checks the firewall of a real server against
  the spec.

## Reverse DNS: `hrobot_rdns`

```hcl
resource "hrobot_rdns" "app" {
  ip  = hrobot_server.app.ipv4_address
  ptr = "app.example.com"
}
```

- `ip` is an address of the account: IPv4, or any address of an IPv6 subnet. A change replaces
  the resource. The plan fails an address not written as Robot writes it (IPv6 compressed,
  lower case), so that another spelling of the same address never replaces it; import takes
  any spelling.
- `ptr` changes in place. The plan fails anything but a lower-case host name without a
  trailing dot, the form Robot reports.
- Create reads the entry first. None, an empty PTR or the PTR Hetzner sets up for this IPv4
  address (either form, dashes in either order) is replaced; another PTR was set outside Terraform: create fails with an import hint. Create and
  update both `POST` (it creates or updates); `PUT`, which fails on an existing entry, is not
  used.
- Destroy restores what Hetzner sets up: for IPv4 its PTR, `static.D.C.B.A.clients.your-server.de`;
  for IPv6 it deletes the entry. An entry that is gone, or has an empty PTR, leaves the state;
  so does an address no longer of the account (`IP_NOT_FOUND`).
- Import by IP address.
- Tested against the fake only: the test account has no addresses. The read-only run checks
  the entry of the main address of a server against the spec. `GET /rdns`, the list, is not
  used: on the same account it took over a minute at times.

## Backlog (after the core is done)

- A Terraform action for a plain reset, without a change of `boot`.
- Standalone fake server binary (`cmd/hrobot-fake`) for manual `terraform apply` runs.
- Ordering `primary_ipv4` for a server without an IPv4 address, if Robot offers it there.
- `hrobot_failover`. Runtime switching (keepalived and the like) fights with Terraform:
  document `ignore_changes = [active_server_ip]`.
- `hrobot_firewall_template` (mainly for `is_default`, applied to newly ordered servers).
- Additional IPs and subnets: `hrobot_server_addon`, `hrobot_ips`, `hrobot_subnets`,
  separate MACs (`hrobot_ip_mac`, `hrobot_subnet_mac`). Robot offers `additional_ipv4`,
  `subnet_ipv4_24` … `_29`, failover IPs and subnets (`GET /order/server_addon/{n}/product`);
  orders of IPv4 need a RIPE `reason`, and an address ordered for an existing server has to be
  configured in its OS by hand.
