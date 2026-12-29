# Getting started

`opsmk` reads a vendor estate (monitors, dashboards, SLOs), translates it to Prometheus rules, Perses or Grafana dashboards and OpenSLO, grades every asset, and then proves the result behaves the same.

## Install

From a release (Linux and macOS, amd64 and arm64): download the archive for your platform, check it against `checksums.txt`, and put `opsmk` on your `PATH`.

```bash
shasum -a 256 --ignore-missing -c checksums.txt    # macOS; on Linux: sha256sum --ignore-missing -c checksums.txt
tar -xzf opsmk_<version>_<os>_<arch>.tar.gz opsmk
./opsmk --version
```

`checksums.txt` is signed with keyless cosign. To verify the signature:

```bash
cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp 'https://github.com/opsmastery/migration-kit/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

A successful check prints `Verified OK`. The bundle holds the signature, the signing certificate and the transparency log entry in one file. `v0.1.0-rc.1` was signed the older way: for that release, pass `--certificate checksums.txt.pem --signature checksums.txt.sig` in place of `--bundle`.

From source (Go 1.27 or later): `make build` writes `bin/opsmk`.

## Try it without a vendor account

The repository holds a synthetic Datadog estate. The release archive does not, so download its snapshot from the tag of the release you installed. It is one file:

```bash
curl -fsSL -o sample-snapshot.json https://raw.githubusercontent.com/opsmastery/migration-kit/v0.1.0-rc.4/testdata/datadog/snapshot.json
opsmk assess -i sample-snapshot.json
opsmk translate -i sample-snapshot.json -o opsmk-out
opsmk check opsmk-out
open opsmk-out/report/fidelity.html    # xdg-open on Linux
```

`assess` prints the estate size, the share that translates automatically and an effort estimate. `translate` writes the rules, dashboards, SLOs and reports. `check` reads the translated folder the way the CI check does. None of them needs a network or a clone of this repository. In a clone, the same file is `testdata/datadog/snapshot.json`, and `make build` writes `bin/opsmk`.

## Run it on your estate

```bash
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # see Extract from Datadog for the scopes
opsmk extract -o snapshot.json
opsmk assess -i snapshot.json
opsmk translate -i snapshot.json -o migration
```

Then read the [fidelity report](fidelity-report.md), and plan the [dual-write window](dual-write-and-parity.md).
