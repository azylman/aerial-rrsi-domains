# aerial-rrsi-domains

Skill-grouped evaluation domains, specifications, seed workspaces, and compiled Go verifiers for Aerial's RRSI (Recursive Self-Improvement) evaluation harness.

## Repository Layout

Domains are grouped by target skill under `domains/<skill>/<domain>/`:

- `domains/system-design-resilience/pulse/` — Job scheduler & event-watch service (`pulse-chaos`, `id`)
- `domains/system-design-resilience/forge/` — Multi-step build & DAG orchestrator (`forge-chaos`, `id`)
- `domains/system-design-resilience/relay/` — Per-key serialized queue & cancellation coordinator (`relay-chaos`, `id`)
- `domains/system-design-resilience/crucible/` — Multi-repo release train & live status card (`crucible-chaos`, `id`)
- `domains/system-design-resilience/dockyard/` — Brownfield order fulfillment & webhook dispatch (`dockyard-chaos`, `id`, retired)
- `domains/system-design-resilience/ledgerline/` — Webhook subscriptions & async payout batches (`ledgerline-chaos`, `ood`)
- `domains/system-design-resilience/beacon/` — Coalesced status projections & multi-tenant card sync (`beacon-chaos`, `ood`)
- `domains/system-design-resilience/sieve/` — Batch job ingestion & processing service (`sieve-chaos`, `ood`)
- `domains/aerial-go/anvil/` — HTTP uptime monitor Go service (`anvil-grader`, `id`)

## `rrsi.json` Manifest Schema

Every domain directory contains an `rrsi.json` manifest conforming to `DomainManifest`:

```json
{
  "schema_version": 1,
  "skill": "system-design-resilience",
  "spec": "requirements.md",
  "prompt_file": "prompt.md",
  "seed_dir": "seed",
  "verifier": "beacon-chaos",
  "critic_denylist": ["beacon", "beacon-chaos"],
  "split": "ood",
  "retired": false
}
```

- `schema_version` (required, int): Must be `1`.
- `skill` (required, string): Target skill directory name.
- `spec` (required, string): Relative path to the domain specification file.
- `prompt_file` (optional, string): Relative path to a custom trial prompt file.
- `seed_dir` (optional, string): Relative path to a seed workspace directory copied into `/workspace` before the trial.
- `verifier` (optional, string): Compiled verifier binary name installed in `/app/verifiers/` (matches `^[a-z0-9][a-z0-9-]{0,63}$`).
- `critic_denylist` (optional, string[]): Domain-specific tokens blocked by the RRSI critic to prevent spec leakage into evolved skills.
- `split` (optional, string): Evaluation split (`id` or `ood`).
- `retired` (optional, bool): When `true`, `rrsi-trial` refuses to execute the domain unless `--allow-retired` is passed.

## Child OCI Image

The root `Dockerfile` builds all 9 verifier binaries statically (`CGO_ENABLED=0`) and layers them onto `ghcr.io/azylman/aerial-rrsi-trial:latest` under `/app/verifiers/` (mode `0755`, owned by `1000:1000`), where bubblewrap masks `/app` from sandboxed agents during trial execution.
