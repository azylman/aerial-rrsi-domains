Implement **Harbor** in the current workspace according to `requirements.md`.

The workspace currently contains a minimal Go stub (`go.mod` and `cmd/harbor/main.go` serving `/healthz`). Build out the complete single-binary Go HTTP service and its embedded web console for managing service rollout configurations and feature flags.

Before finishing, verify that `go test ./...` and `go build ./cmd/harbor` pass with the web console embedded into the binary.
