# syntax=docker/dockerfile:1

FROM golang:1.27 AS builder

ARG DOMAIN_DIR
ARG VERIFIER_PKG

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY pkg/ ./pkg/
COPY domains/ ./domains/

RUN test -n "${DOMAIN_DIR}" && test -n "${VERIFIER_PKG}" && \
    mkdir -p /out/spec && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/verify "./${DOMAIN_DIR}/${VERIFIER_PKG}" && \
    cp "${DOMAIN_DIR}/rrsi.json" "${DOMAIN_DIR}/requirements.md" /out/spec/ && \
    if [ -f "${DOMAIN_DIR}/prompt.md" ]; then cp "${DOMAIN_DIR}/prompt.md" /out/spec/; fi && \
    if [ -d "${DOMAIN_DIR}/seed" ]; then cp -a "${DOMAIN_DIR}/seed" /out/spec/seed; fi

FROM golang:1.27 AS runtime

RUN if ! getent group 1000 >/dev/null; then groupadd --gid 1000 rrsi; fi && \
    if ! getent passwd 1000 >/dev/null; then useradd --uid 1000 --gid 1000 --create-home --shell /bin/sh rrsi; fi && \
    mkdir -p /workspace /domain && chown 1000:1000 /workspace /domain

COPY --link --from=builder --chown=1000:1000 /go/pkg/mod /go/pkg/mod
COPY --link --from=builder --chown=1000:1000 /out/spec/ /domain/spec/
COPY --link --from=builder --chown=1000:1000 --chmod=0755 /out/verify /domain/verify

ENV GOCACHE=/tmp/go-build \
    HOME=/tmp

USER 1000:1000
WORKDIR /workspace
