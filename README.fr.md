<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI : tous les outils d'IA. Un seul serveur. N'importe quel navigateur." width="720">
</picture></a>

### Tous les outils d'IA. Un seul serveur. N'importe quel navigateur.

Exécutez les agents de programmation d'IA officiels et les modèles locaux sur un serveur Linux qui vous appartient, pour un développeur seul, une équipe d'ingénierie ou tous les services, sans rien installer sur le poste de qui que ce soit.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI : tous les outils d'IA, un seul serveur, n'importe quel navigateur. Une session Claude Code dans la console Olivares AI, avec des onglets pour Antigravity, OpenCode, Kimi Code, Codex et Ollama, sur un serveur de votre propre réseau" width="840">
</picture></a>

**Langues :** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · **Français** · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Pourquoi Olivares AI](#pourquoi-olivares-ai) · [Ce que vous obtenez](#ce-que-olivares-ai-community-vous-apporte) · [Outils](#les-outils-quexécute-olivares-ai) · [Architecture](#architecture) · [Éditions](#éditions) · [Installer](#installer-sous-linux) · [Première heure](#la-première-heure) · [Documentation](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Pourquoi Olivares AI

La plupart des équipes adoptent les outils d'IA un ordinateur portable à la fois : une CLI différente sur chaque machine, des clés d'API copiées dans des dotfiles, des sessions qui meurent quand on referme un écran, et aucun moyen pour l'informatique ou les services non techniques de s'y joindre en toute sécurité.

Olivares AI est le serveur d'IA d'une organisation. L'informatique l'installe une fois sur une machine du réseau et l'y gère. Tous les autres ouvrent `https://<host>:8443` depuis n'importe quel navigateur, et rien n'est installé sur leurs postes. Il sert une personne, une équipe de dix ou une entreprise de plusieurs centaines.

Il exécute les outils d'IA officiels tels que leurs éditeurs les livrent, Claude Code en premier, et ne les réimplémente pas. Olivares AI démarre chaque outil, le relie aux personnes, aux dossiers, aux comptes et aux modèles locaux, garde les secrets dont il a besoin, le confine avec le noyau Linux et enregistre ce qui s'est exécuté dans un registre signé.

| Principe | Ce que cela signifie en pratique |
|---|---|
| **Des outils officiels, non modifiés** | Le programme même de chaque éditeur, tel qu'il est livré, à côté des environnements d'exécution de modèles locaux que vous faites tourner. |
| **Des sessions sur le serveur** | Le travail s'exécute là où se trouvent vos dépôts, vos GPU, vos hôtes et vos bases de données. Une session continue de tourner quand un portable se ferme, et elle se rouvre depuis n'importe quel navigateur. |
| **Privé par le noyau** | Les sessions, les transcriptions et les comptes de chaque personne lui appartiennent, y compris face à l'administrateur, et chaque session s'exécute confinée sous Linux. |
| **Des clés que les agents utilisent et que personne ne lit** | Une clé de fournisseur enregistrée reste sur le serveur : chaque session reçoit son propre jeton, jamais la clé. |
| **Des personnes en nombre illimité dans chaque édition** | Commencez gratuitement avec Olivares AI Community (AGPL-3.0) pour une personne ou toute une entreprise. Aucune édition ne compte les postes. |

Ce dépôt est **Olivares AI Community** : le serveur, le moteur et la console web intégrée, en open source. Exécutez les outils d'IA officiels sur votre propre serveur et travaillez avec eux depuis le navigateur : sessions, chat, vos propres fournisseurs, un terminal, des fichiers, des modifications et Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="L'écran Vue d'ensemble de la console Olivares AI Community pour l'organisation Larkspur Freight : les sessions et les approbations du jour, les demandes qui vous attendent, et les sessions au travail dans les outils d'IA officiels">
</picture>
<br><sub><b>Vue d'ensemble</b> : ce qui vous attend, rapproché de vos règles, et chaque session au travail avec son outil, son modèle et son coût.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Une session Claude Code dans la console Olivares AI Community : la conversation, le diff de la modification qu'elle a apportée au composant de paiement, et le volet Modifications avec les fichiers qu'elle a modifiés">
</picture>
<br><sub><b>Session</b> : la conversation, le diff de chaque modification et les fichiers que la session a modifiés, prêts pour Git et une pull request.</sub>
</div>

## Ce que Olivares AI Community vous apporte

- **Sessions, chat et sous-agents.** Démarrez, suivez, orientez, arrêtez et reprenez des sessions des outils officiels depuis le navigateur, et suivez chaque appel d'outil et chaque sous-agent pendant son exécution. [Les outils](#les-outils-quexécute-olivares-ai) liste ceux que cette version exécute.
- **Vos propres fournisseurs et modèles locaux.** Une connexion à un éditeur, une clé d'API, un point d'accès ou un modèle local (Ollama, vLLM, llama.cpp). Une clé enregistrée reste sur le serveur : l'outil reçoit un jeton pour sa session, jamais la clé.
- **Un vrai terminal** dans chaque session, sur l'hôte Linux à côté de l'agent, avec plusieurs terminaux, des onglets et une vue scindée.
- **Fichiers, modifications et Git.** Parcourez, envoyez et téléchargez des fichiers, lisez ce que la session a modifié sous forme de diff et menez-le avec Git jusqu'à la pull request.
- **Utilisateurs locaux, sauvegarde et mise à jour.** Aucune limite de personnes. Chaque installation se sauvegarde chaque jour et teste une restauration chaque semaine.
- **Des sessions confinées par le système d'exploitation.** Sous Linux, chaque session s'exécute confinée, et les sessions, les transcriptions et les comptes de chaque personne lui appartiennent, y compris face à l'administrateur. Le confinement dépend de l'outil et de la connexion : voir les [outils pris en charge](https://docs.olivares.ai/fr/reference/supported-tools/#le-confinement-dépend-de-la-connexion). Le réseau appartient à votre organisation : son routeur, son pare-feu, son DNS et son Linux décident des adresses qu'une session atteint, pas Olivares AI ([destinations réseau par outil](https://docs.olivares.ai/reference/network-destinations/)).
- **Vos propres approbations, l'arrêt d'urgence et le registre signé.** Vous répondez aux confirmations et aux questions que soulève votre agent, un interrupteur arrête toutes les sessions, et un registre de ce qui s'est exécuté, chaîné par hachage et signé en Ed25519, se vérifie avec `olivares audit verify`.
- **Vérifications deny-closed.** Olivares AI dispose de quatre points d'application fermés par défaut (deny-closed) qui vérifient une action avant son exécution. Olivares AI Community en inclut deux : le hook de Claude Code et la porte des appels d'outils MCP. Le proxy de modèles fait partie d'Olivares AI Engineer, et la délégation entre agents d'Olivares AI Business.

## Les outils qu'exécute Olivares AI

Il exécute chaque outil sans le modifier, le programme même de l'éditeur, ainsi que les modèles que vous choisissez, dans un seul espace de travail et sous un seul ensemble de règles :

| Type | Dans cette version | Comment il se connecte |
|---|---|---|
| **Outils d'IA officiels** | **Claude Code** d'abord ; **Codex**, **Antigravity** (l'outil de Google), **Grok Build**, **OpenCode** et **Cursor CLI** | La connexion propre à l'éditeur, une clé d'API ou un fournisseur que vous ajoutez dans Olivares AI. |
| **Depuis l'ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** et **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code et GLM Agent fonctionnent aussi avec un fournisseur que vous ajoutez dans Olivares AI, et GitHub Copilot se connecte via Olivares AI avec un code d'appareil. Muse Code s'exécute avec la connexion que le dossier personnel de son profil contient déjà : le connecter via Olivares AI n'est pas encore dans cette version. |
| **Fournisseurs et modèles locaux** | Clés Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi et Z.ai ; points d'accès compatibles OpenAI ; **Ollama**, **vLLM** et **llama.cpp** | Ajoutés une fois sur le serveur : les comptes cloud et les modèles sur vos propres GPU se retrouvent côte à côte dans un même sélecteur. |

Chaque session s'exécute confinée par le système d'exploitation ; l'étendue du confinement dépend de l'outil et de sa façon de se connecter ou de s'authentifier. Ce que chaque outil peut faire dans une session, et l'étendue du confinement selon le type de connexion : [outils pris en charge](https://docs.olivares.ai/fr/reference/supported-tools/).

## Architecture

Olivares AI est un binaire Go unique et auto-hébergé pour Linux, avec la console web intégrée : **33 modules** et **136 intégrations** derrière une API REST, un sous-ensemble gRPC ciblé, une CLI et un provider Terraform. Il stocke ses données dans SQLite par défaut, ou dans PostgreSQL avec la sécurité au niveau des lignes (row-level security) imposée.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Architecture d'Olivares AI : les outils d'IA officiels, les modèles locaux, les serveurs MCP, les skills et la mémoire, et 136 intégrations se connectent à un seul serveur Linux auto-hébergé ; à l'intérieur, un binaire Go avec une console web intégrée, 33 modules confinés, des politiques aux quatre points d'application deny-closed et un registre d'audit signé sur SQLite ou PostgreSQL ; il sert la console web, les API REST et gRPC, les terminaux de l'hôte et Git, et la CLI">
</picture>
</div>

Comment tout s'articule, ses frontières de confiance et la carte de ses paquets : [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Éditions

Aucune édition ne limite le nombre de personnes. Une licence est active sur un seul serveur à la fois.

| Édition | Prix | Ce que c'est |
|---|---|---|
| **Olivares AI Community** | Gratuit, AGPL-3.0 | Exécutez les outils d'IA officiels sur votre propre serveur et travaillez avec eux depuis le navigateur : tout ce qui est listé ci-dessus. |
| **Olivares AI Engineer** | US$19 par mois ou US$190 par an | Tout Olivares AI Community, plus ce que gère une personne avancée ou une petite équipe : le **cockpit** de nombreuses sessions, la **carte des accès**, les **règles**, les **skills**, les **connaissances**, la **mémoire** des agents, les **serveurs MCP**, le point d'application du proxy de modèles, l'usage et les limites (les vôtres, et pour les administrateurs ceux de chaque personne et le total), des dossiers accordés à des personnes, les fournisseurs partagés et les secrets que vos agents utilisent. |
| **Olivares AI Business** | US$99 par mois ou US$990 par an | Tout Olivares AI Engineer, plus ce dont une entreprise a besoin : chaque personne se connecte avec l'identité de l'organisation (utilisateurs internes, LDAP/AD, Keycloak ou tout SSO), des **groupes et des services**, des dossiers, des fournisseurs, des connexions et des secrets accordés à des personnes, des groupes et des services, le **portail du membre** pour les personnes qui n'ouvrent jamais de terminal, l'usage par service, le coût par personne et par service, la supervision, l'export et la conservation du registre, et la flotte. Ses Compliance Packs rattachent les preuves à **26 catalogues de cadres** et produisent des rapports pour votre équipe de sécurité et vos auditeurs. |
| **Olivares AI Enterprise** | Sur contrat | Plusieurs organisations dans un même déploiement et des sites isolés du réseau (air-gapped). |
| **Olivares AI Server** | Olivares AI Community ; une licence ajoute Olivares AI Engineer ou Olivares AI Business | Le système installable sous AlmaLinux 10 avec SELinux en mode enforcing (une ISO, un disque qcow2 et une OVA) qui démarre sur les éditions ci-dessus. |

Une licence sur le serveur active Olivares AI Engineer ou Olivares AI Business dans le build sous licence ([installer une licence](https://docs.olivares.ai/fr/how-to/install-a-license/)). [Comparer les éditions et acheter](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [Ce qui est ouvert et ce qui est commercial](LICENSING.md)

## Installer sous Linux

Linux est la plateforme serveur : les sessions ont besoin d'un hôte Linux, et tous les autres se connectent depuis un navigateur sur n'importe quel système. Choisissez une méthode et copiez son bloc. Chaque version est signée. Les blocs de paquets vérifient ce qu'ils téléchargent avant de l'installer, et l'image Docker a sa propre étape de vérification ([vérifier vous-même un téléchargement](INSTALL.md#verifying-a-release)). La vérification d'installation de la version couvre le paquet `.rpm` sous AlmaLinux 10, le paquet `.deb` sous Debian 12 et 13 et Ubuntu 24.04 et 26.04 LTS, et l'image de conteneur : voir [ce qui est qualifié](INSTALL.md#installation-qualification).

**Avant de copier un bloc de paquets :** il vérifie la signature de la version avec `cosign` (Sigstore), absent d'une machine AlmaLinux, Debian ou Ubuntu fraîchement installée ; installez d'abord cosign ([vérifier une version](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** Le paquet ajoute un utilisateur `olivares` sans connexion et un service durci, apporte `git` et, sur un hôte systemd en marche, démarre le service.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12, Debian 13, Ubuntu 24.04 LTS et Ubuntu 26.04 LTS.** Le paquet ajoute un utilisateur `olivares` sans connexion et un service durci, et sur un hôte systemd en marche il le démarre. Le bloc lance d'abord `apt-get update` : le paquet dépend de `git`, que les listes de paquets d'une machine neuve peuvent ne pas encore proposer. Sous Ubuntu 24.04 et suivantes, le paquet charge aussi le profil AppArmor qui permet aux sessions de créer leurs espaces de noms utilisateur ; rien d'autre n'est nécessaire.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

Sur un hôte qui exécute firewalld, le réglage par défaut d'une installation Server d'AlmaLinux, les autres machines n'atteignent la console qu'après l'ouverture de ses ports : `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. Sous Ubuntu avec ufw : `sudo ufw allow 'Olivares AI'`. Le message d'installation du paquet affiche la commande correspondante.

Tous les fichiers de la version : la <!-- release -->[page de la version](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Multi-architecture. L'image repose sur AlmaLinux 10, le système d'Olivares AI Server (avec Node.js 24 pour les outils des agents), et s'exécute sans privilèges root. Sur amd64, elle demande un processeur x86-64-v2, ce qu'est tout processeur 64 bits Intel ou AMD depuis 2009 environ ; les processeurs plus anciens et les modèles de processeur qemu64 et kvm64 des machines virtuelles ne sont pas pris en charge : donnez à une machine virtuelle le modèle de processeur de l'hôte ou x86-64-v2. Elle écoute sur toutes les interfaces de l'hôte ; placez `127.0.0.1:` devant chaque `-p` pour la garder en local. Téléchargez l'image :

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` est l'adresse que l'on ouvre depuis d'autres machines. Dans le conteneur, le serveur ne voit que le nom et les adresses du conteneur lui-même : son certificat, l'adresse qu'il affiche et ses passkeys suivent donc ce réglage. `hostname -f` donne le nom complet de cet hôte, celui qu'affichent les paquets. Si l'on joint le serveur par un autre nom, mettez ce nom, avec le port que publie le premier `-p`.

Chaque image est signée sans clé avec Sigstore. Le bloc vérifie avec cosign (qui doit être installé) la signature du digest que vous venez de télécharger, et s'arrête si la vérification échoue. Avant de lancer le conteneur, il extrait les profils de l'image, car les sessions ont besoin du profil seccomp que fournit l'image et, sur les hôtes dont AppArmor restreint les espaces de noms utilisateur (Debian 13, Ubuntu 24.04 et suivantes), du profil AppArmor, que le bloc charge avec `sudo`. `--security-opt systempaths=unconfined` permet aux sessions confinées multi-utilisateurs de monter leur propre `/proc`, tandis que le profil AppArmor de session bloque les chemins que Docker cesse de masquer. Il lance l'image par le digest qu'il a vérifié, et non par le tag : voir [Docker](INSTALL.md#docker) pour Docker Compose (`deploy/compose/docker-compose.yml`) et [Windows](https://docs.olivares.ai/how-to/install-on-windows/) pour `OlivaresAI-Setup-<version>-x64.exe` (vérifié via `checksums.txt` et `cosign`), `install.ps1` (WSL 2), Docker Desktop et l'ISO serveur.
<!-- /install-blocks -->

## La première heure

1. **Lisez le jeton de configuration à usage unique.** Il est affiché une seule fois et n'est conservé que sous forme de hachage. Utilisez la ligne qui correspond à votre méthode d'installation :

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   La première ligne est pour un paquet : le journal, que d'autres comptes que root peuvent lire, ne montre jamais le jeton, donc cette commande en crée un et l'affiche une fois dans votre terminal. La deuxième ligne est pour Docker.
2. **Ouvrez la console depuis une autre machine :** `https://<name>:8443`, où `<name>` est le nom d'hôte ou l'adresse du serveur. Un navigateur n'accepte le certificat que pour un nom qu'il contient. Si les gens vont saisir un autre nom, déclarez-le avec `OLIVARES_PUBLIC_URL` avant le premier démarrage, ou plus tard sous **Paramètres**, **Adresse du serveur** : [installer sur votre réseau](https://docs.olivares.ai/fr/how-to/install-on-your-network/).
3. **Faites confiance à l'autorité de certification du serveur.** Le serveur a créé sa propre autorité de certification et a signé son certificat avec elle, donc le navigateur avertit. Téléchargez l'autorité depuis `https://<name>:8443/v1/server/ca.crt` ou ouvrez `https://<name>:8443/trust`, comparez ses empreintes à celles du panneau de configuration, puis ajoutez-la une fois au navigateur ou au système de chaque machine. Si votre entreprise a déjà une autorité de certification, chargez plutôt le certificat de l'entreprise sous **Paramètres**, **Certificat**.
4. **Créez le premier administrateur** avec le jeton de configuration, votre e-mail et un mot de passe.
5. **Connectez un outil ou ajoutez un modèle.** Ouvrez **Outils d’IA**, installez l'outil voulu et terminez sa propre connexion, ou ajoutez une clé d'API ou un modèle local sous **Outils d’IA**.
6. **Démarrez une session.** Ouvrez **Sessions**, choisissez **Nouvelle session**, un outil prêt et un dossier, puis appuyez sur **Démarrer**.
7. **Ajoutez les personnes qui l'utiliseront.** Ouvrez **Personnes**, invitez chaque personne et définissez un mot de passe initial. Chaque personne choisit son propre mot de passe à la première connexion, et ses sessions, ses comptes et son coffre restent les siens.

Les mêmes étapes, écran par écran : [Quickstart](https://docs.olivares.ai/fr/start/quickstart/) · [Votre première heure](https://docs.olivares.ai/fr/how-to/first-hour/).

## Documentation

Tout se trouve sur [docs.olivares.ai](https://docs.olivares.ai) :

- **Commencer :** [Qu'est-ce qu'Olivares AI](https://docs.olivares.ai/fr/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/fr/start/quickstart/) · [Votre première heure](https://docs.olivares.ai/fr/how-to/first-hour/)
- **L'exploiter :** [Installer sur votre réseau](https://docs.olivares.ai/fr/how-to/install-on-your-network/) · [Sauvegarder et restaurer](https://docs.olivares.ai/fr/how-to/backup-and-restore/) · [Mettre à niveau et revenir en arrière](https://docs.olivares.ai/fr/how-to/upgrade-and-rollback/) · [Durcir une installation](https://docs.olivares.ai/fr/how-to/security-hardening/)
- **Référence :** [Outils pris en charge](https://docs.olivares.ai/fr/reference/supported-tools/) · [Destinations réseau](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI compte 33 modules et 136 intégrations : [tous les modules](https://docs.olivares.ai/fr/reference/modules/overview/) · [tous les connecteurs](connectors/README.md) · Comment tout s'articule : [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Versions :** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Sécurité

Vous avez trouvé une vulnérabilité ? Signalez-la en privé via [`SECURITY.md`](SECURITY.md). Olivares AI n'a aucune télémétrie obligatoire. Olivares AI Community n'appelle jamais Olivares AI. Un serveur activé avec une licence Olivares AI Engineer ou Olivares AI Business renouvelle son bail auprès du service de licences ; un serveur licencié par fichier n'effectue aucun appel. Quand une vérification de l'un des quatre points d'application deny-closed ne peut pas trancher, l'action ne s'exécute pas. [Modèle de sécurité](https://docs.olivares.ai/fr/explanation/security/security-model/) · [Durcir une installation](https://docs.olivares.ai/fr/how-to/security-hardening/).

## Contribuer

Les contributions sont les bienvenues. [`CONTRIBUTING.md`](CONTRIBUTING.md) explique la mise en place, le sign-off et la place des connecteurs. [Code de conduite](CODE_OF_CONDUCT.md) · [Gouvernance](GOVERNANCE.md).

## Assistance

Les bugs et les questions vont dans les issues et les discussions GitHub : [`SUPPORT.md`](SUPPORT.md) dit lesquelles. Olivares AI est développé de façon ouverte. Si le projet vous aide, soutenez son développement via GitHub Sponsors ou offrez-nous un café sur Ko-fi. Les sponsors qui souhaitent être nommés figurent dans [`SUPPORTERS.md`](SUPPORTERS.md). Un parrainage n'est pas un contrat d'assistance.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Licence

Le moteur, les modules et la console sont sous **AGPL-3.0-only** ; le SDK, les connecteurs et les clients sous **Apache-2.0**. Le code commercial est compilé séparément et ne figure pas dans ce dépôt ; licences commerciales : `enterprise@olivares.ai`. Les contributions exigent un DCO sign-off (`git commit -s`) et la [CLA](CLA.md).

> Fourni **en l'état**, sans garantie d'aucune sorte et sans responsabilité en cas de perte de données, d'interruption d'activité ou de manque à gagner. Voir [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Tous les outils d'IA. Un seul serveur. N'importe quel navigateur.</strong> · La ground truth de l'IA d'entreprise · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
