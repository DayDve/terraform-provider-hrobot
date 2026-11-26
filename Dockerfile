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

FROM base AS test
# Acceptance tests run this Terraform instead of downloading one.
ENV TF_ACC_TERRAFORM_PATH=/usr/local/bin/terraform \
    CHECKPOINT_DISABLE=1
RUN --mount=type=bind,from=terraform,source=/bin/terraform,target=/usr/local/bin/terraform \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go test -race ./...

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
