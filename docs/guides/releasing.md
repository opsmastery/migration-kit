# Releasing

For maintainers. Releases are built by `.github/workflows/release.yml` with goreleaser.

1. Make sure `main` is green, and move the `Unreleased` section of `CHANGELOG.md` under the new version. Check that `go.mod` pins `github.com/opsmastery/tvt` by a release tag, not a pseudo-version: `go list -m github.com/opsmastery/tvt` prints a plain tag such as `v0.2.0-rc2`, and `git grep -nE 'tvt v[0-9.]+-0\.[0-9]{14}-' -- go.mod` finds nothing. If it finds a line, pin a tvt tag in a pull request before you cut the tag. Point the sample snapshot URL in `README.md` and in [Getting started](getting-started.md#try-it-without-a-vendor-account) at the new tag. Then run the [clean install check](#clean-install-check) on a local build.
2. Tag and push: `git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0`. A suffix (`v0.1.0-rc.1`) makes a pre-release.
3. The workflow runs the tests, then builds archives for Linux and macOS (amd64, arm64), `checksums.txt` signed with keyless cosign (one Sigstore bundle, `checksums.txt.sigstore.json`), and an SBOM per archive.
4. The release is created as a draft. Run the [clean install check](#clean-install-check) on the draft's files and paste its output into the release pull request. Then paste the changelog section into the notes, and publish. Do not publish a draft that failed the check: fix it in a pull request and cut a new tag.

A pull request that changes `.goreleaser.yaml` or the workflow runs `goreleaser check` and a snapshot build, so the build setup is proven before a tag. The pull request snapshot skips signing.

To prove the signing path before a tag, run the workflow by hand: `gh workflow run release.yml --ref main` (or Actions, release, Run workflow). The `dry-run` job builds the same snapshot, signs `checksums.txt` with keyless cosign, checks the archives against `checksums.txt`, verifies the Sigstore bundle with `cosign verify-blob` and runs the Linux binary. It creates no release and uploads nothing. The signing does leave an entry in the public Rekor transparency log, as every keyless signature does. Run it after any change to the signing setup, and before a tag when the last green tag run is old.

If a tag's run fails, fix it in a pull request and cut a new tag. Never move or reuse a tag.

## Clean install check

The check answers one question: can a person install this release and finish the quick start with the release files and these docs, and nothing else? It is run by someone, or by a run, that did not write the release. It has two stages.

1. **Download, with the network on.** Fetch the archive for the platform, `checksums.txt` and `checksums.txt.sigstore.json` from the release (`gh release download <tag>` reads a draft too), and the sample snapshot from the tag, as the quick start does. Verify the signature and the checksum as in [Getting started](getting-started.md#install). A release with no signature fails here.
2. **Run, with no network.** Start a new container from a plain base image pinned by digest, with `--network none` and only the downloaded files mounted read-only. Mount no clone of this repository. In it, follow [Getting started](getting-started.md#install) and the quick start as written:

   ```bash
   docker run --rm --network none -v "$PWD/files":/dl:ro -w /tmp debian@sha256:<digest> sh -ec '
     cd /dl && sha256sum --ignore-missing -c checksums.txt
     tar -xzf /dl/opsmk_<version>_linux_<arch>.tar.gz -C /usr/local/bin opsmk
     opsmk --version
     opsmk assess -i /dl/sample-snapshot.json
     opsmk translate -i /dl/sample-snapshot.json -o /tmp/opsmk-out
     test -s /tmp/opsmk-out/report/fidelity.html
     opsmk check /tmp/opsmk-out'
   ```

The check passes only when every command exits 0, `opsmk --version` prints the tag and at least one command of the quick start ran. If it needs a file or a tool these docs do not name, it fails: fix the docs or the release, never the check.

Release files exist only once the tag is pushed, so run it twice. Before the tag, on a local build (`goreleaser release --snapshot --clean --skip=sign,sbom` writes the archives and `checksums.txt` into `dist/`), with the signature step left out and said so, and with the sample snapshot taken from the commit you are about to tag, since the tag's URL does not exist yet. After the tag, on the draft release, before you publish it.

A container checks the Linux archives only. For macOS, follow the same steps by hand on a Mac. The sample snapshot comes from the tag and is not listed in `checksums.txt`.

Checked on `v0.1.0-rc.4` on 2026-12-28, for linux/arm64 and linux/amd64 (emulated): all seven steps exit 0, and `opsmk check` reports 240 assets, 292 rules, 0 errors and 0 warnings. That run downloaded the sample snapshot from the tag. The README shipped in `v0.1.0-rc.4` still told the reader to clone the repository.
