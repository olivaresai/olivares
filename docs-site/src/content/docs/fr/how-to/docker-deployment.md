---
title: Déployer avec Docker
description: >-
  Récupérez et vérifiez l'image depuis Docker Hub, puis exécutez Olivares AI
  en production avec Docker — SQLite mono-nœud durci, Postgres multi-locataire,
  sauvegardes DR planifiées, terminaison TLS par reverse-proxy, mises à niveau et
  épinglage par digest.
---

> Les paquets de déploiement sont fournis par le canal Olivares AI Business ; leur publication n’est pas vérifiée ici. Vérifiez le paquet du chart et son éditeur selon les instructions du canal avant d’utiliser le chart local. L’exemple de manifeste utilise un fichier Olivares AI Business nommé `business-install.yaml`. L’installation isolée nécessite Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


Ce guide s'adresse aux ingénieurs et SRE qui mettent Olivares AI en
production avec Docker. Tout le produit est une unique image — le moteur
avec l'interface web embarquée — de sorte qu'un seul hôte peut exécuter la topologie
SQLite sans dépendance externe, et un override Postgres vous donne la topologie
multi-locataire quand vous en avez besoin. Les images de conteneur reposent sur AlmaLinux 10, le système
d'Olivares AI Server (avec Node.js 24 pour les outils d'agent), et s'exécutent en tant qu'utilisateur
non root. Sur amd64, l'image demande un processeur x86-64-v2, ce qu'est tout processeur 64 bits Intel
ou AMD depuis 2009 environ ; les processeurs plus anciens et les modèles de processeur qemu64 et kvm64
des machines virtuelles ne sont pas pris en charge : donnez à une machine virtuelle le modèle de
processeur de l'hôte ou x86-64-v2. Démarré sur un processeur qui ne l'a pas, le conteneur dit pourquoi
et s'arrête. Chaque chemin conserve les mêmes valeurs
par défaut sécurisées : aucune crédential par défaut, un token de configuration à
usage unique et TLS activé par défaut. Le port de l'hôte est publié sur toutes les
interfaces, car c'est un serveur — restreignez-le délibérément, comme ci-dessous.

:::note[Images de conteneur publiées]
Les images de conteneur Olivares AI ainsi que leurs signatures et sommes de contrôle sont publiées sur Docker Hub et GHCR pour chaque release. Vérifiez chaque condensat avant utilisation en production.
:::

Pour la vue page-de-décision de toutes les options de déploiement et de leurs valeurs
par défaut, voir [Auto-héberger Olivares AI](/fr/how-to/self-hosting/). Pour les
sites déconnectés, voir [Installer dans un environnement air-gapped](/how-to/air-gap-install/) ;
pour le scale-out, voir le chemin Kubernetes/Helm ci-dessous.

## 1. Récupérer et vérifier l'image

Le pull de conteneur primaire est **Docker Hub** :

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

Le même contenu est également publié sur `ghcr.io/olivaresai/olivares` — identique par
digest, utilisé comme sauvegarde et comme registre de build. Docker Hub applique une limite
de débit aux pulls **anonymes** ; ghcr.io n'impose aucune limite sur les pulls anonymes
d'images publiques — `docker login` ou la coordonnée ghcr.io est donc la porte de sortie si un
nœud de CI ou une flotte importante atteint le plafond. Les tags ne portent
**aucun `v` initial** : `:<version>` épingle une release et `:latest` flotte sur les deux
registres publics (`linux/amd64`, `linux/arm64`). Les images conteneur durcies FIPS 140-3
et STIG sont distribuées via `licenses.olivares.ai` sous forme d'archives signées pour
`docker load` (`linux/amd64` uniquement) plutôt que par des tags de registre public.

Olivares AI s'exécute sur vos hôtes, donc vérifiez avant d'exécuter. La
signature est **keyless** (Sigstore) contre l'identité GitHub Actions du projet, et
fonctionne de manière identique contre l'un ou l'autre registre — les signatures et
attestations sont copiées vers Docker Hub par `cosign copy`, donc le digest est le
même :

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ crane digest "$IMAGE:$tag" >/dev/null || IMAGE=ghcr.io/olivaresai/olivares; } &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

La chaîne complète — signature des checksums, SBOM, OpenVEX, provenance SLSA — est
dans [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/). Une fois
vérifié, déployez par le **digest** que vous avez vérifié, jamais par un tag mutable
(voir [§8](#8-épingler-par-digest-pour-la-production)).

## 2. Mono-nœud, SQLite

### Avec `docker run` (durci)

La commande par défaut de l'image se lie à `0.0.0.0` **à l'intérieur du conteneur**
pour que vous puissiez la placer derrière un ingress ; le mapping de port côté hôte
ci-dessous décide de l'exposition : il publie sur toutes les interfaces de l'hôte — utilisez
`-p 127.0.0.1:8443:8443` pour garder la console sur l'hôte. Exécutez-la en non-root, en lecture seule,
avec toutes les capabilities retirées :

```bash
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares \
  --hostname olivares \
  --user 65532:65532 \
  --read-only \
  --tmpfs /tmp \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  -p 8443:8443 \
  -p 8444:8444 \
  "$img" \
  serve \
    --listen=0.0.0.0:8443 \
    --grpc-listen=0.0.0.0:8444 \
    --data-dir=/var/lib/olivares \
    --checkpoint-interval=1h
```

Le bloc vérifie avec cosign le digest que vous venez de télécharger et s'arrête si la vérification échoue (cosign doit être installé). Il lance ensuite l'image par ce digest, et non par le tag.

| Flag | Pourquoi |
|---|---|
| `--user 65532:65532` | exécuter sous l'UID non-root `nonroot` intégré à l'image |
| `--read-only` | le système de fichiers racine est immuable ; seuls le volume de données et `/tmp` sont accessibles en écriture |
| `--tmpfs /tmp` | un tmpfs scratch accessible en écriture, requis car le rootfs est en lecture seule |
| `--cap-drop ALL` | le moteur n'a besoin d'aucune capability Linux |
| `--security-opt no-new-privileges` | bloquer l'escalade de privilèges via les binaires setuid |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | le profil seccomp des sessions, lu dans l'image par la première commande : celui de Docker par défaut plus les espaces de noms utilisateur, réseau, montage, PID et IPC où une session confine son outil (là où Docker utilise AppArmor, comme sur Debian et Ubuntu, `$apparmor` sélectionne aussi le profil AppArmor des sessions que le bloc charge) |
| `--security-opt systempaths=unconfined` | sur un serveur de deux personnes ou plus, une session monte un `/proc` qui lui est propre, ce que le noyau refuse tant que Docker couvre des entrées du `/proc` du conteneur ; sans cette option, une telle session ne démarre pas et le refus nomme l'option. Le profil AppArmor des sessions refuse les chemins que Docker cesse de couvrir ([ce qui a été mesuré](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)) |
| `--device /dev/net/tun` | le périphérique TUN dont la route d’une session vers votre réseau a besoin (pasta, dans l’image, donne à chaque session un réseau à elle) ; sans lui, une session n’atteint que HTTP et HTTPS par son proxy, et Git par SSH ou une base de données de votre réseau ne répondent pas |
| `-v olivares-data:/var/lib/olivares` | persister le répertoire de données (voir [§5](#5-notes-dexploitation)) |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` est l'adresse que l'on ouvre depuis d'autres machines. Dans le conteneur, le serveur ne voit que le nom et les adresses du conteneur lui-même : son certificat, l'adresse qu'il affiche et ses passkeys suivent donc ce réglage. `hostname -f` donne le nom complet de cet hôte. Si l'on joint le serveur par un autre nom, mettez ce nom, avec le port que publie le premier `-p`. |
| `-p 8443:8443` | publier HTTPS (REST + interface web) sur **toutes les interfaces de l'hôte** |
| `-p 8444:8444` | publier gRPC (ingestion et API gRPC) sur toutes les interfaces de l'hôte |

Lisez le token de configuration à usage unique dans les logs et créez le premier
administrateur :

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` accepte le certificat auto-signé que le moteur génère au premier démarrage ;
remplacez-le par un vrai certificat via un reverse proxy ([§6](#6-reverse-proxy--terminaison-tls))
ou votre propre matériel TLS. Le token est affiché **une seule fois** et est à usage
unique.

### Avec Docker Compose

Le dépôt fournit une stack Compose qui câble le volume, les ports publiés et
les mêmes flags de durcissement que ci-dessus :

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Where the console answers, and whether first setup is still pending:
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# Read the one-time first-boot setup token:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# What is running, and how to stop it. Every command needs the -f: this file lives in
# deploy/compose/, so a bare `docker compose ps` answers "no configuration file provided".
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down

# Then open https://localhost:8443 (self-signed TLS by default)
```

La ligne `printf` enregistre une fois dans `deploy/compose/.env` l'adresse que l'on ouvre depuis d'autres machines : le nom complet de cet hôte donné par `hostname -f`. Dans le conteneur, le serveur ne voit que le nom du conteneur lui-même : son certificat, l'adresse qu'il affiche et ses passkeys suivent donc `OLIVARES_PUBLIC_URL`. Si l'on joint le serveur par un autre nom, modifiez cette ligne de `deploy/compose/.env` avant `up`.

Le fichier de base met par défaut l'image sur le tag de cette release sur `docker.io/olivaresai/olivares` (Docker Hub) ;
pour un déploiement de production vérifiable, définissez `OLIVARES_IMAGE` dans
`deploy/compose/.env` à une référence épinglée par digest (voir
[§8](#8-épingler-par-digest-pour-la-production)). Les données persistent dans le volume
`olivares-data`.

### Choisir le token de configuration

Le serveur crée le token à usage unique et l'affiche dans ses logs. Vous pouvez aussi le choisir
vous-même, par exemple sur une plateforme qui génère des valeurs et les affiche dans son formulaire.
Mettez au moins 32 caractères aléatoires (`openssl rand -hex 32` en affiche 64) dans l'un de ces
réglages :

| Réglage | Usage |
|---|---|
| `OLIVARES_SETUP_TOKEN` | Le token lui-même. Avec Compose, définissez-le dans `deploy/compose/.env`. Une personne qui administre Docker peut le lire avec `docker inspect`. |
| `OLIVARES_SETUP_TOKEN_FILE` | Le chemin, dans le conteneur, d'un fichier qui contient le token, comme un secret Compose ou Kubernetes. L'UID `65532` doit pouvoir le lire. |

Le serveur n'affiche alors aucun token : ses logs nomment le réglage. Il refuse de démarrer avec un
token court ou facile à deviner, et ne lit plus le réglage dès que le premier compte existe.

### Si les terminaux et les sessions d'outils ne démarrent pas

Un conteneur sans les profils de session sert la console, mais refuse les terminaux et les sessions
d'outils. Le refus, les premières étapes de la console et la page **Personnes** nomment l'option qui
manque.

| Ce qui manque | Ce que vous voyez |
|---|---|
| le profil seccomp des sessions | Aucune session ne démarre : `operation not permitted`. |
| le profil AppArmor des sessions, là où Docker utilise AppArmor | Les sessions d'une seule personne démarrent, et aucune ne démarre quand le serveur a une deuxième personne. Avec Docker antérieur à 29.5 sur Debian 13, aucune session ne démarre. |
| `systempaths=unconfined` | Aucune session ne démarre quand le serveur a une deuxième personne. |

Recréez le conteneur avec le bloc ci-dessus ; le volume de données conserve ce que détient le
serveur. Une plateforme qui crée le conteneur à partir d'un modèle ne peut pas charger un profil
AppArmor : chargez-le une fois sur l'hôte, avec les commandes du bloc.

## 3. Postgres multi-locataire

Pour la topologie multi-locataire, superposez l'override Postgres au-dessus du fichier
de base. Définissez d'abord trois mots de passe distincts, en utilisant uniquement
`A-Z a-z 0-9 . _ ~ -` pour cette démo Compose, puis montez la stack :

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

L'override monte `postgres:16-alpine`, provisionne le rôle **moindre-privilège**
`olivares_app` et la base `olivares` à la première initialisation (en exécutant le
`deploy/postgres/01-app-role.sql` canonique via `initdb/10-app-role.sh`), et pointe le
moteur vers ce rôle non-superutilisateur avec `--engine=postgres`. Cela rend le filet
de sécurité FORCE-RLS par locataire réel : le moteur **refuse de démarrer** contre un
rôle superutilisateur/`BYPASSRLS`.

L'override provisionne aussi `olivares_admin`, un rôle distinct
`NOSUPERUSER BYPASSRLS` avec un accès en lecture seule aux tables du moteur.
Le moteur l'utilise via `--admin-dsn` pour les lectures entre locataires,
y compris lors de la configuration initiale.

:::caution[`sslmode=disable` est réservé à la démo intra-réseau]
Le DSN de l'override utilise `sslmode=disable` car les deux conteneurs partagent un
réseau Docker. **La production utilise TLS avec `sslmode=verify-full`.** Pour un
déploiement durci, préférez le chart Helm avec un Secret DSN et un Postgres managé (ou
le vôtre) — voir [§8](#8-épingler-par-digest-pour-la-production).
:::

## 4. Sauvegardes de reprise après sinistre

Le profil de backup produit des bundles DR planifiés et sûrs pour la continuité du
ledger : le snapshot du store plus les clés de signature, chiffrés sous votre KEK, avec
un manifeste des pointes de chaîne par locataire.

Conservez la phrase secrète dans un fichier privé hors du dépôt et de l'image,
et gardez une copie en lieu sûr hors de cet hôte : sans elle, aucun bundle ne
peut être restauré. Donnez au conteneur de sauvegarde un accès en lecture seule
à ce fichier (l'image s'exécute avec l'UID `65532`) :

```bash
sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-dr
sudo install -o 65532 -g 65532 -m 0400 /path/to/private-passphrase /srv/olivares-dr/dr-pass

BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

Le job partage le volume de données du moteur, écrit le bundle vers le volume
`olivares-backups` et laisse la rétention à l'hôte :
purgez les anciens bundles avec un cron de l'hôte
(`find <backups> -name '*.drbundle' -mtime +14 -delete`). Encapsulez l'exécution dans
un cron de l'hôte pour un RPO planifié et **mirorisez le volume `olivares-backups`
hors site** — une sauvegarde sur le même hôte n'est pas une reprise après sinistre.
Restaurez et vérifiez avec :

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

La procédure complète RPO/RTO, custody de clés et exercice DR vit avec le runbook DR du
dépôt ; la présentation de plus haut niveau est [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).

## 5. Notes d'exploitation

**Santé.** Le contrôle de santé de l'image exécute `olivares readyz` : `docker ps` et votre plateforme
affichent donc `healthy` quand le moteur est prêt. Le moteur répond aussi à `/livez` et `/readyz` sur
le port HTTPS, pour une sonde depuis l'hôte ou votre orchestrateur :

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

La joignabilité de `/readyz` est le signal de disponibilité — câblez-le dans votre
supervision externe (voir [Superviser avec Prometheus](/fr/how-to/monitor-with-prometheus/)).

**Le token de configuration n'apparaît qu'une fois, dans les logs**, sauf si vous l'avez choisi
([§2](#choisir-le-token-de-configuration)). Le premier
démarrage imprime un token `olst_…` à usage unique dans la sortie du conteneur.
Capturez-le avec `docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` (ou l'équivalent
Compose) avant que le buffer ne tourne ; il est consommé quand vous créez le premier
administrateur.

**Sauvegardez le répertoire de données.** `/var/lib/olivares` (le volume
`olivares-data`) contient le **store SQLite, la clé de signature d'audit et le matériel
TLS**. Le perdre fait perdre l'identité de signature du ledger et casse la continuité
de l'audit, donc protégez et sauvegardez le volume — utilisez le profil DR de
[§4](#4-sauvegardes-de-reprise-après-sinistre), pas une copie ad hoc d'un store en activité.

### Servir la console sur le port 443

La console écoute sur 8443 dans le conteneur ; la correspondance de l'hôte décide du port que les personnes
atteignent. Publiez 443 vers elle et déclarez l'adresse sans port, pour que la bannière de démarrage, le
certificat et le nom de la relying party des passkeys indiquent 443 :

- `docker run` : ajoutez `-p 443:8443` (ou remplacez `-p 8443:8443` par celui-ci) et `-e OLIVARES_PUBLIC_URL=https://olivares.example.com`.
- Compose : ajoutez `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"` sous `ports:` dans un fichier d'override
  et définissez `OLIVARES_PUBLIC_URL` dans `.env` (`deploy/compose/README.md`, « Serve the console on port 443 »).

C'est le démon Docker qui ouvre le port de l'hôte, donc `--cap-drop ALL` reste. Le réglage du port de la console
(Paramètres › Adresse du serveur, `olivares port set`) ne s'applique pas dans un conteneur : il répond
`port_set_by_deployment` avec la consigne de changer la correspondance, car déplacer le port à l'intérieur
laisserait la correspondance pointer dans le vide. Un port enregistré avant (un volume de données venu d'une
installation par paquet) est conservé et n'est pas servi. Les paquets ouvrent 443 eux-mêmes
([Installer depuis un paquet](/fr/how-to/install-from-packages/)).

## 6. Reverse proxy / terminaison TLS

D'emblée, le moteur sert son propre certificat **auto-signé**, ce qui convient pour
l'évaluation mais pas pour des clients qui valident la confiance. En production, placez
le moteur restreint à loopback (`OLIVARES_BIND=127.0.0.1`) derrière un reverse proxy qui termine TLS avec un certificat
fourni par l'opérateur (depuis votre CA ou ACME), et faites du proxy la seule chose
exposée sur le réseau.

Parce que le moteur parle lui-même TLS, le proxy s'y connecte en HTTPS sur le port
ce port restreint. Un bloc serveur nginx minimal :

```nginx
server {
  listen 443 ssl;
  server_name olivares.example.com;

  ssl_certificate     /etc/ssl/olivares/fullchain.pem;   # operator-provided cert
  ssl_certificate_key /etc/ssl/olivares/privkey.pem;

  location / {
    proxy_pass         https://127.0.0.1:8443;   # engine restricted to loopback, own TLS
    proxy_ssl_verify   off;                       # engine cert is self-signed
    proxy_set_header   Host              $host;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
  }
}
```

L'équivalent avec Caddy, qui provisionne automatiquement un certificat public :

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

Gardez les ports hôte du moteur liés à `127.0.0.1` (les valeurs par défaut ci-dessus)
pour que seul le proxy soit joignable. Le port d'ingestion gRPC (`8444`) est destiné
aux collecteurs ; exposez-le délibérément, avec son propre chemin TLS, uniquement si
vous exécutez la topologie distribuée.

### Le proxy s'exécute dans un conteneur

Traefik, nginx ou Caddy dans son propre conteneur, ou le proxy d'une plateforme comme Dokploy, Coolify
ou Easypanel, peut se connecter au moteur en HTTP non chiffré sur un réseau Docker qu'ils partagent.
Utilisez `docker-compose.proxy.yml` à la place de `docker-compose.yml` :

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

Dirigez le domaine vers `http://olivares:8443`. Sur une plateforme, choisissez ce fichier dans le
dépôt, dirigez votre domaine vers le service `olivares`, port 8443, en HTTP, et mettez dans
`OLIVARES_PUBLIC_URL` l'adresse `https://` du domaine.

Si des personnes ouvrent la console depuis des adresses privées, comme le réseau d'une entreprise ou un
VPN, mettez dans `OLIVARES_LOGIN_TRUSTED_PROXIES` le seul réseau du proxy. La valeur par défaut de ce
fichier fait confiance à toutes les plages privées : un navigateur de l'une d'elles pourrait choisir
l'adresse à laquelle ses échecs de connexion sont comptés. Faites aussi remplacer `X-Forwarded-For` par
le proxy ; dans nginx : `proxy_set_header X-Forwarded-For $remote_addr;`.

Avec `docker run`, partez du bloc de [§2](#avec-docker-run-durci) et changez ceci :

- Retirez les deux options `-p`.
- Ajoutez `--network <network>`, le réseau du proxy.
- Ajoutez `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`.
- Mettez dans `OLIVARES_PUBLIC_URL` l'adresse `https://` du proxy. Sans elle, le serveur refuse de
  démarrer.
- Ajoutez `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>`, la plage de ce réseau :
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` l'affiche.

:::caution[Ne publiez jamais ces ports]
Ici, les mots de passe et les tokens passent par 8443 et 8444 sans chiffrement. Seuls les conteneurs
du réseau du proxy peuvent les joindre.
:::

Si la connexion indique que le serveur ne fait pas confiance au reverse proxy, ajoutez l'adresse du
proxy à `OLIVARES_LOGIN_TRUSTED_PROXIES` et recréez le conteneur. Les logs du serveur nomment cette
adresse.

## 7. Mises à niveau

Le volume de données persiste à travers les remplacements de conteneur, donc une mise
à niveau consiste à : sauvegarder, récupérer le nouveau tag épinglé, recréer le
conteneur.

```bash
# docker run: back up first (see §4), then run the whole §2 block again with this line added right
# before its "docker run -d". The old container is removed only once the new image is verified and
# its session profiles are ready, and the olivares-data volume is reused. If a step fails, correct
# what it names and run the whole block again.
if docker container inspect olivares >/dev/null 2>&1; then docker stop olivares && docker rm olivares; fi &&
```

```bash
# Compose: back up first (see §4), pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>
# then set OLIVARES_IMAGE to the new digest in .env, and:
docker compose -f deploy/compose/docker-compose.yml up -d
```

Recréer le conteneur ne touche pas au volume nommé, donc le store, la clé de signature
et le matériel TLS sont conservés. **Sauvegardez toujours avant de mettre à niveau**,
et re-vérifiez la nouvelle image avant de recréer.

Un conteneur activé pour Olivares AI Engineer ou Olivares AI Business n'a besoin d'aucune autre étape : au premier démarrage de la nouvelle image, le serveur télécharge le build sous licence de la nouvelle version dans le volume de données avant de servir. Tant que ce build n'est pas disponible, il exécute le build sous licence qu'il a déjà ([Installer une licence](/fr/how-to/install-a-license/#docker-et-compose)).

## 8. Épingler par digest pour la production

Les tags mutables (`:<version>`, `:latest`) sont pour l'évaluation. En production, épinglez
le **digest** que vous avez vérifié — un digest est immuable et correspond exactement à
ce que vous avez validé :

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

Pour Compose, définissez la référence par digest dans `deploy/compose/.env` :

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

Pour le scale-out et le multi-nœud, utilisez le chart dans `./business-chart` et
épinglez l'image publiée par digest. La publication OCI du chart n'est pas vérifiée (`publication-unverified`) : il n'a jamais été publié depuis ce dépôt, et le côté registre n'est pas observable.
Voir [Auto-héberger Olivares AI](/fr/how-to/self-hosting/) pour la commande depuis
les sources et [Installer dans un environnement air-gapped](/how-to/air-gap-install/) pour
les sites entièrement déconnectés.
