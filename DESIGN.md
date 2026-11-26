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
api/openapi.yaml          hand-written spec of the endpoints we use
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
- Success: `200`, `201` on create.
- Errors: `{"error": {"status", "code", "message"}}`; `400 INVALID_INPUT` adds `missing` / `invalid`.
- **Rate limit → `403 RATE_LIMIT_EXCEEDED`** with `max_request` and `interval` (not `429`).
  Limits are per endpoint and low (e.g. `GET /server` 200/h, `POST /reset` 50/h, orders 20/day).
- **`401` is never retried**: 3 failed logins block the client IP for 10 minutes.
- `503` during maintenance → retry with backoff.
- Servers are addressed by **server number**; addressing by IP is deprecated.
- Deprecated and therefore out of scope: Storage Box (moved to the Hetzner Console API),
  `POST /ip/{ip}` and `POST /subnet/{ip}` traffic warnings (removed on 2027-01-12).

### Client rules

- Retry `503` and `403 RATE_LIMIT_EXCEEDED` with backoff bounded by the context deadline.
- Minimise calls: list once and cache per provider run where an endpoint has a tight limit
  (notably `GET /server`).
- Async operations (`in process` states) are polled with configurable timeouts.

## Testing strategy

- `api/openapi.yaml` is the source of truth for the fake. Every request the fake receives and
  every response it returns is validated against the spec, so the fake cannot silently drift.
- The fake is stateful (in-memory) so that acceptance tests exercise real CRUD sequences,
  including async transitions (`in process` → `ready`) and error injection (rate limits, 503).
- Acceptance tests start the fake in-process and point the provider at it via `endpoint`.
- Smoke tests against the real API cover only server-independent resources
  (SSH keys, vSwitches) and server ordering (standard and auction) with `test=true`.

## Provider configuration

| Attribute | Env var | Notes |
|---|---|---|
| `username` | `HROBOT_USERNAME` | webservice user |
| `password` | `HROBOT_PASSWORD` | sensitive |
| `endpoint` | `HROBOT_ENDPOINT` | default `https://robot-ws.your-server.de`; used by tests |

### Safety switches

Destructive or paid operations require an explicit environment variable. Without it the
provider fails **at plan time** with a clear error, never in the middle of an apply.

| Env var | Allows | Why |
|---|---|---|
| `HROBOT_ALLOW_SERVER_ORDER=true` | ordering a server (create, replace) | costs money |
| `HROBOT_ALLOW_SERVER_CANCEL=true` | cancelling a server (destroy, replace) | destroys the server |
| `HROBOT_ALLOW_SERVER_REINSTALL=true` | OS reinstall | wipes the disks |

Import, reads and non-destructive updates (e.g. server name) never require a switch.
To stop managing a server without cancelling it, use a `removed` block with
`lifecycle { destroy = false }` or `terraform state rm`.

## Scope

| Resource | Data sources | API |
|---|---|---|
| `hrobot_ssh_key` | `hrobot_ssh_key`, `hrobot_ssh_keys` | `/key` |
| `hrobot_server` | `hrobot_server`, `hrobot_servers`, `hrobot_server_products` | `/server`, `/order/server*`, `/boot/{n}/linux`, `/reset` |
| `hrobot_vswitch` | `hrobot_vswitch` | `/vswitch` |
| `hrobot_firewall` | — | `/firewall/{n}` |
| `hrobot_rdns` | — | `/rdns` |

`hrobot_vswitch` lists its member servers inline (`servers`), there is no separate attachment
resource. `hrobot_firewall` keeps its rules inline; reuse goes through Terraform locals / modules.

Out of scope: reset / Wake-on-LAN / rescue as standalone operations, traffic statistics,
Storage Box, traffic warnings. Reset and rescue are used internally (reinstall) and may later be
exposed as Terraform actions.

## `hrobot_server`

The central and most dangerous resource; it gets the most careful design.

### Lifecycle

| Operation | API | Switch |
|---|---|---|
| Create | `POST /order/server/transaction` (or `server_market`), poll `GET .../transaction/{id}` until `ready` | ORDER |
| Read | `GET /server/{n}` | — |
| Rename | `POST /server/{n}` (`server_name`) | — |
| Reinstall OS | `POST /boot/{n}/linux` → `POST /reset/{n}` → wait | REINSTALL |
| Delete | `POST /server/{n}/cancellation` | CANCEL |
| Import | `GET /server/{n}`, `GET /boot/{n}/linux/last` | — |

### Attribute semantics

| Attribute | Kind | On change |
|---|---|---|
| `product_id`, `location` | order parameters, readable back from `GET /server` | **replace** (cancel + order) |
| `server_name` | updatable | in-place rename |
| `dist` | OS installation parameter | **in-place reinstall** |
| `authorized_keys` | used on order and reinstall only | stored, no API call; applied on the next reinstall |
| `addons` | order-only | ignored after create |
| `password` | order-only, sensitive | ignored for now (see backlog) |
| `cancellation_date`, `reserve_location` | used on destroy only | stored, no API call |
| `server_number`, `server_ip`, `server_ipv6_net`, `transaction_id`, `host_keys` | computed | — |

- `lang` is not exposed: Linux images offer only `en`, which the client always sends.
  Add an optional attribute only if a real choice ever appears.
- Ordering is resumable: the transaction ID is persisted in state as soon as the order is
  accepted, so an interrupted apply resumes waiting instead of ordering a second server.
- Provisioning may take from minutes to days: create / reinstall timeouts are configurable.
- Reinstall completion: the boot config becomes inactive after the reset; then wait until SSH
  answers with the host key returned on activation (details settled in the iteration).
- After import, OS parameters come from `GET /boot/{n}/linux/last`. If there is no record
  (e.g. installed manually), the first plan adopts the configured values **without** a reinstall.

## Backlog (after the core is done)

- Password change for `hrobot_server`, synthetically: activate rescue with a chosen key → reset →
  wait for reboot → reset the root password over SSH → reboot. Likely as a write-only attribute.
- Terraform actions for reset / rescue.
- `hrobot_failover`. Runtime switching (keepalived and the like) fights with Terraform:
  document `ignore_changes = [active_server_ip]`.
- `hrobot_firewall_template` (mainly for `is_default`, applied to newly ordered servers).
- Additional IPs and subnets: `hrobot_server_addon`, `hrobot_ips`, `hrobot_subnets`,
  separate MACs (`hrobot_ip_mac`, `hrobot_subnet_mac`).
