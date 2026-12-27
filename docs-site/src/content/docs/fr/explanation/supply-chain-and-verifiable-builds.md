---
title: Intégrité de la chaîne d'approvisionnement et builds vérifiables
description: >-
  Ce qui prouve qu'une version d'Olivares AI est authentique, ce que la commande
  d'installation vérifie pour vous et comment une version est construite.
---

Olivares AI travaille avec vos dépôts, vos terminaux et vos outils d'IA. Avant de l'exécuter, vous
devez savoir que le programme est bien celui que ce projet a construit. Chaque version d'Olivares AI
Community apporte cette preuve, et vous n'avez pas besoin de licence pour la vérifier. Les commandes sont dans
[Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/).

## Ce qui prouve qu'une version est authentique

| Ce que vous téléchargez | Ce qui le prouve |
|---|---|
| Les archives, les paquets et l'installateur Windows | `checksums.txt` donne le SHA-256 de chaque fichier. Le workflow de publication signe cette liste avec cosign, et la signature nomme le workflow et la version |
| Les mêmes fichiers | `multiple.intoto.jsonl`, la provenance SLSA Build L3 : le commit et le workflow qui les ont construits |
| Les paquets de `packages.olivares.ai` | La signature du dépôt de paquets |
| L'image de conteneur | Sa signature, sa provenance et son digest |
| Les images d'Olivares AI Server (ISO, QCOW2, OVA) | Le SHA-256 de `SHA256SUMS-server` de la même version. Il montre que le fichier est complet et inchangé, pas qui l'a construit |

Chaque version dit aussi ce qu'elle contient. Les deux documents sont signés et rattachés à l'image de
conteneur :

- `olivares.spdx.sbom.json` est la nomenclature logicielle (SBOM) : tous les composants, au format
  SPDX.
- `olivares.vex.openvex.json` est le document OpenVEX : quelles vulnérabilités connues touchent la
  version, et où le programme n'appelle jamais le code vulnérable.

L'installateur Windows n'a pas de certificat Authenticode, et Apple n'a pas notarié les programmes
macOS. Windows avertit donc que l'éditeur est inconnu. Dans les deux cas, la preuve est la liste signée
des empreintes SHA-256.

## Ce que la commande d'installation vérifie

Le script d'installation de `https://olivares.ai/olivares/install.sh` vérifie tout ce qu'il télécharge
et ne saute jamais cette étape :

- Sur un serveur Linux pris en charge, en tant que root, il vérifie la clé du dépôt de paquets, puis il
  ajoute ce dépôt signé.
- Dans les autres cas, il télécharge l'archive et vérifie sa signature avec cosign. Si votre machine
  n'a pas cosign, il en télécharge une version fixe et vérifie d'abord son SHA-256.

Le script lui-même vous arrive par HTTPS. Pour le lire avant de l'exécuter :

```sh
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sudo sh install.sh
```

## Mises à niveau

Une mise à niveau passe par les mêmes vérifications. Si vous avez installé un paquet, le gestionnaire
de paquets vérifie la signature du dépôt. Si vous avez installé le programme seul, `olivares upgrade`
vérifie un manifeste signé et le SHA-256 du nouveau programme avant de remplacer l'ancien. Le passage à
Olivares AI Engineer ou à Olivares AI Business fonctionne de la même façon.

`olivares upgrade --bundle ./release-bundle --check` vérifie un lot hors ligne dans toutes les éditions
et ne change rien. L'installation à partir d'un lot fait partie d'Olivares AI Enterprise.

## Comment une version est construite

- **Des entrées fixes.** Les versions de Go, des modules Go et des paquets JavaScript sont fixées. Les
  images de base sont fixées par digest, et les étapes tierces du workflow de publication par commit.
  La seule exception est le générateur SLSA : son vérificateur a besoin d'une version, pas d'un commit.
- **Un seul programme statique.** Il ne contient ni code C ni chemins locaux, et sa date est celle du
  commit.
- **Des vérifications qui arrêtent une version.** La publication s'arrête si le code Go appelle une
  fonction qui a une vulnérabilité connue, si un paquet JavaScript du produit en a une élevée ou
  critique, ou si un secret se trouve dans les fichiers. Chaque exception est écrite et a une date de
  fin.

Le build FIPS 140-3 et l'image STIG font partie d'Olivares AI Business.
