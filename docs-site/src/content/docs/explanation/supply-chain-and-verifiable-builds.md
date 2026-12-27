---
title: Supply chain integrity & verifiable builds
description: >-
  What proves that a release of Olivares AI is authentic, what the install
  command checks for you, and how a release is built.
---

Olivares AI works with your repositories, your terminals and your AI tools. Before you run it, you
need to know that the program is the one that this project built. Every release of Olivares AI
Community carries that proof, and you need no license to check it.
[Verify what you downloaded](/how-to/verify-a-release/) has the commands.

## What proves a release

| What you download | What proves it |
|---|---|
| Archives, packages and the Windows setup | `checksums.txt` lists the SHA-256 of each file. The release workflow signs that list with cosign, and the signature names the workflow and the version |
| The same files | `multiple.intoto.jsonl`, the SLSA Build L3 provenance: the commit and the workflow that built them |
| Packages from `packages.olivares.ai` | The signature of the package repository |
| The container image | Its signature, its provenance and its digest |
| The Olivares AI Server images (ISO, QCOW2, OVA) | The SHA-256 in `SHA256SUMS-server` of the same version. It shows that the file is complete and unchanged, not who built it |

Each release also says what is in it. Both documents are signed and attached to the container image:

- `olivares.spdx.sbom.json` is the software bill of materials (SBOM): every component, in the SPDX
  format.
- `olivares.vex.openvex.json` is the OpenVEX document: which known vulnerabilities affect the
  release, and where the program never calls the vulnerable code.

The Windows setup has no Authenticode certificate, and Apple has not notarized the macOS programs.
Windows shows a warning about an unknown publisher. The signed list of checksums is the proof for
both.

## What the install command checks

The installer at `https://olivares.ai/olivares/install.sh` checks everything that it downloads, and
it never skips that step:

- On a supported Linux server, as root, it checks the key of the package repository and then adds
  that signed repository.
- In other cases it downloads the archive and checks its signature with cosign. If your machine has
  no cosign, the installer downloads a fixed version of it and checks its SHA-256 first.

The installer itself comes to you over HTTPS. To read it before you run it:

```sh
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sudo sh install.sh
```

## Upgrades

An upgrade gets the same checks. If you installed a package, the package manager checks the signature
of the repository. If you installed only the program, `olivares upgrade` checks a signed manifest and
the SHA-256 of the new program before it replaces the old one. A change to Olivares AI Engineer or
Olivares AI Business works in the same way.

`olivares upgrade --bundle ./release-bundle --check` checks an offline bundle in every edition and
changes nothing. Installing from a bundle is part of Olivares AI Enterprise.

## How a release is built

- **Fixed inputs.** The versions of Go, of the Go modules and of the JavaScript packages are fixed.
  The base images are fixed by digest, and the third-party steps of the release workflow by commit.
  The SLSA generator is the one exception: its verifier needs a version, not a commit.
- **One static program.** It has no C code and no local paths, and its date is the date of the
  commit.
- **Checks that stop a release.** A release stops if the Go code calls a function with a known
  vulnerability, if a JavaScript package in the product has a high or critical one, or if there is a
  secret in the files. Each exception is written down and has an end date.

The FIPS 140-3 build and the STIG image are part of Olivares AI Business.
