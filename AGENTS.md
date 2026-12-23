# Automation guide

This file applies to the entire repository. Human contributors should also read
[CONTRIBUTING.md](CONTRIBUTING.md).

## Repository map

- Root Go package: public `ccleft` library and provider implementations.
- `cmd/ccleft/`: CLI, configuration, and Prometheus HTTP server.
- `testdata/`: synthetic or redacted provider payloads and their provenance.
- `.github/workflows/`: CI and container publishing.

ccleft is maintained directly in this repository, not as a fork. `NOTICE`
records code origins and references; there is no upstream-sync workflow.

## Working rules

- Keep changes focused on the issue being solved. Reuse existing provider,
  parser, fixture, and CLI patterns.
- Preserve the library-first design. Provider logic belongs in the root package;
  CLI-only concerns belong under `cmd/ccleft/`.
- Keep credential access read-only. Never refresh, rewrite, create, or change
  permissions on credential files. Never invoke `codex` or `claude` for token
  discovery.
- Derive credential paths from `Source.Home` or explicit source environment
  overrides, never the automation process's own home directory.
- Never commit real credentials, account identifiers, e-mail addresses, or
  unredacted captures. Document fixture provenance in `testdata/README.md`.
- Treat unknown payloads as measurement errors, not healthy quota. Preserve
  useful upstream error context after redacting secrets.
- Reference GitHub Actions by exact release tag (`@v7.0.1`) and run
  `gh actions-lock` so `.github/workflows/actions.lock` pins each commit SHA.
  Renovate proposes updates; the `actions-security` check verifies the lockfile.

## Provider changes

A provider implementation separates local `identify` work from bounded `fetch`
work and registers itself with the root package. Update timeouts, detection,
normalized windows, state mapping, fixtures, tests, and README provider tables
as applicable. Tests use `httptest` and local fixtures; they must not contact
live provider APIs.

Declare where a provider's credentials live once, in the `cred` field of its
`register` call (`credentials.go`). `DetectHome`, `DetectEnv` and the CLI's
forwarded environment keys are derived from it; do not repeat the paths or
variable names elsewhere.

State meanings are strict:

- `auth_required`: credentials are missing, expired, or rejected.
- `rate_limited`: the quota endpoint throttled the request.
- `unsupported`: no usable quota source exists for that provider or login.
- `error`: network, timeout, schema, or other measurement failure.

## Required checks

Run from repository root:

```
gofmt -l .
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o /dev/null ./cmd/ccleft
```

`gofmt -l .` must print nothing. A missing C compiler may justify dropping
`-race` locally, but CI runs it. Docker changes also require the image build
shown in `CONTRIBUTING.md`.

CI also gates pull requests on `govulncheck`
(`.github/workflows/govulncheck.yml`), which scans with the toolchain of the
`Dockerfile`'s pinned `golang` image. `CONTRIBUTING.md` shows how to run it
and why a local result can differ.

## Pull requests

Branch from `main`. Use Conventional Commit subjects and DCO-sign every commit
with `git commit -s`. Update documentation when public behavior or provider
support changes. A TunaOS maintainer merges only after required CI passes and
review feedback is resolved.

## Working alongside Hive

This repository is worked by Hive, an automated agent fleet that claims
issues labelled `stage/010-actionable` + `approved-direction`. If you are
an agent that is not Hive, feed and unblock that pipeline rather than
running a parallel one. Canonical guidance:
<https://github.com/tuna-os/.github/blob/main/AGENTS.md#working-alongside-hive>

- Don't implement or open a PR covering a `stage/010-actionable` +
  `approved-direction` issue unless James explicitly directs you to;
  skip anything with a live `hive:claim`, `stage/020-claimed`, or
  `stage/030-pr-in-progress`.
- Shape Hive-ready issues (problem, evidence, scope, acceptance
  checklist) instead of writing parallel PRs, and never add
  `approved-direction` to your own filings — that is a human signal.
- An open PR covering an issue locks Hive out of it
  (`stage/040-covered-by-pr`), even if red or abandoned: land promptly
  or close it and release the issue. Resolve review threads promptly.
- Be CI-light: never re-run a full suite to check greenness (cancelled
  ≠ failed), don't push no-op branch updates, batch related changes.
- Label honestly (`epic` is never-claim; `stage/045-needs-decision`
  parks for a maintainer ruling) and don't strip Hive's `stage/*`,
  `agent/*`, or `hive/*` labels.
- Security-sensitive work (auth, crypto, canonicalisation,
  account-recovery, sec-check findings) stays human-gated: shape the
  issue, flag the risk, and stop.
