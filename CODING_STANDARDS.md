# Coding standards

Judgement rules for review. Mechanical checks (gofmt, vet, tests, fuzz smoke) run in CI; see `.github/workflows/go.yml`.

## Review standards

- Benchmark or performance claims include the device, idle or shared-host conditions, screen state, settings, and per-sample data, recorded with the claim.
- Claims about code or tests in docs name the exact files or tests and are verified against them at review time.
- GitHub Actions are pinned by commit SHA with a version comment.
- CLI flag values (range, enumeration, exclusivity, emptiness) validate before `--help` and `--version`; an explicit invalid value never passes silently because help or version is present.
