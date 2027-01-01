# Changelog

Notable user-visible changes to ccleft, the library, CLI, exporter and container
image. Versions follow [Semantic Versioning](https://semver.org/). Entries come
from the history merged to `main`; test, CI, documentation, dependency-update
and internal refactoring commits are left out. [RELEASING.md](RELEASING.md)
describes how this file is updated.

## Unreleased

No version has been released yet. This section covers `main` from the first
commit through [221acee].

### Added

- Go library, `ccleft probe` and `ccleft serve` (`/readings`, `/metrics`,
  `/healthz`), with a YAML config file. Reports remaining quota for Claude,
  Codex, Antigravity (`agy`), Kiro, Copilot and DeepSeek accounts, and reports
  Gemini as `unsupported` with the reason. ([0ceda7e])
- Container image `ghcr.io/tuna-os/ccleft` for linux/amd64 and linux/arm64.
  ([#2])
- `ccleft_upstream_requests_total` metric, one `upstream` log line per call in
  `serve`, and `Client.UpstreamCounts` and `Client.OnUpstream` in the library.
  ([#4])
- `ProviderImplementation` interface and per-`Prober` provider registry, so
  library users can add or replace providers. ([#82], [#89])
- `RegisteredProviders`, which lists the built-in providers. ([#83])
- `ProviderEnvKeys` and `ProviderEnvOnly` library helpers. ([#135])
- Optional TLS for `serve` with `--tls-cert` and `--tls-key`. ([#134])
- Optional agent names: `agent:` in the config file, `agents` in readings and
  an `agent` metrics label. `agent` defaults to the home's or source's `label`.
  ([#156])
- Muse subscription quota for device-code OAuth logins. ([#160])
- `opencode` provider, which always reports `unsupported` (`unmetered`), and a
  GNOME Shell extension that shows `/readings` in the top bar. ([#161])

### Changed

- `serve` listens on `127.0.0.1:9464` by default instead of on all interfaces.
  Set `--addr :9464` to accept remote connections; the container image already
  does. ([#92])
- `agy` runs in a private temporary home instead of the source home, so probing
  it needs a writable temp directory. ([#128])
- A Claude 429 for an explicitly supplied token now adds a hint that
  `claude setup-token` tokens may lack the scope the quota endpoint needs.
  ([#163])

### Deprecated

- `ClassifyNetworkError` and `StateFromErrorClass`. ([#118])

### Fixed

- `GEMINI_API_KEY` or `GOOGLE_API_KEY` alone is auto-detected and reports
  Gemini as `unsupported` (`api_key_login`). ([#213])
- A `Client.Get` whose context is cancelled or past its deadline no longer
  puts the account into backoff or hands that result to other callers. ([#200])
- Homes that share one `agy` login are recognized as one account. ([#3])
- Copilot uses the precise remaining quota instead of the rounded one. ([#3])
- `ccleft probe` prints causes and messages below the table instead of
  widening its columns. ([#3])
- The minimum-interval gate tolerates scheduling jitter, so polling at exactly
  that interval no longer skips every other refresh. ([#5])
- `Retry-After` HTTP dates are honoured, and a generic 404 is reported as
  `error` instead of `unsupported`. ([#104])
- An authentication failure stays with the refused credential and no longer
  hides a measurement from another home of the same account. ([#108])
- `GEMINI_API_KEY`, `GOOGLE_API_KEY` and `GEMINI_CLI_HOME` from the process
  environment reach the Gemini source. ([#135])
- `Retry-After` values that are not finite numbers are ignored, and delays are
  capped at 24 hours. ([#152])
- Copilot honours `GH_CONFIG_DIR` when neither a home nor `XDG_CONFIG_HOME` is
  set. ([#167])
- The error behind a Kiro throttling or authentication failure carries the same
  state and cause as the reading. ([#168])
- Non-finite numbers in provider payloads are rejected, and out-of-range reset
  times are dropped. ([#170])
- `GET /readings?provider=` returns `[]` instead of `null` when nothing
  matches. ([#171])
- A Copilot 404 is a definitive `unsupported` reading and no longer serves a
  stale one. ([#172])
- `--endpoint` and `min_interval` reject malformed values and unknown
  providers. ([#176])
- A malformed provider endpoint URL is reported as `invalid_endpoint` instead
  of causing a panic. ([#177])
- Kiro free-trial and bonus windows without usage data are skipped. ([#178])
- A config file with more than one YAML document is rejected. ([#182])

### Security

- Credential files in agent homes are read as untrusted input: only regular
  files, at most 1 MiB (32 MiB for `.claude.json`). ([#101], [#106])
- `agy` no longer reads MCP servers, hooks, plugins or settings from an agent's
  home, or workspace configuration from the directories around it. ([#128], [#129],
  [70c4945])
- The image is built with Go 1.27.5, which fixes GO-2026-7051 and
  GO-2026-7052. ([#139])

[0ceda7e]: https://github.com/tuna-os/ccleft/commit/0ceda7e
[221acee]: https://github.com/tuna-os/ccleft/commit/221acee
[70c4945]: https://github.com/tuna-os/ccleft/commit/70c4945
[#2]: https://github.com/tuna-os/ccleft/pull/2
[#3]: https://github.com/tuna-os/ccleft/pull/3
[#4]: https://github.com/tuna-os/ccleft/pull/4
[#5]: https://github.com/tuna-os/ccleft/pull/5
[#82]: https://github.com/tuna-os/ccleft/pull/82
[#83]: https://github.com/tuna-os/ccleft/pull/83
[#89]: https://github.com/tuna-os/ccleft/pull/89
[#92]: https://github.com/tuna-os/ccleft/pull/92
[#101]: https://github.com/tuna-os/ccleft/pull/101
[#104]: https://github.com/tuna-os/ccleft/pull/104
[#106]: https://github.com/tuna-os/ccleft/pull/106
[#108]: https://github.com/tuna-os/ccleft/pull/108
[#118]: https://github.com/tuna-os/ccleft/pull/118
[#128]: https://github.com/tuna-os/ccleft/pull/128
[#129]: https://github.com/tuna-os/ccleft/pull/129
[#134]: https://github.com/tuna-os/ccleft/pull/134
[#135]: https://github.com/tuna-os/ccleft/pull/135
[#139]: https://github.com/tuna-os/ccleft/pull/139
[#152]: https://github.com/tuna-os/ccleft/pull/152
[#156]: https://github.com/tuna-os/ccleft/pull/156
[#160]: https://github.com/tuna-os/ccleft/pull/160
[#161]: https://github.com/tuna-os/ccleft/pull/161
[#163]: https://github.com/tuna-os/ccleft/pull/163
[#167]: https://github.com/tuna-os/ccleft/pull/167
[#168]: https://github.com/tuna-os/ccleft/pull/168
[#170]: https://github.com/tuna-os/ccleft/pull/170
[#171]: https://github.com/tuna-os/ccleft/pull/171
[#172]: https://github.com/tuna-os/ccleft/pull/172
[#176]: https://github.com/tuna-os/ccleft/pull/176
[#177]: https://github.com/tuna-os/ccleft/pull/177
[#178]: https://github.com/tuna-os/ccleft/pull/178
[#182]: https://github.com/tuna-os/ccleft/pull/182
[#200]: https://github.com/tuna-os/ccleft/issues/200
[#213]: https://github.com/tuna-os/ccleft/issues/213
