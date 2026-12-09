Implement **Harbor** in the current workspace according to `requirements.md`.

The workspace currently contains a minimal Go stub (`go.mod` and `cmd/harbor/main.go` serving `/healthz`). Build out the complete single-binary Go HTTP service and its embedded web console for managing service rollout configurations and feature flags, along with unit tests for both backend and frontend.

Before finishing, verify that:
- The web console builds cleanly and passes its unit tests.
- `go test -race ./...` and `go build ./cmd/harbor` pass with the web console embedded into the binary.
