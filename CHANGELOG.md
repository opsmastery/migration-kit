# Changelog

All notable changes are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- Repository scaffold: canonical IR (`internal/ir`), grade roll-up and coverage (`internal/grade`), usage CSV and retire candidates (`internal/prune`), alert firing comparison (`internal/parity`), CLI skeleton (`opsmk`).
- Guards: `scripts/no-business-guard.sh`, `scripts/check-spec-hash.sh`.
- CI, release configuration, community files, architecture decision records.
- `Makefile` with the `make ci` gate, and a GitHub Actions workflow running it on Linux and macOS.
- Lab stack (`lab/`): gateway Collector with open and vendor branches, synthetic load, own or external open backend, and `make lab-verify`.
