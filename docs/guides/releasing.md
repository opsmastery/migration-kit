# Releasing

For maintainers. Releases are built by `.github/workflows/release.yml` with goreleaser.

1. Make sure `main` is green, and move the `Unreleased` section of `CHANGELOG.md` under the new version.
2. Tag and push: `git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0`. A suffix (`v0.1.0-rc.1`) makes a pre-release.
3. The workflow runs the tests, then builds archives for Linux and macOS (amd64, arm64), `checksums.txt` signed with keyless cosign (one Sigstore bundle, `checksums.txt.sigstore.json`), and an SBOM per archive.
4. The release is created as a draft. Download an archive, verify it as in [Getting started](getting-started.md#install), run `opsmk --version`, paste the changelog section into the notes, and publish.

A pull request that changes `.goreleaser.yaml` or the workflow runs `goreleaser check` and a snapshot build, so the build setup is proven before a tag. The snapshot skips signing: keyless signing needs the tag run's identity, so the first real signing test of a changed setup is the next tag. If a tag's run fails, fix it in a pull request and cut a new tag. Never move or reuse a tag.
