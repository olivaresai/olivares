---
title: Démarrage rapide
description: >-
  Installer Olivares AI Community, ouvrir la console depuis une autre machine,
  créer le premier administrateur, ajouter un fournisseur, travailler dans un
  dossier et vérifier l’enregistrement signé.
---

Cette page vous guide pendant la première heure avec Olivares AI Community. Chaque
étape utilise uniquement ce que l’édition gratuite inclut. Les étapes qui demandent
Olivares AI Engineer sont dans [leur propre section](#olivares-ai-engineer--la-carte-daccès),
à la fin.

La page est un parcours d’apprentissage sur un serveur. Pour tous les choix
d’installation, voir [auto-hébergement](/fr/how-to/self-hosting/). Pour le chemin
Docker Compose en détail, voir [votre première heure](/fr/how-to/first-hour/).

:::note[Hôte Linux ou Docker Desktop requis pour les sessions]
Les sessions (étapes 5 et 6) demandent un hôte Linux pour le confinement au niveau du système d’exploitation. Un serveur macOS natif refuse de démarrer une session : il répond HTTP 502 avec `this server cannot confine sessions`. Sur un Mac (ou sous Windows), ignorez l’installation native ci-dessous et exécutez le serveur dans Docker Desktop — voir [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
:::

## 1. Installer

Sur un serveur Linux, installez depuis le dépôt de paquets signé
(`https://packages.olivares.ai`, empreinte OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`).

**AlmaLinux 10 (dnf) :**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 et 13, Ubuntu 24.04 et 26.04 (apt) :**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Exécutez la commande dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`).

Sur une installation par paquet, générez le jeton de configuration à usage unique en root
dans le terminal du serveur : `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
(voir [Installer depuis un paquet](/fr/how-to/install-from-packages/)). Le paquet a déjà
démarré le serveur (`systemctl status olivares`) : passez à l’étape 2 avec le nom ou l’adresse de ce serveur.

Pour essayer Olivares AI sur Linux dans un seul terminal sans root (sur macOS, utilisez plutôt Docker Desktop ci-dessus), téléchargez
l’installateur, lisez-le, puis exécutez-le. Sur Alpine, exécutez d’abord `apk add curl` en tant que root.

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

L’installateur place `olivares` dans `~/.local/bin`, ou dans `/usr/local/bin` lorsqu’il
peut y écrire. Là où `~/.local/bin` n’est pas dans votre `PATH` (comme sur Debian, Arch et Alpine),
exécutez aussi la ligne `export` dans le second terminal. Sur les hôtes dont le noyau restreint les espaces de noms utilisateur non privilégiés via AppArmor (réglage par défaut sur les hôtes Ubuntu 24.04 et 26.04), l'installateur n'installe rien et explique pourquoi : installez depuis le [dépôt APT](/fr/how-to/install-from-packages/).

Après l’installateur, démarrez le serveur et laissez-le tourner. Exécutez les commandes des étapes suivantes
dans un second terminal :

```bash
olivares quickstart
```

`olivares quickstart` démarre le serveur avec les valeurs par défaut sécurisées : TLS
avec un certificat que le serveur génère lui-même, aucun identifiant par défaut et un
stockage SQLite. Il écoute sur toutes les interfaces, sur le port 8443 pour la console
et sur le port 8444 pour gRPC. Il affiche l’adresse de la console et un jeton de
configuration à usage unique.

Pour garder la console sur cette machine uniquement, ajoutez les adresses de loopback :

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

Les autres méthodes d’installation sont dans [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md).
La vérification de la première heure d’une version s’exécute sur le chemin Docker
Compose.

## 2. Ouvrir la console depuis une autre machine

Sur une seconde machine du même réseau, ouvrez `https://<host>:8443` dans un
navigateur. `<host>` est le nom ou l’adresse que `olivares quickstart` a affiché comme
`Console (LAN)`, ou, après une installation par paquet, le nom ou l’adresse de ce serveur.

Le navigateur signale le certificat, parce que le serveur l’a généré lui-même. Pour lui
faire confiance une fois, téléchargez l’autorité de certification du serveur et ajoutez-la
à votre navigateur ou à votre système :

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

Le téléchargement ne demande aucune connexion. Il passe par un canal auquel vous ne
faites pas encore confiance : assurez-vous donc que vous ouvrez votre propre serveur
avant de l’ajouter.

Chaque personne qui utilise la console fait confiance au serveur une fois sur son propre
ordinateur, sans ligne de commande : la page `https://<host>:8443/trust` propose le même
fichier et les étapes pour Windows, macOS, Linux, Firefox, Android et iPhone. Si votre
entreprise a son propre certificat, le service informatique le téléverse dans
**Paramètres**, **Adresse du serveur**, **Certificat**, et personne n’installe rien. Voir
[installer sur votre réseau](/fr/how-to/install-on-your-network/).

## 3. Créer le premier administrateur

Dans la console, saisissez le jeton à usage unique de l’étape 1, votre adresse e-mail et
un mot de passe. La console vous connecte et ouvre **Sessions**. Gardez le jeton et le
mot de passe confidentiels.

Les utilisateurs locaux sont gratuits et sans limite. Invitez d’autres personnes depuis
la console quand vous êtes prêt.

## 4. Ajouter un fournisseur

Ouvrez **Outils d’IA** (`/agent-tools`). Chaque outil officiel indique s’il est installé
et connecté. Installez l’outil que vous voulez et suivez son propre parcours de
connexion.

Pour utiliser plutôt une clé d’API ou un modèle local, ouvrez **Outils**, choisissez
**Fournisseurs** et appuyez sur **Ajouter une clé d’API**. Voir
[ajouter un fournisseur](/fr/how-to/add-a-provider/).

## 5. Démarrer une session sur un dossier

1. Ouvrez **Sessions** et choisissez **Nouvelle session**.
2. Choisissez un outil prêt et un dossier du serveur.
3. Appuyez sur **Démarrer** et envoyez votre premier message dans la conversation.

Sous Linux, la session s’exécute dans le confinement du système d’exploitation. Les
sessions et les comptes de chaque personne lui appartiennent, ceux de l’administrateur
compris.

## 6. Utiliser le terminal, le diff et Git

Chaque session a un vrai terminal dans son dossier. Choisissez **Ouvrir un terminal**
dans la session. **Nouveau terminal** en ouvre un autre.

L’onglet **Modifications** montre, sous forme de diff, ce que la session a changé dans
le dossier. L’onglet **Fichiers** parcourt, affiche, téléverse et télécharge les fichiers
de la session. La section **Git** indexe, valide et change de branche. Un push ou une
pull request demande une seule approbation pour toute la publication.

Git ne s’exécute dans le terminal que dans un dépôt dont la configuration ne peut ni lancer un programme ni envoyer des identifiants ailleurs, ou dans un dépôt que vous avez accepté tel qu’il est maintenant ; tout autre dépôt est refusé avec la commande qui l’accepte, `olivares git trust <path>`, ou **Accepter un dépôt Git…** dans le menu du terminal. Une modification ultérieure de la configuration met fin à l’acceptation, et un agent ne peut jamais accepter. Voir [Git dans le terminal d’une personne](/fr/reference/session-runtime-api/#git-dans-le-terminal-dune-personne-olivares-ai-community).

## 7. Vérifier l’enregistrement signé

Olivares AI écrit un enregistrement signé de ce qui s’est exécuté. Ouvrez **Registre
d’audit** dans la console pour le lire. Pour vérifier que l’enregistrement est intact,
vérifiez-le depuis la ligne de commande.

La ligne de commande demande `curl`, `python3` et le fichier `olivares-ca.crt` que vous
avez enregistré à l’étape 2. Lisez d’abord l’identifiant de votre tenant depuis le
serveur. Saisissez votre propre adresse e-mail, puis le mot de passe à l’invite. Les
commandes fonctionnent dans bash et dans zsh :

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

Ensuite, sur le serveur, en tant qu’utilisateur qui l’exécute :

```bash
olivares audit verify --tenant "$TENANT"
```

Les deux commandes d’audit lisent le répertoire de données qu’utilise
`olivares quickstart`. Un serveur démarré depuis l’unité systemd fournie par les paquets
garde ses données dans `/var/lib/olivares`, que seul l’utilisateur `olivares` peut lire :
exécutez-les en tant que cet utilisateur et ajoutez `--data-dir /var/lib/olivares`, par
exemple `sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`.

Le rapport est en JSON. `chain` et `event_sigs` couvrent chaque événement. `status` vaut
`ok` quand un point de contrôle signé couvre la chaîne, et `latest_attested_at` indique
quand ce point de contrôle a été signé. Le serveur en signe un à la fin de la
configuration initiale, à chaque démarrage et selon un calendrier : un nouveau serveur
indique donc déjà `ok`. `unattested` signifie qu’aucun point de contrôle signé n’existe
encore. Ce n’est pas une altération. Les entrées écrites après le point de contrôle le
plus récent sont couvertes par le suivant. Pour les couvrir maintenant, écrivez un point
de contrôle et vérifiez de nouveau. Avec `--strict`, la commande se termine avec le
statut 0 seulement quand le statut est `ok` :

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer : la carte d’accès

La carte d’accès demande Olivares AI Engineer. Rien dans les étapes ci-dessus ne
l’utilise.

Un serveur avec Olivares AI Community refuse toute requête à la carte d’accès, lectures
comprises. Il répond `403` avec le code `edition_required` et nomme Olivares AI Engineer.

Sur un serveur avec une licence Olivares AI Engineer
([installer une licence](/fr/how-to/install-a-license/)), la carte d’accès est désactivée
sur un serveur neuf. Un administrateur active **Carte des accès** dans
**Paramètres > Modules** et choisit **Appliquer**. Le changement s’applique
immédiatement et aucune session en cours ne s’arrête. Ensuite, deux requêtes lisent le
graphe et sa dérive Permitted-vs-Observed :

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

Sur un serveur avec Olivares AI Community, comme dans cette vérification, les deux
requêtes affichent le `403`.

`$BASE`, `$TOKEN` et `$TENANT` sont ceux de l’étape 7. Le graphe n’est complet que dans
la mesure des sources que vous connectez : voir [connecter une source](/fr/how-to/connect-a-source/)
et la référence de la carte d’accès (Olivares AI Engineer). La
vérification de cette page prouve le refus sur Olivares AI Community. Elle ne mesure pas
les réponses d’un serveur avec Olivares AI Engineer.

Les routes `/v1/m/accessmap/*` ne font pas partie du contrat stable du noyau de
{{core-paths}} chemins. Elles sont publiées dans un document bêta séparé, la
[référence des routes de module](/reference/api-beta/).

## Vérifier cette page vous-même

Les commandes de cette page sont le test. Depuis une copie du dépôt,
`scripts/check-docs-commands.py` lit chaque bloc `bash` de cette page et des deux
tutoriels, et exécute exactement ces caractères, dans l’ordre, sur une installation neuve
d’un binaire construit depuis l’arbre. Un bloc qui ne doit pas s’exécuter est marqué dans
la source de la page avec son motif. La vérification fait l’étape du navigateur, créer le
premier administrateur, avec la requête de configuration, et elle ne démarre aucune
session : les étapes 4 à 6 n’en font donc pas partie. Un second test,
`TestFirstHourPagesMatchThePlacement`, vérifie les marqueurs d’édition et les blocs de
commandes d’API de ces pages par rapport au placement du serveur, et vérifie les
éditions payantes nommées par rapport aux marqueurs de leur paragraphe.

```bash
task smoke:quickstart
```

## Étapes suivantes

- [Votre première heure](/fr/how-to/first-hour/) : l’installation Docker Compose, pas à pas.
- [Nœud unique (systemd)](/fr/tutorials/getting-started/single-node/) : un service sur une machine Linux.
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/) : sauvegarder le serveur et le restaurer sur une seconde machine.
- [Durcissement de la sécurité](/fr/how-to/security-hardening/) : valeurs par défaut sécurisées et vérification d’une version.
- [Limites](/fr/start/honesty-and-limits/) : ce qui fonctionne aujourd’hui et ce qui ne fonctionne pas.
