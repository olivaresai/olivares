---
title: Héberger Olivares AI soi-même
description: >-
  Faites tourner Olivares AI vous-même (binaire unique, Docker Compose ou Kubernetes)
  avec des valeurs par défaut sûres : aucun identifiant par défaut, un jeton d'amorçage
  à usage unique, TLS activé et aucune télémétrie obligatoire.
---

> Les paquets de déploiement sont fournis par le canal Olivares AI Business ; leur publication n’est pas vérifiée ici. Vérifiez le paquet du chart et son éditeur selon les instructions du canal avant d’utiliser le chart local. L’exemple de manifeste utilise un fichier Olivares AI Business nommé `business-install.yaml`. L’installation isolée nécessite Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Les artefacts publiés d’Olivares AI <!-- release -->`1.0.7`<!-- /release --> sont signés avec cosign / Sigstore et accompagnés d’attestations SBOM et SLSA. Vérifiez chaque artefact téléchargé avant exécution.

Olivares AI est conçu **avant tout pour l'auto-hébergement**. Tout le produit tient dans un seul
binaire statique avec l'interface web intégrée : le déploiement le plus simple est donc un seul
fichier. Compose et Kubernetes servent pour plusieurs nœuds et la production. Tous les chemins
ont les mêmes valeurs par défaut sûres : aucun identifiant par défaut, un jeton d'amorçage à
usage unique et TLS activé.

Il n'y a pas de télémétrie obligatoire. Olivares AI Community n'appelle jamais Olivares AI. Olivares AI Engineer et Olivares AI Business achetés en ligne appellent `licenses.olivares.ai` pour activer la licence et renouveler son bail de 72 heures. Un contrat Olivares AI Enterprise peut inclure une licence que le serveur vérifie lui-même, sans cet appel. Tout le reste de ce qui quitte votre réseau, c'est vous qui le configurez ou le lancez : les appels à vos API de modèles, les sorties SIEM et webhook, un fournisseur externe d'embeddings, `olivares upgrade`.

Ce guide est la **page de décision** du déploiement — les options et leurs valeurs par défaut
sécurisées d'un coup d'œil. Pour l'installation pas à pas de chaque scénario, les tutoriels de
prise en main parcourent chaque chemin de bout en bout :
[nœud unique (systemd)](/fr/tutorials/getting-started/single-node/) ·
[Docker Compose](/fr/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/fr/tutorials/getting-started/kubernetes/) ·
[air-gapped](/fr/tutorials/getting-started/air-gapped/). Pour vérifier d'abord les artefacts
cryptographiquement, voir [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/) ;
pour les sites déconnectés, voir
[Installer dans un environnement air-gapped](/how-to/air-gap-install/).

**Distribution des événements NATS :** Le pont Core NATS et NATS JetStream nécessitent Olivares AI Business Identity & Scale. Olivares AI Community distribue les événements dans le processus.

## Valeurs par défaut sécurisées (tous les chemins)

| Valeur par défaut | Comportement |
|---|---|
| **Identifiants** | aucun. Au premier démarrage, un **jeton d'amorçage à usage unique** (`olst_…`) est affiché ; vous créez le premier administrateur avec lui. |
| **TLS** | activé par défaut. `--insecure` (texte en clair) est réservé au développement en local. |
| **Liaison** | **toutes les interfaces** (`:8443`, `:8444`) par défaut : c'est un serveur. Utilisez `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` pour le restreindre à cet hôte. |
| **Licence** | Dans le binaire ouvert (AGPL), la licence est validée **hors ligne** (Ed25519) et sert uniquement d'attestation. elle ne conditionne ni ne dégrade jamais le produit ouvert, et cela ne change pas. Olivares AI Business inclut Regulated Operations, AI Runtime Security, Compliance Packs et Identity & Scale dans un seul abonnement. Les clients peuvent activer ou désactiver chaque famille. Olivares AI Engineer et Olivares AI Business utilisent le même binaire sous licence. Le reste du code commercial est privé. |
| **Télémétrie de retour** | désactivée. Avec Olivares AI Engineer ou Olivares AI Business acheté en ligne, le serveur renouvelle sa licence auprès de `licenses.olivares.ai` au cours de la première minute environ après chaque démarrage. |

## Dépôt de paquets (recommandé)

Sur un serveur Linux, installez Olivares AI depuis le dépôt de paquets signé
(`https://packages.olivares.ai`, empreinte OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`). Voir
[Installer depuis un paquet](/fr/how-to/install-from-packages/) pour Alpine, les
téléchargements directs de paquets et les règles de pare-feu.

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Exécutez la commande dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`).

## Option 1 — binaire unique

Compilez l'unique artefact statique (magasin SQLite en Go pur, donc aucune chaîne d'outils C) et lancez-le :

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

Au premier démarrage, le moteur affiche la bannière d'amorçage :

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

Créez le premier administrateur, puis connectez-vous :

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

Le répertoire de données contient la base SQLite, la clé de signature de l'audit et le matériel
TLS — sauvegardez-le et protégez-le.

### Utiliser le certificat de la société

Un navigateur fait confiance au serveur après qu’une personne a installé l’autorité propre du serveur depuis `https://<nom>:8443/trust`, ou tout de suite quand le serveur sert le certificat de la société. Pour servir le certificat de la société :

1. Enregistrez l’adresse du serveur dans **Paramètres › Adresse du serveur**. Le certificat doit la nommer.
2. Dans **Certificat**, collez ou choisissez la chaîne de certificats (d’abord le certificat du serveur, puis les certificats intermédiaires, PEM), et choisissez le fichier de sa clé privée (PEM, sans phrase secrète). La page n’affiche jamais la clé : elle nomme le fichier, sa taille et l’algorithme de la clé, par exemple « Clé RSA, 2048 bits ». Un fichier qui contient la chaîne et la clé ensemble va dans le champ de la chaîne, et la page en retire la clé.
3. Sélectionnez **Téléverser et utiliser**. Le serveur en marche sert le certificat tout de suite. Il ne redémarre pas.

Dans un terminal, `olivares certificate upload --cert chain.pem --key server-key.pem` fait la même chose, et `olivares certificate show` affiche le certificat en service.

Un changement exige la vérification supplémentaire pour les actions d’administration (totp ou clé d’accès), et le journal d’audit l’enregistre. Le serveur refuse une clé qui ne correspond pas au certificat, une clé plus faible que RSA 2048 ou ECDSA P-256, un certificat expiré ou qui ne nomme pas l’adresse du serveur, et une chaîne qui n’atteint pas d’autorité. Un téléversement refusé ne change rien. Convertissez d’abord un fichier `.pfx` ou `.p12` en PEM : `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` et `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`.

Le serveur écrit la clé là où il garde sa propre clé TLS : `tls.key` dans le répertoire de données, lisible seulement par le compte du serveur. Aucune route ne la renvoie. Tant que le certificat de la société est en service, le serveur garde sa propre paire sous `tls.crt.local` et `tls.key.local`. **Utiliser l’autorité propre du serveur** (ou `olivares certificate revert --yes`) remet cette paire en place. Chaque certificat qu’un téléversement remplace ou qu’un retour retire est gardé sous `tls.crt.operator-<UTC>` et `tls.key.operator-<UTC>`. Le serveur garde les trois paires les plus récentes et supprime les plus anciennes. Supprimez-les à la main quand vous n’en avez plus besoin.

### Répertoire de données personnalisé (`layout: custom`)

La disposition native par défaut est `/var/lib/olivares`. L’adaptateur de service
signé (`install.sh --data-dir`, `scripts/install-service.sh`) admet un répertoire
de données **personnalisé** par **forme**, pas par liste d’autorisation. Le
manifeste de propriété enregistre `"layout": "custom"`
(`INSTALL.md`).

SDD 04 §6 : chaque champ configurable déclare propriétaire, schéma, sources
acceptées et validateur. Ici l’adaptateur possède le répertoire dédié ; l’opérateur
possède le parent. Ce sont les chaînes de refus de l’adaptateur lui-même
(`scripts/install-service.sh`) :

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` applique la même règle à deux niveaux pour `OLIVARES_DATA_DIR` :
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`. Il honore `OLIVARES_DATA_DIR` et un `OLIVARES_WORKSPACE_DIR`
choisi explicitement.

L'unité rend le répertoire comme `ReadWritePaths=<data-dir>`. Elle fixe
`ProtectHome=false` et `PrivateTmp=false` : un répertoire sous `/home`, `/root`,
`/run/user`, `/tmp` ou `/var/tmp` n'a donc besoin d'aucun montage supplémentaire.
L'installateur avertit que `/tmp` et `/var/tmp` peuvent être vidés au démarrage ou par
un minuteur.

`olivares uninstall` n’admet ce répertoire personnalisé que lorsque l’unité à son
chemin indexé exécute le moteur avec lui, ou lorsqu’un preserve a déjà laissé un
témoin de désinstallation à côté de la configuration du service. Diagnostiquez
la disposition AgentOps enregistrée avec `olivares doctor` — voir
[Dépannage](/fr/how-to/troubleshooting/#agentops-layout-check).

Pour les installations par paquet, la valeur par défaut reste `/var/lib/olivares`.
Voir [Installer depuis un paquet](/fr/how-to/install-from-packages/). Sous macOS, voir
[Installer avec Homebrew](/fr/how-to/install-from-homebrew/).

## Option 2 — Docker Compose (nœud unique, SQLite)

Le dépôt fournit une pile Compose :

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

La ligne `printf` enregistre une fois dans `deploy/compose/.env` l'adresse que l'on ouvre depuis d'autres machines : le nom complet de cet hôte donné par `hostname -f`. Dans le conteneur, le serveur ne voit que le nom du conteneur lui-même : son certificat, l'adresse qu'il affiche et ses passkeys suivent donc `OLIVARES_PUBLIC_URL`. Si l'on joint le serveur par un autre nom, modifiez cette ligne de `deploy/compose/.env` avant `up`.

Pour un backend Postgres multi-tenant, définissez les mots de passe et superposez la surcharge
Postgres :

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[Sur quelles interfaces de l'hôte les ports écoutent]
La commande par défaut du conteneur se lie à `0.0.0.0` *à l'intérieur du conteneur* ; le
mappage des ports côté hôte décide qui l'atteint. La pile Compose publie les ports 8443 et
8444 sur toutes les interfaces de l'hôte par défaut : définissez `OLIVARES_BIND=127.0.0.1`
dans `deploy/compose/.env` pour les garder sur l'hôte lui-même. Pour un seul conteneur sans
Compose, suivez la recette `docker run` durcie de [Déployer avec Docker](/fr/how-to/docker-deployment/).
Si un reverse proxy dans un conteneur termine TLS, utilisez `docker-compose.proxy.yml`, qui ne publie
aucun port : [Le proxy s'exécute dans un conteneur](/fr/how-to/docker-deployment/#le-proxy-sexécute-dans-un-conteneur).
:::

## Option 3 — Kubernetes (Helm)

Les paquets de déploiement sont fournis par le canal Olivares AI Business ; leur publication n’est pas vérifiée ici. Vérifiez le paquet du chart et son éditeur selon les instructions du canal avant d’utiliser le chart local. L’exemple de manifeste utilise un fichier Olivares AI Business nommé `business-install.yaml`. L’installation isolée nécessite Olivares AI Enterprise.

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## Choisir une topologie

| Topologie | Quand | Magasin | Bus d'événements |
|---|---|---|---|
| **Binaire unique** | nœud unique, labo, petit estate, air-gap | SQLite (embarqué) | en cours de processus |
| **Distribuée** | multi-hôte, mise à l'échelle, multi-tenant | Postgres + RLS | en cours de processus + **pont NATS** (`OLIVARES_BUS_CONFIG`; la livraison inter-nœuds est honnêtement au-plus-une-fois) |
| **Air-gapped** | aucune sortie réseau autorisée | SQLite ou Postgres | en cours de processus (pont NATS optionnel à l'intérieur du périmètre) |

Le **plan de données (collecteurs) tourne toujours sur votre infrastructure** — le serveur est
la seule chose dont vous choisissez l'hébergement. La
[vue d'ensemble de l'architecture](/fr/explanation/architecture/overview/) explique les compromis.

## Connecter de vraies sources

Une installation fraîche a un estate vide. Câblez de vraies sources (pgAudit de Postgres, CloudTrail,
OpenTelemetry depuis les agents, eBPF) pour que l'access map se peuple — voir
[connecter une source](/fr/how-to/connect-a-source/) et
[connecter Claude Code](/fr/how-to/connect-claude-code/). Pour la surface de configuration, voir la
[référence de configuration](/fr/reference/configuration/).
