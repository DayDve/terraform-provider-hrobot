# Design

## Goals

- Manage Hetzner Robot resources as code: **only what makes sense in IaC** (declarative,
  long-lived state). One-off imperative operations are out of the main scope.
- Full server lifecycle — order, rename, OS reinstall, cancel, import — with explicit opt-in
  for anything that costs money or destroys data.
- Testable without real servers: a stateful fake API validated against our own OpenAPI spec.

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
- **An empty list is a `404`** (`GET /server` → `SERVER_NOT_FOUND "No server found"`,
  `GET /key` → `NOT_FOUND "No keys found"`, ...).
- Success: `200`, `201` on create.
- Errors: `{"error": {"status", "code", "message"}}`; `400 INVALID_INPUT` adds `missing` / `invalid`.
- **Rate limit → `403 RATE_LIMIT_EXCEEDED`** with `max_requests` and `interval` (not `429`;
  the docs say `max_request`).
  Limits are per endpoint and low (e.g. `GET /server` 200/h, `POST /reset` 50/h, orders 20/day).
- **`401` is never retried**: 3 failed logins block the client IP for 10 minutes.
- `503` during maintenance.
- vSwitch server status is `processing` in reality (the docs say `in process`).
- Servers are addressed by **server number**; addressing by IP is deprecated.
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
- **Rate limit wait.** The API tells the limit and window but not when the window frees up.
  Backoff 5, 10, 20, 40, 60, 60… seconds, at most **2 minutes** in total (a constant), then an
  error naming the limit and the endpoint.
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
  A generic store is extracted when the second resource needs one.
- No fault injection in the fake until an acceptance test needs it: client unit tests cover
  rate limits and maintenance.
- Acceptance tests run Terraform (pinned, copied from the official `hashicorp/terraform` image
  and passed as `TF_ACC_TERRAFORM_PATH`) against the provider in-process:
  - **against the fake** via `resource.UnitTest`: always, without `TF_ACC`, each test with its
    own fake instance, so tests run in parallel;
  - **against the real API** with the standard `TF_ACC=1`: the same scenario is run again for
    resources marked safe (SSH keys, vSwitches). One scenario, two backends — no separate
    smoke tests.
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
| `ssh.agent` | — | use ssh-agent (`SSH_AUTH_SOCK`), default `true` |
| `ssh.private_key` | — | optional, sensitive |

SSH is needed only for `installimage` installations. Like a provisioner `connection` block,
provider configuration is never stored in state, so the private key does not leak there.

### Safety switches

Destructive or paid operations require an explicit environment variable. Without it the
provider fails **at plan time** with a clear error, never in the middle of an apply.

| Env var | Allows | Why |
|---|---|---|
| `HROBOT_ALLOW_SERVER_ORDER=true` | ordering a server (create, replace) | costs money |
| `HROBOT_ALLOW_SERVER_CANCEL=true` | cancelling a server (destroy, replace) | destroys the server |
| `HROBOT_ALLOW_SERVER_REINSTALL=true` | changing the `os` block, or adding it to an existing server | wipes the disks |

Import, reads and non-destructive updates (e.g. server name) never require a switch.
To stop managing a server without cancelling it, use a `removed` block with
`lifecycle { destroy = false }` or `terraform state rm`.

## Scope

| Resource | Data sources | API |
|---|---|---|
| `hrobot_ssh_key` | `hrobot_ssh_key`, `hrobot_ssh_keys` | `/key` |
| `hrobot_server` | `hrobot_server`, `hrobot_servers`, `hrobot_server_products` | `/server`, `/order/server`, `/boot/{n}/linux`, `/boot/{n}/rescue`, `/reset` |
| `hrobot_auction_server` | — | `/order/server_market`, the rest as above |
| `hrobot_vswitch` | `hrobot_vswitch` | `/vswitch` |
| `hrobot_firewall` | — | `/firewall/{n}` |
| `hrobot_rdns` | — | `/rdns` |

`hrobot_vswitch` lists its member servers inline (`servers`), there is no separate attachment
resource. `hrobot_firewall` keeps its rules inline; reuse goes through Terraform locals / modules.

Out of scope: reset / Wake-on-LAN / rescue as standalone operations, traffic statistics,
Storage Box, traffic warnings. Reset and rescue are used internally (reinstall) and may later be
exposed as Terraform actions.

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
| Order parameters | `product_id`, `location`, `addons` | `product_id`, `addons` |
| Billing | — | hourly with a monthly cap |

```hcl
resource "hrobot_server" "app1" {
  product_id = "AX42-1"
  location   = "FSN1"
  name       = "app1"

  os {
    dist            = "Ubuntu 24.04 LTS base"        # installed by Hetzner
    # installimage  = file("installimage/app.conf")  # OR our own installimage config
    authorized_keys = [hrobot_ssh_key.me.fingerprint]
    # user_data     = file("cloud-init/app.yaml")    # cloud-init, installimage only
  }
}
```

### Reading servers

`GET /server` and `GET /server/{n}` share a limit of 200 requests per hour, while Terraform
reads every server of a configuration on each plan. All server reads therefore use one
`GET /server` per provider process: concurrent reads wait for the same request, and every write
to a server drops the cache. The list has everything the provider exposes, so `GET /server/{n}`
(which adds only availability flags) is not used. Unlike the docs say, the list also carries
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
to check `os.dist`), `locations`, `addons` (`id`, `name`, `min`, `max`). Prices are not exposed:
nothing in a configuration decides on them.

- Product IDs are variants that differ only in their description: `AX42-1`, `AX42-2`,
  `Dell PowerEdge™ R470 DX154-1`. A server reports the product name instead (`AX42` in
  `GET /server`), so `product_id` cannot be recovered on import.
- Auction lots are given by their ID, copied from the auction page; there is no auction data
  source and no automatic selection. All lots offer only the rescue system: auction servers are
  installed with `installimage`.
- The auction catalog of the API (`GET /order/server_market/product`) matches the public page
  <https://www.hetzner.com/sb/> (its feed `live_data_sb.json`): same lot IDs, same net prices
  (checked 2026-11-27 on a test account, 69 lots). The Robot web interface shows fewer lots at
  higher prices; the API is not affected by that.
- An auction `product_id` missing from the catalog only warns at plan time: the catalog of
  another account might differ, and a sold lot fails the order anyway.
- Orders are sent one at a time, even when Terraform creates several servers in parallel
  (the Robot web interface mixes up lots when several are ordered at once; the API behaviour
  with parallel orders is unknown). See Attribute semantics for what the lock covers.

### Lifecycle

| Operation | API | Switch |
|---|---|---|
| Create | order → poll `GET .../transaction/{id}` until `ready` → OS installation if `os` is set | ORDER |
| Read | the cached `GET /server` list | — |
| Rename | `POST /server/{n}` (`server_name`) | — |
| OS (re)install | see below | REINSTALL (not on create) |
| Delete | `POST /server/{n}/cancellation` | CANCEL |
| Import | the cached `GET /server` list | — |

### Attribute semantics

| Attribute | On change |
|---|---|
| `product_id`, `location` | `hrobot_server`: **replace** (cancel + order); `hrobot_auction_server`: order-only, ignored after create (the lot is gone once bought) |
| `name` | in-place rename |
| `os` block | in-place OS reinstall (see below) |
| `addons` | order-only, ignored after create; empty by default |
| `cancellation_date` (default `now`), `reserve_location` (default `false`) | used on destroy only |
| `server_number`, `ipv4_address`, `ipv6_network`, `ips`, `subnets`, `datacenter`, `status`, `cancelled`, `transaction_id` | computed |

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
  the transaction list instead, listed right before the request (no clock comparison): exactly
  one new transaction for the same product (location and addons) → adopt it and keep waiting; none →
  a plain error, the next apply orders again; several (another process ordered at the same
  time) → an error listing the transaction IDs. The order `comment` cannot be used as a marker:
  a comment sends the order to manual processing.
- `addons` are empty by default, as in Robot: **without `primary_ipv4` the server has no IPv4
  address**. The provider never adds a paid addon by itself; the documentation says so up front.
  `addons` is a list, not a set: a product may need an addon more than once (`min` and `max` in
  the catalog; e.g. `primary_ipv4` exactly twice), and Robot checks the counts.
- Robot accepts no order without an SSH key or a root password, so ordering needs the `os`
  block (its `authorized_keys`); an imported server may have none.

Import:

- `product_id`, `location` and `addons` cannot be read back (a server reports `AX52`, not the
  variant `AX52-1`), so they are null after import. The first plan takes them from the
  configuration as an in-place update that only records them, without an API call and without
  replacing the server, provided they match the server: `product_id` is a variant of the
  server's product and `location` starts the `datacenter` (`FSN1` for `FSN1-DC14`). A mismatch
  fails the plan: the wrong server was imported.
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

### OS installation: the `os` block

Installation is an action, not an infrastructure object, so it is an optional block of the
server, not a resource. The block records the installation Terraform performed; the OS itself
cannot be read back from the API.

- Exactly one of `dist` (Hetzner installs) or `installimage` (our config: RAID, partitions,
  extra disks bought with the server).
- `authorized_keys` (**required**) — fingerprints of keys stored in Robot.
- `user_data` (optional, `installimage` only) — cloud-init config applied on first boot.
  `dist` + `user_data` fails at plan time: Hetzner's installation has no hook for it.

| Case | Mechanism |
|---|---|
| Create with `dist` | `dist` is passed with the order |
| Create with `installimage` | order → rescue → `installimage` over SSH → reboot |
| Change of `dist` | `POST /boot/{n}/linux` → `POST /reset/{n}` → wait |
| Change of `installimage` | rescue → `installimage` over SSH → reboot |
| `os` added to an existing server (e.g. after import) | treated as a reinstall |
| `os` removed | nothing happens |
| only `authorized_keys` changed | nothing happens; applied on the next install |
| `user_data` changed | reinstall (it is part of the installation) |

- After import the block is empty in state, so an imported server with an `os` block in the
  configuration fails at plan time unless REINSTALL is allowed: configuration and reality never
  silently diverge.
- A failed installation leaves the previous `os` value in state; the next apply retries it.
- Reinstalls done outside Terraform are not detected (documented limitation).
- `lang` is not exposed: Linux images offer only `en`, which the client always sends.

#### Root password

There is no password attribute; the root password is never set by Terraform.
`installimage` disables it whenever SSH keys are present (rescue activated with keys): root gets
`*` in `/etc/shadow` and `PermitRootLogin without-password`. Without keys it would copy the
Hetzner-generated rescue password into the new system — hence `authorized_keys` is required and
`FORCE_PASSWORD` is not supported. Orders pass `authorized_key[]`, never `password`.
Whether Hetzner's own `dist` installation leaves a password when keys are given is to be checked
on a live server. A password, if really needed, is set as a hash via `user_data`.

#### Cloud-init (`user_data`)

`installimage` has no cloud-init support but runs a post-install script inside the chroot of the
new system (`-x <file>`). The provider generates that script:

1. installs the `cloud-init` package;
2. writes the NoCloud seed `/var/lib/cloud/seed/nocloud/{user-data,meta-data}` — no
   `network-config`; `instance-id` is unique per installation;
3. writes `/etc/cloud/cloud.cfg.d/99-hrobot.cfg` with `network: {config: disabled}` and
   `datasource_list: [NoCloud, None]`;
4. installs a systemd unit ordered after `cloud-final.service` that creates
   `/etc/cloud/cloud-init.disabled`, so cloud-init runs exactly once.

Network configuration stays with `installimage`: cloud-init takes network settings only from
system config and the datasource, never from user data, and both are locked down above.
Explicit `runcmd` / `write_files` can still change anything — that is the user's call.
A raw `post_install` script is not exposed (YAGNI) until cloud-init proves insufficient.

`installimage` flow: activate rescue with `authorized_keys` → reset → wait for SSH with the rescue
host key from the activation response → upload the config and run `installimage` → reboot →
wait for SSH with a **different** host key.

The SSH key is checked **only when the plan contains an `installimage` installation**: then, at
plan time, a key from ssh-agent / `ssh.private_key` must match one of `authorized_keys` registered
in Robot, otherwise the plan fails listing local and Robot fingerprints. Without such an
installation SSH is not used at all: no agent is required and the `ssh` block may be omitted.
Keys are never uploaded implicitly.

## Backlog (after the core is done)

- Terraform actions for reset / rescue.
- Standalone fake server binary (`cmd/hrobot-fake`) for manual `terraform apply` runs.
- Detect OS reinstalls done through Robot: compare the host key of `GET /boot/{n}/linux/last`
  with the one of our installation and clear `os` in state on mismatch (then the import rule
  applies). Manual `installimage` from rescue stays undetectable.
- `hrobot_failover`. Runtime switching (keepalived and the like) fights with Terraform:
  document `ignore_changes = [active_server_ip]`.
- `hrobot_firewall_template` (mainly for `is_default`, applied to newly ordered servers).
- Additional IPs and subnets: `hrobot_server_addon`, `hrobot_ips`, `hrobot_subnets`,
  separate MACs (`hrobot_ip_mac`, `hrobot_subnet_mac`).
