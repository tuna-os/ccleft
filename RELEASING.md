# Releasing ccleft

A human maintainer chooses the version and pushes the tag. Automation may
prepare the release pull request, but must not create a tag or a GitHub release.

## Choose the version

- **Proposal for the first release: `v0.1.0`.** `Version` in `prober.go` is
  already `0.1.0-dev`, and a `0.x` version leaves room to change the library API.
  The maintainer decides.
- Later releases follow [Semantic Versioning](https://semver.org/). Before
  `v1.0.0`, raise the minor version for breaking changes and new features, and
  the patch version for fixes only.
- Use the full `vX.Y.Z` form; Go modules and the image tags both need it.
- Do not push a pre-release tag such as `v0.1.0-rc.1`, or a patch for an older
  release line, without first changing `publish.yml`: it moves `latest` on
  **every** `v*` tag, whether the run is started by the push or by hand.

## Prepare the release pull request

- [ ] List what was merged since the last release with
      `git log --oneline vX.Y.Z..origin/main`. For the first release, use
      `221acee..origin/main`; the existing changelog covers everything before.
- [ ] Add the user-visible changes to `CHANGELOG.md`, each with its pull request.
      Use only merged commits and pull requests as the source.
- [ ] Rename `Unreleased` to `X.Y.Z - YYYY-MM-DD`, remove its introductory
      paragraph, and add an empty `Unreleased` section above it.
- [ ] Set `Version` in `prober.go` to `X.Y.Z`. Library users and `go install`
      builds report this value; the image overrides it at build time.
- [ ] Merge the pull request.

## Tag

- [ ] Check that `ci`, `govulncheck` and `publish` passed on `main` for the
      release commit. The tag build does not run or wait for the tests.
- [ ] Tag that commit and push only the tag:

      git fetch origin
      git tag -a vX.Y.Z -m "ccleft vX.Y.Z" <commit>
      git push origin vX.Y.Z

Never move or reuse a pushed tag: the Go module proxy may keep the first
content it saw. If a release is broken, publish a new patch version.

## Image tags

`.github/workflows/publish.yml` runs on a push to `main`, on a push of a `v*`
tag, and when started by hand (`workflow_dispatch`) on a selected branch or tag.
The ref decides which tags it pushes to `ghcr.io/tuna-os/ccleft`:

| ref | trigger | image tags |
|---|---|---|
| `main` | push or manual run | `main`, `sha-<short>` |
| tag `vX.Y.Z` | push or manual run | `X.Y.Z`, `X.Y`, `latest`, `sha-<short>` |
| another branch | manual run only | the branch name (`/` becomes `-`), `sha-<short>` |

Image version tags have no `v`. `latest` means the `v*` tag that was published
last, not the tip of `main` and not necessarily the highest version. All of
these tags can move, and the tag build repoints the `sha-<short>` that the
`main` build of the same commit pushed. Only a digest is fixed.

A manual run, or a re-run of an earlier run, builds and pushes again. For a
`v*` tag that repoints its version tags, usually to a new digest, and moves
`latest` to it, even when a newer release exists. Do this only to repair a
failed publish of the newest release, not after its digest has been announced.

## After the tag

- [ ] Check that the `publish` run for the tag passed, and copy the digest from
      its job summary (the last successful run, if it ran more than once). It
      differs from the digest of the `main` build.
- [ ] Check the image: `docker run --rm ghcr.io/tuna-os/ccleft:X.Y.Z version`
      prints `ccleft vX.Y.Z-<commit>`.
- [ ] Create the GitHub release from the existing tag, with the changelog
      section and the image digest as its notes. No workflow does this.
- [ ] Open a pull request that sets `Version` in `prober.go` to the next
      `-dev` version.
- [ ] For the first release, include these README edits in that pull request.
      They wait for the tag because the images do not exist before it:
  - In both examples (the sidecar and the image volume), replace
    `ghcr.io/tuna-os/ccleft:main` with
    `ghcr.io/tuna-os/ccleft:X.Y.Z@sha256:<digest>`.
  - Replace the sentence that says `latest` and version tags exist only once a
    release is tagged with what each tag means (see [Image tags](#image-tags)).
  - Change the pinning advice: pin the digest from the GitHub release, and keep
    the version in the reference so that people can read it.
- [ ] For later releases, update the version and digest in the README examples.
