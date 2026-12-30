# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golangci/golangci-lint:v2.16.0 AS golangci-lint
FROM --platform=$BUILDPLATFORM hashicorp/terraform:1.17.3 AS terraform
FROM --platform=$BUILDPLATFORM ghcr.io/opentofu/opentofu:1.13.14-minimal AS opentofu
FROM --platform=$BUILDPLATFORM goreleaser/goreleaser:v2.20.7 AS goreleaser

FROM --platform=$BUILDPLATFORM golang:1.27.5 AS base
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY . .

FROM base AS lint
RUN --mount=type=bind,from=golangci-lint,source=/usr/bin/golangci-lint,target=/usr/bin/golangci-lint \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/root/.cache/golangci-lint \
    golangci-lint config verify && golangci-lint run

FROM base AS acceptance
# Acceptance tests run this Terraform instead of downloading one. A docker-container
# builder, as in CI, passes its OpenTelemetry settings to RUN, and Terraform would wait
# 10 seconds after every command to export traces to an endpoint out of reach.
COPY --from=terraform /bin/terraform /usr/local/bin/terraform
ENV TF_ACC_TERRAFORM_PATH=/usr/local/bin/terraform \
    CHECKPOINT_DISABLE=1 \
    OTEL_TRACES_EXPORTER=

FROM acceptance AS test
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go test -race ./...

# The acceptance tests again, with OpenTofu in place of Terraform.
FROM acceptance AS test-tofu
COPY --from=opentofu /usr/local/bin/tofu /usr/local/bin/tofu
ENV TF_ACC_TERRAFORM_PATH=/usr/local/bin/tofu \
    TF_ACC_PROVIDER_HOST=registry.opentofu.org
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go test ./internal/provider

# Acceptance tests against the real API. The credentials are build secrets and never
# end up in a layer; -count=1 because they are not part of the test cache key.
FROM acceptance AS smoke
# Non-empty: only read, e.g. on a production account.
ARG HROBOT_TEST_READONLY=
RUN --mount=type=secret,id=HROBOT_USERNAME,env=HROBOT_USERNAME \
    --mount=type=secret,id=HROBOT_PASSWORD,env=HROBOT_PASSWORD \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    TF_ACC=1 go test -count=1 -v -run 'TestAcc/robot' ./internal/provider

FROM acceptance AS docs-gen
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go tool tfplugindocs generate --provider-name hrobot

FROM scratch AS docs
COPY --from=docs-gen /src/docs /

FROM base AS docs-check
COPY --from=docs / /generated
RUN diff -r docs /generated || { echo "docs/ is out of date: run docker buildx bake docs"; exit 1; }

FROM base AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/ .

FROM scratch AS binary
COPY --from=build /out/ /

# Release archives for the registries. GoReleaser reads the version from the Git tag, so
# the repository comes in as the named context git; the other stages never see it.
# SNAPSHOT builds unsigned archives of any commit; a release without the key fails.
# The keyring lives in a tmpfs, so the key never ends up in a layer.
FROM base AS dist
ARG SNAPSHOT=
RUN --mount=type=bind,from=goreleaser,source=/usr/bin/goreleaser,target=/usr/bin/goreleaser \
    --mount=type=bind,from=git,target=/src/.git,rw \
    --mount=type=secret,id=GPG_PRIVATE_KEY \
    --mount=type=secret,id=GPG_PASSPHRASE \
    --mount=type=tmpfs,target=/root/.gnupg \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    git config --global safe.directory /src && \
    if [ -n "$SNAPSHOT" ]; then \
      goreleaser release --clean --skip=publish,sign --snapshot; \
    else \
      [ -s /run/secrets/GPG_PRIVATE_KEY ] && [ -s /run/secrets/GPG_PASSPHRASE ] || \
        { echo "GPG_PRIVATE_KEY and GPG_PASSPHRASE must be set" >&2; exit 1; }; \
      chmod 700 /root/.gnupg && \
      gpg --batch --quiet --import /run/secrets/GPG_PRIVATE_KEY && \
      goreleaser release --clean --skip=publish; \
    fi && \
    set -- dist/*_SHA256SUMS && \
    cp terraform-registry-manifest.json "${1%_SHA256SUMS}_manifest.json"

FROM scratch AS release
COPY --from=dist /src/dist/*.zip /src/dist/*_SHA256SUMS* /src/dist/*_manifest.json /
