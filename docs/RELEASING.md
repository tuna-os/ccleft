# Releasing ccleft

Checklist for cutting a `v*` release. Tagging and publishing a release are
maintainer actions; automation and contributors do not push release tags.

No `v*` tag exists yet. Until the first one is pushed, the published images are
only `main` and `sha-<short>`, and `latest` does not exist.

## 1. Choose the version

The version number is a maintainer decision. Proposal for discussion only:

- The public API and the CLI/metrics surface are still changing, so a `v0.x.y`
  first release (for example `v0.1.0`) signals that without promising
  stability. Tagging `v1.0.0` instead commits to Go module compatibility.
- Go modules require the `v` prefix. A `v2` or later major also needs a
  `/v2` module path suffix, so decide before going past `v1`.
- Pre-releases (`v0.1.0-rc.1`) are possible, but see the `latest` caveat below.

## 2. Prepare the changelog

- Source of entries is the merged pull requests since the last tag (or, for the
  first release, since the start of history): `git log --first-parent --oneline`
  or the merged PR list.
- Move the entries under `## Unreleased` in `CHANGELOG.md` to a new
  `## vX.Y.Z - YYYY-MM-DD` heading, leaving an empty `## Unreleased` above it.
- Keep entries user-facing. Dependency bumps and test-only changes can be
  omitted or grouped.
- Land the changelog change through a normal pull request on `main`.

## 3. Pre-flight

- `main` is green on CI, including `govulncheck`.
- The README sidecar and install examples are still accurate.
- No unreleased security fix is pending (see `SECURITY.md`).

## 4. Tag

From an up-to-date `main` at the commit that contains the changelog update:

```
git tag -s vX.Y.Z -m "ccleft vX.Y.Z"
git push origin vX.Y.Z
```

Pushing the tag triggers `.github/workflows/publish.yml`. Then create the
GitHub release for the tag, using the changelog section as its notes.

## 5. Image tags produced

`publish.yml` builds `linux/amd64` and `linux/arm64` and pushes
`ghcr.io/tuna-os/ccleft` with these tags (via `docker/metadata-action`):

| Trigger | Tags |
| --- | --- |
| push to `main` | `main`, `sha-<short>` |
| tag `vX.Y.Z` | `X.Y.Z`, `X.Y`, `sha-<short>`, `latest` |

Notes:

- `latest` is enabled for any ref starting with `v`, including pre-release
  tags such as `v0.1.0-rc.1`. If a pre-release must not move `latest`, change
  the workflow first (a separate, maintainer-reviewed change).
- The `X.Y` tag is a moving tag that follows the newest patch release.
- The build embeds `VERSION=<tag>-<commit sha>`.

## 6. After the tag

- Check the `publish` job summary for the pushed tags and the image digest.
- Pull the image by tag and run `ccleft version` or `--help` as a smoke test.
- Confirm the GitHub release exists and links the changelog section.

## Pinning guidance for deployments

Tags are mutable. For deployments, pin the digest printed in the `publish` job
summary, optionally keeping the tag for readability:

```
image: ghcr.io/tuna-os/ccleft:X.Y.Z@sha256:<digest>
```

Use `main` only for development or testing. Do not use `latest` in production.
