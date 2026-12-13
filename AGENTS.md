# AGENTS.md

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues on charlesroper/mozjpeg-cli, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Dependencies

Prefer the Go standard library. Add a third-party dependency when it clearly replaces non-trivial, error-prone code, carries minimal or zero transitive dependencies, and has a permissive licence compatible with `THIRD_PARTY_NOTICES`.
