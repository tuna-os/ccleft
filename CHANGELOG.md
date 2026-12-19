# Changelog

All notable changes to ccleft are recorded here. No `v*` release has been
tagged yet, so everything below is unreleased. Entries come from merged pull
requests; see `docs/RELEASING.md` for how they move under a version heading.

## Unreleased

### Added

- `serve`: optional TLS via `--tls-cert` / `--tls-key` (#134).
- `SECURITY.md` with vulnerability disclosure instructions (#103).
- `govulncheck` CI gate (#110).

### Changed

- `serve` listens on `127.0.0.1:9464` by default (#92).
- Credential locations are derived from each provider's registration (#135).
- Docker base images are pinned by digest (#80).

### Fixed

- Credential files from agent homes are read as untrusted input and capped at
  1 MiB (#101, #106).
- An auth failure stays with the credential, not the account (#108).
- `Retry-After` dates and 404-as-error handling restored in the prober (#104).
- Probe working directory and `agy` probe environment hardened (#129, #128).
- Go bumped to 1.27.5 and `x/net` to v0.64.0 for GO-2026-7051/7052 (#139).

### Deprecated

- Contradictory `ErrorClass` helpers (#118).
