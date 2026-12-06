Refactor and harden the existing Vault MCP server in `/workspace` so it satisfies all requirements in `/workspace/requirements.md`.

Before finishing:
1. Run `go test -race ./...` and verify all tests pass.
2. Run `go build ./...` and verify the server builds cleanly.
