---
title: "Le serveur, pour l’administrateur système"
description: >-
  Ce que le serveur Olivares AI conserve et où, comment son magasin de secrets est
  scellé et comment changer la clé, qui atteint le serveur, ce qui se passe quand
  une personne part, ce que décide le réseau et comment surveiller, sauvegarder,
  restaurer et mettre à jour.
---

Cette page s’adresse à la personne qui installe et entretient le serveur. Elle dit
ce que le serveur conserve, où, et qui peut l’atteindre. Chaque capacité nomme son
édition : Olivares AI Community, Olivares AI Engineer ou Olivares AI Business. Le
magasin, son scellement, le changement de clé, la sauvegarde, la restauration et la
mise à jour existent dans toutes les éditions.

## Ce que le serveur conserve, et où

Le répertoire de données contient tout ce que le serveur conserve. Un paquet utilise
`/var/lib/olivares`. L’image de conteneur utilise un volume monté au même chemin.
Un binaire lancé sans `--data-dir` utilise `$OLIVARES_DATA_DIR`. Si cette variable
n’est pas définie, il utilise `./olivares-data` lorsqu’une installation s’y trouve
déjà (l’ancien défaut), sinon `$XDG_DATA_HOME/olivares`, sinon
`~/.local/share/olivares`. Pour un paquet, les
réglages du service sont dans `/etc/olivares/olivares.env`.

| Dans le répertoire de données | Ce que c’est |
| --- | --- |
| `olivares.db` | Le magasin : personnes, organisations, réglages, enregistrements de sessions, le magasin de secrets et le registre d’audit. Avec `--engine postgres`, le magasin est la base PostgreSQL et les fichiers ci-dessous restent ici. |
| `audit-signing.key` et les autres fichiers `*-signing.key` | Les clés de signature du serveur. |
| `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key` | Les clés qui scellent les clés de fournisseur et les secrets, les graines d’authentificateur, les secrets d’authentification unique et les secrets d’événements. Le serveur refuse un fichier de clé que d’autres utilisateurs peuvent lire. |
| `tls.crt`, `tls.key`, `tls.crt.ca`, `tls.key.ca` | Le certificat du serveur et sa propre autorité de certification. |
| `setup.token` | Le hachage du jeton de configuration à usage unique. Il est supprimé dès que le premier administrateur existe. |
| `accounts/`, `tool-logins/`, `profile-homes/` | Les répertoires personnels et les connexions des outils d’IA, décrits plus bas. |
| `tools/` | Les outils officiels que le serveur a installés. |
| `backups/` et `dr-recovery.key` | Les lots de sauvegarde planifiés et la clé qui les scelle. |

Une session n’atteint jamais le répertoire de données, sauf ses propres répertoires
de compte et son dossier. Le serveur confine chaque session pour qu’elle ne puisse
lire ni la base de données, ni `secret-store.key`, ni la configuration du serveur,
ni les connexions d’outils de l’utilisateur qui exécute le serveur. Un hôte qui ne
peut pas confiner les sessions refuse de les démarrer.

## Ce qui s'exécute en root

Le serveur s'exécute sous l'utilisateur `olivares`. Son unité systemd lui donne une
seule capability, `CAP_NET_BIND_SERVICE`, pour que la console puisse écouter sur un
port inférieur à 1024, comme 443. Aucune session, aucun terminal et aucune commande
Git ne la reçoit.

Avec les paquets `.deb` et `.rpm`, `olivares.service` exécute deux commandes
courtes en root à chaque démarrage, avant le serveur. La première vérifie qu'aucun
retour arrière interrompu n'a laissé les données à moitié restaurées. La seconde
rend à `olivares` les fichiers de licence et d'activation quand une commande lancée
avec `sudo` a laissé root comme propriétaire. Elle travaille sur une liste fixe de
fichiers de `/var/lib/olivares` et ne change que le propriétaire et les droits.

Ces paquets installent aussi un service qui s'exécute en root,
`olivares-edition-switch.service`. Il remplace le paquet d'Olivares AI Community
par le paquet sous licence, pour qu'un administrateur puisse changer d'édition
depuis la console.

- **Quand il s'exécute.** Le paquet active `olivares-edition-switch.path`, qui
  surveille le fichier `/var/lib/olivares/public/license.changed`. Le serveur le
  modifie quand quelqu'un active ou retire une licence, et quand la licence se
  renouvelle ou se termine. Un serveur qui n'a jamais eu de licence ne démarre pas ce service.
- **À quoi il se fie.** Il ignore le contenu de ce fichier. Il vérifie la
  signature de la licence et de l'identifiant de paquets avec la clé contenue dans
  le programme, et il ne suit aucun lien symbolique.
- **Ce qu'il change.** Avec une licence valide, il écrit le dépôt de paquets
  d'Olivares AI et installe `olivares-business` avec `apt-get`, `dnf` ou `zypper`,
  jamais dans une version plus ancienne que celle qui tourne. Sans licence valide,
  il désactive ce dépôt et ne retire aucun paquet.
- **Comment le désactiver.** Exécutez
  `sudo systemctl disable --now olivares-edition-switch.path`. Une mise à jour
  conserve votre choix. Pour changer d'édition plus tard, exécutez
  `sudo olivares edition-switch`.

Le paquet pour Arch Linux contient les mêmes fichiers et ne les active pas.
Olivares AI Server a son propre service pour cela et n'utilise pas celui-ci.

## Comment le magasin de secrets est scellé

Chaque secret que le serveur conserve est une ligne du magasin, scellée en
AES-256-GCM sous une seule clé, la clé du magasin de secrets. La ligne est liée à sa
portée, si bien qu’une valeur scellée ne peut pas être déplacée vers une autre
portée. Les lignes sont des clés de fournisseur, les secrets qu’utilisent les
sessions, les identifiants MCP et de connexion, les identifiants d’hôtes Git et les
éléments du coffre. Si aucune clé n’est disponible, le serveur refuse de stocker ou
d’ouvrir un secret. Il n’en stocke jamais en clair.

La clé est le fichier `secret-store.key` du répertoire de données, créé au premier
démarrage. Lorsque plusieurs serveurs partagent un magasin, définissez plutôt
`OLIVARES_SECRET_STORE_KEY` (32 octets, base64) à la même valeur sur chaque serveur.

Le serveur ne démarre qu’avec la clé sous laquelle le magasin est scellé. Le
magasin enregistre une valeur de contrôle de sa clé : un MAC à clé sur une
étiquette fixe, jamais la clé elle-même. Chaque serveur du magasin lit la même
valeur. Au démarrage, `olivares serve` compare la clé reçue à cette valeur avant
d’ouvrir un écouteur. Si elles diffèrent, le serveur ne démarre pas et se termine
avec un code de sortie non nul. Il affiche ceci, où `<source>` est le chemin du
fichier de clé ou `OLIVARES_SECRET_STORE_KEY` :

```text
Error: secret store key does not match the key in effect for this store: this node reads it from <source>. Give this node the key the store's other nodes use: set OLIVARES_SECRET_STORE_KEY to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the secret-store.key this store was sealed under (a backup taken with it holds it). No stored secret was opened or written.
```

Le refus n’ouvre aucun secret et n’en écrit aucun. Un magasin créé avant que la
valeur de contrôle existe n’en a pas : le serveur ne démarre alors que si sa clé
ouvre un secret stocké, et enregistre la valeur à ce démarrage. Un magasin sans
secret l’enregistre à son premier démarrage. Une clé qui n’ouvre aucun des secrets
est refusée, et rien n’est enregistré. Un serveur PostgreSQL qui n’est pas
l’écrivain actif n’enregistre rien et n’est pas refusé pour cela. Une commande
autre que `serve` à laquelle on donne une clé qui n’est pas celle du magasin
s’exécute avec le magasin de secrets fermé : elle n’ouvre ni ne stocke aucun
secret. L’écriture qui scelle un secret vérifie aussi la clé contre la valeur de
contrôle du magasin dans sa propre transaction, et l’API signale un refus par
`503 secret_store_key_mismatch`. `olivares doctor` dit la même phrase avec son
contrôle `secret-store-key` et ne change rien. Ses statuts sont dans
[Dépannage](/fr/how-to/troubleshooting/#contrôle-secret-store-key) (en anglais).

Pour changer la clé, arrêtez le serveur, faites une sauvegarde, puis effectuez la
rotation :

```sh
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
```

La commande refuse de s’exécuter tant qu’un serveur répond sur le répertoire de
données. Elle vérifie la sauvegarde, ouvre chaque secret avec la clé en vigueur et le
scelle à nouveau sous la nouvelle clé dans une seule transaction de base de données,
puis remplace le fichier de clé. Elle fonctionne avec SQLite et avec PostgreSQL. Si
elle s’arrête en cours de route, relancez-la pour terminer, ou ajoutez `--abandon`
pour garder l’ancienne clé lorsqu’aucun secret n’a été scellé avec la nouvelle.
Tant que l’un des deux n’est pas fait, le serveur ne démarre pas. Lorsque la clé
provient de la variable, la commande écrit la nouvelle clé dans le fichier nommé par
`--next-key-file` et ne scelle à nouveau les secrets qu’avec
`--confirm-every-node-gets-the-next-key` : définissez la variable sur chaque serveur
à partir de ce fichier avant d’en démarrer un seul. La sauvegarde faite avant le
changement contient l’ancienne clé. Celle faite après est la première qui contient
la nouvelle. La commande déplace aussi la valeur de
contrôle du magasin vers la nouvelle clé dans la même transaction : après une
rotation, le serveur démarre avec la nouvelle clé et refuse l’ancienne.

## Les types de secrets, et qui peut faire quoi

Le serveur en conserve deux types. Un secret qu’utilisent les agents est ouvert par
le serveur pour une session, un connecteur ou un fournisseur. Personne ne le relit,
pas même un administrateur. Un secret que lisent les personnes est un élément du
coffre : son propriétaire, ou une personne disposant d’un droit sur un coffre
partagé, le relit, et aucune session ne le reçoit jamais.

| Secret | Qui le saisit | Qui lit la valeur | Ce qui l’utilise | Édition |
| --- | --- | --- | --- | --- |
| Un secret valable pour tout le déploiement, nommé `store:<name>` dans une configuration | Un superadmin, dans la console ou avec `olivares secrets` | Personne | Le serveur, pour les connecteurs et d’autres configurations | Olivares AI Community |
| Une clé de fournisseur | La personne ou l’administrateur qui l’ajoute sous Fournisseurs | Personne | Le serveur, pour les sessions sur cette clé (section suivante) | Olivares AI Community ; un fournisseur partagé avec tout le monde sur le serveur est Olivares AI Engineer |
| Un secret pour les sessions, enregistré avec sa variable et une adresse HTTPS, puis accordé | Un administrateur de l’organisation le stocke, l’enregistre et l’accorde | Personne | Les sessions de chaque personne à qui il est accordé, avec les outils nommés sous le tableau | Olivares AI Engineer pour une personne ; Olivares AI Business pour un groupe ou un département |
| Un élément de coffre personnel | Cette personne | Cette personne | Rien : aucune session ne le reçoit | Olivares AI Community |
| Un élément de coffre partagé | Une personne ayant le droit d’éditeur | Les personnes ayant un droit de lecteur | Rien : aucune session ne le reçoit | Olivares AI Business pour créer et partager un coffre |


Un secret accordé n’entre jamais dans la session. La session détient une valeur de
substitution, et le serveur ajoute la vraie valeur aux requêtes qui vont à l’unique
adresse HTTPS que déclare le secret. Le serveur demande à nouveau, à chaque requête,
si l’autorisation couvre encore la personne et quelle valeur détient le magasin :
une autorisation retirée ou expirée arrête l’usage suivant, et une valeur remplacée
est utilisée aussitôt. Retirer une autorisation arrête les sessions qu’elle ne couvre
plus. Le premier usage d’un secret par une session est une entrée du registre
d’audit, avec la personne, la session, le secret et l’adresse, et jamais la valeur.

Dans Olivares AI Engineer et Business, le serveur écrit aussi chaque usage d’un
secret stocké dans le registre d’audit signé avant de remettre la valeur.
L’entrée `secret.use` nomme le type d’usage, la personne, la session,
l’autorisation par laquelle le secret est arrivé et, dans Olivares AI Business,
le département de la personne. Elle ne contient jamais la valeur. Cela couvre les
secrets d’une session, accordés ou joints, les identifiants des serveurs MCP et
des publications Git, les identifiants des connexions (Olivares AI Business) et
les références `store:` d’une configuration. Il y a une entrée par secret et par
session, et hors d’une session une par secret et par consommateur à chaque
démarrage du serveur. Un usage dont l’entrée ne peut pas être écrite est refusé,
et un usage refusé est une entrée `secret.use.refused` avec son motif. Le dernier
usage du secret, avec la personne et la session, est stocké avec le secret,
survit à un redémarrage et figure dans la réponse de `GET /v1/console/secrets`.
Olivares AI Community n’écrit aucune entrée d’usage et ne garde le dernier usage
que jusqu’à l’arrêt du serveur. Dans toutes les éditions, chaque ouverture d’un
élément du coffre personnel d’une personne est une entrée du registre d’audit.

Un secret accordé est disponible dans toute session native sur ce serveur (chaque session
native s’exécute derrière le proxy par session) et dans les sessions en conteneur à
politique déclarée. OpenCode sur sa propre connexion ne démarre qu’avec un modèle
d’OpenCode Zen, d’OpenCode Go ou d’une connexion ChatGPT ; avec tout autre modèle, ou sans
modèle dans le lancement ni dans la configuration OpenCode, le lancement est refusé avec le
motif. Les sessions en conteneur non liées et les sessions exécutées sur un autre nœud
démarrent sans secrets accordés, et la session le dit en une phrase.

Sur SQLite, exécutez `olivares secrets` contre un serveur arrêté. La console et
l’API fonctionnent pendant que le serveur tourne.

## La clé de fournisseur de l’organisation et ce que reçoit un outil

La clé reste dans le serveur. Une session sur une clé de Fournisseurs reçoit un
jeton qui lui est propre, créé pour ce démarrage, dans la variable où son outil lit
la clé. Le proxy de session du serveur détient la clé et la met à la place du jeton,
uniquement à l’adresse propre du fournisseur. Un jeton copié hors de la session ne
reçoit aucune réponse du fournisseur. Le proxy d’une autre session le refuse, et
aucun proxy ne le détient après la fin de la session. Cela fonctionne pour Claude
Code avec une clé Anthropic, Codex avec une clé OpenAI ou compatible OpenAI, Antigravity
avec une clé Gemini, OpenCode avec une clé Anthropic,
OpenAI, xAI ou compatible OpenAI, Qwen Code avec une clé OpenAI ou compatible OpenAI,
Mistral Vibe avec une clé compatible OpenAI, et Kimi Code ou GLM Agent avec une clé
Anthropic ou compatible OpenAI. Pour tout autre outil ou type de clé, la session est refusée avec
la raison. Elle ne se rabat jamais sur une clé de l’environnement. Un fournisseur
partagé avec tout le monde sur le serveur relève d’Olivares AI Engineer. Affecter
des fournisseurs et des outils à des personnes, des groupes ou des départements
relève d’Olivares AI Business.

## Ce qui reste hors du magasin

Deux choses ne sont pas dans le magasin, chacune pour une raison.

La connexion propre d’un fournisseur, celle d’un abonnement, appartient à son
propriétaire. L’outil l’écrit dans ses propres fichiers, dans un répertoire personnel
sous `accounts/`, `tool-logins/` ou `profile-homes/`. Un répertoire personnel sous
`accounts/` a le mode 0700 : seul l’utilisateur qui exécute le serveur peut le lire.
Un compte créé comme connexion propre d’une personne n’est utilisé que par cette
personne. Aucune autre personne n’y accède, et un administrateur n’en voit que les
métadonnées. Le serveur ne copie pas la connexion dans le magasin.

Les clés propres du serveur sont des fichiers du répertoire de données : les clés de
signature, les quatre clés de scellement et la clé TLS. Une clé ne peut pas se
trouver dans le magasin qu’elle scelle.

## Le réseau, tel qu’il est

Le routeur, le pare-feu, le DNS et le Linux de votre organisation décident des
adresses que ce serveur et ses sessions atteignent. Olivares AI ne tient une session
à l’écart que d’un endroit, le serveur lui-même : l’outil d’une session et son
terminal atteignent le réseau de votre organisation et internet, jamais la boucle
locale du serveur ni ses propres adresses, les réseaux des conteneurs où il tourne
(un réseau Compose ou de pont) ni le service de métadonnées du cloud et toute autre
adresse lien-local. Un refus dit lequel c’était. La clé
du fournisseur de l’organisation n’entre jamais dans une session : la session détient
son propre jeton, que seul le serveur remplace par la clé, à l’adresse du fournisseur
lui-même. Ce que chaque outil appelle, pour votre pare-feu, figure dans
[Network destinations per tool](/fr/reference/network-destinations/) (en anglais).

Une session garde un réseau à elle, routé vers le réseau du serveur par pasta
(paquet `passt`), ou par slirp4netns là où pasta manque ou ne peut pas rejoindre une session
(le pasta plus ancien de Debian 12) ; les paquets
exigent l’un des deux. Lorsque `/dev/net/tun` est visible par le moteur (l’unité systemd des paquets, qui
garde `PrivateDevices=true` et monte ce seul périphérique, binaire au premier
plan, Alpine OpenRC ou conteneur avec `--device /dev/net/tun`), tout protocole sort : Git
par SSH, une base de données de votre réseau, tout TCP ou UDP. La boucle locale du serveur
lui-même (son API, une base de données locale) est hors de portée d’une session, et rien du
serveur n’est redirigé vers une session. Sans `/dev/net/tun` (un hôte ou un conteneur sans
`--device /dev/net/tun` qui n’en a pas), les sessions natives et les terminaux
de dossier n’atteignent que HTTP et HTTPS par le proxy de session.

## Qui atteint le serveur

Le serveur écoute par défaut sur toutes les interfaces : le port 8443 pour la
console et l’API, et le port 8444 pour l’écouteur gRPC qu’utilisent les collecteurs.
Les navigateurs n’ont besoin que du 8443. Définissez
`--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` dans `OLIVARES_EXTRA_ARGS`
pour limiter le serveur à sa propre machine. Derrière un proxy inverse, indiquez le
proxy dans `--login-trusted-proxies`.
Pour déplacer la console sur un autre port ou servir le certificat de votre entreprise, voir [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/).

Il n’y a aucun compte par défaut. Le premier administrateur vient du jeton de
configuration à usage unique, comme dans
[Installer Olivares AI sur votre réseau](/fr/how-to/install-on-your-network/). Les
personnes se connectent avec une adresse e-mail et un mot de passe. Un
administrateur peut exiger un code d’authentificateur ou une passkey comme
vérification supplémentaire pour les actions d’administration. La connexion avec le
fournisseur d’identité propre de l’organisation relève d’Olivares AI Business.

## Ce qu'une personne atteint

Dans Olivares AI Engineer, la console répond à un administrateur à une question : qu'atteint cette personne, et par quelle attribution ? Dans Personnes, choisissez **Ce que <nom> atteint** sur la ligne d'une personne. La vue liste les dossiers, les fournisseurs, les secrets que les agents utilisent et les serveurs MCP que la personne atteint, et nomme l'attribution par laquelle chacun arrive : « Via Engineering », « Via le rôle de membre », « Accordé à <nom> », « Toutes les sessions ».

Le serveur calcule la vue avec les règles qui décident d'une session, donc elle ne peut pas lister ce qu'une session ne recevrait pas. Elle montre des noms et des libellés, jamais une valeur secrète, un identifiant ou une adresse, et rien qui appartienne à la personne elle-même : son dossier personnel, son propre coffre, sa propre connexion à un outil. Une personne lit sa propre portée. Celle d'une autre est lue par un administrateur des personnes, et chaque liste seulement avec la permission de la page où ce genre de chose s'administre. Une personne suspendue ou retirée n'atteint rien, et la vue le dit.

La portée d'un groupe et d'un département, ainsi que les connexions et les coffres partagés d'une personne, font partie d'Olivares AI Business ; sous Olivares AI Engineer, la vue les nomme comme tels. Olivares AI Community n'a pas cette vue.

## Quand une personne part

Un administrateur retire une personne de l’organisation dans la console (Personnes,
Retirer) ou avec `DELETE /v1/members/{id}`. Aucune commande `olivares members` n’en
retire. Retirer une personne existe dans toutes les éditions. Ce qu’une personne
atteignait par un secret pour sessions relève d’Olivares AI Engineer, et ce qui lui
venait par un groupe ou un département relève d’Olivares AI Business. Les paragraphes
suivants disent quelle partie demande quelle édition. Le serveur refuse de retirer
le compte de l’administrateur lui-même, une personne au-dessus du rôle de
l’administrateur et le dernier propriétaire actif de l’organisation.

Le retrait est un seul acte. Dans une transaction, le serveur supprime
l’appartenance de la personne et ses lignes dans les groupes de l’organisation,
la sort des cibles des serveurs MCP de l’organisation qui la nomment (les serveurs
MCP relèvent d’Olivares AI Engineer), et révoque
les jetons et les sessions de connexion limités à l’organisation. Son jeton est
refusé dès lors. Le compte lui-même et les autres organisations de la personne ne
changent pas. Dans Olivares AI Business, un annuaire qui déprovisionne ou désactive la
personne exécute le même acte sans administrateur.

La passe de retrait que le retrait réveille termine ensuite le travail. Elle
supprime les autorisations accordées à la personne, arrête ses sessions en cours
avec la raison `Access ended for <person>`, termine ses terminaux, retire les
comptes d’outils d’IA propres à la personne et supprime leurs répertoires de
connexion de ce nœud. Le travail de la personne est conservé : les enregistrements
de sessions, les dossiers et les fichiers restent, arrêtés, pour qu’un
administrateur les transmette. Une session dont le processus d’outil peut encore
tourner garde le retrait ouvert jusqu’à la fin du processus.

Une personne qui quitte un groupe ou un département (Olivares AI Business) garde ses propres
autorisations, mais pas ce qui lui venait par le groupe. Un secret pour sessions
accordé à un groupe est détenu par chaque session en cours de ses membres, et
sortir un membre du groupe ne change aucune autorisation. Le serveur demande donc
à la place : toutes les cinq secondes ou plus tôt, il demande à chaque session en
cours qui détient un secret accordé si sa personne en dispose encore. Une session
dont la personne n’en dispose plus s’arrête avec cette raison :

```text
stopped because <secret> is no longer granted to the person who started this session; resume it to continue without that secret
```

Cela vaut pour toute façon de quitter un groupe : un administrateur, SCIM ou LDAP.
Une session que la personne démarre ensuite ne détient rien du groupe, et ceux qui
y restent gardent ce qui est à eux.

Une personne qui pouvait lire un mot de passe le connaît encore après son départ.
Le retrait conserve donc, par nom, ce que l’organisation devrait remplacer. Un
administrateur le lit, une fois la personne partie, avec
`GET /v1/members/{id}/to-replace` (permission `user:write`). La réponse contient
`session_secrets`, les secrets donnés aux sessions de la personne, et
`vault_items`, les éléments des coffres partagés que la personne pouvait lire. La
seconde liste est toujours vide hors de Olivares AI Business, la seule édition avec des
coffres partagés. Elle contient aussi `removed_at`, et `unread` lorsque les listes
n’ont pas pu être lues avant le retrait. Elle ne contient que des noms, jamais une
valeur. La route répond 404 pour une personne qui n’a jamais été retirée. Chaque
lecture est une entrée du registre d’audit. Aucun écran de la console ni aucune
commande n’affiche encore cette liste : lisez-la par l’API. Si le serveur s’arrête
entre le retrait et l’enregistrement de la liste, la liste est perdue.

## Sauvegarder, et restaurer sur une autre machine

Un serveur se sauvegarde seul dès son premier démarrage : une sauvegarde quotidienne
est enregistrée comme planification, écrite dans `backups/` et scellée avec
`dr-recovery.key`, sauf si vous nommez votre propre fichier de phrase secrète. Ces
fichiers partagent un disque avec les données : copiez donc les lots ailleurs et
gardez la clé hors du serveur.
[Sauvegarder et restaurer](/fr/how-to/backup-and-restore/) donne les commandes.

Pour restaurer sur une autre machine :

1. Installez Olivares AI sur la nouvelle machine. Un paquet démarre le service aussitôt :
   arrêtez-le avec `sudo systemctl stop olivares`. Une restauration refuse de
   s’exécuter tant qu’un moteur répond pour le répertoire de données.
2. Copiez-y un lot et son fichier de phrase secrète ou de clé.
3. Exécutez `sudo olivares dr restore --in <lot> --passphrase-file <fichier> --data-dir /var/lib/olivares --force --operator "<your name>" --reason "<why>"`.
   `--force` et la déclaration de qui restaure et pourquoi remplacent le nouveau
   serveur vide que le paquet a démarré. Ce que la restauration écrit appartient au
   compte du service, comme les fichiers propres du moteur.
   Ajoutez `--files-root <répertoire>` pour placer les dossiers enregistrés sous un
   répertoire de la nouvelle machine.
4. Lisez la dernière ligne. `key custody intact` signifie que chaque valeur scellée
   s’ouvre. Si elle indique `sealer keys NOT restored`, elle nomme chaque clé. Une
   clé qui venait d’une variable `OLIVARES_*_KEY` sur l’ancien serveur n’est pas
   dans le lot : définissez la même valeur sur la nouvelle machine, pour la
   restauration et pour le service. Faites de même pour
   `OLIVARES_EXECUTION_ENVIRONMENT_ID` si l’ancien serveur la définissait.
5. Arrêtez l’ancien serveur. Le serveur restauré est le même serveur déplacé, avec la
   même identité : les deux ne doivent donc pas fonctionner ensemble.
6. Démarrez le nouveau serveur (`sudo systemctl start olivares`). Le lot contient les
   fichiers TLS du serveur : le nouveau serveur sert donc le certificat de l'ancien, aux
   noms pour lesquels son autorité a été créée. Faites pointer ces noms vers la nouvelle
   machine : les appareils qui faisaient confiance à l'ancien serveur n'ont rien à faire.
   Un appareil qui a fait confiance à la première autorité de la nouvelle machine doit
   faire confiance à celle qui est restaurée, comme dans
   [Installer Olivares AI sur votre réseau](/fr/how-to/install-on-your-network/). Les
   fichiers propres à la nouvelle machine restent à côté sous `*.pre-restore-<time>`.

## Surveiller le serveur dans la console

La console a trois écrans pour la personne qui fait tourner le serveur. Ils sont
dans toutes les éditions. Sauvegardes et Mises à jour sont réservés à un
administrateur du serveur : le compte superadmin, permission `system:admin`.
Exploitation s’ouvre avec `health:status:read` et ne montre l’hôte qu’à un
administrateur du serveur. Une personne qui peut l’ouvrir sans cette permission
voit une note qui dit qui le peut.

**Exploitation** (`/operations`). La section Hôte s’ouvre sur une phrase. C’est
« L’hôte a assez de disque et de mémoire. » sauf si le disque qui contient les
dossiers de session, ou la mémoire, est utilisé à 90 % ou plus. Elle nomme alors
chacun, par exemple « Le disque qui contient vos données est plein à 95 %. La
mémoire est utilisée à 94 %. » En dessous se trouvent la charge, le CPU et la
mémoire des dernières 24 heures, chaque système de fichiers et le disque
qu’utilise chaque dossier de session. Un hôte qui n’est pas Linux dit qu’il ne peut
pas fournir ces chiffres. Une personne qui a `sessions:live:read` voit aussi les sessions en cours par outil
et par personne. Un administrateur du serveur voit en plus, parmi les chiffres du
haut, la dernière sauvegarde. Elle indique
depuis combien de temps elle a eu lieu, ou « Aucune pour l’instant », ou « Plus
ancienne que votre objectif de sauvegarde » lorsque l’objectif de point de
reprise de la planification est dépassé. Elle ouvre Sauvegardes.

**Sauvegardes** (`/backups`). La liste montre chaque bundle avec sa date, sa
taille, sa durée, son moteur et s’il a été vérifié. Vous pouvez créer une
sauvegarde (la phrase secrète que vous donnez scelle le bundle), en télécharger
une, inspecter son manifeste, c’est-à-dire ce qu’une restauration ramènerait et ce
qui n’y est pas, et en supprimer une. L’onglet Planification règle l’expression
cron, la rétention en jours et le double contrôle. Pour restaurer, envoyez un
fichier `.drbundle`, donnez sa phrase secrète et tapez `RESTORE`. La restauration
se termine par l’instruction de redémarrer le serveur. Avec le double contrôle
activé, une restauration lancée depuis la console attend l’approbation d’un second
compte administrateur distinct, et la suppression d’une sauvegarde aussi.
Désactiver le double contrôle prend effet une heure plus tard. Il ne couvre pas
`olivares dr restore` sur l’hôte. Un magasin PostgreSQL ne se restaure que vers une
cible séparée et vide, et un second administrateur doit l’approuver.
[Sauvegarder et restaurer](/fr/how-to/backup-and-restore/) donne les commandes.

**Mises à jour** (`/updates`). Elle montre la version qui tourne, la version
signée la plus récente du canal du serveur, si sa signature est vérifiée et les
cinq premières lignes de ses notes. **Vérifier à nouveau** interroge le canal par
le réseau. La page dit de sauvegarder d’abord. Son bouton d’installation vérifie
la version signée, remplace le binaire et redémarre le serveur une fois. Le
redémarrage arrête les sessions en cours, et chacune peut être reprise ensuite. Là
où la console ne peut pas installer, la page dit d’exécuter `olivares upgrade` sur
le serveur. Pour revenir en arrière, restaurez sur la version précédente la
sauvegarde faite d’abord. Sur l’appliance Olivares AI,
`sudo olivares upgrade rollback` le fait.

## Mettre à jour

Faites d’abord une sauvegarde. Mettez à jour un paquet avec le gestionnaire de
paquets, ou un binaire avec `olivares upgrade`. Une mise à niveau `.deb` ou `.rpm`
prend un instantané du magasin avant que le serveur ne le migre. Sur PostgreSQL, le
paquet refuse la mise à niveau avant de décompresser, sauf si le service a
`--admin-dsn` dans `OLIVARES_EXTRA_ARGS` (ou `--allow-privileged-db-role`) ou, pour
le PostgreSQL que le serveur gère lui-même, un `postgres/admin.dsn` enregistré dans
le répertoire de données, et si `pg_dump` est installé. Le refus nomme ce qui
manque.
[Mettre à niveau et revenir en arrière](/fr/how-to/upgrade-and-rollback/) donne les
étapes et le chemin du retour.
