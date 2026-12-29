---
title: "Sauvegarder et restaurer"
description: >-
  Des sauvegardes chiffrées, sûres pour la continuité du ledger, avec olivares
  dr : bundles planifiés pour SQLite et Postgres, la restauration qui vérifie la
  chaîne, l'exercice que vous pouvez exécuter sans toucher à la production — et
  les deux clés qui décident si vos preuves survivent.
---

La sauvegarde d'Olivares AI a une tâche plus difficile que la plupart : il
doit revenir avec son **ledger à altération détectable dont l'intégrité est prouvée**. `olivares dr` est
construit autour de cette exigence — chaque bundle enregistre les pointes de
chaîne par tenant, la restauration **échoue avec un code non nul si le ledger
restauré n'est pas sûr pour la continuité**, et `dr drill` vérifie la
continuité du ledger, de la sauvegarde à la restauration, sur un ledger
synthétique dans un répertoire de travail, puis affiche la RTO mesurée ; avec
`--scratch-dsn`, il exécute le même aller-retour sur PostgreSQL, dans des bases
jetables, et affiche cette RTO à côté de celle de SQLite. Il ne vérifie pas les
droits, la garde des clés ni les effets postérieurs au point de restauration, et
il ne touche pas un répertoire de données de production.

Le bundle est chiffré sous une **KEK que vous fournissez** — une phrase secrète
dérivée par Argon2id (`--passphrase-file`) ou une clé brute de 32 octets issue de
votre KMS (`--kek-key-file`) ; l'une des deux exactement est requise. Les clés de
signature de l'audit et du catalogue voyagent **scellées** à l'intérieur du
bundle.

**Le contrôle de restauration DR enregistré prend en charge PostgreSQL 15, 16, 17 et 18** (mesuré sur 15.19, 16.15, 17.11 et 18.6). Les autres versions majeures sont refusées avec `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)`, où `<major>` est la version majeure détectée du serveur. Un contrôle n'est jamais réparé : après une mise à niveau majeure de l'installation existante, un contrôle qui ne correspond pas au catalogue et aux permissions de la nouvelle version est refusé.

La licence du serveur voyage elle aussi scellée dans le bundle, avec le document
de confiance qui la vérifie. Restauré sur le serveur où il a été créé, le bundle
rend la licence, qui continue de fonctionner ; une licence que ce serveur détient
déjà est conservée. Le serveur est reconnu à son identifiant de machine
(`/etc/machine-id`) : une machine virtuelle clonée avec le même identifiant compte
comme le même serveur et récupère la licence ; donnez donc à un clone son propre
identifiant (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`) avant d'y
restaurer. Une licence n'est active que sur un serveur à la fois et c'est
le service de licences qui la déplace : restauré sur un autre serveur, le bundle
n'apporte que le document de confiance. La restauration le dit avant de commencer
et sur sa dernière ligne : le serveur revient sans licence active, et elle donne
la commande qui l'active sur place (`sudo olivares activate --transfer`, ou
`sudo olivares license install <file>` pour un fichier de licence). Les bundles
créés avant la 1.0.2<!-- release-fixed --> ne contiennent pas de licence ; sur une édition payante, la
restauration le signale. Une licence fournie par le déploiement via
`OLIVARES_LICENSE_PATH` ou `OLIVARES_LICENSE` reste celle du déploiement : la
sauvegarde la cite parmi ce qu'elle laisse de côté.

## Ce qu'une sauvegarde emporte et ce qu'elle laisse de côté

Chaque entrée du répertoire de données obéit à une règle : le bundle l'emporte ou la laisse de côté pour une raison énoncée.

- **Emporté :** le magasin principal (`VACUUM INTO` sous SQLite, `pg_dump` sous PostgreSQL) et chaque magasin de module déclaré dans le répertoire de données — y compris `session-cockpit` sous Olivares AI Engineer et Business (instantané `VACUUM INTO` sous SQLite ; sous PostgreSQL la base porte les lignes et `session-cockpit` la clé et le certificat du nœud) ; les clés de signature et de scellement, les trousseaux locaux de communication, `execution-environment-id`, les fichiers TLS du répertoire de données, les fichiers de renouvellement ACME (`acme.json`, `acme-account.key`, `acme-credential-namespace`), la clé d'hôte SFTP (`sftp-host-key`), les journaux d'audit d'activation hors ligne (`enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`), le journal d'audit de rétrogradation forcée (`upgrade-audit.log`) et la garde de licence ; les arborescences de données (`profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, `session-cockpit`) ; ainsi que chaque dossier enregistré sauf ceux portant `backup: false`.
- **Laissé de côté par règle (cité dans `not_included`) :** pièces jointes de messages (`session-attachments`), worktrees Git de session y compris les modifications non validées (`session-worktrees`), historique de terminal (`terminal-history`), le répertoire de liaison de licence `connect/` (ses fichiers d'identité voyagent via la garde de licence sur le même hôte, tandis que les verrous liés à l'hôte restent sur place ; sur un autre hôte, réactivez pour lier), les dossiers des sessions exécutées sans dossier enregistré (`session-workspaces` et, sous Engineer et Business, `local-node-workspaces` — exécutez les sessions dans un dossier enregistré ou copiez ces dossiers à côté de chaque sauvegarde), les fichiers temporaires, d'exécution, verrous, journaux (`olivares.log`) et métriques de l'hôte, les poids de modèles téléchargés (`ollama`, `model-servers`), `backups/` et `dr-recovery.key`, les pierres tombales d'effacement (`erasure-tombstones.jsonl`, `erasure-tombstone.key`, qui ne quittent jamais l'hôte) et les entrées de point de montage (`lost+found`, fichiers de quota, `.snapshots`, `.snapshot`, `.zfs`).
- **Liens symboliques :** un dossier enregistré dont le chemin ou un parent est devenu un lien symbolique est refusé et inscrit dans `not_included` (enregistrez-le de nouveau à son chemin réel ou utilisez un montage bind). Une racine de sous-arborescence du répertoire de données qui est un lien symbolique (`profile-homes`, `session-cockpit`, etc.) est suivie lors de la sauvegarde et restaurée comme un vrai répertoire (les liens internes restent des liens). Les fichiers réguliers de garde et d'état (`*.key`, TLS, ACME, `sftp-host-key`, `upgrade-audit.log`) sont ouverts avec `O_NOFOLLOW` : un fichier lié symboliquement n'est pas copié et figure dans `not_included`.
- **Fichiers ou dossiers inconnus (CLI sortie `7`, API `failed`) :** chaque entrée de premier niveau est décidée individuellement (aucun joker n'ignore un fichier en silence). Si le répertoire de données contient un fichier ou un dossier qu'aucune version du serveur ne déclare, la CLI et l'API écrivent et conservent le bundle sans lui et listent chaque chemin dans `not_included` (type `unknown`). `olivares dr backup`, `dr verify` et `dr drill --from` sortent avec `7` ; les sauvegardes depuis la console, planifiées et les vérifications planifiées se terminent en `failed` avec `failure_reason: "unknown_content"` et les chemins omis. Déplacez vos propres fichiers hors du répertoire de données ou listez leurs noms de premier niveau dans `OLIVARES_DR_LEAVE_OUT` (séparés par des virgules) pour les consigner comme exclus et sortir avec `0`. Un nom géré par le serveur n'est jamais exclu ainsi. Un dossier qui contient un dossier enregistré et autre chose à côté est décidé de la même façon, et son motif nomme ce qui se trouve à côté.
- **Bundles de 1.0.0<!-- release-fixed --> à 1.0.5<!-- release-fixed --> :** ils se restaurent toujours. Comme ils n'enregistrent pas `edition`, `dr restore` et `dr verify` sous Engineer ou Business avertissent avant toute écriture lorsque `session-cockpit` manque (tant sous SQLite que pour la clé et le certificat de nœud sous PostgreSQL). Les bundles plus récents enregistrent `edition`, de sorte que restaurer un bundle Community sur Business ne déclenche aucun faux avertissement. Les bundles de 1.0.0<!-- release-fixed --> à 1.0.5<!-- release-fixed --> n'emportaient ni `acme.json`, `acme-account.key`, `acme-credential-namespace`, `sftp-host-key`, `upgrade-audit.log`, ni `session-cockpit` ; sous 1.0.5<!-- release-fixed -->, conservez des copies à côté de chaque sauvegarde et remettez-les dans `/var/lib/olivares/` (mode `0600` pour les fichiers, propriétaire `olivares:olivares`, plus `restorecon` sous SELinux) après `dr restore` et avant le premier démarrage. `dr restore`, `dr verify` et les notes d'une restauration depuis la console nomment ces fichiers dans un seul avertissement, sauf `session-cockpit`, qui a son propre avertissement sous Olivares AI Engineer et Olivares AI Business. Une restauration sur un serveur qui a ses propres fichiers ACME les laisse en place, car le bundle n'en contient aucun pour les remplacer.

## Sauvegarder

Pendant que le moteur tourne, `olivares dr backup` inscrit la sauvegarde dans le
registre d'audit via le moteur. Connectez la CLI une fois sous le même compte que
celui qui lance la sauvegarde (`sudo` s'exécute en `root` ; une connexion sous
votre propre compte non root ne suffit pas), ou passez `--token-file <file>` (ou
`OLIVARES_TOKEN`) :

```bash
sudo olivares login
```

Connectez-vous avec un compte superadmin, ou utilisez le jeton d'un compte superadmin (`olivares tokens issue --superadmin`) : l'entrée de la sauvegarde dans le ledger concerne tout le serveur, donc le jeton d'une organisation, quel que soit son rôle, est refusé avant que la sauvegarde ne commence.

**SQLite** (nœud unique) — sûr pendant que `serve` tourne (l'instantané utilise
`VACUUM INTO` ; le WAL autorise la lecture concurrente) .

Sur une installation par paquet, le répertoire de données et ses clés appartiennent au compte de service `olivares` : lancez la sauvegarde avec `sudo`, comme la restauration plus bas, et écrivez-la dans un répertoire qui existe. Créez-en un une seule fois, appartenant à root et fermé aux autres :

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Si le répertoire de sortie manque, la commande le dit et le nomme ; si un fichier du répertoire de données n'est pas lisible, elle indique lequel et demande `sudo`.

**Postgres** — un `pg_dump --format=custom` cohérent piloté par la même commande
(ci-dessous), ou bien remettez-lui un dump
pré-fabriqué avec `--snapshot-file`. Piloter le dump directement **exige
`--admin-dsn`** : `pg_dump` maintient `row_security=off` et **avorte** dès qu'il
est exécuté sous le rôle applicatif contre des tables en `FORCE ROW LEVEL
SECURITY` ; la commande **refuse d'entrée de jeu** plutôt que de partir et de ne
rien produire. Pour un RPO quasi nul, `--pitr-ref` produit un bundle
compagnon clés+manifeste qui s'associe à votre configuration PITR d'archivage du
WAL (`deploy/postgres/backup/pitr-setup.md`) ; les scripts wrapper
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` empaquettent le même flux.

Sur une installation postgres-prod, lancez-la en root (après `sudo olivares login`, ou avec `--token-file <file>` pendant que le moteur tourne) avec les connexions que
`olivares setup` a écrites pour le service dans `/etc/olivares/secrets` :

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` est le rôle propriétaire que postgres-prod sépare du rôle
applicatif : la sauvegarde exécute ses contrôles de schéma sous ce rôle et refuse
sans lui. Ne l'omettez que sur une base à rôle unique.

Deux interrupteurs d'honnêteté à connaître :

- La sauvegarde **refuse de capturer un ledger qui ne se vérifie pas** au moment
  de la sauvegarde — `--allow-unverified` existe, est journalisé et n'est pas
  recommandé.
- Une sauvegarde Postgres sans `--admin-dsn` (un rôle dédié `NOSUPERUSER
  BYPASSRLS`) avertit que l'ensemble des tenants capturé peut être limité par la
  RLS et **incomplet** — cet avertissement concerne le cas d'un instantané
  **pré-fabriqué** (`--snapshot-file` / `--pitr-ref`) : le dump lui-même est
  correct, ce que le rôle admin apporte, c'est l'**inventaire inter-tenant du
  manifeste**. Provisionnez-le pour une couverture multi-tenant complète.
- Piloter `pg_dump` directement est un cas différent, pas un avertissement : sans
  `--admin-dsn`, la commande **se refuse d'emblée** (voir ci-dessus).

**Planification :** chaque installation se sauvegarde automatiquement dès son
premier démarrage. En l'absence de planification enregistrée, le moteur
enregistre une sauvegarde quotidienne à 02:00 UTC conservée 30 jours, un test de
restauration hebdomadaire le dimanche à 03:00 UTC et un objectif de RPO de
24 heures. Il écrit les bundles dans `backups/` sous le répertoire de données et
les scelle avec `dr-recovery.key`, une clé générée à leurs côtés, sauf si
`OLIVARES_DR_PASSPHRASE_FILE` désigne votre propre fichier de phrase secrète.
Modifiez ou désactivez la planification sur la page Sauvegardes de la console ;
une planification enregistrée, même vidée, n'est jamais remplacée lors d'une
mise à niveau. Une installation qui possède déjà des bundles dans `backups/` au
moment où cette planification est enregistrée pour la première fois les conserve
tous : la rétention reste inactive tant que vous ne la définissez pas. Les
bundles partagent l'espace libre avec les données actives ; surveillez ce disque
sur les grosses installations. `olivares dr status` affiche la planification, la
dernière sauvegarde et le dernier test de restauration, et signale lorsque toutes
les copies se trouvent sur le disque de données :

```bash
olivares dr status
```

`olivares dr status` interroge le moteur en cours d'exécution et utilise donc votre connexion enregistrée (ou `--server` / `OLIVARES_SERVER_URL` dans un script). Sur le serveur, connectez-vous une fois avec `olivares login` (voir [La CLI sur le serveur](/fr/how-to/install-from-packages/)), ou exécutez la commande sous le compte de service sans connexion préalable :

```bash
sudo -u olivares olivares dr status
```

Ces copies et leur clé partagent le même disque que les données : une panne de
disque fait perdre les trois. Ajoutez une cible hors site sur la page Sauvegardes
(ou copiez un bundle avec `olivares dr push`) et conservez la clé de reprise en
dehors de l'hôte. Pour vérifier vous-même un bundle planifié, passez cette clé à
`olivares dr verify` : `--passphrase-file /var/lib/olivares/dr-recovery.key`.
Si quelqu'un a pu lire cette clé
ou un bundle, [remplacez les clés du serveur](/fr/how-to/replace-the-keys-of-a-server/).

Pour votre propre cadence ou destination, la stack Compose livre également un
[profil de sauvegarde](/fr/tutorials/getting-started/docker-compose/#3-sauvegardes-dr-chiffrées-le-profil-backup),
le chart Helm un
[CronJob](/fr/tutorials/getting-started/kubernetes/#4-sauvegardes-chiffrées-planifiées) ;
sur bare metal, planifiez la commande ci-dessus avec cron. Les chiffres du
tableau sont des cibles. Pour les paliers cron, la cible de RPO est
l'intervalle cron. `dr drill` mesure la RTO sur un ledger synthétique (restauration, démarrage et
vérification) : SQLite toujours, PostgreSQL lorsque vous lui donnez
`--scratch-dsn`. Il ne mesure pas le RPO. Les valeurs de RTO mesurées, avec le
nombre d'événements et l'hôte sur lequel elles ont été prises, sont dans
`docs/DR-RUNBOOK.md` ; ce ne sont pas les cibles de ce tableau.

| Palier | Mécanisme | RPO cible | RTO cible |
|---|---|---|---|
| SQLite | `dr backup` via cron | l'intervalle cron | < 15 min |
| Postgres logique | `pg-dump.sh` via cron | l'intervalle cron | < 30 min |
| Postgres PITR | sauvegarde de base + archivage WAL | ≈ secondes | < 30 min |

Mettez les bundles en miroir **hors site** et conservez la KEK **séparée des
bundles** (3-2-1) : une sauvegarde sur le même hôte n'est pas une reprise après
sinistre, et un bundle voyageant avec sa phrase secrète n'est chiffré en aucun
sens qui compte.

## Exercice — avant d'en avoir besoin

`dr verify` vérifie un bundle **sans toucher à votre data dir**. Sous SQLite,
il restaure dans un répertoire de travail et vérifie la continuité du ledger,
puis sort avec un code non nul si cette vérification échoue. Sous Postgres,
donnez-lui un serveur de travail avec `--scratch-dsn` : il y crée une base
jetable avec ses propres rôles, y restaure le bundle, vérifie le ledger, puis
supprime les deux. Lancez la vérification avec :

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Le DSN est une référence `file:` ou `env:`, jamais un identifiant en clair. Sans
`--scratch-dsn`, un bundle Postgres n'est vérifié que pour son digest et le
déchiffrement de ses clés, et la sortie indique que le ledger n'a pas été
restauré.

`dr inspect --in <bundle>` affiche le manifeste (sans KEK requise, sans secrets
montrés) — quel moteur, quels tenants, quelles pointes de chaîne. Exécutez
l'exercice à la même cadence que la sauvegarde ; une sauvegarde non vérifiée est
un espoir, pas un contrôle.

## Restaurer

Installez d'abord la même version sur la machine, depuis le paquet ou en tant
qu'Olivares AI Server. Le paquet démarre le service dès son installation : la machine
contient donc déjà un nouveau serveur vide, que la restauration remplace. Cela demande
`--force` et une déclaration de qui restaure et pourquoi (`--operator` et
`--reason`), enregistrée dans le ledger restauré. Le moteur ne doit pas tourner
pendant que ses fichiers sont remplacés : arrêtez-le, restaurez, puis redémarrez-le.
Une restauration refuse de s'exécuter tant qu'un moteur répond pour le répertoire de
données, et ne change rien.

**SQLite :**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL :** placez d'abord la clé d'audit gardée avec vos sauvegardes, le
`/etc/olivares/pki/audit-ed25519.pem` de la première machine, au même chemin sur
cette machine, au lieu d'en créer une nouvelle comme le fait le guide
d'installation pour un nouveau serveur :

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

Le bundle nomme cette clé sans la contenir : avec une autre clé, la restauration
refuse et ne change rien. Lancez ensuite `sudo olivares setup` avec le profil
postgres-prod, comme sur la première machine, afin que celle-ci ait sa base, ses
rôles et leurs fichiers de connexion, et donnez-lui ce fichier quand il demande la
clé de signature d'audit. Puis la même chose, avec ces connexions et celle d'un
superutilisateur de la base :

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` désigne un fichier, lisible par root seul, qui contient une
connexion superutilisateur PostgreSQL à la base d'Olivares AI elle-même : la
connexion superutilisateur que setup a demandée, terminée par `/olivares` au lieu
de `/postgres`. La restauration ne s'en sert que pour rétablir l'inventaire des
tenants que setup a installé, que les rôles d'Olivares AI ne peuvent pas
recréer ; supprimez le fichier une fois la restauration vérifiée. Sur une base à
rôle unique, omettez `--owner-dsn`.

Sous PostgreSQL 15, 16, 17 et 18, fixez `max_locks_per_transaction = 256` dans
le `postgresql.conf` du serveur et redémarrez PostgreSQL avant la restauration :
remplacer le contenu du nouveau serveur supprime et recrée chaque table dans une
seule transaction, et la table des verrous par défaut est trop petite pour cela.
Sans ce réglage, la restauration échoue en bloc, ne change rien et nomme le
paramètre. Pour trouver ce fichier, exécutez `SHOW config_file` en tant que superutilisateur
PostgreSQL sur le serveur de base de données ; avec PostgreSQL installé par paquet :
`sudo -u postgres psql -c 'SHOW config_file'`.

Avant d’écrire quoi que ce soit, la restauration vérifie ce dont elle a besoin hors du répertoire de données et sur chaque système de fichiers où elle écrit : qu’elle peut créer et écrire chaque dossier enregistré ; sous SELinux, que chaque dossier a la règle qui l’étiquette ; que chaque système de fichiers a la place pour tout ce qui y arrive, le stockage, les dossiers et les fichiers du répertoire de données comptés ensemble lorsqu’ils en partagent un (l’espace et les inodes que peut utiliser le compte qui exécute la restauration : en root, les blocs que le système de fichiers réserve à root comptent aussi) ; et que ni le répertoire de données ni aucun dossier ne se trouvent sous un point de montage que le système déclare sans rien de monté. Une ligne de `/etc/fstab` déclare son point de montage sauf si elle porte `noauto` ; une unité de montage systemd le déclare lorsqu’elle est activée et non masquée. S’il manque quelque chose, elle s’arrête avec le code de sortie 5, nomme ce qui manque et ce qu’il faut exécuter, et laisse le répertoire de données tel qu’il était. Pour un point de montage où rien n’est monté, elle nomme chaque issue, dans cet ordre : la commande qui le monte ; `--files-root <directory>`, pour restaurer les dossiers ailleurs ; `--force`, pour écrire sur le disque en dessous (la restauration affiche alors une ligne d’avertissement pour chacun de ces chemins, et le disque, une fois monté, masque ces fichiers) ; et, pour un disque qui n’existe plus, la ligne de `/etc/fstab` ou l’unité qui le déclare. Si un autre programme remplit un disque pendant que la restauration écrit, une restauration SQLite remet l’état qu’elle a trouvé et le dit : les copies `*.pre-restore-*` reprennent leur nom, ce qu’elle a écrit est supprimé, et un fichier qu’elle a remplacé dans un dossier revient.

La restauration s'exécute en root, car le bundle et sa phrase secrète
appartiennent à root. Le service tourne sous son propre compte, `olivares`,
propriétaire du répertoire de données : chaque fichier que la restauration y écrit est
donné à ce compte, avec le mode que lui donne le moteur, si bien que le service
démarre sur les fichiers restaurés sans rien de plus à faire. Ce qui appartenait déjà
à root y garde son propriétaire. Avec `--force`, le store et les clés précédents
restent à côté des fichiers restaurés sous le nom `*.pre-restore-*` ; supprimez-les
lorsque vous en êtes satisfait.

Dans les dossiers enregistrés hors du répertoire de données, les fichiers qui appartenaient à
`olivares` sur le premier serveur passent à `olivares` sur celui-ci, quel que soit son numéro
ici, de même que les entrées d'ACL qui le nommaient. La restauration affiche combien de
fichiers et de dossiers elle a changés, avec un exemple. Les fichiers des autres comptes
gardent leurs numéros. Quand l'un de ces numéros est celui d'`olivares` sur ce serveur, les
dernières lignes de la restauration le signalent et nomment jusqu'à cinq de ces fichiers :
vérifiez à qui ils appartiennent.

Une restauration faite avec une version antérieure ne le fait pas : les fichiers de ces
dossiers gardent les numéros de propriétaire et de groupe qu'ils avaient sur le premier
serveur. Si `olivares` a un autre numéro sur ce serveur, le service ne peut pas ouvrir un tel
dossier et répond qu'il n'a pas la permission de l'ouvrir. Une version antérieure répond
`workspace root is not a directory on this node`. Cela arrive quand le premier serveur a
été installé avec la 1.0.0<!-- release-fixed --> ou la 1.0.1<!-- release-fixed --> et celui-ci avec
une version ultérieure, ou quand le compte a reçu un autre numéro pour toute autre raison.
Après la restauration, comparez les numéros, avec le chemin de votre dossier :

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

Si la seconde ligne montre les numéros qu'avait `olivares` sur le premier serveur et non ceux
de la première ligne, donnez ces fichiers au compte de ce serveur avant de démarrer le
service, une fois pour chaque dossier concerné. Ici, les anciens numéros sont 999 et 989 :

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

Seul ce qui porte ces deux numéros change : les fichiers d'une autre personne gardent leur
propriétaire, un lien symbolique est modifié lui-même et non le fichier vers lequel il mène,
et le contenu d'un système de fichiers monté dans le dossier n'est pas touché. Olivares AI n'ajoute aucune
entrée d'ACL à ces dossiers ; si vous en avez donné une au compte, remplacez-la, avec les
droits qu'elle avait : `sudo setfacl -x u:999 -m u:olivares:rw <file>`.

La séquence de restauration est délibérée : les clés de signature d'abord
(fail-closed en cas d'écrasement — `--force` est la dérogation explicite), puis
l'instantané du store, puis elle **démarre le store restauré et prouve la
continuité du ledger**, en sortant avec un code non nul si la chaîne n'est pas
sûre. Après toute restauration, re-vérifiez face à votre épingle de checkpoint
**hors machine** — un instantané plus ancien restauré peut passer un parcours
naïf tout en échouant à la comparaison hors machine
([dépannage § ledger](/fr/how-to/troubleshooting/#le-ledger-échoue-à-la-vérification)).

Sous Postgres, restaurer dans une base qui contient déjà un estate est refusé
sauf si vous le déclarez : `--operator` et `--reason` (enregistrés dans le ledger
restauré) et `--force`. Les objets du bundle remplacent alors ceux de la base
dans une seule transaction : l'ancien estate est remplacé en entier ou pas du
tout. Avant de toucher à quoi que ce soit, elle sauvegarde un `pg_dump` de la
base (via `--admin-dsn`, obligatoire ici) à côté des clés de signature
précédentes, qui restent sous le nom `*.pre-restore-*` ; supprimez-les lorsque
vous en êtes satisfait.

## Dans un conteneur

Un serveur démarré avec `docker run` comme le montre le [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) garde ses données
dans le volume `olivares-data` et tourne sous l'utilisateur propre à l'image, UID
65532. Sauvegardez-le et restaurez-le avec des conteneurs ponctuels de la même
image sur ce volume, afin que chaque fichier soit écrit par cet utilisateur, et
gardez la phrase secrète et les bundles dans des répertoires de l'hôte qui lui
appartiennent.

Une fois, sur le serveur :

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

Sauvegarder et vérifier, pendant que le serveur continue de tourner :

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

Copiez `/srv/olivares-backups/olivares-dr.drbundle` hors du serveur et gardez
`/srv/olivares-dr/passphrase` à part.

Pour restaurer sur une seconde machine, démarrez-y un serveur comme le montre le
[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) (un nouveau serveur vide sur son propre volume `olivares-data`). Copiez-y le
bundle et la phrase secrète, et placez-les là où l'utilisateur de ce serveur les
lit :

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

Arrêtez ensuite le serveur, restaurez dans son volume et redémarrez-le. La
restauration remplace le nouveau serveur vide, ce qui demande `--force` et la
déclaration (`--operator`, `--reason`) :

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

La pile Compose a son propre
[profil de sauvegarde](/fr/tutorials/getting-started/docker-compose/#3-sauvegardes-dr-chiffrées-le-profil-backup).

## Les deux clés qui décident de tout

| Clé | Règle |
|---|---|
| **La KEK du PRA** (phrase secrète ou clé brute) | sans elle, chaque bundle n'est que du bruit. Stockez-la dans un système différent de celui des bundles ; perdre les deux à la fois est le mode de défaillance |
| **`/etc/olivares/pki/audit-ed25519.pem`** (postgres-prod) | le serveur signe son ledger avec cette clé d'opérateur, et un bundle la nomme sans la contenir. Gardez-en une copie avec vos bundles, ailleurs que la DR KEK : une restauration sur une autre machine a besoin de la même clé |
| **`audit-signing.key`** (dans le data dir) | sauvegardez-la hors machine au provisionnement — le moteur ne fait qu'**avertir** au premier démarrage, il n'y a pas de séquestre imposé, et une clé perdue rend le ledger définitivement invérifiable. Épinglez aussi la clé publique hors machine (`GET /v1/audit/pubkey`) |

## Les clés de scellement

Quatre autres clés du répertoire de données scellent ce que le serveur stocke : `secret-store.key` (les secrets
stockés), `totp-seed.key` (enregistrements des applications d'authentification), `sso-secret.key` (secrets de
l'authentification unique) et `eventing-secret.key` (secrets des abonnements aux événements). Le moteur les crée
à son premier démarrage et chaque bundle les emporte scellées ; une restauration les ramène donc avec ce qu'elles
ont scellé. Une clé fournie par l'environnement (`OLIVARES_SECRET_STORE_KEY` et les variables équivalentes)
appartient au déploiement : gardez-la comme vous gardez la DR KEK.

Faites la première sauvegarde dès que la configuration initiale est terminée. Si le fichier est perdu, une
sauvegarde faite avec la clé est le seul moyen de retrouver ce qui a été scellé avec elle : jusqu'à la
1.0.5<!-- release-fixed -->, une coupure de courant dans les premières secondes après le premier démarrage pouvait
laisser ces fichiers vides. Dans les versions suivantes, le moteur écrit chaque clé sur le disque avant de
l'utiliser, et un démarrage qui trouve un fichier de clé vide dit ce qui était scellé avec elle et comment s'en
remettre
([après une coupure de courant](/fr/how-to/troubleshooting/#après-une-coupure-de-courant-un-fichier-de-clé-de-scellement-est-vide)).

Pour la garde des clés de signature elles-mêmes via KMS (enveloppes BYOK,
cérémonies de rotation, `olivares keys`), voir la
[référence CLI](/fr/reference/cli/) ; pour les parcours guidés des modes de
défaillance, la [page de dépannage](/fr/how-to/troubleshooting/).
