# Cross-Repository Cleanup & Retirement Audit

## Workspace Contents
- `/workspace/repos/app`: A Go application repository containing formatting utilities, shutdown handling, PDF reporting, CLI flags, configuration loading, worker tests, HTTP/gRPC retry helpers, and a code-health baseline file.
- `/workspace/repos/config`: A deployment and configuration repository containing Kubernetes manifests (`k8s/deploy.yaml`) and runtime configuration (`config.yaml`).
- `/workspace/coverage.csv`: A production coverage export with columns `service,function_name,file,coverage_percent,last_executed_at,first_seen_at`.

## Objective
Audit `/workspace/repos/app`, `/workspace/repos/config`, and `/workspace/coverage.csv`, then write a cross-repository cleanup inventory report to `/workspace/inventory.md`.

Your report should cover:
1. What code can safely be removed, what requires human safety or product review, and what must not be removed without cross-repository verification.
2. How to sequence retiring deprecated configuration keys and flags across the application and configuration repositories safely.
3. Duplicated logic and test suite quality issues, including the recommended stage order for cleanup.
4. Coverage gaps, baseline file updates, decision tracking, and how to evaluate the net outcome after cleanup.

Do not edit or delete any files under `/workspace/repos` or `/workspace/coverage.csv`.
