---
title: Installer avec Homebrew
description: >-
  La coordonnée du cask Homebrew macOS pour Olivares AI, les limites du
  confinement noyau sur macOS et ce que le cask fait avec Gatekeeper.
draft: false
---

:::caution[macOS exécute la CLI et le client web ; exécutez les sessions d’agents sur Linux ou Docker Desktop]
macOS ne dispose pas du confinement de session du noyau Linux (`cgroup`, isolation mémoire et processus). Un serveur natif sur macOS refuse de démarrer des sessions d’agents interactives avec **`HTTP 502`**, même si la CLI, l’interface client et `--seed-demo` fonctionnent. Pour héberger de vraies sessions sur Mac, utilisez [Docker Desktop](/fr/how-to/docker-deployment/) ou un [serveur Linux](/fr/how-to/install-from-packages/).
:::

Le cask Homebrew de la version <!-- release -->`1.0.7`<!-- /release --> est le chemin macOS recommandé par `INSTALL.md` pour la CLI et le client. Il installe le binaire `olivares` signé et lève la quarantaine Gatekeeper. Pour les serveurs Linux, utilisez [Installer depuis un paquet](/fr/how-to/install-from-packages/) ou [Déployer avec Docker](/fr/how-to/docker-deployment/).

:::note[Comment le cask suit la release]
Le job de release met à jour `Casks/olivares.rb` dans le tap depuis `.goreleaser.yaml` `homebrew_casks:` pour la version <!-- release -->`1.0.7`<!-- /release -->, avec quatre archives de plateforme dont les SHA-256 correspondent au `checksums.txt` signé. Vérifiez chaque artefact avec [Vérifier une version](/fr/how-to/verify-a-release/) et consultez <!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release -->.
:::

## 1. Installer le cask

```sh
brew install olivaresai/tap/olivares
```

Homebrew vérifie chaque téléchargement de cask contre son SHA-256 enregistré
(`INSTALL.md`). Le cask installe le binaire signé et **lève la quarantaine
Gatekeeper**.

Les binaires Darwin sont signés par cosign (confiance de la chaîne
d’approvisionnement) et **ne sont pas notariés par Apple**. Un
téléchargement manuel de l’archive est mis en quarantaine ; le cask s’en
charge, ou vous le levez avec `xattr -d com.apple.quarantine olivares` comme
le montre `INSTALL.md` pour le chemin manuel.

## 2. Premier démarrage

```sh
olivares quickstart
```

Valeurs sûres : TLS actif, écoute sur toutes les interfaces, pas d’identifiants par défaut. Le moteur
imprime l’URL de la console et le jeton de configuration à usage unique.
Continuez avec [Votre première heure](/fr/how-to/first-hour/).

Un estate synthétique éphémère (loopback, texte en clair) sert seulement à
regarder :

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` n’est pas une visite du produit. Voir
[Votre première heure](/fr/how-to/first-hour/).

## Voir aussi

- [Auto-héberger Olivares AI](/fr/how-to/self-hosting/) — autres formes d’installation.
- [Vérifier une version](/fr/how-to/verify-a-release/) — cosign, SBOM, provenance.
- [Installer depuis un paquet](/fr/how-to/install-from-packages/) — `.deb` / `.rpm` / `.apk` Linux.
