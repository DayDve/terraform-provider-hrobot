# Contributing

## Workflow

Work proceeds **one resource (or data source group) per iteration**.
Tasks are tracked as draft items in the GitHub Project linked to this repository.

Every iteration starts with a short design discussion of the resource:

- attribute schema: required / optional / computed, sensitive;
- which changes are in-place, which require replacement, which are ignored;
- import ID format;
- asynchronous operations and what exactly we wait for;
- rate limits of the endpoints involved.

Decisions that outlive the iteration go to [DESIGN.md](DESIGN.md).

## Definition of Done

An iteration is done when all of the following hold:

1. **Spec** — every endpoint used is described in `api/openapi.yaml`
   (from the official docs, corrected by observed behaviour where they differ).
2. **Client** — methods in `internal/client` with unit tests.
3. **Fake** — handlers in `internal/fake`; requests and responses are validated against the spec.
4. **Provider** — resource / data source in `internal/provider`.
5. **Acceptance tests** — run against the fake: create, read, update, import, destroy,
   plus the edge cases agreed in the design discussion.
6. **Docs** — example in `examples/`, generated docs are up to date.
7. **Real API** — safe resources run the same acceptance tests against the real API
   (`smoke`); for the others a read-only test checks their endpoints (`smoke-readonly`).
8. **Checks pass** — `docker buildx bake` (format, lint, tests, build) is green.
9. **Quality review** — the code was reviewed for readability and maintainability (see below).

## Code quality

- **DRY, KISS, YAGNI.** Boilerplate and spaghetti code are not accepted.
- Extract a shared helper as soon as the same logic appears in a **second** place — not earlier,
  not later. No abstractions "for the future".
- Small functions with one job; names explain intent; comments explain *why*, not *what*.
- Errors are wrapped with context; no silently ignored errors.
- The linter configuration (`.golangci.yml`) is strict on purpose: complexity, duplication,
  function length. Do not disable a check inline without a comment explaining why.

## Commits

- **Atomic**: one logical change per commit; every commit builds and passes tests on its own.
- **Small**: aim for < ~300 changed lines (excluding generated files); giant commits are not accepted.
  A typical iteration is 4–6 commits: design → spec → client → fake → resource, tests and docs.
- [Conventional Commits](https://www.conventionalcommits.org/): `feat(client): ...`, `test(fake): ...`,
  `docs: ...`, `build: ...`, `refactor: ...`.
- Stage files explicitly by name; never `git add -A` / `git add .` / `git commit -a`.

## Building

Everything runs in Docker; only Docker with buildx is required locally.

| Command | Does |
|---|---|
| `docker buildx bake` | lint, check `docs/`, test with Terraform and OpenTofu, build `./bin/terraform-provider-hrobot` |
| `docker buildx bake lint` | `golangci-lint` (formatting included) |
| `docker buildx bake test` | `go test -race ./...` |
| `docker buildx bake test-tofu` | the acceptance tests against the fake with OpenTofu |
| `docker buildx bake build` | binary for the local platform in `./bin` |
| `docker buildx bake docs` | regenerate `docs/` from the schema and `examples/` |
| `docker buildx bake release-snapshot` | unsigned release archives in `./dist` (not emptied first), to check them before tagging |
| `HROBOT_USERNAME=... HROBOT_PASSWORD=... docker buildx bake smoke` | acceptance tests against the real API (not part of the default group) |
| `HROBOT_USERNAME=... HROBOT_PASSWORD=... docker buildx bake smoke-readonly` | the same, reading only: safe for a production account |

CI runs `docker buildx bake` on every push to `master` and every pull request, never `smoke`.
Dependabot proposes weekly updates to the workflows' actions, the Go modules and the images in the `Dockerfile`.

## Testing

| Level | Runs against | When |
|---|---|---|
| Unit | `httptest` servers | always |
| Acceptance (`resource.UnitTest`) | in-process fake | always |
| Acceptance on the real API (`TF_ACC=1`) | real Robot API through a validating proxy | manually (`docker buildx bake smoke`), safe resources only |

Real API runs never order or cancel a server for real: ordering is exercised with `test=true`.
They create and delete only throwaway SSH keys and vSwitches.

A scenario that only reads uses `testAccReadOnly` instead of `testAcc`. With `HROBOT_TEST_READONLY`
set (`smoke-readonly`), real API runs skip the scenarios that write, and the proxy fails the test
on any request other than `GET` without passing it on.

Never run tests with wrong credentials against the real API: three failed logins block the IP for 10 minutes.

## Releasing

1. Check the release archives of `master`: `rm -rf dist && docker buildx bake release-snapshot`.
2. Tag and push: `git tag v0.1.0 && git push origin v0.1.0`.

The release workflow runs the checks, builds the archives signed with the GPG key from the
repository secrets `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE` and publishes the GitHub release.
The Terraform and OpenTofu registries pick it up once the repository and the public key are
registered there. Never change or delete a published release.
