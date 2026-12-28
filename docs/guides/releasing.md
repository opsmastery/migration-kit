# Releasing

For maintainers. Releases are built by `.github/workflows/release.yml` with goreleaser.

1. Make sure `main` is green, and move the `Unreleased` section of `CHANGELOG.md` under the new version. Check that `go.mod` pins `github.com/opsmastery/tvt` by a release tag, not a pseudo-version: `go list -m github.com/opsmastery/tvt` prints a plain tag such as `v0.2.0-rc2`, and `git grep -nE 'tvt v[0-9.]+-0\.[0-9]{14}-' -- go.mod` finds nothing. If it finds a line, pin a tvt tag in a pull request before you cut the tag.
2. Tag and push: `git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0`. A suffix (`v0.1.0-rc.1`) makes a pre-release.
3. The workflow runs the tests, then builds archives for Linux and macOS (amd64, arm64), `checksums.txt` signed with keyless cosign (one Sigstore bundle, `checksums.txt.sigstore.json`), and an SBOM per archive.
4. The release is created as a draft. Download an archive, verify it as in [Getting started](getting-started.md#install), run `opsmk --version`, paste the changelog section into the notes, and publish.

A pull request that changes `.goreleaser.yaml` or the workflow runs `goreleaser check` and a snapshot build, so the build setup is proven before a tag. The pull request snapshot skips signing.

To prove the signing path before a tag, run the workflow by hand: `gh workflow run release.yml --ref main` (or Actions, release, Run workflow). The `dry-run` job builds the same snapshot, signs `checksums.txt` with keyless cosign, checks the archives against `checksums.txt`, verifies the Sigstore bundle with `cosign verify-blob` and runs the Linux binary. It creates no release and uploads nothing. The signing does leave an entry in the public Rekor transparency log, as every keyless signature does. Run it after any change to the signing setup, and before a tag when the last green tag run is old.

If a tag's run fails, fix it in a pull request and cut a new tag. Never move or reuse a tag.
