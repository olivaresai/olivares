---
title: Répliquer les images conteneur Olivares AI et vérifier les digests pour registres privés
description: >-
  Résolvez le digest SHA-256 immuable d'une image conteneur Olivares AI, vérifiez
  sa signature Cosign sans clé, son SBOM SPDX, son OpenVEX et sa provenance SLSA,
  répliquez l'image et ses attestations vers un registre privé et déployez par digest.
---

Pour répliquer les images conteneur Olivares AI vers un registre privé sans rompre la vérification de la chaîne logistique, résolvez le tag de version en son `@sha256:<digest>` immuable sur Docker Hub ou GHCR, vérifiez la signature Sigstore sans clé, le SBOM `spdxjson`, l'`openvex` et la provenance SLSA sur ce digest, copiez l'image avec ses signatures et attestations via `cosign copy`, confirmez l'égalité stricte du digest répliqué et déployez uniquement par `@sha256:<digest>`.

> La réplication connectée standard depuis Docker Hub ou GHCR fonctionne pour chaque version d'Olivares AI. Les archives de conteneur durcies FIPS 140-3 et STIG (livrées via `licenses.olivares.ai` pour `docker load`, `linux/amd64` uniquement) sont des artefacts Olivares AI Business. Une installation totalement déconnectée (air-gapped) via un bundle hors ligne signé avec une clé cosign contrôlée par l'opérateur requiert Olivares AI Enterprise (voir [Installer dans un environnement isolé](/fr/how-to/air-gap-install/)).

## Prérequis

- `curl`, `crane`, `cosign` et `slsa-verifier` installés sur un poste de staging de confiance ou un runner CI disposant d'un accès sortant vers GitHub, Sigstore Rekor et le registre source.
- Des identifiants d'écriture (`docker login` ou `crane auth login`) pour votre registre OCI privé (par exemple `registry.internal.example/platform/olivares`).
- Un registre privé compatible OCI 1.1 (tel que Harbor, GitLab Container Registry, AWS ECR, Artifact Registry ou Azure Container Registry) capable de stocker les signatures et attestations Cosign aux côtés des manifestes multi-architectures.

## Registres amont et coordonnées des images

Olivares AI publie des images multi-architectures identiques (`linux/amd64` nécessitant `x86-64-v2`, et `linux/arm64`) sur deux registres publics :

| Registre | Coordonnée | Remarques |
|---|---|---|
| Docker Hub (principal) | `docker.io/olivaresai/olivares:<version>` | Coordonnée officielle de téléchargement ; les pulls anonymes sont soumis aux limites de débit de Docker Hub. |
| GHCR (secours / build) | `ghcr.io/olivaresai/olivares:<version>` | Digest SHA-256, signatures et attestations identiques (copiés via `cosign copy`) ; aucune limite de débit sur les pulls anonymes d'images publiques. |
| Variantes durcies (Business) | `licenses.olivares.ai` (archives `docker load`) | `linux/amd64` uniquement ; archives signées FIPS 140-3 et STIG distribuées avec Olivares AI Business plutôt que par des tags de registre public. |

Les tags de version ne portent **pas de préfixe `v`** (par exemple `<MAJOR.MINOR.PATCH>`, et non `v<version>`).

## 1. Résoudre le tag de version et le digest SHA-256 immuable

Ne vérifiez jamais un tag mutable pour ensuite le répliquer séparément. Résolvez d'abord le tag en son digest immuable d'index multi-architectures :

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Secours avec digest identique si Docker Hub limite les pulls anonymes :
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. Vérifier signature, SBOM, OpenVEX et provenance SLSA

Vérifiez le digest résolu par rapport à l'identité du workflow GitHub Actions de publication avant de répliquer quoi que ce soit vers votre registre privé :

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

Chaque commande doit se terminer avec le code `0`. Les attestations `spdxjson` et `openvex` correspondent au SBOM (`olivares.spdx.sbom.json`) et à l'OpenVEX (`olivares.vex.openvex.json`) liés au digest de l'image.

## 3. Répliquer l'image, les signatures et les attestations par digest

Utilisez `cosign copy` afin de transférer ensemble l'index multi-architectures, les couches, les signatures Cosign et les attestations vers votre registre privé tout en préservant le digest exact :

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

Vérifiez que le digest du manifeste répliqué est strictement identique à celui d'origine, puis revérifiez la signature Cosign directement sur la référence du registre privé :

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. Épingler et déployer par digest

Configurez vos manifestes de déploiement pour référencer `$MIRROR_REF` (`@sha256:<digest>`), jamais un tag flottant :

| Cible | Configuration |
|---|---|
| Docker Compose (`deploy/compose/.env`) | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` avec `imagePullSecrets` |
| Chart Helm Olivares AI Business | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

Laissez `OLIVARES_TOOL_RELEASE_CHECK` non défini (désactivé par défaut) afin que le moteur n'effectue aucune vérification sortante de version sur votre réseau privé.

## 5. Admission chaîne logistique vs exécution en runtime

Comprenez comment la réplication et l'épinglage par digest s'articulent avec le modèle de sécurité d'Olivares AI :

- **L'admission d'images est deny-closed :** Lorsque votre contrôleur d'admission Kubernetes valide les signatures Cosign et `@sha256:<digest>` sur votre registre privé, toute image non signée ou altérée est bloquée avant le démarrage du pod.
- **Observation vs application en runtime :** En cours d'exécution, l'observation d'Olivares AI (collecteurs et ingestion d'audit) est hors bande, tandis que les hooks d'application adossés au moteur (comme le hook Claude Code) échouent en mode **deny-closed** si le moteur devient injoignable. Répliquer des images vérifiées dans un registre interne hautement disponible évite que le remplacement d'un nœud ou la replanification d'un pod ne reste bloqué par les limites de débit Docker Hub ou une coupure externe.

## Récapitulatif de vérification

| Étape | Commande | Résultat attendu |
|---|---|---|
| Égalité du digest | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | Code de sortie `0` (correspondance SHA-256 exacte) |
| Signature répliquée | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Signature sans clé vérifiée sur le registre privé |
| SBOM répliqué | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Attestation SPDX vérifiée sur le registre privé |
| Liste des architectures | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | Liste `linux/amd64` et `linux/arm64` |

## Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| `TOOMANYREQUESTS` depuis Docker Hub | Limite de débit anonyme atteinte sur `docker.io`. | Authentifiez-vous via `docker login` ou passez `SOURCE_REPO` sur `ghcr.io/olivaresai/olivares` (digest identique). |
| `cosign verify` échoue sur le registre privé après copie | Utilisation de `docker pull`/`docker push` ou `crane copy`, qui omet les tags de signature/attestation Cosign. | Utilisez `cosign copy "$REF" "$PRIVATE_REPO:$tag"` pour transférer signatures et attestations avec l'image. |
| Le digest change après push vers le registre privé | Docker a recompressé les couches ou réduit l'index multi-architectures à une seule plateforme. | N'utilisez pas `docker pull`/`docker push` pour répliquer ; utilisez `cosign copy` pour conserver le digest d'index OCI. |
| `cosign verify` signale une identité de certificat non concordante | Le tag dans `--certificate-identity` contient un préfixe `v` ou diffère de `$tag`. | Vérifiez que `$tag` ne porte pas de préfixe `v` et correspond exactement au tag GitHub. |
| Le registre privé rejette les artefacts OCI referrer | Registre ancien ne supportant pas les tags Cosign ni les referrers OCI 1.1. | Mettez à niveau le registre ou activez le support des artefacts OCI / Cosign sur le dépôt cible. |

## Liste de contrôle opérationnelle

- Tag de version amont résolu en `@sha256:<digest>` immuable avant vérification.
- Vérifications Cosign sans clé, SBOM `spdxjson`, `openvex` et `slsa-verifier` toutes réussies avec le code `0`.
- Image, signatures et attestations répliquées via `cosign copy` (jamais republiées via `docker push`).
- Digest répliqué confirmé identique au digest amont et revérifié directement sur le registre privé.
- Tous les déploiements Docker Compose, Kubernetes et Helm référencent `@sha256:<digest>` avec `OLIVARES_TOOL_RELEASE_CHECK` non défini.
