---
title: "Install otelsight: Homebrew, Docker, Linux packages, Go"
description: "Install otelsight with Homebrew, the container image, a .deb or .rpm package, mise or go install, and verify the release signature and provenance."
---
# Install

Every release publishes the same build in each of these forms, for Linux and macOS on amd64 and
arm64. Pick the one your team already uses.

## Homebrew (macOS and Linux)

```sh
brew install otelsight/tap/otelsight
```

`brew upgrade otelsight` moves to the next release.

On macOS the binary is signed with Sigstore (see [Verify a release](#verify-a-release)) but not
notarized by Apple yet, so the first run may be blocked. Allow it once in System Settings, Privacy
and Security ("Open Anyway"), or install with `go install` instead.

## Container image

```sh
docker run --rm -v "$PWD:/work" -w /work ghcr.io/otelsight/otelsight:v0 run
```

`ghcr.io/otelsight/otelsight` is a distroless image for linux/amd64 and linux/arm64, tagged with
each version (`0.1.0`), the major (`v0`) and `latest`. Pin a version or a digest in CI.

### An image per Collector minor

otelsight runs the components of the Collector release it is built with (`otelsight version` prints
it). For a config that runs on another Collector, each release also publishes images built at the
latest patch of the last six `opentelemetry-collector-contrib` minors:

```sh
docker run --rm -v "$PWD:/work" -w /work ghcr.io/otelsight/otelsight:otelcol-0.160 run
```

Tags: `otelcol-0.N` (the newest otelsight on that minor) and `<version>-otelcol-0.N` (pinned). They
are signed like the release images. A minor whose modules no longer build with an otelsight release
gets no image for it; `otelsight build --to <release>` builds a binary at any release instead, and
the drift note of `run` and `diff` names both.

## Linux packages

Download the package for your distribution from the
[releases](https://github.com/otelsight/otelsight/releases) and install it:

```sh
sudo apt install ./otelsight_<version>_linux_amd64.deb   # Debian, Ubuntu
sudo dnf install ./otelsight_<version>_linux_amd64.rpm   # Fedora, RHEL
```

The packages put `otelsight` in `/usr/bin`. They are covered by the signed `checksums.txt` like the
archives (see [Verify a release](#verify-a-release)). On Alpine, use the tarball or the container
image.

## mise

```sh
mise use -g github:otelsight/otelsight
```

[mise](https://mise.jdx.dev) installs the release binary for your platform and can pin it per
project in `mise.toml`.

## Binary

Download `otelsight_<version>_<os>_<arch>.tar.gz` from the
[releases](https://github.com/otelsight/otelsight/releases), verify it (below), and put `otelsight`
on your `PATH`.

## Go

```sh
go install github.com/otelsight/otelsight/cmd/otelsight@latest
```

Builds from source with your Go toolchain (Go 1.26 or newer).

## In CI

The [GitHub Action](action.md) and the [GitLab include](gitlab.md) download and verify the
release binary themselves: nothing to install.

## Verify a release

Releases are signed keylessly with Sigstore from the release workflow and carry a build
provenance attestation:

```sh
gh attestation verify otelsight_<version>_linux_amd64.tar.gz --repo otelsight/otelsight
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/otelsight/otelsight/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
cosign verify ghcr.io/otelsight/otelsight:<version> \
  --certificate-identity-regexp '^https://github.com/otelsight/otelsight/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Each archive also ships an SPDX SBOM. `otelsight version` prints the otelsight and Collector
versions of the binary you run.
