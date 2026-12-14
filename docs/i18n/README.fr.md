<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Tous les outils d'IA. Un seul serveur. N'importe quel navigateur.**

[Installer](#installer) · [Documentation](https://docs.olivares.ai) · [Versions](https://github.com/olivaresai/olivares/releases) · [Architecture](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · **Français** · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="L'écran Vue d'ensemble de la console Olivares AI Community pour l'organisation Larkspur Freight : les sessions et les approbations du jour, les demandes qui vous attendent, et les sessions au travail dans les outils d'IA officiels">
</picture>

</div>

Olivares AI exécute les agents de programmation IA officiels et vos modèles locaux sur un serveur Linux qui vous appartient, et chacun travaille avec eux depuis un navigateur. Il démarre Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI et les outils de l'ACP Registry tels que leurs éditeurs les livrent, à côté de modèles sur Ollama, vLLM ou llama.cpp, confine chaque session avec le noyau Linux et consigne ce qui s'est exécuté dans un registre signé. Ce dépôt est Olivares AI Community : le serveur, le moteur et la console web open source.

## Ce que vous obtenez

- **Des sessions dans le navigateur.** Démarrez, suivez, orientez, arrêtez et reprenez des sessions des outils officiels, et suivez chaque appel d'outil et chaque sous-agent pendant son exécution. Une session continue quand un portable se ferme.
- **Vos propres fournisseurs et modèles locaux.** Une connexion à un éditeur, une clé d'API, un point d'accès compatible OpenAI, ou Ollama, vLLM et llama.cpp. Une clé enregistrée reste sur le serveur : chaque session reçoit son propre jeton, jamais la clé.
- **Un terminal, des fichiers et Git.** Des terminaux sur l'hôte Linux à côté de l'agent, un explorateur de fichiers, le diff de chaque modification et Git jusqu'à la pull request.
- **Des sessions confinées par le noyau.** Sous Linux, chaque session s'exécute confinée, et les sessions, les transcriptions et les comptes de chaque personne lui appartiennent, y compris face à l'administrateur. La portée du confinement dépend de l'outil : [outils pris en charge](https://docs.olivares.ai/fr/reference/supported-tools/).
- **Approbations, arrêt d'urgence et registre signé.** Vous répondez aux questions que soulève votre agent, un interrupteur arrête toutes les sessions, et [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) vérifie le registre de ce qui s'est exécuté, chaîné par hachage et signé en Ed25519.
- **Vérifications deny-closed.** Olivares AI dispose de quatre points d'application fermés par défaut (deny-closed) qui vérifient une action avant son exécution. Olivares AI Community en inclut deux : le hook de Claude Code et la porte des appels d'outils MCP.
- **Aucune limite de personnes.** Des utilisateurs locaux sans décompte de sièges. Chaque installation se sauvegarde chaque jour et teste une restauration chaque semaine.
- **Un seul binaire Go.** 33 modules et 136 intégrations derrière une API REST, un sous-ensemble gRPC et une CLI, sur SQLite ou sur PostgreSQL avec la sécurité au niveau des lignes.

## Installer

Le serveur s'exécute sur Linux (ou dans Docker Desktop sur macOS et Windows) ; chacun utilise la console depuis un navigateur sur n'importe quel système. Chaque version est signée avec Sigstore.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 et Fedora 45.** Le paquet `.rpm` ajoute un service `olivares` durci avec sa politique SELinux, apporte `git` et, sur un hôte systemd en marche, démarre le service.

**openSUSE Leap 16.0.** Le même `.rpm`, installé avec `zypper` avec sa politique SELinux, ajoute le même service `olivares` durci et, sur un hôte systemd en marche, le démarre.

**Debian 12, Debian 13, Ubuntu 24.04 LTS et Ubuntu 26.04 LTS.** Le paquet `.deb` ajoute un service `olivares` durci, et sur un hôte systemd en marche il le démarre. Sous Ubuntu 24.04 et suivantes, il charge aussi le profil AppArmor dont les sessions ont besoin.

Les étapes des paquets dans `INSTALL.md` vérifient les sommes de contrôle signées avec `cosign` et le paquet avec `sha256sum` avant de l'installer, et montrent comment ouvrir le pare-feu. Tous les fichiers de la version : la [page de la version](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Une image multi-architecture basée sur AlmaLinux 10, qui s'exécute sans privilèges root. Les [étapes Docker](../../INSTALL.md#docker) vérifient la signature de l'image avec `cosign`, chargent les profils des sessions et exécutent le digest vérifié. Sous Windows : l'installateur `OlivaresAI-Setup-<version>-x64.exe`, `install.ps1` (WSL 2) ou Docker Desktop, dans [installer sous Windows](https://docs.olivares.ai/how-to/install-on-windows/).

Le premier démarrage, le jeton de configuration à usage unique et le certificat du serveur : [`INSTALL.md`](../../INSTALL.md) et [installer sur votre réseau](https://docs.olivares.ai/fr/how-to/install-on-your-network/).

## Documentation

Tout se trouve sur [docs.olivares.ai](https://docs.olivares.ai) : [Quickstart](https://docs.olivares.ai/fr/start/quickstart/) · [Votre première heure](https://docs.olivares.ai/fr/how-to/first-hour/) · [Sauvegarder et restaurer](https://docs.olivares.ai/fr/how-to/backup-and-restore/) · [Mettre à niveau et revenir en arrière](https://docs.olivares.ai/fr/how-to/upgrade-and-rollback/) · [Destinations réseau](https://docs.olivares.ai/reference/network-destinations/) · [Tous les modules](https://docs.olivares.ai/fr/reference/modules/overview/).

Comment tout s'articule : [`ARCHITECTURE.md`](../ARCHITECTURE.md). Tous les connecteurs : [`connectors/README.md`](../../connectors/README.md). Ce qui a changé : [`CHANGELOG.md`](../../CHANGELOG.md).

## Sécurité

Vous avez trouvé une vulnérabilité ? Signalez-la en privé via [`SECURITY.md`](../../SECURITY.md). Olivares AI n'a aucune télémétrie obligatoire. Olivares AI Community n'appelle jamais Olivares AI. Une licence en libre-service Olivares AI Engineer ou Olivares AI Business nécessite une activation en ligne auprès du service de licences (`licenses.olivares.ai`) et renouvelle un bail de 72 heures toutes les 12 heures tant que le service est joignable ; les commandes de mise à jour et de canal de paquets contactent également le service lors de leur exécution. Pour fonctionner sans appel sortant vers Olivares AI, utilisez Olivares AI Community ou une licence hors ligne sous contrat Olivares AI Enterprise. Quand une vérification de l'un des quatre points d'application deny-closed ne peut pas trancher, l'action ne s'exécute pas. [Modèle de sécurité](https://docs.olivares.ai/fr/explanation/security/security-model/) · [Durcir une installation](https://docs.olivares.ai/fr/how-to/security-hardening/).

## Contribuer

Les contributions sont les bienvenues. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) explique la mise en place, le sign-off et la place des connecteurs. [Code de conduite](../../.github/CODE_OF_CONDUCT.md) · [Gouvernance](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) indique où vont les questions et les bugs.

## Licence

Le moteur, les modules et la console sont sous **AGPL-3.0-only** ; le SDK, les connecteurs et les clients sous **Apache-2.0** : [`LICENSING.md`](../../LICENSING.md). Les contributions exigent un DCO sign-off (`git commit -s`) et la [CLA](../../.github/CLA.md). Fourni **en l'état**, sans garantie d'aucune sorte et sans responsabilité en cas de perte de données, d'interruption d'activité ou de manque à gagner : [`DISCLAIMER.md`](../../DISCLAIMER.md).
