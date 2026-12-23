# AGENTS.md

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues on charlesroper/mozjpeg-cli, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

Ticket splitting: a ticket's acceptance criteria must only rely on flags or behaviour it builds itself or its blockers build. Put combination tests that need two sibling tickets' features on a ticket blocked by both, or add the blocking edge.

### Triage labels

Default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Layout and data flow

Layout, data-flow, or write-path changes: read `PLAN.md` §Architecture and §Data flow first; plan deviations name the owning ticket, and changes to them update that section in the same commit.

## Review standards

See `CODING_STANDARDS.md`.

## Dependencies

Prefer the Go standard library. Add a third-party dependency when it clearly replaces non-trivial, error-prone code, carries minimal or zero transitive dependencies, and has a permissive licence compatible with `THIRD_PARTY_NOTICES`.

## Parallel integration

Merge parallel subagent branches onto an integration branch in a dedicated integration worktree (`git worktree add`), never in a checkout that holds uncommitted user work. Orchestrators merge branches that are already on the integration tip directly with `git merge --ff-only` and run `go test ./...`, without spawning a merger subagent. Non-fast-forward merges pass explicit Conventional `-m` messages per `/root/.config/agent/commit-policy.md`.
