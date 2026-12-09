---
title: Vérifier ce que vous avez téléchargé
description: >-
  Vérifiez la signature, la provenance SLSA, le SBOM et les attestations
  OpenVEX d'une release avant de l'exécuter. Ne canalisez jamais un installeur
  directement dans un shell.
---

> Les paquets de déploiement sont fournis par le canal Olivares AI Business ; leur publication n’est pas vérifiée ici. Vérifiez le paquet du chart et son éditeur selon les instructions du canal avant d’utiliser le chart local. L’exemple de manifeste utilise un fichier Olivares AI Business nommé `business-install.yaml`. L’installation isolée nécessite Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

Vérifiez chaque archive, paquet et image de conteneur d'une release Olivares AI à l’aide de son manifeste signé `checksums.txt`, du SBOM, d’OpenVEX et de la provenance SLSA avant utilisation.

Olivares AI s'exécute sur vos hôtes, donc la première chose à faire avec une release est
de **prouver que c'est bien celle que le projet a publiée**. Les releases d'Olivares AI livrent
tout ce dont vous avez besoin pour vérifier cryptographiquement : une signature sur les sommes de
contrôle, une attestation de provenance SLSA, ainsi qu'un SBOM (SPDX) et un document OpenVEX,
tous deux attestés sur l'image conteneur — toutes référencées **par empreinte (digest), jamais par tag**.

:::danger[Jamais `curl | bash`]
Ne canalisez pas un installeur dans un shell. Téléchargez les artefacts, **vérifiez-les**, et
seulement ensuite exécutez-les. Les étapes ci-dessous expliquent comment.
:::

## Ce qui est livré avec une release

| Artefact | Ce que c'est |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 des archives, des paquets, de l'installeur, de `release-commit.txt` et de `release-build-context.json`, avec une signature et un certificat cosign |
| `*_<os>_<arch>.tar.gz` | la ou les archives de release |
| `olivares.spdx.sbom.json` | le SBOM (SPDX) de la release, généré à partir de l'image conteneur et attesté sur celle-ci par digest |
| `olivares.vex.openvex.json` | l'OpenVEX de la release, attesté sur l'image conteneur par digest |
| `*.intoto.jsonl` | provenance SLSA Build L3 |
| image conteneur | publiée sur GHCR et Docker Hub, vérifiée et épinglée par digest |
| source du chart Helm | installer depuis `./business-chart` ; sa publication OCI n'est pas vérifiée (`publication-unverified` : jamais publié depuis ce dépôt) |

## Le chemin en une commande

Le dépôt fournit `scripts/verify-release.sh`, qui exécute la chaîne complète : vérifie la
signature sur `checksums.txt`, recalcule le SHA-256 de chaque artefact et vérifie la
provenance SLSA. Ses étapes SBOM et OpenVEX par archive sont signalées comme sautées : la
release atteste les deux documents sur l'image conteneur à la place (voir plus bas).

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

L'étape de provenance échoue en mode fermé, quelle que soit la version de la release. Si [slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) n'est pas installé, si le `multiple.intoto.jsonl` de la release n'est pas dans le répertoire, ou si aucune archive `.tar.gz` ou `.zip` n'y est présente pour le vérifier, le script s'arrête avec une erreur qui indique (en anglais : `provenance was NOT verified`) que la provenance **n'a pas été vérifiée** et quoi faire. Le seul moyen de sauter la provenance est `--no-provenance` ; le script dit alors que la provenance NOT verified, et sa dernière ligne le dit aussi à la place de la ligne de succès. N'utilisez pas cette option pour une release que vous allez exécuter. Les étapes SBOM et OpenVEX sont différentes : elles sont signalées comme sautées et l'exécution réussit quand même, car la release atteste les deux documents sur l'image conteneur (voir plus bas).

`--key` vérifie les signatures avec une clé publique au lieu de l'identité du workflow de release
et ignore le journal de transparence. Cela prouve que les fichiers ont été signés avec la clé
privée correspondante, pas que le projet les a publiés. Obtenez cette clé publique auprès de son
détenteur par un canal distinct des fichiers que vous vérifiez.

`--offline` retire seulement la consultation Rekor des appels cosign ; la vérification ne se passe
pas pour autant du réseau. La vérification sans clé a toujours besoin du matériel de racine de
confiance Sigstore, que cosign récupère s'il n'est pas déjà en cache, et le script n'a pas
d'option `--trusted-root`. L'étape SLSA exécute `slsa-verifier` sans option hors ligne.

## Ce qu'il vérifie, étape par étape

Si vous préférez exécuter les contrôles vous-même, voici ce que fait le script :

1. **Signature sur les sommes de contrôle** — sans clé, vérifiée par rapport à l'identité GitHub
   Actions du projet et à l'émetteur OIDC :

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Intégrité des artefacts** — chaque artefact téléchargé doit correspondre à `checksums.txt` :

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) et OpenVEX** (la déclaration de vulnérabilité du projet fondée sur l'atteignabilité) —
   la release en atteste un de chaque sur l'image conteneur ; voir *Vérifier l'image conteneur* ci-dessous.

4. **Provenance SLSA** (installez d'abord [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation)) :

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path <artifact>.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## Vérifier l'image conteneur

Pour l'image publiée, résolvez l'empreinte et vérifiez par rapport à l'identité GitHub Actions
(ce chemin est sans clé et nécessite le réseau). Les attestations `spdxjson` et `openvex` sont
le SBOM (`olivares.spdx.sbom.json`) et l'OpenVEX (`olivares.vex.openvex.json`) de la release,
attestés sur l'image par digest :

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

Déployez toujours l'image **par empreinte** (`@sha256:…`), jamais par un tag mutable.

## Vérifier une image Server

Téléchargez l'ISO ainsi que `SHA256SUMS-server`, `SHA256SUMS-server.sig` et
`SHA256SUMS-server.pem` de la **même release** depuis [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
et placez-les dans un même répertoire. Un fichier d'une release GitHub ne peut pas dépasser 2 Gio,
c'est pourquoi les images sont servies depuis cette adresse. La page de la release sur
[les releases Olivares AI Server](https://github.com/olivaresai/olivares-server/releases) contient les mêmes fichiers de sommes de
contrôle, les notes de version et un lien vers chaque image. Les images Server utilisent un workflow de signature
distinct de celui des archives Olivares AI Community. Vérifiez la table de sommes de
contrôle avant de vérifier l'image :

```bash
set -euo pipefail
TAG='<tag>'   # le tag de release : la dernière partie de l'adresse de téléchargement
cosign verify-blob \
  --certificate SHA256SUMS-server.pem \
  --signature SHA256SUMS-server.sig \
  --certificate-identity "https://github.com/olivaresai/olivares-enterprise/.github/workflows/fleet-appliance-image.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS-server

# Vérifier exactement l'ISO téléchargée et exiger sa présence dans la table signée.
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) exit 1 }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Ne poursuivez que si la vérification de signature réussit et que l'ISO affiche `OK`. Pour
l'ISO bureau, définissez `ISO=olivares-appliance-server-gnome-amd64.iso`. La même procédure
permet de vérifier un fichier QCOW2 ou OVA figurant dans la table.

L'identité de certificat ci-dessus correspond à l'exécution du workflow d'images Server sur
ce tag de release. Une signature issue d'une exécution sur une branche telle que
`refs/heads/main` appartient à une compilation nocturne ou candidate et échoue ici. La
signature de la table couvre également le document de provenance de l'ensemble Server, qui
figure parmi ses lignes plutôt que d'être signé séparément. N'utilisez pas l'identité
`release.yml` d'Olivares AI Community pour les images Server et ne supprimez pas la
vérification d'identité pour faire passer une vérification en échec.

## Dans un environnement air-gapped

Un opérateur construit le **bundle air-gap** avec sa propre clé cosign, et le bundle embarque le
fichier `cosign.pub` correspondant. Ses scripts vérifient le chart Helm et les images
enregistrées avec cette clé, sans Rekor ; une image n'est acceptée que si elle porte une signature
faite avec cette clé. Une clé lue dans le bundle qu'elle sert à vérifier n'authentifie pas ce
bundle : avant de faire confiance au bundle, comparez-la à une copie que le détenteur de la clé
vous a remise par un canal distinct. Voir
[Installer dans un environnement air-gapped](/how-to/air-gap-install/).

:::note[Note honnête sur la disponibilité des attestations]
La vérification n'est complète que dans la mesure des attestations qu'une release donnée a
réellement publiées. Le vérificateur rapporte chaque étape qu'il exécute ; si une release omet un
artefact (par exemple un build qui n'a pas attaché de SBOM), l'étape correspondante n'a rien à
vérifier. Le workflow de release attache les artefacts SBOM, OpenVEX et SLSA nommés ci-dessus
pour le build standard.
:::
