---
title: Olivares AI Container-Images spiegeln und Digests für private Registries prüfen
description: >-
  Unveränderlichen SHA-256-Digest eines Olivares AI Container-Images auflösen,
  schlüssellose Cosign-Signatur, SPDX-SBOM, OpenVEX und SLSA-Provenance prüfen,
  Image samt Nachweisen in eine private Registry spiegeln und per Digest ausrollen.
---

Um Olivares AI Container-Images in eine private Registry zu spiegeln, ohne die Lieferketten-Prüfung zu unterbrechen, lösen Sie das Release-Tag auf Docker Hub oder GHCR in seinen unveränderlichen `@sha256:<digest>` auf, prüfen die schlüssellose Sigstore-Signatur sowie `spdxjson`-SBOM, `openvex` und SLSA-Provenance gegen diesen Digest, kopieren Image samt Signaturen und Nachweisen mit `cosign copy`, bestätigen die bitgenaue Gleichheit des gespiegelten Digests und stellen ausschließlich per `@sha256:<digest>` bereit.

> Die reguläre Spiegelung aus Docker Hub oder GHCR gilt für jedes Olivares AI Release. Gehärtete FIPS-140-3- und STIG-Container-Archive (über `licenses.olivares.ai` für `docker load`, nur `linux/amd64`) sind Artefakte von Olivares AI Business. Eine vollständig netzgetrennte Air-Gap-Installation über ein signiertes Offline-Bundle mit betreiberkontrolliertem Cosign-Schlüssel erfordert Olivares AI Enterprise (siehe [Installation in einer Air-Gap-Umgebung](/de/how-to/air-gap-install/)).

## Voraussetzungen

- `curl`, `crane`, `cosign` und `slsa-verifier` auf einer vertrauenswürdigen Staging-Workstation oder einem CI-Runner mit ausgehendem Zugriff auf GitHub, Sigstore Rekor und die Quell-Registry.
- Push-Zugangsdaten (`docker login` oder `crane auth login`) für Ihre private OCI-Registry (z. B. `registry.internal.example/platform/olivares`).
- Eine OCI-1.1-kompatible private Registry (wie Harbor, GitLab Container Registry, AWS ECR, Artifact Registry oder Azure Container Registry), die Cosign-Signaturen und Attestierungen neben Multi-Arch-Manifesten speichert.

## Upstream-Registries und Image-Koordinaten

Olivares AI veröffentlicht identische Multi-Arch-Images (`linux/amd64` mit `x86-64-v2`-Anforderung und `linux/arm64`) in zwei öffentlichen Registries:

| Registry | Koordinate | Hinweise |
|---|---|---|
| Docker Hub (primär) | `docker.io/olivaresai/olivares:<version>` | Offizielle Pull-Koordinate; anonyme Pulls unterliegen Docker-Hub-Ratenlimits. |
| GHCR (Fallback / Build) | `ghcr.io/olivaresai/olivares:<version>` | Identischer SHA-256-Digest, identische Signaturen und Nachweise (per `cosign copy` übertragen); kein Ratenlimit für anonyme Pulls öffentlicher Images. |
| Gehärtete Varianten (Business) | `licenses.olivares.ai` (`docker load`-Archive) | Nur `linux/amd64`; signierte FIPS-140-3- und STIG-Container-Archive im Rahmen von Olivares AI Business statt öffentlicher Registry-Tags. |

Release-Tags tragen **kein führendes `v`** (z. B. `<MAJOR.MINOR.PATCH>`, nicht `v<version>`).

## 1. Release-Tag und unveränderlichen SHA-256-Digest auflösen

Prüfen Sie niemals ein veränderliches Tag und spiegeln es anschließend getrennt. Lösen Sie das Release-Tag zuerst in den unveränderlichen Multi-Arch-Index-Digest auf:

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Fallback mit identischem Digest bei Docker-Hub-Ratenlimits:
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. Signatur, SBOM, OpenVEX und SLSA-Provenance prüfen

Prüfen Sie den aufgelösten Digest gegen die GitHub-Actions-Release-Workflow-Identität des Projekts, bevor Sie Artefakte in Ihre private Registry spiegeln:

```bash
IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag"
ISSUER="https://token.actions.githubusercontent.com"

cosign verify "$REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "$tag"
```

Jeder Befehl muss mit Exit-Code `0` enden. Die Nachweise `spdxjson` und `openvex` entsprechen der Release-SBOM (`olivares.spdx.sbom.json`) und OpenVEX (`olivares.vex.openvex.json`), die an den Image-Digest gebunden sind.

## 3. Image, Signaturen und Nachweise per Digest spiegeln

Verwenden Sie `cosign copy`, damit Multi-Arch-Index, Layer, Cosign-Signaturen und Nachweise gemeinsam in Ihre private Registry übertragen werden und der Digest unverändert bleibt:

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

Prüfen Sie, dass der gespiegelte Manifest-Digest exakt dem Upstream-Digest entspricht, und verifizieren Sie die Cosign-Signatur erneut direkt gegen die private Registry:

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. Per Digest fixieren und bereitstellen

Referenzieren Sie in allen Deployment-Manifesten `$MIRROR_REF` (`@sha256:<digest>`), niemals ein bewegliches Tag:

| Ziel | Konfiguration |
|---|---|
| Docker Compose (`deploy/compose/.env`) | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` mit `imagePullSecrets` |
| Olivares AI Business Helm-Chart | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

Lassen Sie `OLIVARES_TOOL_RELEASE_CHECK` ungesetzt (Standard ist aus), damit die laufende Engine in Ihrem privaten Netz keine ausgehenden Abfragen an externe Release-Kanäle durchführt.

## 5. Lieferketten-Admission vs. Laufzeit-Durchsetzung

Verstehen Sie das Zusammenspiel von Image-Spiegelung, Digest-Pinning und dem Laufzeit-Sicherheitsmodell von Olivares AI:

- **Image-Admission arbeitet deny-closed:** Wenn Ihr Kubernetes-Admission-Controller Cosign-Signaturen und `@sha256:<digest>` gegen Ihre private Registry prüft, wird ein unsigniertes oder verändertes Image vor dem Pod-Start blockiert.
- **Laufzeit-Beobachtung vs. Durchsetzung:** Im Betrieb arbeitet die Beobachtung (Collectoren und Audit-Ingest) außerhalb des Datenpfads (out-of-band), während engine-gestützte Durchsetzungs-Hooks (etwa der Claude-Code-Hook) bei Nichterreichbarkeit der Engine **deny-closed** reagieren. Das Spiegeln verifizierter Images in eine interne, hochverfügbare Registry verhindert, dass Node-Wechsel oder Pod-Neustarts an Docker-Hub-Ratenlimits oder externen Netzstörungen scheitern.

## Prüfübersicht

| Schritt | Befehl | Erwartetes Ergebnis |
|---|---|---|
| Digest-Gleichheit | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | Exit-Code `0` (exakte SHA-256-Übereinstimmung) |
| Gespiegelte Signatur | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Verifizierte schlüssellose Signatur in privater Registry |
| Gespiegelte SBOM | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Verifizierter SPDX-Nachweis in privater Registry |
| Architektur-Liste | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | Listet `linux/amd64` und `linux/arm64` |

## Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
|---|---|---|
| `TOOMANYREQUESTS` von Docker Hub | Anonymes Pull-Ratenlimit auf `docker.io` erreicht. | Mit `docker login` anmelden oder `SOURCE_REPO` auf `ghcr.io/olivaresai/olivares` umstellen (identischer Digest). |
| `cosign verify` schlägt nach dem Kopieren in privater Registry fehl | Es wurde `docker pull`/`docker push` oder `crane copy` verwendet, wodurch Cosign-Signatur-/Attestierungs-Tags fehlen. | Verwenden Sie `cosign copy "$REF" "$PRIVATE_REPO:$tag"`, um Signaturen und Nachweise mitzukopieren. |
| Digest ändert sich beim Push in die private Registry | Docker hat Layer neu komprimiert oder die Multi-Arch-Liste in ein Einzelplattform-Manifest umgewandelt. | Nutzen Sie zum Spiegeln kein `docker pull`/`docker push`, sondern `cosign copy`, damit der Multi-Arch-OCI-Index-Digest unverändert bleibt. |
| `cosign verify` meldet Abweichung bei der Zertifikatsidentität | Das Tag in `--certificate-identity` enthält ein führendes `v` oder weicht vom aufgelösten `$tag` ab. | Stellen Sie sicher, dass `$tag` kein führendes `v` enthält und exakt dem GitHub-Release-Tag entspricht. |
| Private Registry lehnt OCI-Referrer-Artefakte ab | Ältere Registry unterstützt keine Cosign-Tags oder OCI-1.1-Referrer. | Aktualisieren Sie die Registry oder aktivieren Sie OCI-Artefakt-/Cosign-Unterstützung für das Ziel-Repository. |

## Betriebs-Checkliste

- Upstream-Release-Tag vor jeder Prüfung in einen unveränderlichen `@sha256:<digest>` aufgelöst.
- Schlüssellose Cosign-Signatur, `spdxjson`-SBOM, `openvex` und `slsa-verifier` alle mit Exit-Code `0` bestanden.
- Image, Signaturen und Nachweise mit `cosign copy` gespiegelt (kein Re-Push über `docker push`).
- Gespiegelter Digest als identisch zum Upstream-Digest bestätigt und direkt gegen die private Registry neu verifiziert.
- Alle Docker-Compose-, Kubernetes- und Helm-Deployments nutzen `@sha256:<digest>` und lassen `OLIVARES_TOOL_RELEASE_CHECK` ungesetzt.
