---
title: Integrität der Lieferkette und überprüfbare Builds
description: >-
  Wie Olivares AI Releases baut, signiert und attestiert – von schlüssellosen
  Cosign-Signaturen und SLSA-Build-L3-Provenance bis zu SPDX-SBOMs, OpenVEX
  und editionsübergreifenden Prüfworkflows.
---

Olivares AI läuft auf Ihrer eigenen Infrastruktur mit direktem Zugriff auf Ihre Repositories, Terminals und KI-Werkzeuge. Einem Binary oder Container-Image zu vertrauen darf kein bloßes Herstellerversprechen sein: Jedes Release liefert kryptografische Nachweise darüber, was aus welchem Quell-Commit und durch welchen automatisierten Workflow gebaut wurde.

## Die überprüfbare Build-Kette

Jedes getaggte Release (`MAJOR.MINOR.PATCH`) entsteht mit einer fest gepinnten Toolchain und wird vor der Veröffentlichung geprüft:

1. **Gepinnte Quellen und Actions:** GitHub Actions von Drittanbietern im Release-Workflow sind auf vollständige 40-stellige Commit-SHAs gepinnt; der wiederverwendbare `slsa-github-generator`-Workflow ist per Semver-Tag gepinnt, damit `slsa-verifier` die Builder-Identität prüfen kann.
2. **Gepinnte Go-Toolchain und statische Builds:** `core/go.mod` pinnt die Go-Toolchain (`go 1.26.6`), und `CGO_ENABLED=0` mit reinem Go-SQLite (`modernc.org/sqlite`), `-trimpath`, `-buildid=` sowie auf den Commit-Zeitstempel gesetztem `mod_timestamp` erzeugt deterministische, statische Binaries für Linux und macOS (`amd64` und `arm64`). Ein Rebuild aus dem Quellcode mit `-tags release` und den beiden veröffentlichten öffentlichen Prüfankern (`OLIVARES_LICENSE_PUBKEY` und `OLIVARES_OTA_PUBKEY`) reproduziert die veröffentlichte SHA-256-Prüfsumme.
3. **Sicherheits-Gates vor der Veröffentlichung:** Bevor ein Artefakt signiert oder freigegeben wird, führt die CI `govulncheck` über jedes Go-Modul (blockierend bei erreichbaren, nicht genehmigten Schwachstellen), einen `gitleaks`-Secret-Scan sowie `scripts/sbom-check-cisa.sh` auf der erzeugten SBOM aus.

## Artefakt-Signierung, SBOM und OpenVEX

| Artefakt | Format / Standard | Überprüfung |
|---|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256-Manifest, schlüssellos mit Cosign signiert (Fulcio + Rekor) | `cosign verify-blob` gegen die GitHub-OIDC-Identität des Release-Workflows, danach `sha256sum --check` |
| Binaries, `.tar.gz`, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, Windows `.exe` | Native Pakete und Archive | Abgedeckt durch `checksums.txt` sowie `slsa-verifier verify-artifact` gegen `multiple.intoto.jsonl` |
| Container-Image (`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`) | Multi-Arch-OCI-Image (`amd64`, `arm64`), per `@sha256:...`-Digest gepinnt | `cosign verify` und `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | Einzelne Release-SBOM im SPDX-JSON-Format (`syft` über das ausgelieferte Container-Image) | `cosign verify-attestation --type spdxjson` per Digest am Image |
| `olivares.vex.openvex.json` | Erreichbarkeitsbasiertes OpenVEX-Dokument (`govulncheck -format openvex`) | `cosign verify-attestation --type openvex` per Digest am Image |
| Olivares AI Server-Images (ISO, QCOW2, OVA) | Bereitgestellt unter `downloads.olivares.ai/server/` | `sha256sum --check` gegen `SHA256SUMS-server` (keine Cosign-Signatur für Server-Images veröffentlicht) |

Ein Release veröffentlicht **eine** SPDX-JSON-SBOM (`olivares.spdx.sbom.json`), die per Digest am Container-Image attestiert ist, anstatt separater SBOM-Dateien pro Archiv; die signierte `checksums.txt` deckt jedes Archiv, jedes native Paket und den Windows-Installer ab.

:::note[Installationsskripte niemals direkt in eine Shell pipen]
Führen Sie niemals `curl | bash` auf einer Release-URL aus. Laden Sie die Artefakte herunter, prüfen Sie zuerst die Cosign-Signatur und die SHA-256-Prüfsummen wie unter [Heruntergeladene Dateien prüfen](/de/how-to/verify-a-release/) beschrieben, und installieren Sie erst danach.
:::

## Einordnung über alle Editionen hinweg

Die Überprüfung der Lieferkette gehört zur Vertrauensbasis und ist niemals hinter einer kostenpflichtigen Lizenz gesperrt:

- **Olivares AI Community:** Kostenlos, AGPL-3.0-only, ohne Nutzerlimit. Umfasst alle signierten Binaries, nativen Linux-Pakete, die Windows-`.exe`, Multi-Arch-Container-Images, Olivares AI Server-Installationsimages sowie `olivares upgrade --bundle ./release-bundle --check` zur lizenzfreien Prüfung eines Offline-Update-Bundles.
- **Olivares AI Engineer:** Ergänzt Community um die Agenten-Artefakt-Registry und Stückliste (Bill of Materials) auf derselben signierten Release-Basis.
- **Olivares AI Business:** Ergänzt Helm-Charts, Kubernetes-Operatoren, Terraform-Module, Modell-Governance-Nachweise (einschließlich produktinterner Modell-AIBOMs in den Profilen CycloneDX 1.6 und SPDX 3.0.1 AI) sowie FIPS-140-3- (`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`) und STIG-Container-Varianten über den Business-Kanal.
- **Olivares AI Enterprise:** Deckt vollständige Air-Gap-Installationen (`olivares upgrade --bundle` ohne `--check`), vom Betreiber signierte Air-Gap-Bundles mit unabhängigem `cosign.pub`-Schlüssel sowie individuelle LTS- oder Mirror-Vereinbarungen ab.

Schritt-für-Schritt-Befehle finden Sie unter [Heruntergeladene Dateien prüfen](/de/how-to/verify-a-release/). Zur Abgrenzung der Editionen siehe [Open Core & Lizenzierung](/de/explanation/open-core-and-licensing/).
