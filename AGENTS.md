# AGENTS.md

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues on charlesroper/mozjpeg-cli, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Layout and data flow

Layout, data-flow, or write-path changes: read `PLAN.md` §Architecture and §Data flow first. Deferrals from the plan must name the owning ticket (for example `internal/cli/` and the atomic write land with #5).

## Review standards

- Benchmark or performance claims state the device, conditions (idle or shared host, screen state), settings, and per-sample data; a verdict from blocked sampling on a shared host does not hold.

## Dependencies

Prefer the Go standard library. Add a third-party dependency when it clearly replaces non-trivial, error-prone code, carries minimal or zero transitive dependencies, and has a permissive licence compatible with `THIRD_PARTY_NOTICES`.
