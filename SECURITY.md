# Security

Report a vulnerability privately through
[GitHub security advisories](https://github.com/paulojmdias/pipetest/security/advisories/new),
not in a public issue. Expect a first answer within a week.

## Verifying a release

Every release's `checksums.txt` is signed keylessly with Sigstore, and every archive has a build
provenance attestation. The GitHub Action verifies the checksum and the provenance before it runs
pipetest. By hand:

```sh
gh attestation verify pipetest_<version>_linux_amd64.tar.gz --repo paulojmdias/pipetest
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/paulojmdias/pipetest/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
cosign verify ghcr.io/paulojmdias/pipetest:<version> \
  --certificate-identity-regexp '^https://github.com/paulojmdias/pipetest/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Each archive also ships an SPDX SBOM.
