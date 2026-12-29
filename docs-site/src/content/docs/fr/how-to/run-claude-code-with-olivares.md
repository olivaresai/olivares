---
title: "Exécuter Claude Code avec Olivares AI (co-déploiement)"
description: "Co-déployez Olivares AI et un runtime Claude Code sur une seule machine Linux, sécurisé par défaut, afin que le moteur lance, gouverne et démantèle des sessions Claude Code partageant un workspace — en quatre topologies."
---

C'est la moitié **Operate** de l'histoire Anthropic-first : non seulement *observer* et
*gouverner* Claude Code, mais le **conduire**. Olivares AI lance un véritable processus `claude`,
relie ses E/S dans un flux gouverné, ancre chaque transition de cycle de vie dans
le ledger d'audit, et le démantèle — sur un workspace partagé, depuis l'API/la CLI (et,
plus tard, le portail), **sans SSH**. Cette page co-déploie les deux moitiés sur un seul hôte Linux
en quatre topologies, sécurisées par défaut.

Pour le chemin *observation coopérative* (télémétrie OTLP → access map), voir
[Connecter Claude Code](/fr/how-to/connect-claude-code/) ; pour le chemin *gouvernance* (hooks PreToolUse
en tant que PEP), voir l'[exemple govern-claude-code](https://github.com/olivaresai/olivares/tree/main/examples/govern-claude-code).
Cette page traite du **co-déploiement** : faire fonctionner les deux runtimes ensemble.
Pour lancer Claude, Codex ou Grok sous un profil fournisseur une fois les
runtimes présents, voir
[Exploiter une session fournisseur](/fr/how-to/operate-provider-sessions/).

:::note[Comment la gouvernance atteint réellement la session]
Une session est gouvernée parce que **le moteur possède les stdin/stdout de `claude`** — le
transport headless `stream-json`. Le moteur lance `claude` en tant que processus enfant (le
procRunner natif) et relie chaque frame NDJSON. Cela ne fonctionne que lorsque le moteur et
`claude` partagent un contexte d'exécution (le même hôte, ou le même conteneur). Les topologies
recommandées les placent ensemble pour exactement cette raison ; les topologies mixtes,
et leurs contraintes honnêtes, sont décrites plus bas.
:::

## Deux principes avant de commencer

1. **Opt-in.** L'image Olivares AI **ne porte aucun `claude`**. Dans Docker, Olivares AI installe
   les outils d'agent dans son volume de données et les connecte via le produit quand vous les
   demandez ; en natif, le module complémentaire d'installation ci-dessous s'en charge. Si vous
   n'exécutez pas de Claude Code gouverné, rien n'est installé.
2. **Source officielle, jamais redistribuée.** Les conditions d'Anthropic n'autorisent pas la
   redistribution du binaire `claude`, donc nous **l'installons depuis la source officielle d'Anthropic,
   signée GPG** à l'installation (en natif, les dépôts apt/dnf/apk signés ; dans l'image, la
   version signée d'Anthropic, vérifiée avec la même clé), épinglée
   et avec l'auto-updater désactivé. Nous ne livrons aucun binaire tiers. Vous pouvez aussi
   **apporter le vôtre** (`claude`) et y pointer le moteur.

## Les quatre topologies en un coup d'œil

| # | Olivares AI | Claude Code | Comment le moteur le conduit | Statut |
|---|----------|-------------|----------------------------|--------|
| 1 | Docker | Docker | **Même conteneur** (l'image standard), enfant procRunner | **Recommandé** (même chemin gouverné que 2) |
| 2 | Natif | Natif | Même hôte (systemd), enfant procRunner | **Recommandé**, testé en smoke de bout en bout |
| 3 | Docker | Natif (hôte) | Inter-namespace — non gouvernable tel quel | Co-localisez plutôt (voir ci-dessous) |
| 4 | Natif | Conteneur par session (podman ou Docker) | Conteneur par session via la CLI de conteneurs | Disponible là où l'hôte a podman ou Docker |

Les deux topologies **co-localisées** (1, 2) sont le défaut sécurisé. La topologie 2 (native) est
testée de bout en bout par [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh) ;
la topologie 1 réutilise le **même** chemin procRunner gouverné, et la CI exécute la vérification
du runtime d'agents de l'image (`scripts/qualify-container-agent-runtime.sh`). La topologie 3 veut le gouverneur et le gouverné dans des espaces de noms *différents*, ce que
le moteur ne peut pas relier. La topologie 4 démarre le conteneur de la session avec la CLI de
conteneurs de l'hôte lui-même, et n'a donc besoin d'aucun accès à l'API Docker. Les deux sont
détaillées dans [Topologies mixtes](#topologies-mixtes-3-et-4).

---

## Topologie 1 — les deux dans Docker (recommandée)

Le conteneur standard du moteur exécute aussi `claude` : Olivares AI installe les outils d'agent dans
son volume de données et les connecte via le produit. Non-root, système de
fichiers racine en lecture seule — la posture du compose de base, sans seconde image ni fichier
override.

### Démarrer

Épinglez le moteur par digest et vérifiez-le d'abord :

```sh
# resolve the latest release, verify its image by digest, and start Compose with that digest
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
export OLIVARES_IMAGE="$img" &&
export OLIVARES_BIND=127.0.0.1 &&
docker compose -f deploy/compose/docker-compose.yml up -d
```

### Installer et connecter Claude Code

Depuis **Outils d’IA** dans la console, ou avec la CLI :

```sh
olivares tool install claude
olivares tool login claude
```

La commande se connecte avec un abonnement Claude. Pour un compte Anthropic Console, facturé
à l'usage, lancez `olivares tool login claude --method console`. Dans **Outils d’IA**,
**Se connecter** demande lequel des deux vous voulez.

L'outil réside dans le volume de données et la connexion appartient à votre organisation ; les
sessions n'utilisent jamais une connexion stockée dans le home du compte serveur.

---

## Topologie 2 — les deux en natif (sans Docker)

Le moteur et `claude` sur l'hôte ; systemd exécute le moteur, qui conduit `claude`. Le
workspace réside dans `/var/lib/olivares/workspaces`.

### Télécharger, vérifier, puis exécuter

Ne redirigez pas l'installateur vers un shell. Vérifiez la liste signée des sommes de
contrôle de la version, extrayez exactement le commit qu'elle nomme et lancez l'installateur
depuis cette copie. Il lit alors `install.sh` et ses fichiers d'empaquetage dans la copie,
jamais dans une branche. Le bloc s'exécute dans un sous-shell avec `set -eu` : il s'arrête à
la première étape en échec et n'atteint jamais l'installateur après une vérification
échouée.

```sh
(
set -eu
cd "$(mktemp -d)"
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}"
base="https://github.com/olivaresai/olivares/releases/download/$tag"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
curl -fsSLO "$base/release-commit.txt"
cosign verify-blob \
  --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep ' release-commit.txt$' checksums.txt | sha256sum --check
git clone https://github.com/olivaresai/olivares.git
cd olivares && git checkout --detach "$(cat ../release-commit.txt)"
OLIVARES_TOPOLOGY=native OLIVARES_VERSION="$tag" sh scripts/install-agentops.sh
)
```

Il détecte automatiquement la topologie native, installe le binaire du moteur **vérifié** (le
`install.sh` gardé par cosign), installe `claude` depuis le dépôt apt/dnf/apk signé (avec
vérification de l'empreinte de clé — ou `OLIVARES_CLAUDE_INSTALL=byo` pour ignorer), crée
l'utilisateur de service `olivares` sans login et le répertoire workspace, et dépose
l'override systemd durci + l'exemple d'environnement. Il ne démarre **pas** automatiquement un plan de
gouvernance — en exécuter un est votre décision explicite.

### Ce que l'installateur câble (et pourquoi)

- `packaging/systemd/olivares.service.d/agentops.conf` — un drop-in qui donne au
  `claude` conduit un `HOME` inscriptible pour `~/.claude` (gardé sous `/var/lib/olivares`),
  s'assure que le répertoire workspace existe, et reprend la politique de système de
  fichiers de l'unité de base : `ProtectSystem=full`, `ProtectHome=false`,
  `PrivateTmp=false` et `MemoryDenyWriteExecute=false` (le runtime `claude` compile en JIT
  et a besoin de mémoire W→X). Les répertoires personnels et `/tmp` restent visibles pour
  le moteur afin que les dossiers choisis restent accessibles ; le `claude` de chaque
  session et ses serveurs MCP stdio sont confinés par dossier avec Landlock. Toutes les
  autres directives de durcissement de l'unité de base restent en vigueur.
- `/etc/olivares/agentops.env` — la configuration du session-runtime (fichier de jeton, TTL, URL de
  base de gateway optionnelle, chemin BYO `claude` optionnel).

Ensuite, délibérément :

```sh
sudo nano /etc/olivares/agentops.env     # wire the short-lived inference token (refresher)
sudo systemctl enable --now olivares     # listens on every interface by default
```

:::note[Pourquoi il n'y a pas de service `claude` séparé]
Un démon `claude` long-running mettrait ses stdin/stdout hors de portée du moteur — et
le transport gouverné *est* le stdio. Donc le moteur lance et possède le processus `claude`
lui-même ; l'« unité runtime » est le propre service du moteur, configuré pour le rôle Operate
par le drop-in.
:::

---

## Lancer la première session gouvernée

Les mêmes étapes dans l'une ou l'autre topologie co-localisée. Authentifiez la CLI, enregistrez le
workspace partagé, lancez :

```sh
export OLIVARES_SERVER_URL=https://127.0.0.1:8443
export OLIVARES_TOKEN=<your-api-token>
export OLIVARES_TENANT=<your-tenant-id>

# 1) register the shared workspace (the session's working dir; jailed file API on top)
olivares agent workspace add /var/lib/olivares/workspaces/project-x --name project-x --mode rw --dlp off

# 2) launch a governed session over the stream-json transport
olivares agent session create --transport stream-json \
  --permission-mode acceptEdits --model opus \
  --workspace <workspace-ref> --isolation native

# 3) attach to its live, bridged I/O (lossless replay from a cursor); send input; stop
olivares agent session attach <run-ref>
olivares agent session input  <run-ref> --line '{"type":"user","message":{"role":"user","content":"…"}}'
olivares agent session stop   <run-ref>
```

`--dlp off` enregistre le dossier sans classification du contenu, qu'Olivares AI Community n'inclut pas. À partir d'Olivares AI Engineer, l'option peut être omise et le contenu lu est étiqueté.

Chaque transition (`created → launched → … → stopped`) est **ancrée dans le ledger d'audit
signé** (`olivares agent session events <run-ref>`) ; l'API de fichiers du workspace
(`olivares agent workspace files|get|put|…`) est jailée et auditée. Le contrat de reproductibilité
de tout cela est [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh),
qui fait monter le co-déploiement natif contre un faux `claude` hermétique et affirme que la
session est gouvernable de bout en bout.

:::note[`--isolation container` demande podman ou Docker sur l'hôte du moteur]
`native` est la valeur par défaut. `container` exécute la session dans un conteneur qui lui est
propre là où l'hôte a podman ou Docker (voir
[Topologie 4](#topologie-4--olivares-ai-natif-claude-dans-un-conteneur-par-session)) ; là où il n'a ni l'un ni l'autre, et pour `sandbox`, qu'aucun runner ne
fournit encore, le moteur **refuse** le lancement avec HTTP 422 (`isolation_unsupported`)
avant de créer une exécution, un répertoire de workspace ou un identifiant. Exécutez
`olivares doctor` pour voir quel runtime le moteur a trouvé.
:::

:::caution[`bypassPermissions` doit rester derrière la gouvernance]
Exécuter `claude` en headless avec un `--permission-mode` permissif (`bypassPermissions`,
`dontAsk`) est exactement le moment où vous voulez le plan de gouvernance. L'environnement à allowlist du
moteur ne fuit jamais un secret `OLIVARES_*`/`ANTHROPIC_*` vers l'agent, et le
PEP PreToolUse / le budget / le kill-switch décident de ce que la session peut réellement faire.
:::

---

## Topologies mixtes (3 et 4)

Celles-ci séparent le gouverneur et le gouverné de part et d'autre d'une frontière de conteneur. Soyez
lucide sur ce que cela coûte.

### Topologie 3 — Olivares AI dans Docker, Claude sur l'hôte

Il n'y a **aucun chemin gouverné propre** : un moteur conteneurisé ne peut pas posséder le stdio d'un
processus dans les namespaces de l'hôte, et le transport gouverné est le stdio. Atteindre un `claude`
hôte exigerait de partager le namespace PID de l'hôte et les mounts dans le conteneur du moteur
— une dé-isolation importante et délibérée qui anéantit l'intérêt de contenir le
moteur. **Co-localisez plutôt** : exécutez les deux dans l'image standard (c'est *bien* la topologie 1), ou
exécutez les deux en natif (topologie 2). C'est une limite réelle, énoncée plutôt que masquée.

### Topologie 4 — Olivares AI natif, Claude dans un conteneur par session

Chaque session s'exécute dans un tout nouveau conteneur qui lui est propre : le système de
fichiers racine est en lecture seule, aucune capability n'est conservée, aucun privilège ne
peut être gagné, et la session ne voit que son workspace, le répertoire de compte de l'outil
et le programme de l'outil, montés depuis l'hôte. Le moteur le démarre avec la CLI de
conteneurs de l'hôte (`podman run` ou `docker run`) et relie son stdio exactement comme pour
un processus enfant natif. Le moteur n'a besoin d'aucun socket Docker ni d'aucun privilège
supplémentaire : il exécute la CLI sous son propre utilisateur, ce qui est sans root
(rootless) avec podman.

```bash
olivares session start . --isolation container
```

**Le runtime.** Le moteur utilise podman lorsqu'il est installé, et Docker sinon ; podman est
ce que fournissent AlmaLinux et RHEL 10. `OLIVARES_SESSION_CONTAINER_RUNTIME` impose `podman`
ou `docker`, ou désactive (`off`) l'isolation par conteneur. Pour utiliser Docker CE sur un
Olivares AI Server, installez-le depuis le dépôt officiel de Docker pour votre distribution,
supprimez `podman-docker` (il possède la commande `docker`) et définissez
`OLIVARES_SESSION_CONTAINER_RUNTIME=docker`. Redémarrez le moteur ; `olivares doctor` affiche
le runtime qu'il a trouvé.

**podman rootless avec une installation par paquet.** Le service du paquet a `NoNewPrivileges=true` : podman
rootless ne peut pas préparer son espace de noms utilisateur depuis ce service. Gardez ce réglage, qui protège
le serveur, et activez une fois le service podman du compte `olivares`. Le moteur le trouve et démarre ses
conteneurs par son intermédiaire, sous le même compte :

```bash
sudo systemctl --user -M olivares@ enable --now podman.socket
```

Tant que ce service est arrêté, podman répond `cannot set user namespace` et la session en conteneur ne démarre
pas. Les sessions natives ne sont pas concernées. Un Olivares AI Server est livré avec podman déjà configuré.

**Où démarrent les sessions en conteneur.** Le premier processus du conteneur est le programme
du moteur lui-même : il vérifie que chaque dossier monté dans le conteneur est le dossier que
le moteur a contrôlé (le même périphérique et le même inode), et ne démarre l'outil qu'ensuite.
Cela demande un runtime qui exécute le conteneur sur le noyau Linux du moteur, sous
l'utilisateur du moteur : podman, rootless ou rootful, ou Docker Engine. Là où le contrôle ne
peut pas être fait, le moteur refuse la session et nomme le runtime : un runtime dans une
machine virtuelle (Docker Desktop, podman machine), un moteur qui ne tourne pas sous Linux, ou
un utilisateur de conteneur autre que celui du moteur (Docker rootless, Docker avec
`userns-remap`). Un dossier dont le nom menait ailleurs lors de la création du conteneur est
refusé avec HTTP 409 et enregistré dans le registre d'audit.

**L'image.** `OLIVARES_SESSION_CONTAINER_IMAGE` la désigne. L'image par défaut,
`localhost/olivares-session:latest`, est construite à partir de
`packaging/container/session/Containerfile` : un shell, `git`, `ssh`, `curl`, `jq` et `rg` sur
Debian 13, et rien de l'outil ni de ses réglages, que l'hôte monte. Les paquets installent la
recette ; construisez l'image une fois, depuis le paquet ou depuis une copie du code source
(`docker build` accepte les mêmes arguments). Depuis le paquet :

```bash
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

**Si vous avez installé podman après Olivares AI,** redémarrez une fois le gestionnaire utilisateur du compte `olivares` avant de construire l'image. Sinon, la construction s'arrête à sa première étape `RUN` et podman avertit avec `couldn't determine address of session bus`. Les sessions s'exécutent sous ce gestionnaire : faites-le quand aucune session n'est en cours. Un redémarrage du serveur a le même effet.

```bash
sudo systemctl restart "user@$(id -u olivares).service"
```

Depuis une copie du code source :

```bash
podman build -f packaging/container/session/Containerfile -t localhost/olivares-session:latest packaging/container/session
```

Les stockages d'images appartiennent à un utilisateur : construisez l'image sous l'utilisateur
qui exécute le moteur, et exécutez `olivares doctor` sous cet utilisateur pour la vérifier.
Tant que l'image manque, `olivares doctor` l'indique, la disponibilité du lancement de session
signale `container_image_missing`, et un lancement en conteneur est refusé avec HTTP 422 avant
que quoi que ce soit démarre. Nommez votre propre image avec le préfixe `localhost/` pour
qu'elle soit vérifiée ; une image nommée autrement est récupérée par le runtime à la première
utilisation et n'est pas vérifiée. Votre propre image doit être compatible avec le programme de
l'outil de l'hôte, qui y est monté, et contenir ce que l'outil appelle : un shell et `git`.

**Rootless et étiquettes.** podman s'exécute sans root lorsque le moteur s'exécute sous un
utilisateur autre que root, ce qui est la façon dont l'utilisateur de service d'un serveur le
lance. Un moteur qui s'exécute en root obtient des conteneurs rootful, comme il obtient des
sessions root. Sur un hôte qui applique SELinux, les montages de la session portent
l'étiquette `z`, qui change définitivement l'étiquette du dossier et du répertoire de compte,
et un gros dossier met du temps à être ré-étiqueté.

**Gouvernance et réseau.** Un serveur qui gouverne les appels d'outil avec des hooks (le
défaut) les garde dans le conteneur. Le programme du hook et les réglages de l'exécution sont
montés en lecture seule, les managed settings de Claude Code de l'hôte sont montés là où le
conteneur les lit (`/etc/claude-code`), et un hook qui ne peut pas s'exécuter dans l'image
(autre architecture, pas de `/bin/sh`) bloque l'appel d'outil au lieu de le laisser passer.
Les hooks appellent le moteur sur son adresse de loopback. Une session liée à un fournisseur
dans Fournisseurs, y compris un point de terminaison Ollama local, l'atteint par un proxy côté
moteur qui garde la clé de l'organisation et ne l'ajoute qu'aux requêtes vers le point de
terminaison lié ; des relais de loopback transportent les requêtes de fournisseur et de hook.
S'ils ne peuvent pas être mis en place, la session ne démarre pas. Lié ou non, le conteneur
garde le réseau propre à son runtime, y compris sur les hôtes SELinux : un programme de la
session peut se connecter directement, sans ce proxy, au réseau de votre organisation et à
Internet, mais jamais au loopback de ce serveur. Limitez ses autres destinations, y compris
les adresses de métadonnées de votre cloud, dans le pare-feu du serveur, et laissez le port 53
ouvert à une adresse que le serveur utilise aussi comme résolveur DNS.

**Exigences de l'image.** Un outil qui est un seul fichier de programme fonctionne ; un outil
qui a besoin de son propre répertoire à côté, ou d'un runtime comme Node, a besoin d'une image
qui le contient. L'image a besoin de `/bin/sh`, de `git` et de ce que l'outil appelle. Les
skills assignés et les worktrees git demandent l'isolation native. La co-localisation, l'image
standard, reste le défaut.

---

## Posture de sécurité (toutes topologies)

- **Ports publiés.** Docker Compose publie HTTPS et gRPC sur toutes les interfaces de
  l’hôte (`0.0.0.0`) par défaut. Définissez `OLIVARES_BIND=127.0.0.1`, comme dans la
  commande ci-dessus, pour les limiter à cet hôte. Le moteur écoute sur `0.0.0.0`
  dans le conteneur ; le mappage des ports de l’hôte contrôle l’exposition. Les
  listeners natifs/systemd écoutent aussi sur toutes les interfaces par défaut ;
  configurez leurs adresses d’écoute pour limiter l’accès.
- **Non-root, moindre privilège.** uid/gid 65532, système de fichiers racine en lecture seule, `cap_drop:
  ALL`, `no-new-privileges` (Docker) / les directives `Protect*`/`Restrict*` du noyau et
  des espaces de noms, avec les répertoires personnels et `/tmp` visibles, W^X autorisé et
  chaque session confinée à son dossier par Landlock (systemd).
- **Environnement à données minimales, à allowlist.** Le `claude` enfant n'hérite que d'une allowlist
  explicite (PATH, HOME, locale…) plus le jeton d'inférence en mémoire — **aucune** clé de signature
  `OLIVARES_*`, **aucun** `ANTHROPIC_*`/`CLAUDE_CODE_*` ambiant qui pourrait masquer le
  credential émis.
- **Chaîne d'approvisionnement vérifiée.** Le moteur est signé par cosign (vérifiez-le / épinglez par
  digest) ; `claude` s'installe depuis les dépôts signés d'Anthropic avec l'empreinte de clé épinglée.
  L'installateur **refuse d'exécuter un moteur non vérifié**, sans contournement de vérification.
- **Audit ancré.** Chaque transition de cycle de vie et chaque mutation de workspace est scellée dans
  le ledger signé et hash-chaîné par `PayloadHash` — les octets des fichiers et le contenu
  des frames ne sont jamais persistés.

## Voir aussi

- [Connecter Claude Code](/fr/how-to/connect-claude-code/) — le chemin d'observation coopérative.
- [Sécurité et durcissement](/fr/how-to/security-hardening/) — la posture de référence du moteur.
- [Vérifier une version](/fr/how-to/verify-a-release/) — vérification cosign / SBOM / SLSA.
- [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification) — la matrice d'installation.
