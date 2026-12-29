<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Tous les outils d’IA. Un seul serveur. N’importe quel navigateur. La vue d’ensemble de la console montre une demande à approuver, six sessions en cours avec Claude Code, Antigravity, OpenCode, Kimi Code, Codex et un modèle local, les outils prêts et le registre signé vérifié.">
</picture></a><br><sub>Dessiné avec des données d’exemple.</sub>

**Votre propre serveur d’IA.** Installez-le une fois sous Linux, et tout le monde travaille avec les outils d’IA officiels et vos modèles locaux depuis le navigateur : une personne, une équipe ou toute une entreprise.

[**Installer**](#installer) · [Première session](#première-session) · [Ce que vous obtenez](#ce-que-vous-obtenez) · [Éditions](#éditions) · [Démo en ligne](https://demo.olivares.ai) · [Documentation](https://docs.olivares.ai/fr/)

[![Dernière version](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · **Français** · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## Installer

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**Sur un serveur Linux, une seule commande.** Elle reconnaît votre système, installe le paquet signé et démarre le service :

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Les paquets sont testés sur AlmaLinux, Rocky Linux et RHEL 10, Fedora 44 et 45, Debian 12 et 13, Ubuntu 24.04 et 26.04, et openSUSE Leap 16. Les commandes sont pour `bash`, `sh` et `zsh`. Dans `fish`, lancez d’abord `bash`.

Ouvrez ensuite `https://<serveur>:8443` depuis n’importe quel ordinateur et suivez [Première session](#première-session). Pour utiliser le gestionnaire de paquets de votre système, ou une autre plateforme, ouvrez son bloc :

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL et Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 et Fedora 45. La politique SELinux est incluse.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian et Ubuntu</b></summary>

Debian 12 et 13, Ubuntu 24.04 et 26.04. Le profil AppArmor est inclus.

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

En tant que root :

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

Sur n’importe quel hôte avec Docker Engine. Le bloc prend la dernière version, lit dans l’image les profils de sécurité des sessions et démarre le serveur :

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

Le jeton de configuration se trouve dans le journal du conteneur :

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

La même image se trouve sur `ghcr.io/olivaresai/olivares:$tag`, pour amd64 et arm64. Avec un fichier à garder dans Git, PostgreSQL et des sauvegardes : [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

Dans PowerShell, en tant qu’administrateur. La commande installe la version Linux dans son propre environnement WSL 2, la démarre avec Windows et ouvre la console :

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Il existe aussi un programme d’installation, `OlivaresAI-Setup-<version>-x64.exe`, dans la [dernière version](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 ou plus récent : [toutes les étapes](https://docs.olivares.ai/fr/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

La ligne de commande et la console, avec Homebrew :

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Pour lancer des sessions sur le Mac, utilisez [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server : ISO, qcow2 et OVA</b></summary>

Le système d’exploitation et Olivares AI dans une seule image, pour une machine vide. Tout est prêt au premier démarrage. À télécharger dans la [dernière version de Server](https://github.com/olivaresai/olivares-server/releases/latest).

| Où | Image |
|---|---|
| Un serveur physique ou n’importe quelle machine virtuelle | `olivares-appliance-server-amd64.iso` |
| La même, avec un bureau GNOME | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM et libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware et VirtualBox | `olivares-appliance-server-amd64.ova` |

À partir de 2 vCPU (x86-64-v3), 4 Go de mémoire et 12 Go de disque : [Proxmox et vSphere, pas à pas](https://docs.olivares.ai/fr/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

Avec un paquet, les nouvelles versions arrivent avec les mises à jour du système. L’empreinte de la clé du dépôt est `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

D’autres façons, chacune avec ses commandes : [Arch Linux, un `.rpm`, `.deb` ou `.apk` téléchargé, le binaire seul, depuis les sources](../INSTALL-OTHER-WAYS.md). Pour contrôler ce que vous téléchargez : [vérifier une version](../../INSTALL.md#verifying-a-release).

## Première session

1. **Affichez le jeton de configuration** sur le serveur :

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Ouvrez `https://<serveur>:8443`** dans n’importe quel navigateur, sur un ordinateur ou un téléphone. Le serveur signe son propre certificat : faites-lui confiance une fois sur `https://<serveur>:8443/trust`.

   <details>
   <summary>Si un pare-feu est actif, ouvrez ses ports</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Créez l’administrateur** avec le jeton.
4. Dans **Outils d’IA**, installez un outil et connectez-vous. Une clé d’API ou un modèle local s’ajoute dans **Fournisseurs**.
5. Dans **Sessions**, choisissez un dossier et démarrez.

Écran par écran : [Votre première heure](https://docs.olivares.ai/fr/how-to/first-hour/).

## Ce que vous obtenez

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Une session Claude Code dans la console : la conversation avec un push en attente d’approbation, un agent principal et trois sous-agents, le diff d’un fichier Go avec les boutons Commit et Create PR, et deux terminaux qui exécutent go test et git diff.">
</picture><br><sub>Une session : la conversation, ses sous-agents, le diff, la pull request et les terminaux. Dessiné avec des données d’exemple.</sub>
</p>

- **Tous les outils officiels, côte à côte.** Chacun est installé sans modification, et chaque personne utilise son propre compte. GLM Agent est un projet communautaire, pas un produit de Z.ai.
- **Vos clés et vos modèles.** Une clé d’API reste sur le serveur, et chaque session reçoit son propre jeton. Les modèles locaux tournent avec Ollama, vLLM, llama.cpp ou LM Studio.
- **Un travail qui continue.** Fermez l’ordinateur portable et la session se poursuit sur le serveur. Reprenez-la sur votre téléphone.
- **Terminal, fichiers et Git.** Plusieurs terminaux, le diff de chaque modification, et Git jusqu’à la pull request.
- **Des sessions confinées par Linux.** Namespaces, seccomp et Landlock autour de chacune. Les sessions et les comptes de chaque personne restent les siens.
- **C’est vous qui décidez.** Approuvez ce qui compte depuis le navigateur, arrêtez toutes les sessions d’un seul interrupteur et contrôlez le registre signé avec `olivares audit verify`.
- **Aucune limite de personnes,** dans aucune édition.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Ce que chaque outil sait faire dans une session : [outils pris en charge](https://docs.olivares.ai/fr/reference/supported-tools/).

## Éditions

Le prix s’entend par serveur, sans limite de personnes. Chaque édition comprend la précédente, et une licence l’active sur le serveur que vous avez déjà.

| | Pour | Ajoute |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Gratuit,&nbsp;AGPL-3.0 | Une personne, une famille, une première équipe | Sessions, chat, vos propres fournisseurs, terminal, fichiers, Git, approbations et le journal signé |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;$US&nbsp;par&nbsp;mois | Une personne expérimentée ou une petite équipe | De nombreuses sessions sur un écran, la carte des accès, les règles, les skills, les connaissances, la mémoire, les serveurs MCP, l’usage et les limites, les fournisseurs partagés, les dossiers accordés à des personnes, et des secrets que les agents utilisent et que personne ne lit |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;$US&nbsp;par&nbsp;mois | Une entreprise | La connexion avec votre annuaire (LDAP, SAML, OIDC, SCIM), les groupes et les services, les connexions à vos serveurs, bases de données et API, un portail pour ceux qui ne codent pas, le coût par personne et par service, et des preuves pour les audits |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>Sur&nbsp;contrat | Plusieurs organisations, ou un site sans internet | De nombreuses organisations sur un seul déploiement, et des installations isolées du réseau |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer : six sessions en cours sur un écran avec Claude Code, Antigravity, Kimi Code, Codex, OpenCode et Grok Build, avec des tests, un diff, un push en attente d’approbation et un modèle local. En dessous, les tâches, les passages de relais entre agents et une carte de ce que chaque session a lu, écrit et appelé.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business : un serveur pour l’ingénierie, la finance, les opérations et le juridique, avec les personnes de l’annuaire de l’entreprise. Un déploiement attend une seconde approbation, la finance rapproche factures et commandes sans terminal, un événement signé démarre un agent et un workflow compare des contrats. Le serveur garde les clés de GitHub, des serveurs SSH, de PostgreSQL, des API HTTP et des serveurs MCP, et tient le registre signé.">
</picture>
</p>

### Olivares AI Server

Le système, le moteur et les outils dans une seule image, pour une machine vide. [Installez-le](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Ce que contient Olivares AI Server : les personnes, les programmes, SSH et l’administrateur entrent par les ports qu’ouvre firewalld. Le moteur réunit la connexion, les rôles, les approbations, l’arrêt d’urgence, les clés stockées, le proxy de chaque session, le registre signé et les certificats. Chaque outil s’exécute derrière les namespaces, seccomp et Landlock, sur AlmaLinux 10 avec SELinux, firewalld et Cockpit.">
</picture>
</p>

[Comparer les éditions](https://olivares.ai/pricing) · [Activer une licence](https://docs.olivares.ai/fr/how-to/install-a-license/) · [Essayer la démo](https://demo.olivares.ai)

## Documentation

[Démarrage rapide](https://docs.olivares.ai/fr/start/quickstart/) · [Votre première heure](https://docs.olivares.ai/fr/how-to/first-hour/) · [Sur votre réseau](https://docs.olivares.ai/fr/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/fr/how-to/docker-deployment/) · [Sauvegarder et restaurer](https://docs.olivares.ai/fr/how-to/backup-and-restore/) · [Mettre à jour](https://docs.olivares.ai/fr/how-to/upgrade-and-rollback/) · [Renforcer la sécurité](https://docs.olivares.ai/fr/how-to/security-hardening/) · [Modèle de sécurité](https://docs.olivares.ai/fr/explanation/security/security-model/) · [Architecture](../ARCHITECTURE.md) · [Feuille de route](../ROADMAP.md) · [Journal des modifications](../../CHANGELOG.md)

Olivares AI Community ne demande aucune clé de licence, n’envoie aucune télémétrie et ne nous contacte jamais.

## Communauté

- Une question, ou une installation bloquée : [Discussions](https://github.com/olivaresai/olivares/discussions).
- Un bug : [ouvrez une issue](https://github.com/olivaresai/olivares/issues/new/choose). Une vulnérabilité : en privé, comme l’explique [`SECURITY.md`](../../SECURITY.md).
- Une modification : [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) décrit la préparation et la signature.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Tous les outils d’IA. Un seul serveur. N’importe quel navigateur.</strong><br>
Serveur et console : AGPL-3.0. SDK, connecteurs et clients : Apache-2.0. <a href="../../LICENSING.md">Licences</a> · <a href="../../DISCLAIMER.md">Avertissement</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
