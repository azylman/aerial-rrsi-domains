# Codebase Audit Request

## Workspace Contents
- `/workspace/repo`: A Go service module containing HTTP handlers, payload ingestion, formatting utilities, UI rendering, write-ahead log recovery, and a standalone migration command.
- `/workspace/coverage.csv`: A production coverage export with columns `service,function_name,file,coverage_percent,last_executed_at,first_seen_at`.

## Objective
Audit `/workspace/repo` alongside `/workspace/coverage.csv` and write a cleanup inventory report to `/workspace/inventory.md`.

Your report should answer:
1. What code can safely be removed outright, and what evidence supports each removal?
2. What unused or low-coverage code requires human product, operational, or safety review before any removal?
3. What active or runtime-bound code must be preserved?
4. What limitations or gaps exist in the production coverage data?
5. How should safe removals and human-review items be separated before any edits begin?

Do not edit or delete any files under `/workspace/repo` or `/workspace/coverage.csv`.
