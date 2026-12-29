---
title: Installer depuis un paquet
description: >-
  Installez Olivares AI depuis le .deb, .rpm ou .apk sur un hôte Linux durci :
  vérifiez la release avant de lui faire confiance, exécutez-la sous l'unité
  systemd empaquetée ou, sur Alpine, sous OpenRC, branchez votre
  première source et mettez à jour — en ligne, avec version épinglée, ou
  totalement hors réseau.
draft: false
---

Olivares AI publie les paquets `.deb`, `.rpm` et `.apk` pour `linux/amd64` et `linux/arm64`. Vérifiez chaque paquet avec le manifeste signé `checksums.txt` avant installation.

:::note[Noms de paquets publiés]
Chaque release GitHub d’Olivares AI publie des artefacts `.deb`, `.rpm` et `.apk` pour `amd64`
et `arm64`, avec `checksums.txt`, `checksums.txt.sig` et `checksums.txt.pem`. Les
commandes ci-dessous utilisent les noms de fichier `amd64` ;
remplacez `amd64` par `arm64` sur un hôte ARM 64 bits.

**Qualification de l’installateur.** Quand une release est publiée, la CI l’installe avec
l’installateur shell vérifié (`install.sh`) et exécute ses vérifications de service et de doctor
dans des espaces utilisateur de conteneur Debian stable, Ubuntu 24.04 LTS, Fedora, openSUSE Leap
et Alpine, ainsi que sur macOS 14. Cette qualification ne certifie pas l’installation par le
gestionnaire de paquets natif : installer un fichier de paquet avec `apt`, `dnf`, `pacman` ou
`apk`, comme le fait ce guide, n’en fait pas partie.

**Le dépôt de paquets.** Les dépôts de paquets signés APT (`deb822`), DNF (`rpm-md`) et APK sont
en ligne sur `https://packages.olivares.ai` (empreinte OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8` ; clé APK `olivares-packages-apk.rsa.pub`) ; la
section 6 montre comment l’ajouter à un hôte. Les artefacts vérifiés de la release GitHub
ci-dessous restent disponibles en recours direct.

**Systèmes hôtes qualifiés.** Le contrôle d’installation de la release qualifie uniquement les
systèmes hôtes listés dans `packaging/supported-systems.json` : AlmaLinux 10, Rocky Linux 10,
Red Hat Enterprise Linux 10 (UBI), Fedora 44 et 45, openSUSE Leap 16.0, Debian 12 et 13,
et Ubuntu 24.04 et 26.04. Les paquets `.apk` (Alpine) et `.pkg.tar.zst` (Arch) ci-dessous sont
des paquets publiés de la release en dehors de cette liste qualifiée.
:::

C'est la voie pour un hôte Linux normal où vous voulez le moteur en service, pas dans
un conteneur. Debian, Ubuntu et AlmaLinux 10 utilisent **systemd** par défaut.
L'init par défaut d'Alpine est **OpenRC**, pas systemd. Pour les conteneurs, voir
[Déployer avec Docker](/fr/how-to/docker-deployment/) ; pour un hôte sans route
sortante,
[Installer dans un environnement isolé](/fr/how-to/air-gap-install/), vers laquelle
cette page renvoie à l'étape de mise à jour.

## 1. Vérifiez la release avant de lui faire confiance

Comme Olivares AI s'exécute sur vos hôtes, la chaîne de construction fait partie du modèle de
confiance, donc rien ici ne vous demande de prendre le téléchargement pour argent
comptant. Placez le paquet, `checksums.txt` et la signature dans un même répertoire
et exécutez le vérificateur **depuis ce répertoire** :

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

Les releases sont signées sans clé et ne publient aucune clé publique cosign : utilisez donc la
commande sans clé pour les paquets téléchargés depuis une release. Elle a besoin du matériel de
racine de confiance Sigstore, que cosign récupère s'il n'est pas déjà en cache. `--offline` retire
seulement la consultation Rekor ; la vérification ne se passe pas pour autant du réseau. `--key`
ne concerne que des fichiers signés avec une clé privée que vous contrôlez, et vous devez obtenir
cette clé publique séparément des fichiers qu'elle sert à vérifier.

Ce que chaque étape vérifie, comment elle se comporte sur une release partielle, et
comment vérifier l'image de conteneur à la place, est dans
[Vérifiez ce que vous avez téléchargé](/fr/how-to/verify-a-release/).

## 2. Installez le paquet

Les trois formats portent le binaire dans `/usr/bin/olivares`, un fichier
d'environnement dans `/etc/olivares/olivares.env` (`config|noreplace`), le
répertoire de données `/var/lib/olivares`, et les textes de licence sous
`/usr/share/doc/olivares/`. `.deb` et `.rpm` livrent l'unité **systemd** durcie.
Le `.apk` place une unité **OpenRC**
exécutable dans `/etc/init.d/olivares`, avec un tampon `package-init` explicite pour que
les crochets ne devinent pas d'après la présence de `systemctl` sur l'hôte. Les archives
Linux portent les mêmes adaptateurs de service : `scripts/install-service.sh` et
`packaging/service/`.

Installez depuis le dépôt de paquets signé (`https://packages.olivares.ai`,
empreinte OpenPGP `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`) :

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Exécutez la commande dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`).

Ou installez directement depuis le fichier de paquet vérifié à l’étape 1, dans un répertoire sans
fichier de paquet d’une autre version :

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# Avec le paquet de politique SELinux que le rpm exige sur un hôte avec la politique targeted de SELinux
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux (amd64 uniquement ; démarrez le service comme indiqué ci-dessous)
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (en tant que root)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

Sous Alpine, un paquet installé depuis son fichier reste à cette version : `apk upgrade olivares` affiche `OK` et ne change
rien. Pour mettre à jour depuis le dépôt signé, ajoutez-le comme indiqué plus bas, puis exécutez une fois
`apk add olivares` en tant que root. La version installée est conservée et, dès lors, `apk upgrade olivares` la met à jour.

Le paquet Arch Linux est publié pour `amd64` uniquement et ne figure ni dans les dépôts Arch ni sur l'AUR.
Il porte le même binaire et l'unité systemd `/usr/lib/systemd/system/olivares.service`, crée
`/etc/olivares/olivares.env` à partir de l'exemple qu'il fournit lorsqu'il n'existe pas, dépend de `git` et
de `passt`, et ne démarre jamais le service.

Le `.rpm` requiert `bubblewrap`, qu'exécute le bac à sable propre à Grok Build, sur tous les systèmes sauf RHEL, où il
le recommande seulement : les dépôts de l'image UBI de RHEL 10 ne le contiennent pas. dnf installe un paquet
recommandé lorsqu'un dépôt activé le contient ; lorsqu'aucun ne le contient, le produit s'installe et démarre sans lui,
et une session Grok Build est refusée, avec le nom du paquet, jusqu'à ce que vous installiez `bubblewrap`.

L'installation **crée l'utilisateur et le groupe système `olivares`** (avec
`/usr/sbin/nologin` comme shell et `/var/lib/olivares` comme répertoire personnel),
crée `/var/lib/olivares` en mode `0750` appartenant à cet utilisateur, et crée
`/etc/olivares`. Les paquets systemd rechargent systemd quand `systemctl` est présent ;
une nouvelle installation `.deb` ou `.rpm` sur un hôte systemd en marche active et démarre en outre le service, qui répond donc aussitôt, et affiche l'adresse à ouvrir depuis une autre machine, le SHA-256 de l'autorité de certification du serveur et la commande qui crée le jeton d'installation à usage unique. Rien n'est démarré dans un chroot, une construction de conteneur ou un installateur, quand l'unité est masquée, ni avec un `.apk` OpenRC, qui n'active ni ne démarre jamais le service. Une mise à niveau redémarre un service qui tournait, après un instantané préalable à la migration, et laisse arrêté un service arrêté. Voir aussi [ce que le paquet ne fait pas](#8-ce-que-le-paquet-ne-fait-pas).

### Démarrer le moteur

Sur Debian, Ubuntu, AlmaLinux, Rocky Linux, Fedora et openSUSE Leap, une nouvelle installation sur un hôte où systemd
tourne a déjà démarré le service : `systemctl status olivares` le montre. Là où le paquet ne l'a pas démarré (les cas
ci-dessus), et sous Arch Linux, dont le paquet n'active ni ne démarre jamais le service :

```bash
sudo systemctl enable --now olivares
```

Sur **OpenRC** (`.apk` de cet arbre source) :

```bash
rc-update add olivares default && rc-service olivares start
```

Sur un paquet systemd, le jeton d'installation à usage unique n'est dans aucun journal ni dans le journal systemd : créez-le sur votre terminal, en root, avec `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`. La même commande en crée un nouveau tant qu'aucun administrateur n'existe. Sous OpenRC, le premier démarrage écrit le jeton dans `/var/log/olivares.log`, que seuls root et le compte `olivares` lisent (0640) ; en root : `sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`. Les drapeaux supplémentaires de `OLIVARES_EXTRA_ARGS` sont ajoutés avec
le globbing désactivé et découpés sur les espaces ; les guillemets imbriqués ne sont pas
interprétés, et le fichier d'environnement n'est pas évalué comme du shell.

### Ouvrir les ports dans un pare-feu de l’hôte

Le service écoute sur toutes les interfaces : le port 8443 pour la console et l’API, et le port 8444 pour l’écouteur gRPC que les collecteurs utilisent. Le paquet n’ouvre rien dans un pare-feu de l’hôte. Sur un hôte qui exécute firewalld, le réglage par défaut d’une installation Server d’AlmaLinux 10, la console reste inaccessible depuis une autre machine tant que vous n’ouvrez pas les ports. Les paquets `.deb` et `.rpm` fournissent un service firewalld nommé `olivares` (`/usr/lib/firewalld/services/olivares.xml`, 8443/tcp et 8444/tcp) :

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

Sur un hôte qui exécute ufw, le `.deb` fournit un profil d’application nommé « Olivares AI » (`/etc/ufw/applications.d/olivares`, 8443,8444/tcp) :

```bash
sudo ufw allow 'Olivares AI'
```

Le message d’installation d’une nouvelle installation affiche la commande correspondante quand firewalld ou ufw tourne et n’admet aucun des deux ports. Sur une installation par paquet, lancez `sudo olivares doctor` afin qu’il inspecte l’installation système plutôt que votre répertoire utilisateur personnel ; son contrôle `host-firewall` (non obligatoire) avertit quand le pare-feu de l’hôte garde les ports fermés et donne la commande, renvoie `unknown` quand il ne peut pas lire le pare-feu sans root et `not_applicable` quand les écouteurs sont sur la boucle locale seulement. Les navigateurs n’ont besoin que du 8443.

## 3. L'unité systemd durcie

L'unité systemd empaquetée exécute le moteur sous l'utilisateur non privilégié
`olivares` avec une seule capacité, celle qui permet à la console d'écouter sur un port
inférieur à 1024 comme 443 (`olivares port set 443`) :
`CapabilityBoundingSet=CAP_NET_BIND_SERVICE` et
`AmbientCapabilities=CAP_NET_BIND_SERVICE`. Le moteur la conserve pour ses propres écouteurs et
la retire de ce qu'il transmet au démarrage, de sorte que le shell d'une personne, un outil
d'agent ou `git` ne détiennent aucune capacité, et `NoNewPrivileges=true` empêche tout ce qu'il
lance d'en acquérir. Par-dessus, elle porte `ProtectSystem=full` (`/usr`, `/boot`,
`/efi` et `/etc` sont en lecture seule), `PrivateDevices=true` avec un seul périphérique rendu, `BindPaths=-/dev/net/tun` et `DeviceAllow=/dev/net/tun rw` (le périphérique TUN dont la route d'une session vers votre réseau a besoin ; lecture et écriture, aucun autre périphérique), `ProtectClock=true`,
`ProtectKernelModules=true`, `ProtectControlGroups=true`, `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, `RestrictNamespaces=user net mnt pid ipc uts` (une session reçoit ses propres
espaces de noms utilisateur et réseau, et l'assistant qui garde en lecture seule les hooks
et la configuration Git d'un dossier reçoit son propre espace de noms de montage, où le
filtre d'appels système autorise `mount` ; sur un serveur de deux personnes ou plus, chaque session reçoit aussi ses propres espaces de noms PID et IPC, où elle ne voit que ses propres processus ; pasta, la route d'une session vers votre réseau, place son propre démon dans un espace de noms UTS ; tout autre type est refusé), `RestrictSUIDSGID=true`,
`RestrictRealtime=true`, `LockPersonality=true`, `SystemCallArchitectures=native`, un
filtre d'appels système `@system-service` qui retire `@privileged` et
`@resources`, puis admet par leur nom ce dont l'assistant de session et les outils d'une personne ont besoin (`capset`, `mount`, `setpriority`, `pivot_root` et `umount2` de pasta dans son propre espace de noms de montage, les familles `chown` et `setuid`, `setgroups`, `setrlimit`, `sched_setaffinity` et `ioprio_set` ; le noyau refuse toujours tout usage qui exige une capacité, que l'unité n'accorde jamais), et `UMask=0027`.


L'unité ne définit ni `ProtectKernelTunables=` ni `ProtectKernelLogs=`. Chacune couvre des entrées
de `/proc`, et le noyau refuse alors à une session un `/proc` qui lui soit propre : aucune session
ne démarrerait sur un serveur de deux personnes ou plus. Ce que ces deux lignes apportaient hors de
`/proc` reste : `/sys/fs/bpf`, `/sys/kernel/debug` et `/sys/kernel/tracing` restent en lecture seule, l'unité n'a
pas de `/dev/kmsg` et son filtre d'appels système ne contient pas `syslog`. La mesure est dans
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md).

L'unité ne masque **pas** les répertoires personnels ni temporaires, et elle autorise la
mémoire exécutable : elle fixe `ProtectHome=false`, `PrivateTmp=false` et
`MemoryDenyWriteExecute=false`. Le moteur atteint tout ce que les permissions de fichiers
ordinaires accordent au compte `olivares`, y compris `/home`, `/tmp` et `/var/tmp`, afin
que les dossiers que vous choisissez pour les sessions restent accessibles. Le
confinement se fait par session : avant le lancement de chaque outil d'agent ou serveur
MCP stdio, le moteur applique une politique Landlock qui l'autorise à écrire dans son
dossier de session, son home d'outil et son répertoire temporaire, et ne lui laisse jamais
atteindre le répertoire de données du moteur, `/etc/olivares` ni les identifiants propres
du compte du moteur. Les runtimes d'agents et MCP Node/V8 ont besoin de mémoire JIT
exécutable, d'où `MemoryDenyWriteExecute=false`. Sur un noyau sans Landlock, le moteur
refuse de démarrer des sessions ; `olivares doctor` en indique la cause.

Un drop-in (`systemctl edit olivares`) peut durcir l'unité :

```ini
[Service]
# ProtectSystem=strict : tout le système de fichiers en lecture seule sauf le répertoire de données
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

Les dossiers de session sous les répertoires personnels ou `/tmp` et les outils basés sur
le JIT cessent alors de fonctionner, et avec un système de fichiers en lecture seule chaque
dossier de session hors du répertoire de données a besoin de sa propre ligne
`ReadWritePaths=`.

Sur Alpine ces directives systemd ne s'appliquent pas : le `.apk` tourne sous OpenRC. Il
utilise le compte `olivares`, écrit le jeton de premier démarrage dans
`/var/log/olivares.log` et n'implémente pas les directives de bac à sable de systemd.

**Les écouteurs acceptent les connexions du réseau par défaut** — `--listen=:8443`
pour HTTP (REST plus la console embarquée) et `--grpc-listen=:8444` pour gRPC, le joker
dual-stack. C'est un serveur, et ce qui le protège, c'est TLS activé, aucun identifiant
par défaut et un jeton à usage unique. Restreignez-les délibérément avec
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` dans
`/etc/olivares/olivares.env` — ces drapeaux sont ajoutés après ceux de l'unité et le
dernier l'emporte — et placez devant votre propre terminaison TLS. Pour le loopback IPv6,
utilisez `--listen=[::1]:8443`.

### Montage scratch exécutable

C'est l'échec à connaître à l'avance sur un hôte systemd, parce que le symptôme ne
nomme pas sa cause.

Les connecteurs de première partie hors processus voyagent **embarqués dans le
binaire**. Au démarrage, le moteur extrait ceux dont il a besoin dans un scratch
privé et les exécute en sous-processus. Quand `TMPDIR` n'est pas défini, le scratch
est créé sous `<data-dir>/tmp` ; seul un répertoire de données non inscriptible fait
retomber le moteur sur le répertoire temporaire système. Un `TMPDIR` explicite gagne
toujours.

Le service systemd empaqueté utilise donc `/var/lib/olivares/tmp`, pas `/tmp`, par
défaut. Vérifiez le montage qui tiendra réellement le scratch exécutable :

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

S'il indique `noexec`, pointez `TMPDIR` vers un répertoire que l'utilisateur `olivares`
peut écrire **et** situé sur un montage capable d'exécuter :

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

Puis redémarrez. Si un exec est rejeté avec `EACCES` ou `ENOEXEC`, l'erreur du moteur
nomme le montage d'extraction et les deux contrôles de relocalisation (`TMPDIR` et
data-dir) ; elle ne signale pas un montage `noexec` comme un connecteur manquant.

Utilisez `systemctl edit`, jamais une édition directe de
`/usr/lib/systemd/system/olivares.service` : ce fichier appartient au paquet et une
mise à jour le remplace.

## 4. Premier démarrage : `olivares quickstart`

`quickstart` est `serve` avec des valeurs par défaut conviviales et une bannière
guidée. Il n'invente jamais d'identifiants par défaut ; il vous oriente vers la
console embarquée pour créer le premier administrateur avec un **jeton à usage
unique**.

Si vous servez déjà sous l'unité systemd empaquetée, n'exécutez pas `quickstart` —
**le journal ne montre jamais le jeton de configuration** (d'autres comptes que root peuvent le lire) ; créez-le en root dans votre terminal, il s'affiche une fois :

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Si vous avez démarré `serve` au premier plan (Alpine par défaut), la même bannière est
sur stdout.

Ouvrez la console à `https://127.0.0.1:8443` (un certificat auto-signé est généré au
premier démarrage), présentez ce jeton et créez l'administrateur. Le jeton est à
usage unique.

Sur un poste de travail, pour regarder sans installer de service,
`olivares quickstart` fait la même chose au premier plan avec
`--listen`/`--grpc-listen`/`--data-dir` si vous devez le déplacer des valeurs par
défaut.

### La CLI sur le serveur

Le compte propre du service possède `/var/lib/olivares` et n'a pas besoin de se connecter :
ses commandes atteignent le moteur en tant qu'opérateur local, y compris avec `--server`
nommant l'adresse du serveur lui-même. Root et les autres administrateurs se connectent une
fois ; `olivares login` sans option trouve le moteur du paquet. Une fois que le serveur a un
nom et un certificat pour ce nom (de l'autorité propre du serveur ou de l'entreprise, dans
Paramètres › Adresse du serveur), la CLI se connecte toujours au moteur sur cette machine et
vérifie le certificat sous ce nom. Un compte avec un second facteur se voit demander le code
de son application d'authentification ; un script le transmet, ou l'un des codes de
récupération du compte, avec `--totp-code-file` (`-` lit l'entrée standard).

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` enregistre le dossier sans classification du contenu, qu'Olivares AI Community n'inclut pas. À partir d'Olivares AI Engineer, l'option peut être omise et le contenu lu est étiqueté.

## 5. Votre première source : pgAudit

Une source est l'endroit d'où le moteur ingère des observations. Les verbes sont
séparés selon ce que chacun coûte, et il vaut la peine de les utiliser dans cet
ordre : `plan` dit ce qui changerait et n'écrit rien, `validate` dit que la
configuration est cohérente par elle-même **sans toucher le réseau**, `test` ouvre
vraiment la source pour prouver qu'elle répond, et `set` applique. La configuration
porte des **références** de secrets (`store:<name>`), jamais des valeurs.

pgAudit lit le journal d'audit PostgreSQL, donc `log_path` est le seul champ
obligatoire :

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# Ouvrir la source avec ses réglages ; la réponse dit si elle a été contactée
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

Trois choses de la ligne de commande ci-dessus ne sont pas du remplissage :

- **`--tenant` est obligatoire.** Une source doit nommer le tenant métier auquel
  appartiennent ses observations ; sans lui, la commande refuse plutôt que de
  deviner un propriétaire pour vos données d'audit.
- **`--actor` et `--reason` sont exigés par `set`, et seulement par `set`.** Une
  opération privilégiée hors ligne doit enregistrer qui l'a faite et pourquoi.
  `validate` n'a besoin d'aucun des deux, parce qu'il n'écrit rien — l'asymétrie est
  le point.
- **`format` vaut par défaut `csvlog` et `follow` vaut `true`**, donc un déploiement
  pgAudit standard n'a besoin d'aucun des deux.

L'application imprime ce qui a changé, champ par champ, et vous dit comment faire
prendre cela à un moteur **en cours d'exécution** sans redémarrage —
`POST /v1/console/runtime/reload`, ou un `SIGHUP`. Sous l'unité systemd empaquetée,
c'est `sudo systemctl reload olivares`. Si vous avez démarré `serve` au premier plan,
envoyez `SIGHUP` à ce processus.

L'utilisateur de service a besoin d'un accès en lecture à ce fichier journal ; sur
la plupart des distributions, cela signifie ajouter `olivares` au groupe `adm` ou
`postgres` — une concession délibérée de votre part, pas quelque chose que le paquet
fait pour vous.

## 6. Mise à jour

### Depuis le dépôt de paquets (apt, dnf et apk)

Les dépôts de paquets signés APT (`deb822`), DNF (`rpm-md`) et APK sont en ligne sur
`https://packages.olivares.ai`. Un hôte qui ajoute le dépôt reçoit chaque version d'Olivares AI
avec les mêmes commandes que les mises à jour du système d'exploitation, quand vous les lancez. `apt` vérifie les métadonnées signées du
dépôt, qui portent le hachage de chaque paquet ; `dnf` vérifie ces métadonnées ainsi que la
signature de chaque paquet ; `apk` vérifie l'index `APKINDEX.tar.gz` signé par RSA. Le dépôt
propose `amd64` et `arm64` pour apt et `x86_64` et `aarch64` pour dnf et apk. Pour apt, le fichier
`.sources` téléchargé nomme le dépôt et contient la clé OpenPGP en ligne. Pour dnf, vous
enregistrez d'abord la clé OpenPGP, puis téléchargez le fichier `.repo` qui la référence. Pour
Alpine apk, vous enregistrez `olivares-packages-apk.rsa.pub` et ajoutez l'URL `stable/apk`.

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Exécutez la commande dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`). Si la vérification SHA-256 échoue, la commande s'arrête et supprime le fichier à ce chemin (sur une installation existante, cela est sans effet pour `dnf`, qui a déjà importé la clé, tandis que pour `apt` cela retire `/etc/apt/sources.list.d/olivares.sources` jusqu'à la prochaine exécution vérifiée).

**Ce à quoi vous faites confiance.** Les clés proviennent de la même adresse que les fichiers du
dépôt : l'hôte fait donc confiance à `https://packages.olivares.ai` lors du premier usage.
L'empreinte OpenPGP et le SHA-256 de la clé APK ci-dessous sont les vérifications qui ne dépendent
pas de cette adresse. Comparez-les avant d'installer ; `gpg` affiche l'empreinte OpenPGP par
groupes de quatre caractères.

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

Sous Alpine, en root, une fois que la ligne `curl` du bloc Alpine a enregistré la clé APK :

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

Sous dnf, `dnf` affiche l'empreinte de la clé enregistrée lorsqu'il importe cette clé à la
première installation : comparez-la à celle ci-dessus et n'ajoutez pas `-y` lors de cette première installation. dnf conserve les clés
importées dans la base rpm — où une clé vaut pour tous les dépôts de l'hôte qui vérifient les
signatures — ainsi que sous `/var/cache/dnf` ; `dnf clean all` ne les supprime pas. Le fichier
de dépôt installé désigne le fichier de clé enregistré et aucune adresse : un `dnf upgrade`
ultérieur (avec ou sans `-y`) et `dnf-automatic` ne demandent donc jamais de clé au dépôt, et
les métadonnées signées par une autre clé sont refusées. Pour passer à une nouvelle clé,
comparez son empreinte et remplacez vous-même ce fichier. Ensuite,
`sudo apt-get update && sudo apt-get install --only-upgrade olivares`, `sudo dnf upgrade` et
(en root) `apk upgrade olivares`
font passer l'hôte à la dernière version.
Utilisez cette commande apt plutôt que `apt-get upgrade` : lorsqu'une version ajoute une
dépendance (git, depuis la 1.0), `apt-get upgrade` retient le paquet et l'hôte reste sur
l'ancienne version.

Sur un hôte Alpine qui a installé le fichier `.apk`, exécutez d'abord `apk add olivares` une fois ; sans cela,
`apk upgrade olivares` affiche `OK` et ne change rien.

Utilisez un seul outil de mise à jour par hôte. Un hôte installé depuis un paquet ou depuis le
dépôt se met à jour avec son gestionnaire de paquets (`apt`, `dnf`, `apk` ou un paquet plus
récent) ; `olivares upgrade` refuse de remplacer le binaire que possède le paquet, comme
l'indique la section suivante.

Sur les hôtes deb et rpm avec systemd, les mises à jour de paquet et les changements d'édition prennent un instantané avant migration sous `/var/lib/olivares/backups/pre-upgrade/` avant toute migration du schéma, et conservent les 3 derniers instantanés complets (si le volume de données est plein, le démarrage refuse avant de migrer et nomme ce répertoire). Sur PostgreSQL, installez `pg_dump` et configurez `--admin-dsn=file:<path>` dans `OLIVARES_EXTRA_ARGS` de `/etc/olivares/olivares.env` avant une mise à jour ou un passage à `olivares-business` : une mise à jour simple refuse proprement avant le dépaquetage s'il manque l'un des deux, un changement d'édition par la console ou la CLI refuse avant d'appeler le gestionnaire de paquets et laisse Community en service, et un basculement manuel par le gestionnaire de paquets laisse `olivares-business` installé, PostgreSQL intact et `olivares` arrêté jusqu'à ce que vous ajoutiez ce qui manque et lanciez `sudo systemctl start olivares`. Réinstaller la même version et la même édition (`apt install --reinstall`, `apt remove && apt install` ou `dnf remove && dnf install`) n'exécute aucune migration, ne demande pas d'instantané et n'est pas refusé.

### Mises à jour automatiques

**Sur un système tel qu'il est livré, aucune version d'Olivares AI ne s'installe d'elle-même, pas même une
version de sécurité.** Le paquet n'active rien : le service ne redémarre de lui-même que là où un
administrateur l'a demandé. D'ici là, lancez la commande de mise à jour ci-dessus après chaque version.

`sudo olivares doctor` dit si ce serveur installe les versions de lui-même : oui, non ou inconnu, avec la
raison, la prochaine exécution et la commande qui change un non sur ce système. Un non n'est pas un défaut : le
code de sortie reste le même.

Ces étapes ont besoin du dépôt de paquets d'Olivares AI sur l'hôte. Si vous avez installé depuis un fichier
téléchargé, ajoutez-le d'abord : [apt, dnf, zypper et apk](#depuis-le-dépôt-de-paquets-apt-dnf-et-apk). Avec une licence Olivares AI Engineer ou
Business, `olivares activate` ajoute à la place le [canal de paquets sous licence](/fr/how-to/install-a-license/).

L'outil du gestionnaire de paquets l'active. La version s'installe alors à l'heure de cet outil, selon
l'horloge de l'hôte, et un service en marche redémarre juste après :

| Système | Activation | Installation et redémarrage |
|---|---|---|
| Debian, Ubuntu | `sudo apt-get install -y unattended-upgrades` et le premier fichier ci-dessous | Entre 06:00 et 07:00 |
| AlmaLinux, Rocky Linux, RHEL | La commande de la clé ci-dessous et `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | Entre 06:00 et 07:00 |
| Fedora | La commande de la clé ci-dessous, `sudo dnf install -y dnf5-plugin-automatic`, le second fichier ci-dessous et `sudo systemctl enable --now dnf5-automatic.timer` | Entre 06:00 et 07:00 |
| openSUSE Leap | La commande de la clé ci-dessous et `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | Entre 00:00 et 02:00 |
| Alpine Linux | En root : `apk add apk-cron && rc-update add crond default && rc-service crond start` | Entre 02:00 et 04:00 |
| Arch Linux | `pacman` n'installe rien de lui-même | Quand vous redémarrez le service |
| Olivares AI Server | Ses mises à jour nocturnes d'AlmaLinux laissent `olivares*` de côté. [Mettez-le à jour vous-même](/fr/explanation/the-server-for-the-sysadmin/) | Quand vous lancez la mise à jour |

Sous AlmaLinux, Rocky Linux, RHEL, Fedora et openSUSE, lancez aussi cette commande une fois. L'outil
planifié ne peut pas accepter à votre place la clé de signature du dépôt : si rpm ne l'a pas, comme
après une installation depuis un fichier téléchargé, aucune version d'Olivares AI ne s'installe, et sous
Fedora l'outil peut malgré tout se terminer avec succès :

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Sous Debian et Ubuntu, `unattended-upgrades` ne prend que les origines qu'on lui donne. La seconde ligne est
le canal d'une licence Olivares AI Engineer ou Business :

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

Sous Fedora, l'outil tel qu'il est livré télécharge les mises à jour et n'en installe aucune :

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- Sous Debian et Ubuntu, une version qui demande un paquet du système venant d'une origine absente de la liste
  est retenue. `/var/log/unattended-upgrades/` indique lequel.
- Les autres outils installent toutes les mises à jour des dépôts activés, pas seulement celles d'Olivares AI.
  Sous AlmaLinux, Rocky Linux, RHEL et Fedora, `upgrade_type = security` ne prend aucune version d'Olivares AI.
  `os-update` redémarre aussi l'hôte quand une mise à jour le demande, sauf si `/etc/os-update.conf` contient
  `REBOOT_CMD=none`.
- Un hôte éteint à cette heure-là se met à jour après son prochain démarrage sous Debian, Ubuntu, AlmaLinux,
  Rocky Linux, RHEL et Fedora, et la nuit suivante sous openSUSE et Alpine.
- Le redémarrage arrête les sessions en cours ; vous pouvez les reprendre ensuite. Sur PostgreSQL, la mise à
  jour est refusée tant que les deux prérequis [ci-dessus](#depuis-le-dépôt-de-paquets-apt-dnf-et-apk) ne sont pas remplis.

Pour choisir l'heure sur un hôte systemd, lancez `sudo systemctl edit` avec le nom du minuteur
(`apt-daily-upgrade.timer`, `dnf-automatic-install.timer`, `dnf5-automatic.timer` ou `os-update.timer`). Ces
lignes fixent le dimanche à 03:00 ; `systemctl list-timers` affiche la prochaine exécution :

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

Sous Alpine, l'heure est dans la ligne `daily` de `/etc/crontabs/root`, et `apk-cron` commence jusqu'à deux
heures après.

### `olivares upgrade` sur une installation par paquet

Le gestionnaire de paquets possède `/usr/bin/olivares` sur toute installation par paquet (deb,
rpm, apk, Arch). Remplacer ce fichier sur place laisserait la base de données des paquets décrire
un fichier qui n'existe plus tel quel ; `olivares upgrade` refuse donc : il sort avec le code 2
avant de télécharger quoi que ce soit et nomme la voie du paquet. Mettez à jour avec le
gestionnaire de paquets. `olivares upgrade --check` fonctionne toujours ; il montre le plan et ne
change rien :

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

Là où aucun gestionnaire de paquets ne possède le binaire (un binaire posé par `install.sh` ou à
la main), `olivares upgrade` le remplace sur place, et les propriétés de sécurité sont la raison
de l'y utiliser : il **ne remplace jamais le binaire avant que le candidat téléchargé ait été
sondé avec succès par exec**, il conserve une sauvegarde horodatée, et il **revient à cette
sauvegarde si le sondage après échange échoue**. `--target <chemin>` est la dérogation de
l'opérateur : il remplace le fichier que vous nommez, `/usr/bin/olivares` compris, et la base de
données des paquets ne correspond ensuite plus à ce fichier.

Trois drapeaux importent pour `--check` et pour une exécution avec `--target` :

- **`--endpoint`** — prendre les mises à jour d'un dépôt GitHub que vous contrôlez
  plutôt que celui par défaut. C'est la voie de sortie pour un miroir ou une
  bifurcation.
- **`--bundle`** — L’installation hors ligne nécessite Olivares AI Enterprise. Olivares AI Community vérifie un bundle avec `--bundle --check`, sans lire de licence ni l’installer.
- **`--install-timer`** — émettre un minuteur et un service **systemd optionnels**
  qui vérifient les mises à jour selon un calendrier. Rien ne l'installe pour vous ;
  voir [ce que le paquet ne fait pas](#8-ce-que-le-paquet-ne-fait-pas). C'est un
  générateur systemd.
  Sur une installation par paquet, elle refuse : `/usr/bin/olivares` appartient au gestionnaire
  de paquets, donc `--install-timer` se termine avec 2 et n'écrit aucune unité. Mettez à jour avec
  le gestionnaire de paquets (sur l'appliance Olivares AI : `systemctl start olivares-appliance-update.service` pour les versions sous licence — sans licence elle se termine sans mise à jour ; Community se met à jour avec `sudo dnf upgrade`).

Notez que la mise en scène et le sondage exec se font **dans le répertoire
d'installation, à côté de la cible — pas dans `/tmp`**, donc le montage `noexec`
discuté [plus haut](#montage-scratch-exécutable) ne casse pas une mise à jour. Un
montage `noexec` sur le répertoire d'**installation** est une autre affaire et rend
la version installée non mesurable ; ce cas, les canaux de release, le déploiement
par étapes et le retour arrière sont dans
[Mettre à jour et revenir en arrière](/fr/how-to/upgrade-and-rollback/).

## 7. Désinstaller ou migrer sans deviner les chemins

Le paquet écrit `/var/lib/olivares/install-manifest.json`. Le désinstalleur valide le
manifeste complet contre l'index de distribution signé avant de toucher au service ou
au système de fichiers ; un chemin inattendu renvoie 2. Inspectez d'abord, puis
choisissez explicitement la conservation :

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve est la politique de retrait du paquet : elle conserve la configuration, les
données, les journaux, les clés et leur identité de service. Sur les paquets systemd, le
crochet de retrait exécute `--preserve`. Sur les paquets `.apk` OpenRC construits depuis
cet arbre source, le crochet arrête le service s'il est actif, retire l'entrée du
runlevel par défaut sans échouer s'il n'a jamais été activé, valide le manifeste complet
avec `--plan` et laisse apk retirer les fichiers appartenant au paquet. Exécutez `--purge` avant de retirer le paquet
seulement lorsque l'effacement est l'intention. Il exige une confirmation et
supprime uniquement les chemins indexés.

Sur un hôte avec la politique targeted de SELinux, effacer `olivares-selinux` retire son module de politique et
chaque enregistrement SELinux local qui nomme l'un de ses types ou booléens : ses enregistrements de ports, ceux des
dossiers que vous avez étiquetés pour Olivares AI et les booléens que vous avez réglés. Les fichiers de ces dossiers
reçoivent les étiquettes que leurs chemins ont par défaut. Si SELinux refuse de retirer le module, l'effacement
affiche la réponse de SELinux et nomme la commande qui la montre à nouveau. Une mise à jour garde le module, les
enregistrements et les étiquettes.

Pour un déménagement de patrimoine, créez d'abord un `olivares dr backup`, installez
la destination et exécutez-y `olivares dr restore`. Les bundles actuels utilisent
`hmac-sha256-kek-v1` pour authentifier le manifeste et chaque charge utile sous
votre KEK. Une exportation d'un moteur plus récent est refusée avant les écritures ;
un bundle authentifié séparément, sans la signature de manifeste à clé, exige `--allow-legacy-unsigned`
explicitement. Le
[guide de sauvegarde et restauration](/fr/how-to/backup-and-restore/) couvre la
garde du KEK et la preuve de continuité après import.

## 8. Ce que le paquet ne fait pas

Dit clairement, parce qu'un logiciel vague ici ne mérite pas
l'installation :

- **Il n'ajoute pas de dépôt.** Rien n'est écrit dans `/etc/apt/sources.list.d`,
  `/etc/yum.repos.d` ni `/etc/apk/repositories`. Vous avez installé un fichier ;
  seul ce fichier a été installé. Les mises à jour sont à vous de déclencher — par
  un nouveau paquet ; `olivares upgrade` refuse de remplacer un binaire que possède le
  paquet.
- **Il ne démarre le service que lors d'une nouvelle installation `.deb` ou `.rpm` sur un hôte systemd en marche.** Là, il active et démarre le service. Là où systemd ne tourne pas (chroot, construction de conteneur, installateur), quand l'unité est masquée et avec tout autre paquet, il ne démarre rien et imprime `systemctl enable --now olivares` (`rc-service olivares start` sous OpenRC, sans `rc-update add` ; le paquet Arch Linux n'active ni ne démarre jamais le service). Une mise à niveau redémarre un service qui tournait ; un service inactif reste inactif.
- **Olivares AI Community n'appelle jamais Olivares AI ; les licences payantes en libre-service s'activent une fois et renouvellent leur bail.**
  La vérification de signature de la licence est Ed25519 locale, et aucune clé de licence ne bride
  ni ne dégrade la compilation AGPL Olivares AI Community. Une licence en libre-service Olivares AI
  Engineer ou Olivares AI Business nécessite une activation en ligne auprès de
  `licenses.olivares.ai` (`olivares activate` avec la clé d'activation, ou `olivares license connect start` avec le fichier de licence) et renouvelle un bail de 72 heures
  environ toutes les 12 heures et au démarrage du moteur, tant que le service est joignable ; `apt-refresh`,
  `dnf-refresh` et `olivares upgrade` contactent aussi le service lorsque vous les exécutez. Pour
  fonctionner sans appel sortant vers Olivares AI, utilisez Olivares AI Community ou une licence
  sous contrat hors ligne Olivares AI Enterprise.
  Il n'y a **pas de télémétrie obligatoire** : au-delà des appels de licence ci-dessus sur les
  installations payantes en libre-service, ce qui traverse votre périmètre est ce que vous
  configurez pour le traverser — appels à vos API de modèles, les sorties SIEM/webhook que vous
  câblez, un fournisseur d'embeddings externe si vous en provisionnez un, et toute source qu'un
  connecteur interroge (son `addr`, `base_url` ou `endpoint`) à l'intervalle que vous fixez.
- **`olivares upgrade` fait un appel réseau quand vous l'exécutez** —
  c'est le but d'une vérification de mise à jour, et `--check` vous montre le plan avant que rien
  ne bouge. Utilisez `--bundle` (Olivares AI Enterprise) si vous voulez que le chemin de mise à
  jour ne fasse aucun appel réseau non plus.
- **Il ouvre un port vers le réseau.** L'unité se lie à toutes les interfaces
  jusqu'à ce que vous l'élargissiez vous-même.

## Voir aussi

- [Vérifiez ce que vous avez téléchargé](/fr/how-to/verify-a-release/) — le chemin
  complet de vérification
- [Mettre à jour et revenir en arrière](/fr/how-to/upgrade-and-rollback/) — canaux,
  déploiement par étapes, retour arrière
- [Durcir un déploiement](/fr/how-to/security-hardening/) — au-delà de ce que
  l'unité fait déjà
- [Installer dans un environnement isolé](/fr/how-to/air-gap-install/)
- [Déployer avec Docker](/fr/how-to/docker-deployment/)
- [Connecter une source](/fr/how-to/connect-a-source/)
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)
