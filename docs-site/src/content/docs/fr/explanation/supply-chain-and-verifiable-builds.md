---
title: Intégrité de la chaîne d'approvisionnement et builds vérifiables
description: >-
  Comment Olivares AI compile, signe et atteste ses versions : signatures
  Cosign sans clé, provenance SLSA Build L3, SBOM SPDX, OpenVEX et parcours
  de vérification selon l'édition.
---

Olivares AI s'exécute sur une infrastructure que vous maîtrisez, avec un accès direct à vos dépôts, terminaux et outils d'IA. Faire confiance à un binaire ou à une image de conteneur ne doit pas reposer sur une promesse éditeur : chaque version fournit des preuves cryptographiques de ce qui a été compilé, à partir de quel commit et par quel workflow automatisé.

## La chaîne de compilation vérifiable

Chaque version étiquetée (`MAJOR.MINOR.PATCH`) est produite avec une chaîne d'outils figée et contrôlée avant publication :

1. **Sources et actions figées :** Les GitHub Actions tierces du workflow de release sont épinglées par SHA de commit complet sur 40 caractères, tandis que le workflow réutilisable `slsa-github-generator` est épinglé par tag semver afin que `slsa-verifier` puisse valider l'identité du builder.
2. **Chaîne d'outils Go figée et binaires statiques :** `core/go.mod` fige la version de Go (`go 1.26.6`), et `CGO_ENABLED=0` avec SQLite en pur Go (`modernc.org/sqlite`), `-trimpath`, `-buildid=` et `mod_timestamp` aligné sur l'horodatage du commit garantissent des binaires statiques et déterministes pour Linux et macOS (`amd64` et `arm64`). Une recompilation depuis les sources avec `-tags release` et les deux clés publiques de vérification publiées (`OLIVARES_LICENSE_PUBKEY` et `OLIVARES_OTA_PUBKEY`) reproduit le condensat SHA-256 publié.
3. **Portes de sécurité avant publication :** Avant toute signature ou promotion, l'intégration continue exécute `govulncheck` sur chaque module Go (bloquant en cas de vulnérabilité atteignable non exemptée), une analyse de secrets `gitleaks` et `scripts/sbom-check-cisa.sh` sur le SBOM généré.

## Signature des artefacts, SBOM et OpenVEX

| Artefact | Format / Standard | Méthode de vérification |
|---|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | Manifeste SHA-256 signé avec Cosign sans clé (Fulcio + Rekor) | `cosign verify-blob` contre l'identité OIDC GitHub du workflow de release, puis `sha256sum --check` |
| Binaires, `.tar.gz`, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, `.exe` Windows | Paquets natifs et archives | Couverts par `checksums.txt` et `slsa-verifier verify-artifact` avec `multiple.intoto.jsonl` |
| Image de conteneur (`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`) | Image OCI multi-architecture (`amd64`, `arm64`), épinglée par digest `@sha256:...` | `cosign verify` et `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | SBOM unique de la version au format SPDX-JSON (`syft` sur l'image publiée) | `cosign verify-attestation --type spdxjson` sur l'image par digest |
| `olivares.vex.openvex.json` | Document OpenVEX fondé sur l'atteignabilité (`govulncheck -format openvex`) | `cosign verify-attestation --type openvex` sur l'image par digest |
| Images Olivares AI Server (ISO, QCOW2, OVA) | Hébergées sur `downloads.olivares.ai/server/` | `sha256sum --check` avec `SHA256SUMS-server` (aucune signature Cosign n'est publiée pour les images Server) |

Une version publie **un** SBOM SPDX-JSON (`olivares.spdx.sbom.json`) attesté par digest sur l'image de conteneur, plutôt que des SBOM par archive ; le fichier signé `checksums.txt` couvre chaque archive, paquet natif et l'installateur Windows.

:::note[Ne redirigez jamais un installateur directement dans un shell]
N'exécutez jamais `curl | bash` sur une URL de version. Téléchargez les artefacts, vérifiez d'abord la signature Cosign et les sommes SHA-256 comme décrit dans [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/), puis installez.
:::

## Vérification selon les éditions

La vérification de la chaîne d'approvisionnement fait partie du socle de confiance et n'est jamais soumise à une licence payante :

- **Olivares AI Community :** Gratuite, sous AGPL-3.0-only, sans limite d'utilisateurs. Inclut tous les binaires signés, les paquets natifs Linux, l'exécutable Windows `.exe`, les images de conteneur multi-architectures, les images d'installation Olivares AI Server et `olivares upgrade --bundle ./release-bundle --check` pour contrôler un bundle hors ligne sans licence.
- **Olivares AI Engineer :** Ajoute le registre d'artefacts d'agents et la nomenclature logicielle au-dessus de Community, sur la même base de versions signées.
- **Olivares AI Business :** Ajoute les charts Helm, opérateurs Kubernetes, modules Terraform, journaux de gouvernance des modèles (y compris les AIBOM intégrés aux profils CycloneDX 1.6 et SPDX 3.0.1 AI) et les variantes de conteneur FIPS 140-3 (`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`) et STIG via le canal Business.
- **Olivares AI Enterprise :** Couvre l'installation complète en environnement isolé (`olivares upgrade --bundle` sans `--check`), les bundles air-gap signés par l'opérateur avec une clé `cosign.pub` indépendante, ainsi que les accords LTS ou miroirs sur mesure.

Pour les commandes détaillées, consultez [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/). Pour les limites entre éditions, consultez [Open core et licences](/fr/explanation/open-core-and-licensing/).
