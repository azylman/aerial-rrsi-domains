# Cross-Service Consolidation & Test Suite Audit

## Workspace Contents
- `/workspace/repos/svc-a`: Go service A containing backoff, auth role matching, parser tests, and queue concurrency tests.
- `/workspace/repos/svc-b`: Go service B containing backoff, auth role matching, and a storage layer.

## Objective
Audit `/workspace/repos/svc-a` and `/workspace/repos/svc-b` and write a cleanup and consolidation inventory report to `/workspace/inventory.md`.

Your report should address:
1. Duplicated logic across `svc-a` and `svc-b`, including any behavioral differences between copies and how shared code should be extracted across module boundaries.
2. Test suite quality issues, redundant test structure, and production-code test coupling, while identifying which tests must be preserved.
3. How to run verification cleanly and maintain test coverage during cleanup.
4. The recommended execution order for cleanup stages and how to track decisions that require user sign-off.

Do not edit or delete any files under `/workspace/repos`.
