# AGENTS.md

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues on charlesroper/mozjpeg-cli, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Layout and data flow

Layout, data-flow, or write-path changes: read `PLAN.md` §Architecture and §Data flow first; plan deviations name the owning ticket.

## Review standards

- Benchmark or performance claims include the device, idle or shared-host conditions, screen state, settings, and per-sample data, recorded with the claim.
- Claims about code or tests in docs name the exact files or tests and are verified against them at review time.
- GitHub Actions are pinned by commit SHA with a version comment.
- CLI flag values (range, enumeration, exclusivity, emptiness) validate before `--help` and `--version`; an explicit invalid value never passes silently because help or version is present.

## Dependencies

Prefer the Go standard library. Add a third-party dependency when it clearly replaces non-trivial, error-prone code, carries minimal or zero transitive dependencies, and has a permissive licence compatible with `THIRD_PARTY_NOTICES`.
