Audit and refactor the Quill documentation in `/workspace` according to `/workspace/requirements.md`.

Before finishing:
1. Verify every documented CLI flag, YAML configuration key, default value, and HTTP route against the Go source code in `cmd/quill/` and `internal/`.
2. Confirm `go build ./...` still succeeds cleanly.
