---
title: "Vérifier les avis OpenVEX, les SBOM et signaler des vulnérabilités"
description: >-
  Guide complet pour vérifier les signatures de publication Olivares AI, les
  SBOM SPDX et CycloneDX ainsi que les déclarations d'atteignabilité OpenVEX
  en CI, et pour divulguer les failles de manière responsable via SECURITY.md.
---

Toutes les éditions partagent le même processus de vérification cryptographique et de divulgation coordonnée : **Olivares AI Community** (l'édition de base gratuite sous AGPL-3.0) publie des sommes de contrôle signées, une provenance SLSA Build L3, des SBOM SPDX et des déclarations OpenVEX sur ses publications publiques, tandis qu'**Olivares AI Engineer** ajoute le registre et la nomenclature des artefacts d'agent, et qu'**Olivares AI Business** ajoute des API de preuves de conformité dans le produit (dont les AIBOM de modèles en CycloneDX 1.6 et profil IA SPDX 3.0.1) sur la même chaîne de compilation vérifiée.

## 1. Artefacts d'assurance de publication

Chaque publication standard d'Olivares AI fournit les artefacts vérifiables suivants :

| Artefact | Rôle | Méthode de vérification |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | Manifeste SHA-256 des archives, paquets et installateurs | `cosign verify-blob` (Sigstore sans clé) + `sha256sum --check` |
| `multiple.intoto.jsonl` | Provenance SLSA Build L3 | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | Nomenclature logicielle (SPDX JSON) | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | Déclaration OpenVEX basée sur l'atteignabilité | `cosign verify-attestation --type openvex` |
| Image de conteneur (`@sha256:…`) | Image OCI signée sur GHCR et Docker Hub | `cosign verify` épinglée par digest |

Épinglez toujours les images de conteneur et les commandes de vérification par digest immuable (`@sha256:…`), jamais uniquement par étiquette mutable.

## 2. Vérifier les signatures et sommes de contrôle en CI

Dans vos pipelines CI, vérifiez la signature de `checksums.txt` par rapport à l'identité OIDC GitHub Actions du projet avant d'utiliser tout binaire ou paquet téléchargé :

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

Pour les déploiements par conteneur, résolvez le digest et vérifiez la signature de l'image ainsi que la provenance SLSA :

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

## 3. Vérifier et exploiter les SBOM SPDX et CycloneDX

Olivares AI joint `olivares.spdx.sbom.json` à chaque publication et l'atteste sur le digest de l'image de conteneur. Vérifiez l'attestation en CI et extrayez la charge utile :

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

Si votre scanner de vulnérabilités ou processus d'achat exige **CycloneDX 1.6** (`cyclonedx-json@1.6`) en complément de SPDX, générez un SBOM CycloneDX directement depuis le digest vérifié de l'image avec `syft` :

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. Exploiter les déclarations de vulnérabilité OpenVEX

Olivares AI génère `olivares.vex.openvex.json` grâce à l'analyse d'atteignabilité sur le graphe d'appels Go (`govulncheck -format openvex`). Lorsqu'une CVE d'une dépendance est présente dans `go.mod` ou l'image mais n'est pas atteignable dans le graphe compilé, le document OpenVEX indique `status: "not_affected"` avec la justification `vulnerable_code_not_in_execute_path`.

### Vérifier l'attestation OpenVEX

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### Filtrer les résultats du scanner avec OpenVEX

Transmettez le document OpenVEX vérifié à votre scanner en CI afin d'écarter les CVE transitives non atteignables avec une justification vérifiable :

```bash
# Exemple avec Trivy : analyser le SBOM SPDX vérifié avec OpenVEX
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# Inspecter les déclarations dont le statut est différent de not_affected
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. Signaler une vulnérabilité via SECURITY.md

Si vous découvrez une faille de sécurité dans Olivares AI, suivez le processus de divulgation coordonnée publié dans `SECURITY.md` et annoncé de façon lisible par machine à [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt) (RFC 9116) :

- **Canal privé** : envoyez vos signalements à **`security@olivares.ai`**. N'ouvrez **pas** d'issue publique, de pull request ni de discussion GitHub pour une vulnérabilité suspectée.
- **Chiffrement** : si vous souhaitez chiffrer votre rapport, demandez la clé PGP à `security@olivares.ai` avant d'envoyer des détails sensibles.
- **Éléments à inclure** :
  - Description claire du problème et de son impact de sécurité.
  - Composant(s) affecté(s) et version ou commit exact (`olivares version`).
  - Étapes minimales de reproduction, preuve de concept et configuration pertinente.
  - Toute proposition de remédiation.
- **Versions prises en charge** : les correctifs de sécurité sont appliqués sur `main` et publiés dans la version signée `1.x` suivante. Les versions antérieures ne sont pas corrigées ; mettez à niveau vers la dernière version.
- **Objectifs de divulgation coordonnée** (objectifs d'un projet à mainteneur unique, sans engagement contractuel SLA) :
  - **Accusé de réception** : sous 3 jours ouvrés.
  - **Évaluation initiale / triage** : sous 10 jours ouvrés.
  - **Fenêtre de divulgation** : jusqu'à 90 jours à compter de l'accusé de réception (raccourcie si un correctif sort plus tôt, ou prolongée d'un commun accord pour les cas complexes).
- **Sphère de sécurité (safe harbor)** : `SECURITY.md` définit un engagement de bonne foi envers les chercheurs qui respectent le périmètre, ne testent que des systèmes dont ils sont propriétaires ou autorisés à tester, et accordent un délai raisonnable de correction avant toute publication.

## Guides associés

- [Vérifier vos téléchargements](/fr/how-to/verify-a-release/)
- [Durcissement de la sécurité](/fr/how-to/security-hardening/)
- [Confiance et acquisition](/fr/explanation/security/trust-and-procurement/)
