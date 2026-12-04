FROM golang:1.27 AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY pkg/ ./pkg/
COPY domains/ ./domains/

RUN mkdir -p /out && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pulse-chaos ./domains/system-design-resilience/pulse/cmd/pulse-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/forge-chaos ./domains/system-design-resilience/forge/cmd/forge-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/relay-chaos ./domains/system-design-resilience/relay/cmd/relay-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/crucible-chaos ./domains/system-design-resilience/crucible/cmd/crucible-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/dockyard-chaos ./domains/system-design-resilience/dockyard/cmd/dockyard-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ledgerline-chaos ./domains/system-design-resilience/ledgerline/cmd/ledgerline-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/beacon-chaos ./domains/system-design-resilience/beacon/cmd/beacon-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/sieve-chaos ./domains/system-design-resilience/sieve/cmd/sieve-chaos && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/anvil-grader ./domains/aerial-go/anvil/cmd/anvil-grader

FROM ghcr.io/azylman/aerial-rrsi-trial:latest

COPY --from=builder --chown=1000:1000 --chmod=0755 /out/ /app/verifiers/
