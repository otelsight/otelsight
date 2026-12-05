# Security

Report a vulnerability privately through
[GitHub security advisories](https://github.com/otelsight/otelsight/security/advisories/new),
not in a public issue. Expect a first answer within a week.

## Verifying a release

Every release's `checksums.txt` is signed keylessly with Sigstore, and every archive has a build
provenance attestation. The GitHub Action verifies the checksum and the provenance before it runs
otelsight. By hand:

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

Each archive also ships an SPDX SBOM.
