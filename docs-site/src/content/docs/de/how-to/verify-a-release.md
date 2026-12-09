---
title: Überprüfen, was Sie heruntergeladen haben
description: >-
  Verifizieren Sie die Signatur, SLSA-Provenance, SBOM und OpenVEX-Attestierungen
  eines Releases, bevor Sie es ausführen. Leiten Sie niemals einen Installer direkt
  in eine Shell.
---

> Deployment-Pakete werden über den Olivares AI Business-Kanal bereitgestellt; ihre Veröffentlichung ist hier nicht bestätigt. Prüfen Sie das Chart-Paket und den Herausgeber anhand der Kanalanleitung, bevor Sie das lokale Chart verwenden. Das Manifest-Beispiel nutzt eine von Olivares AI Business bereitgestellte Datei namens `business-install.yaml`. Die Installation ohne Netz erfordert Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

Prüfen Sie jedes Release-Archiv, Paket und Container-Image von Olivares AI anhand der signierten `checksums.txt`, SBOM, OpenVEX und SLSA-Provenienz vor der Verwendung.

Olivares AI läuft auf Ihren Hosts, daher sollten Sie als Erstes mit einem
Release **beweisen, dass es genau das ist, das das Projekt veröffentlicht hat**. Releases
von Olivares AI liefern alles mit, was Sie zur kryptografischen Verifizierung brauchen:
eine Signatur über die Prüfsummen, eine SLSA-Provenance-Attestierung sowie ein SBOM
(SPDX) und ein OpenVEX-Dokument, beide am Container-Image attestiert — alle referenziert
**per Digest, niemals per Tag**.

:::danger[Niemals `curl | bash`]
Leiten Sie keinen Installer in eine Shell. Laden Sie die Artefakte herunter,
**verifizieren Sie sie**, und führen Sie sie erst dann aus. Die folgenden Schritte zeigen,
wie.
:::

## Was mit einem Release ausgeliefert wird

| Artefakt | Was es ist |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 der Archive, Pakete, des Installers, von `release-commit.txt` und `release-build-context.json`, mit einer cosign-Signatur und einem Zertifikat |
| `*_<os>_<arch>.tar.gz` | das/die Release-Archiv(e) |
| `olivares.spdx.sbom.json` | das SBOM (SPDX) des Releases, aus dem Container-Image erzeugt und per Digest an ihm attestiert |
| `olivares.vex.openvex.json` | das OpenVEX des Releases, per Digest am Container-Image attestiert |
| `*.intoto.jsonl` | SLSA Build L3 Provenance |
| Container-Image | in GHCR und Docker Hub veröffentlicht, per Digest geprüft und gepinnt |
| Helm-Chart-Quelle | aus `./business-chart` installieren; die OCI-Veröffentlichung ist unbestätigt (`publication-unverified`: aus diesem Repository nie veröffentlicht) |

## Der Ein-Befehl-Weg

Das Repository liefert `scripts/verify-release.sh`, das die vollständige Kette ausführt:
verifiziert die Signatur über `checksums.txt`, berechnet das SHA-256 jedes Artefakts neu,
und verifiziert die SLSA-Provenance. Seine SBOM- und OpenVEX-Schritte pro Archiv melden
„übersprungen“: Das Release bescheinigt beide Dokumente stattdessen am Container-Image (siehe unten).

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# Run it from the directory that holds the downloaded files.

# Default: keyless (Sigstore). Needs Rekor and Sigstore trusted-root material.
/path/to/olivares/scripts/verify-release.sh

# Pin the SLSA provenance to the latest (or a specific) source tag.
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
/path/to/olivares/scripts/verify-release.sh --source-tag "$tag"

# Key-based: only for files signed with a private key you control.
# Releases are signed keyless and do not publish a public key.
/path/to/olivares/scripts/verify-release.sh --key /path/to/your-cosign.pub

# Skip the SLSA provenance on purpose. The script says provenance was NOT verified.
/path/to/olivares/scripts/verify-release.sh --no-provenance
```

Der Provenance-Schritt schlägt geschlossen fehl, unabhängig von der Release-Version. Ist [slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) nicht installiert, liegt die `multiple.intoto.jsonl` des Releases nicht im Verzeichnis oder ist kein `.tar.gz`- oder `.zip`-Archiv vorhanden, gegen das sie geprüft werden kann, beendet sich das Skript mit einem Fehler. Er sagt (auf Englisch: `provenance was NOT verified`), dass die Provenance **nicht verifiziert** wurde, und was zu tun ist. Die Provenance lässt sich nur mit `--no-provenance` bewusst überspringen; das Skript meldet dann, dass die Provenance NOT verified wurde, und seine letzte Zeile sagt dasselbe anstelle der Erfolgszeile. Verwenden Sie das Flag nicht für ein Release, das Sie gleich ausführen wollen. Bei den SBOM- und OpenVEX-Schritten ist es anders: Sie melden „übersprungen“, und der Lauf gelingt trotzdem, weil das Release beide Dokumente am Container-Image bescheinigt (siehe unten).

`--key` prüft Signaturen gegen einen öffentlichen Schlüssel statt gegen die Identität des
Release-Workflows und ignoriert das Transparenzprotokoll. Das belegt, dass die Dateien mit dem
passenden privaten Schlüssel signiert wurden, nicht dass das Projekt sie veröffentlicht hat.
Beziehen Sie diesen öffentlichen Schlüssel von seinem Inhaber über einen Kanal, der von den
geprüften Dateien getrennt ist.

`--offline` entfernt nur die Rekor-Abfrage aus den cosign-Aufrufen; die Prüfung wird dadurch
nicht netzwerkfrei. Die schlüssellose Prüfung benötigt weiterhin Sigstore-Trusted-Root-Material,
das cosign abruft, sofern es nicht bereits zwischengespeichert ist, und das Skript hat keine
Option `--trusted-root`. Der SLSA-Schritt ruft `slsa-verifier` ohne Offline-Option auf.

## Was es prüft, Schritt für Schritt

Falls Sie die Prüfungen lieber selbst ausführen, ist dies, was das Skript tut:

1. **Signatur über die Prüfsummen** — keyless, verifiziert gegen die GitHub-Actions-Identität
   und den OIDC-Issuer des Projekts:

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Artefakt-Integrität** — jedes heruntergeladene Artefakt muss mit `checksums.txt`
   übereinstimmen:

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) und OpenVEX** (die auf Erreichbarkeit basierende Schwachstellenaussage des Projekts) —
   das Release bescheinigt je eines davon am Container-Image; siehe *Das Container-Image verifizieren* unten.

4. **SLSA-Provenance** (zuerst muss [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation) installiert sein):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path <artifact>.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## Das Container-Image verifizieren

Für das veröffentlichte Image lösen Sie den Digest auf und verifizieren gegen die
GitHub-Actions-Identität (dieser Weg ist keyless und benötigt Netzwerk). Die Attestierungen
`spdxjson` und `openvex` sind das SBOM (`olivares.spdx.sbom.json`) und das OpenVEX
(`olivares.vex.openvex.json`) des Releases, per Digest am Image attestiert:

```bash
IMAGE=docker.io/olivaresai/olivares
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares --source-tag "$tag"
```

Stellen Sie das Image immer **per Digest** (`@sha256:…`), niemals über einen
veränderlichen Tag.

## Ein Server-Image verifizieren

Laden Sie das ISO sowie `SHA256SUMS-server`, `SHA256SUMS-server.sig` und
`SHA256SUMS-server.pem` **desselben Releases** von [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
herunter und legen Sie sie in ein gemeinsames Verzeichnis. Eine Datei eines GitHub-Releases darf
höchstens 2 GiB groß sein, deshalb liegen die Images dort. Die Seite des Releases unter
[Olivares AI Server Releases](https://github.com/olivaresai/olivares-server/releases) enthält dieselben Prüfsummendateien, die
Versionshinweise und einen Link zu jedem Image. Server-Images verwenden einen
anderen Signier-Workflow als die Olivares-AI-Community-Archive. Prüfen Sie zuerst die
Prüfsummentabelle, bevor Sie das Image prüfen:

```bash
set -euo pipefail
TAG='<tag>'   # der Release-Tag: der letzte Teil der Adresse, von der Sie heruntergeladen haben
cosign verify-blob \
  --certificate SHA256SUMS-server.pem \
  --signature SHA256SUMS-server.sig \
  --certificate-identity "https://github.com/olivaresai/olivares-enterprise/.github/workflows/fleet-appliance-image.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS-server

# Genau das heruntergeladene ISO prüfen und verlangen, dass es in der signierten Tabelle steht.
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) exit 1 }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Fahren Sie nur fort, wenn die Signaturprüfung erfolgreich ist und das ISO `OK` meldet. Für
das Desktop-ISO setzen Sie `ISO=olivares-appliance-server-gnome-amd64.iso`. Dasselbe
Verfahren prüft auch eine in der Tabelle aufgeführte QCOW2- oder OVA-Datei.

Die obige Zertifikatsidentität gehört zum Lauf des Server-Image-Workflows auf diesem
Release-Tag. Eine Signatur aus einem Lauf auf einem Branch wie `refs/heads/main` stammt aus
einem Nightly- oder Kandidaten-Build und besteht diese Prüfung nicht. Die Signatur über der
Tabelle deckt auch das Provenance-Dokument des Server-Satzes ab, das als eigene Zeile darin
steht statt separat signiert zu werden. Verwenden Sie für Server-Images weder die
`release.yml`-Identität von Olivares AI Community noch entfernen Sie die Identitätsprüfung,
um eine fehlgeschlagene Verifikation künstlich bestehen zu lassen.

## In einer air-gapped-Umgebung

Das **Air-Gap-Bundle** erstellt ein Betreiber mit einem eigenen cosign-Schlüssel; das Bundle
enthält die passende `cosign.pub`. Seine Skripte prüfen das Helm-Chart und die gespeicherten
Images ohne Rekor gegen diesen Schlüssel; ein Image besteht nur, wenn es eine mit diesem Schlüssel
erstellte Signatur trägt. Ein Schlüssel aus dem Bundle, das mit ihm geprüft wird, authentifiziert
dieses Bundle nicht: Vergleichen Sie ihn, bevor Sie dem Bundle vertrauen, mit einer Kopie, die
Sie vom Schlüsselinhaber über einen getrennten Kanal erhalten haben. Siehe
[Installation in einer air-gapped-Umgebung](/how-to/air-gap-install/).

:::note[Ehrliche Anmerkung zur Verfügbarkeit von Attestierungen]
Die Verifizierung ist nur so vollständig wie die Attestierungen, die ein bestimmtes
Release tatsächlich veröffentlicht hat. Der Verifizierer meldet jeden Schritt, den er
ausführt; falls ein Release ein Artefakt auslässt (zum Beispiel ein Build, der kein SBOM
angehängt hat), hat der entsprechende Schritt nichts zu prüfen. Der Release-Workflow hängt
die oben benannten SBOM-, OpenVEX- und SLSA-Artefakte für den Standard-Build an.
:::
