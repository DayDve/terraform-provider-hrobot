# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27.4
ARG GOLANGCI_LINT_VERSION=v2.15.0
ARG TERRAFORM_VERSION=1.17.2

FROM --platform=$BUILDPLATFORM golangci/golangci-lint:${GOLANGCI_LINT_VERSION} AS golangci-lint
FROM --platform=$BUILDPLATFORM hashicorp/terraform:${TERRAFORM_VERSION} AS terraform

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS base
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
# Acceptance tests run this Terraform instead of downloading one.
COPY --from=terraform /bin/terraform /usr/local/bin/terraform
ENV TF_ACC_TERRAFORM_PATH=/usr/local/bin/terraform \
    CHECKPOINT_DISABLE=1

FROM acceptance AS test
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go test -race ./...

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
