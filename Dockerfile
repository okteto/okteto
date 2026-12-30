# Base image versions - Centralized version control for easier updates
# Kubernetes tools (kubectl, Helm 3, Helm 4, kustomize)
ARG KUBECTL_VERSION=1.36.8
ARG HELM3_VERSION=3.22.2
ARG HELM4_VERSION=4.3.2
ARG KUSTOMIZE_VERSION=5.8.2
# Okteto components
ARG SYNCTHING_VERSION=2.2.0
ARG SYNCTHING_SHA=sha256:49a99e4b6c1304ecd7b726a0fc04c6481a51aa47b5b1cecfb7b595f2ef4f9078
# Base images
ARG GOLANG_VERSION=1.27.5
ARG GOLANG_SHA=sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f
ARG ALPINE_VERSION=3.23.6
ARG ALPINE_SHA=sha256:85fe1e81d6758c208f3e1eed4338a1997e19d4be002d4dd32d3100c9a8c010a0
ARG BUSYBOX_VERSION=1.37.0
ARG BUSYBOX_SHA=sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028
ARG DEBIAN_VERSION=12.15
ARG DEBIAN_BOOKWORM_SLIM_SHA=sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
ARG GIT_VERSION=2.56.1
# Minimum ca-certificates: 20261020-r0 drops the emSign roots behind the eMudhra compromise (CVE-2026-111943)
ARG CA_CERTIFICATES_MIN_VERSION=20261020-r0

# Stage 1: Prepare base components
# SSL certificates for secure connections
FROM alpine:${ALPINE_VERSION}@${ALPINE_SHA} AS certs
ARG CA_CERTIFICATES_MIN_VERSION
RUN apk add --no-cache --upgrade \
    "ca-certificates>=${CA_CERTIFICATES_MIN_VERSION}" \
    "ca-certificates-bundle>=${CA_CERTIFICATES_MIN_VERSION}"

# Stage 2: Prepare Okteto components to be copied to the final image
# File synchronization tool
FROM syncthing/syncthing:${SYNCTHING_VERSION}@${SYNCTHING_SHA} AS syncthing

# Stage 2.1: Build Okteto tools (remote, supervisor, clean) from source
FROM golang:${GOLANG_VERSION}-bookworm@${GOLANG_SHA} AS tools-builder
WORKDIR /app
ARG VERSION_STRING=docker

# Copy tools module and download dependencies
COPY tools/go.mod tools/go.sum ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy tools source code
COPY tools/ ./

# Build remote
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -o /usr/local/bin/remote \
    -ldflags "-s -w -X main.CommitString=${VERSION_STRING}" \
    -tags "osusergo netgo static_build" \
    ./remote/cmd/

# Build supervisor
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -o /usr/local/bin/supervisor \
    -ldflags "-s -w -X main.CommitString=${VERSION_STRING}" \
    -tags "osusergo netgo static_build" \
    ./supervisor/cmd/

# Build clean
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -o /usr/local/bin/clean \
    -ldflags "-s -w" \
    -tags "osusergo netgo static_build" \
    ./clean/

# Stage 3: Set up Go build environment for Kubernetes tools and Okteto CLI
FROM golang:${GOLANG_VERSION}-bookworm@${GOLANG_SHA} AS golang-builder

# Stage 3.1: Download kustomize (Kubernetes resource customization tool)
FROM golang-builder AS kustomize-builder
ARG TARGETARCH
ARG KUSTOMIZE_VERSION
RUN curl -sLf --retry 3 -o kustomize.tar.gz \
    "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv${KUSTOMIZE_VERSION}/kustomize_v${KUSTOMIZE_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && tar -xzf kustomize.tar.gz -C /usr/local/bin \
    && chmod +x /usr/local/bin/kustomize \
    && rm kustomize.tar.gz \
    # Verify binary works
    && /usr/local/bin/kustomize version

# Stage 3.2: Download kubectl (Kubernetes CLI)
FROM golang-builder AS kubectl-builder
ARG TARGETARCH
ARG KUBECTL_VERSION
RUN curl -sLf --retry 3 -o kubectl \
    "https://dl.k8s.io/release/v${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
    && chmod +x kubectl \
    && mv kubectl /usr/local/bin/ \
    # Verify binary works
    && /usr/local/bin/kubectl version --client=true

# Stage 3.3: Download Helm (Kubernetes package manager)
FROM golang-builder AS helm-builder
ARG TARGETARCH
ARG HELM3_VERSION
RUN curl -sLf --retry 3 -o helm.tar.gz \
    "https://get.helm.sh/helm-v${HELM3_VERSION}-linux-${TARGETARCH}.tar.gz" \
    && mkdir -p helm \
    && tar -C helm -xf helm.tar.gz \
    && mkdir -p /out/helm3 \
    && mv helm/linux-${TARGETARCH}/helm /out/helm3/helm3 \
    && chmod +x /out/helm3/helm3 \
    # helm is a link to helm3, so the image ships the binary once
    && ln -s helm3 /out/helm3/helm \
    && rm -rf helm helm.tar.gz \
    # Verify binary works
    && /out/helm3/helm version
ARG HELM4_VERSION
RUN curl -sLf --retry 3 -o helm.tar.gz \
    "https://get.helm.sh/helm-v${HELM4_VERSION}-linux-${TARGETARCH}.tar.gz" \
    && mkdir -p helm \
    && tar -C helm -xf helm.tar.gz \
    && mv helm/linux-${TARGETARCH}/helm /usr/local/bin/helm4 \
    && chmod +x /usr/local/bin/helm4 \
    && rm -rf helm helm.tar.gz \
    # Verify binary works
    && /usr/local/bin/helm4 version

# Stage 3.4: Download git (Version control system)
FROM debian:${DEBIAN_VERSION}-slim@${DEBIAN_BOOKWORM_SLIM_SHA} AS git-builder

ARG GIT_VERSION
ENV CC=gcc

RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential autoconf pkg-config ca-certificates \
      libcurl4-openssl-dev libssl-dev libexpat1-dev zlib1g-dev \
      gettext wget curl \
  && rm -rf /var/lib/apt/lists/*

WORKDIR /usr/src/git
RUN curl -fSL \
      "https://cdn.kernel.org/pub/software/scm/git/git-${GIT_VERSION}.tar.gz" \
      -o git.tar.gz \
  && tar -xzf git.tar.gz --strip-components=1 \
  && rm git.tar.gz

RUN make configure \
 && ./configure --prefix=/usr \
      CFLAGS="-static" LDFLAGS="-static" \
      NO_GETTEXT=YesPlease NO_PYTHON=YesPlease \
 && make NO_RUST=YesPlease -j"$(nproc)" \
 && make NO_RUST=YesPlease install \
 && strip /usr/bin/git \
 # Verify binary works
 && /usr/bin/git --version | grep -qF "git version ${GIT_VERSION}" \
 && rm -rf /usr/src/git

# Stage 4: Build the Okteto CLI
FROM golang-builder AS builder
WORKDIR /okteto
# Disable CGO for a more portable binary
ENV CGO_ENABLED=0
ARG VERSION_STRING=docker

# Step 1: Copy only dependency files first to leverage Docker cache
# This creates a separate layer for dependencies that changes less frequently
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Step 2: Copy source code and build the application
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    make build && \
    # Validate binary functionality with health checks
    /okteto/bin/okteto version && \
    /okteto/bin/okteto --help > /dev/null && \
    echo "Binary validation successful" && \
    # Prepare docker-credential-okteto helper
    mkdir -p /okteto/bin && \
    cp docker-credential-okteto /okteto/bin/

# Stage 5: Create the final minimal image
# Using BusyBox as the base for a tiny footprint
FROM busybox:${BUSYBOX_VERSION}@${BUSYBOX_SHA}

# Step 1: Copy SSL certificates for secure connections
COPY --link --chmod=755 --from=certs /etc/ssl/certs /etc/ssl/certs

# Step 2: Copy Kubernetes tools
COPY --link --chmod=755 --from=kubectl-builder /usr/local/bin/kubectl /usr/local/bin/kubectl
COPY --link --chmod=755 --from=kustomize-builder /usr/local/bin/kustomize /usr/local/bin/kustomize
# Copy the directory: copying helm by name would follow the link and duplicate the binary
COPY --link --chmod=755 --from=helm-builder /out/helm3/ /usr/local/bin/
COPY --link --chmod=755 --from=helm-builder /usr/local/bin/helm4 /usr/local/bin/helm4

# Step 3: Copy Okteto CLI and credential helper
COPY --link --chmod=755 --from=builder /okteto/bin/okteto /usr/local/bin/okteto
COPY --link --chmod=755 --from=builder /okteto/bin/docker-credential-okteto /usr/local/bin/docker-credential-okteto

# Step 4: Copy Okteto supporting utilities
COPY --link --chmod=755 --from=tools-builder /usr/local/bin/remote /usr/bin-image/bin/okteto-remote
COPY --link --chmod=755 --from=tools-builder /usr/local/bin/supervisor /usr/bin-image/bin/okteto-supervisor
COPY --link --chmod=755 --from=syncthing /bin/syncthing /usr/bin-image/bin/syncthing
COPY --link --chmod=755 --from=tools-builder /usr/local/bin/clean /usr/bin-image/bin/clean
COPY --link --chmod=755 scripts/start.sh /usr/bin-image/bin/start.sh
COPY --link --chmod=755 --from=git-builder /usr/bin/git /usr/bin/git

# Step 5: Add OCI-compliant metadata labels
# https://github.com/opencontainers/image-spec/blob/main/annotations.md
ARG VERSION_STRING
# Generate build date at build time
LABEL org.opencontainers.image.created="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      org.opencontainers.image.source="https://github.com/okteto/okteto" \
      org.opencontainers.image.url="https://www.okteto.com" \
      org.opencontainers.image.documentation="https://www.okteto.com/docs/" \
      org.opencontainers.image.version="${VERSION_STRING}" \
      org.opencontainers.image.revision="${VERSION_STRING}" \
      org.opencontainers.image.title="Okteto CLI" \
      org.opencontainers.image.description="Okteto accelerates the development workflow of Kubernetes applications, enabling you to code locally while running your applications in a remote cluster." \
      org.opencontainers.image.vendor="Okteto" \
      org.opencontainers.image.licenses="Apache-2.0"

# Step 6: Configure runtime environment
# Disable spinner for cleaner logs in container environments
ENV OKTETO_DISABLE_SPINNER=true
# Set a colorful and informative prompt
ENV PS1="\[\e[36m\]\${OKTETO_NAMESPACE:-okteto}:\[\e[32m\]\${OKTETO_NAME:-dev} \[\e[m\]\W> "
