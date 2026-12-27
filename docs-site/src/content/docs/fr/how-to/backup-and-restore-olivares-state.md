---
title: "Sauvegarder et restaurer l'état d'Olivares AI"
description: >-
  Inventaire complet de l'état et guide de reprise pour les postes de travail et
  serveurs Olivares AI : instantanés SQLite et PostgreSQL, garde des clés KEK et
  de scellement, réplication hors site, rotation des clés et restauration
  vérifiée avec olivares dr.
---

Dans Olivares AI, la sauvegarde et la restauration complètes sur une machine vierge, les sauvegardes planifiées, la réplication hors site et la rotation de la clé du coffre font partie d'**Olivares AI Community** et fonctionnent dans **toutes les éditions** (Olivares AI Community, Olivares AI Engineer et Olivares AI Business). Selon les règles de conservation par édition d'Olivares AI, toutes les données écrites par des fonctionnalités placées au-dessus d'Olivares AI Community restent stockées dans la base de données et dans les bundles `olivares dr backup`, de sorte qu'une restauration sur un serveur doté d'une licence en rétablit l'accès sans perte de données. **Olivares AI Business** ajoute la signature de points de contrôle hors machine (`OLIVARES_LEDGER_SIGNER`), la garde imposée par KMS (`OLIVARES_KEY_CUSTODY`, `OLIVARES_LEDGER_CUSTODY`). `GET /v1/audit/verify` et `olivares audit verify` sont tous deux disponibles dans chaque édition.

Une sauvegarde Olivares AI n'est pas une simple copie brute de base de données. Chaque bundle (`*.drbundle`) doit préserver la **continuité de la chaîne de hachage par tenant** et la **garde des clés de signature** afin que le ledger d'audit restauré soit vérifiable de bout en bout. Si une restauration ne peut pas prouver la continuité du ledger, `olivares dr restore` se termine avec un code de sortie non nul.

## 1. Ce que contient l'état d'Olivares AI

`olivares dr backup` empaquette l'instantané du magasin, l'identité cryptographique et l'état local de l'hôte dans un bundle compressé par gzip dont l'instantané est scellé par blocs AES-256-GCM de 1 Mio (`aes-256-gcm-chunked-v1`) et dont le manifeste est authentifié par votre clé de chiffrement de clés (`hmac-sha256-kek-v1`).

| Classe d'état | Contenu transporté par le bundle | Remarques et règles de garde |
|---|---|---|
| **Instantané du magasin** | SQLite (`VACUUM INTO`) ou PostgreSQL (`pg_dump --format=custom`), ou un pointeur de métadonnées `--pitr-ref` | Les versions majeures de PostgreSQL prises en charge sont **15, 16, 17 et 18** ; les compagnons PITR omettent les octets du magasin et s'associent à l'archivage WAL |
| **Clés de signature et trousseaux** | `*-signing.key` (`audit-signing.key`, `catalog-signing.key`, `policy-signing.key`), `memory-portability.key`, `communication-content-keyring.json`, `communication-cursor-keyring.json` | Chiffrés sous la KEK du bundle ; les trousseaux doivent être des fichiers réguliers en mode `0400`, `0440`, `0600` ou `0640`. La clé `OLIVARES_AUDIT_SIGNING_KEY_FILE` détenue par l'opérateur et les clés enveloppées BYOK/CMEK restent hors du bundle (`operator_keys`) |
| **Clés de scellement et sondes** | `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key`, plus sondes HMAC-SHA-256 | Les clés fournies par `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY` ou `OLIVARES_EVENTING_SECRET_KEY` relèvent du déploiement et ne sont pas mises sous séquestre ; définissez les mêmes valeurs lors de la restauration |
| **Identité d'exécution** | `execution-environment-id` | Lie les comptes fournisseurs ; si `OLIVARES_EXECUTION_ENVIRONMENT_ID` diffère sur la cible, la restauration refuse avant toute écriture |
| **Matériel TLS et ACME** | `tls.crt`, `tls.key`, autorité locale, paire de secours `.local` et état de renouvellement ACME (`acme.json`, `acme-account.key`, `acme-credential-namespace`) du répertoire de données | Les chemins externes `--tls-cert` / `--tls-key` restent propres au déploiement et figurent dans `not_included` |
| **Fichiers d'état du serveur** | `sftp-host-key`, `enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`, `upgrade-audit.log` | Scellés sous la KEK du bundle (`O_NOFOLLOW` : les fichiers liés symboliquement sont exclus et nommés dans `not_included`) ; restaurés avec mode `0600`, propriétaire du moteur et étiquettes SELinux |
| **Garde de licence** | `license.key`, `license-trust.json`, `activation-refresh.json`, `channel-credential.tok`, `connect/` (fichiers d'identité) | Restaurée active uniquement si `/etc/machine-id` correspond ; un nouvel hôte ne reçoit que le document de confiance (`sudo olivares activate --transfer` ou `sudo olivares license install <file>`). Les verrous propres à l'hôte dans `connect/` sont exclus par règle. Les surcharges `OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` restent propres au déploiement |
| **Dossiers d'outils, magasins de modules et répertoires** | Copies de `profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, magasins de modules déclarés par l'édition (`session-cockpit` sous Engineer/Business, instantané `VACUUM INTO` sous SQLite et clé/certificat du nœud sous PostgreSQL) et des dossiers enregistrés. Dans les dossiers propres au répertoire de données, les jetons de session et les valeurs conservées par le magasin de secrets du serveur sont masqués. Les identifiants de connexion propres aux outils d'IA qui s'y trouvent et les dossiers enregistrés sont copiés tels quels, scellés avec la KEK du bundle | Exclus et nommés dans `not_included` : `session-attachments`, `session-worktrees` (y compris les modifications non validées), `terminal-history`, `connect/` en tant qu'arborescence de données, dossiers marqués `backup: false` ou chemins symboliques, dossiers de sessions sans dossier enregistré (`session-workspaces`, `local-node-workspaces`), poids de modèles téléchargés (`ollama`, `model-servers`) et fichiers SMB `/etc/olivares/netfolders/<name>.cred`. Les racines de sous-arborescences liées symboliquement dans le répertoire de données sont suivies et restaurées en vrais répertoires. Toute entrée non déclarée est consignée en `unknown` : le bundle est écrit et conservé sans elle, la CLI sort avec `7` et les tâches API se terminent en `failed` avec `failure_reason: "unknown_content"` sauf si elle figure dans `OLIVARES_DR_LEAVE_OUT` |

:::note[Clé d'audit opérateur sous PostgreSQL de production]
Avec le profil `postgres-prod`, le serveur signe les événements à l'aide de `/etc/olivares/pki/audit-ed25519.pem` (`OLIVARES_AUDIT_SIGNING_KEY_FILE`). Comme le bundle n'enregistre que son empreinte publique (`operator_keys`) et n'embarque jamais cette clé privée, sauvegardez `/etc/olivares/pki/audit-ed25519.pem` avec vos bundles (dans un emplacement distinct de la KEK DR).
:::

## 2. Choisir et protéger votre KEK DR

Chaque exécution de `olivares dr backup`, `dr verify` et `dr restore` exige **exactement une** source de clé de chiffrement de clés (KEK) :

- **Fichier de phrase secrète Argon2id :** `--passphrase-file <path>` ou `OLIVARES_DR_PASSPHRASE_FILE`
- **Fichier de clé brute ou base64 de 32 octets (voie KMS) :** `--kek-key-file <path>` ou `OLIVARES_DR_KEK_FILE`

Sans la KEK, ni les clés de signature ni l'instantané du magasin ne peuvent être déchiffrés. Conservez la KEK dans un système distinct des fichiers `.drbundle`.

Au premier démarrage, une installation sans planification enregistrée crée un planning quotidien (`02:00 UTC`, rétention de 30 jours, vérification hebdomadaire le dimanche à `03:00 UTC`) écrivant dans `<data-dir>/backups/` et scellé avec `<data-dir>/dr-recovery.key`, sauf si `OLIVARES_DR_PASSPHRASE_FILE` est défini. Inspectez cet état et déportez les copies hors machine :

```bash
sudo -u olivares olivares dr status
```

Pour orienter les sauvegardes planifiées vers un point de montage local dédié (tel que `/mnt/olivares-backups/<uuid>`) :

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# Ou revenir au dossier backups/ du répertoire de données :
sudo olivares dr target --default
```

## 3. Effectuer des sauvegardes cohérentes

Lorsque `olivares serve` tourne, `olivares dr backup` enregistre l'événement de sauvegarde dans le ledger d'audit système via l'API du moteur. Connectez-vous en tant que superadmin (`sudo olivares login` sur une installation par paquet sous root) ou passez `--token-file <file>` / `OLIVARES_TOKEN` avec un jeton superadmin (`olivares tokens issue --superadmin`).

### SQLite (postes de travail et serveurs mono-nœud)

Les sauvegardes SQLite utilisent `VACUUM INTO` sur WAL, ce qui est sûr pendant que `serve` fonctionne :

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Si une clé de scellement active (telle que `OLIVARES_SECRET_STORE_KEY` ou `secret-store.key`) ne correspond pas au magasin, `dr backup` refuse avant d'écrire un bundle.

### PostgreSQL (instantané logique ou compagnon PITR)

Sous PostgreSQL, `pg_dump` conserve `row_security=off` et échoue sous `FORCE ROW LEVEL SECURITY` s'il s'exécute avec le rôle applicatif. Passez `--dsn`, `--owner-dsn` (en séparation propriétaire/application) et `--admin-dsn` (`NOSUPERUSER BYPASSRLS`) par références `file:` ou `env:` :

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Deux autres modes PostgreSQL existent dans `olivares dr backup` :

- **Dump préalable (`--snapshot-file <path>`) :** empaquette un fichier `pg_dump --format=custom` généré en amont avec les clés et le manifeste des pointes de chaîne (passez toujours `--admin-dsn` pour que l'inventaire multi-tenant soit complet).
- **Compagnon de reprise à un instant donné (`--pitr-ref <uri>`) :** écrit un bundle clés + manifeste sans octets du magasin à associer à l'archivage continu des WAL (`deploy/postgres/backup/pitr-setup.md`).

Pour un guide détaillé des planifications standard et en conteneur, consultez [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).

## 4. Répliquer hors site et appliquer la rétention (3-2-1)

Un bundle conservé uniquement sur l'hôte qu'il protège ne constitue pas une reprise après sinistre. Répliquez directement vers un bucket compatible S3 (AWS S3, Cloudflare R2, MinIO, Wasabi) et élaguez selon une politique Grandfather-Father-Son (GFS) :

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

Pour un stockage résistant aux ransomwares sur un bucket doté de S3 Object Lock, séparez les identifiants d'écriture et de purge :

1. Exécutez `dr backup ... --offsite-immutable` avec au moins un palier `--gfs-*` et un identifiant d'écriture dépourvu de `s3:DeleteObject`. Chaque bundle est verrouillé en mode `COMPLIANCE` pour le palier GFS le plus court.
2. Exécutez `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` depuis un hôte d'administration avec un identifiant de purge distinct.

Gérez directement les bundles hors site existants avec `olivares dr push`, `olivares dr ls --offsite` et `olivares dr pull` :

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. Inspecter, vérifier et s'exercer avant un incident

Inspectez le manifeste non secret d'un bundle (moteur, tenants, pointes de chaîne, chemins `not_included`) sans le déchiffrer :

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

Vérifiez un bundle de façon non destructive (extrait, déchiffre, restaure dans une cible temporaire et contrôle chaque signature d'événement, point de contrôle et pointe de chaîne) :

```bash
# SQLite (aucun serveur de base de données requis) :
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL (crée une base et des rôles temporaires via --scratch-dsn) :
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Pour mesurer le RTO et consigner un événement d'audit signé `dr.drill` sur un vrai bundle SQLite par rapport à vos objectifs SLO :

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. Restaurer l'état proprement

Arrêtez le moteur en cours avant la restauration afin qu'aucun écrivain actif n'entre en conflit avec le magasin ou les fichiers restaurés. Si un moteur répond sur `--data-dir`, `olivares dr restore` refuse et ne modifie rien.

### Vérifications préalables à la restauration

1. Installez la même version (ou une version plus récente compatible) d'Olivares AI sur l'hôte cible.
2. Veillez à ce que `/etc/machine-id` soit unique sur les machines virtuelles clonées (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`) avant la restauration si vous ne souhaitez pas cloner l'identité de la machine source.
3. Exportez ou configurez toutes les clés de scellement propres au déploiement (`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, `OLIVARES_EVENTING_SECRET_KEY`) ainsi que `OLIVARES_EXECUTION_ENVIRONMENT_ID` afin qu'elles correspondent à l'environnement source.
4. Sous PostgreSQL, placez la clé de signature d'audit détenue par l'opérateur à `/etc/olivares/pki/audit-ed25519.pem` (`0640`, groupe `olivares`) et provisionnez les rôles de base de données avec `olivares setup` ou `olivares db init`.
5. Sous PostgreSQL 15, 16, 17 et 18, définissez `max_locks_per_transaction = 256` dans `postgresql.conf` et redémarrez PostgreSQL avant une restauration qui remplace un environnement existant.

### Restauration sur SQLite

Utilisez `--in-place` sur une installation SQLite existante pour préparer et vérifier la restauration avant d'écarter le magasin et les clés en place sous `*.pre-restore-<timestamp>` :

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

Si les dossiers enregistrés doivent être placés sous un nouveau répertoire parent sur un hôte de remplacement, ajoutez `--files-root /srv/olivares-folders`.

### Restauration sur PostgreSQL

Lors de la restauration d'un bundle contenant la routine isolée d'inventaire de répertoire, passez `--superuser-dsn` pointant vers la base cible (par exemple `.../olivares` plutôt que `.../postgres`), puis supprimez ce fichier DSN superutilisateur temporaire après vérification :

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

Vous pouvez consulter les contrôles de restauration locaux sans démarrer le moteur avec `olivares dr restore-status --data-dir /var/lib/olivares -o json`.

### Vérification après restauration

1. Confirmez que le service démarre sainement et vérifiez `olivares doctor` ainsi que `olivares dr status`.
2. Re-vérifiez le ledger d'audit via la CLI et comparez-le à votre empreinte de point de contrôle conservée hors machine :
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. Sous PostgreSQL, si le déploiement utilise la barrière d'écriture eventing (**Olivares AI Engineer** et **Business**), vérifiez qu'elle est active :
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. En cas de restauration sur un autre serveur avec une édition payante, transférez ou installez la licence (`sudo olivares activate --transfer` ou `sudo olivares license install <file>`).

## 7. Faire pivoter ou récupérer les clés de chiffrement du magasin

`secret-store.key` (qui scelle les clés de fournisseurs, les secrets utilisés par les agents, les identifiants de connexion et les éléments du coffre) peut être renouvelée moteur arrêté via `olivares keys rotate-store` :

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- Lorsque `OLIVARES_SECRET_STORE_KEY` fournit la clé depuis l'environnement (par exemple entre plusieurs réplicas PostgreSQL HA), passez `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key`, puis mettez à jour `OLIVARES_SECRET_STORE_KEY` sur chaque nœud avant d'en redémarrer aucun.
- Si une rotation est interrompue et laisse `secret-store-next.key`, relancez `olivares keys rotate-store` pour la terminer, ou passez `--abandon` lorsqu'aucun secret n'a encore été re-scellé.
- Uniquement lorsque la clé du magasin est définitivement perdue sur toutes les sauvegardes et tous les nœuds, exécutez `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>` moteur arrêté pour purger les secrets impossibles à ouvrir et consigner l'événement dans le ledger avant de ressaisir les identifiants.
- Inspectez à tout moment la garde des clés de signature et les enveloppes KMS avec `olivares keys status` (ou `--verify-envelopes` pour authentifier les enveloppes scellées auprès du backend KMS configuré).

## Guides associés

- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)
- [Mettre à niveau et revenir en arrière](/fr/how-to/upgrade-and-rollback/)
- [Durcir un déploiement](/fr/how-to/security-hardening/)
- [Dépannage](/fr/how-to/troubleshooting/)
