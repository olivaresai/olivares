---
title: "OpenVEX-Hinweise und SBOMs verifizieren sowie Schwachstellen melden"
description: >-
  Durchgängige Anleitung zur Verifizierung von Olivares-AI-Release-Signaturen,
  SPDX- und CycloneDX-SBOMs sowie OpenVEX-Erreichbarkeitsaussagen in CI und zur
  verantwortungsvollen Meldung von Sicherheitsfunden über SECURITY.md.
---

Alle Editionen teilen denselben kryptografischen Verifizierungs- und Offenlegungsprozess: **Olivares AI Community** (die kostenlose AGPL-3.0-Basis-Edition) veröffentlicht signierte Prüfsummen, SLSA-Build-L3-Provenance, SPDX-SBOMs und OpenVEX-Dokumente zu öffentlichen Releases, während **Olivares AI Engineer** die Agent-Artefakt-Registry mit Stückliste ergänzt und **Olivares AI Business** darauf aufbauend APIs für Compliance-Nachweise im Produkt (darunter Modell-AIBOMs im Profil CycloneDX 1.6 und SPDX 3.0.1 AI) bereitstellt.

## 1. Release-Sicherheitsartefakte

Jedes reguläre Olivares-AI-Release veröffentlicht folgende verifizierbare Artefakte:

| Artefakt | Zweck | Verifizierungsmethode |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | SHA-256-Manifest für Archive, Pakete und Installer | `cosign verify-blob` (schlüsselloses Sigstore) + `sha256sum --check` |
| `multiple.intoto.jsonl` | SLSA Build L3 Provenance | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | Release-SBOM (SPDX JSON) | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | Erreichbarkeitsbasierte OpenVEX-Schwachstellenaussage | `cosign verify-attestation --type openvex` |
| Container-Image (`@sha256:…`) | Signiertes OCI-Image auf GHCR und Docker Hub | `cosign verify` gepinnt per Digest |

Pinnen Sie Container-Images und Verifizierungsbefehle stets über den unveränderlichen Digest (`@sha256:…`), niemals nur über ein veränderliches Tag.

## 2. Release-Signaturen und Prüfsummen in CI verifizieren

Verifizieren Sie in CI-Pipelines die Signatur von `checksums.txt` gegen die GitHub-Actions-OIDC-Identität des Projekts, bevor Sie Binärdateien oder Pakete verwenden:

```bash
set -euo pipefail

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt

sha256sum --check --ignore-missing checksums.txt
```

Für Container-Bereitstellungen lösen Sie den Digest auf und verifizieren die Image-Signatur sowie die SLSA-Provenance:

```bash
IMAGE="docker.io/olivaresai/olivares"
TAG="<release-tag>"
DIGEST="$(crane digest "${IMAGE}:${TAG}")"
REF="${IMAGE}@${DIGEST}"

cosign verify "${REF}" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

slsa-verifier verify-image "${REF}" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "${TAG}"
```

## 3. SPDX- und CycloneDX-SBOMs verifizieren und nutzen

Olivares AI fügt jedem Release `olivares.spdx.sbom.json` bei und attestiert es an den Container-Image-Digest. Verifizieren Sie die Attestierung in CI und extrahieren Sie die Nutzdaten:

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

Wenn Ihr Schwachstellenscanner oder Beschaffungsprozess zusätzlich **CycloneDX 1.6** (`cyclonedx-json@1.6`) benötigt, erzeugen Sie ein CycloneDX-SBOM direkt aus dem verifizierten Image-Digest mit `syft`:

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. OpenVEX-Schwachstellenaussagen verarbeiten

Olivares AI erzeugt `olivares.vex.openvex.json` mithilfe der Call-Graph-Erreichbarkeitsanalyse von Go (`govulncheck -format openvex`). Ist eine CVE einer Abhängigkeit zwar in `go.mod` oder dem Image vorhanden, aber im kompilierten Aufrufgraphen nicht erreichbar, vermerkt das OpenVEX-Dokument `status: "not_affected"` mit der Begründung `vulnerable_code_not_in_execute_path`.

### OpenVEX-Attestierung verifizieren

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### Scanner-Funde mit OpenVEX filtern

Übergeben Sie das verifizierte OpenVEX-Dokument in CI an Ihren Scanner, um nicht erreichbare transitive CVEs mit nachvollziehbarer Begründung herauszufiltern:

```bash
# Beispiel mit Trivy: verifiziertes SPDX-SBOM scannen und OpenVEX anwenden
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# Aussagen prüfen, bei denen status != not_affected ist
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. Schwachstellen über SECURITY.md melden

Wenn Sie eine Sicherheitslücke in Olivares AI entdecken, folgen Sie dem koordinierten Offenlegungsprozess in `SECURITY.md`, der maschinenlesbar unter [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt) (RFC 9116) veröffentlicht ist:

- **Privater Meldekanal**: Senden Sie Meldungen an **`security@olivares.ai`**. Erstellen Sie für eine vermutete Sicherheitslücke **kein** öffentliches GitHub-Issue, keinen Pull Request und keine Diskussion.
- **Verschlüsselung**: Wenn Sie Ihre Meldung verschlüsseln möchten, fordern Sie vor dem Versand sensibler Details den PGP-Schlüssel unter `security@olivares.ai` an.
- **Erforderliche Angaben**:
  - Klare Beschreibung des Problems und seiner Sicherheitsauswirkung.
  - Betroffene Komponente(n) sowie genaue Version bzw. Commit (`olivares version`).
  - Minimale Reproduktionsschritte, Proof of Concept und relevante Konfiguration.
  - Eventuelle Vorschläge zur Behebung.
- **Unterstützte Versionen**: Sicherheitskorrekturen fließen in `main` ein und erscheinen im nächsten signierten `1.x`-Release. Ältere Releases erhalten keine Patches; aktualisieren Sie auf das neueste Release.
- **Zielwerte für die koordinierte Offenlegung** (Zielwerte eines einzelnen Maintainers, kein vertragliches SLA):
  - **Eingangsbestätigung**: innerhalb von 3 Werktagen.
  - **Erste Bewertung / Triage**: innerhalb von 10 Werktagen.
  - **Offenlegungsfenster**: bis zu 90 Tage ab Eingangsbestätigung (verkürzt bei früherem Fix oder einvernehmlich verlängert bei komplexen Fällen).
- **Safe Harbor**: `SECURITY.md` erklärt einen Good-Faith-Safe-Harbor für Forschende, die im definierten Rahmen bleiben, nur eigene oder autorisierte Systeme testen und ein angemessenes Zeitfenster zur Behebung gewähren.

## Weiterführende Anleitungen

- [Heruntergeladene Releases verifizieren](/de/how-to/verify-a-release/)
- [Sicherheitshärtung](/de/how-to/security-hardening/)
- [Vertrauen & Beschaffung](/de/explanation/security/trust-and-procurement/)
