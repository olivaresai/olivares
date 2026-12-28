---
title: "Configurer le pooling de connexions PostgreSQL et les montées de version majeure"
description: >-
  Dimensionnez les pools de connexions PostgreSQL d'Olivares AI avec
  OLIVARES_DB_MAX_CONNS, imposez le pooling en mode session et les rôles à
  moindre privilège, exécutez des migrations expand-contract en ligne et menez
  des mises à niveau vérifiées vers PostgreSQL 15 à 18.
---

**Synthèse exécutive :** Olivares AI limite par défaut le pool applicatif PostgreSQL de chaque nœud à **20 connexions** via `OLIVARES_DB_MAX_CONNS`, en plus de connexions dédiées à l'élection de leader HA, aux migrations de schéma et à l'administration multitenant optionnelle (`--admin-dsn`). Si vous déployez un pooler comme PgBouncer, vous **devez utiliser le pooling en mode session (`pool_mode = session`)** : le pooling transactionnel rompt à la fois l'ancrage fail-closed de `search_path` et les verrous consultatifs (*advisory locks*) de session. Pour les montées de version majeure prises en charge (**PostgreSQL 15, 16, 17 et 18**), associez une sauvegarde chiffrée `olivares dr` et un exercice de vérification sur base temporaire à `olivares db check --strict` et `olivares migrate status`.

## Architecture et prérequis

Olivares AI s'appuie sur PostgreSQL pour la montée en charge multitenant, la sécurité au niveau des lignes (`FORCE ROW LEVEL SECURITY`) et la coordination HA actif-passif. Avant d'ajuster les pools ou de planifier une montée de version majeure, vérifiez les points suivants :

- **Versions majeures PostgreSQL prises en charge :** PostgreSQL **15, 16, 17 et 18** (les contrats vérifiés de contrôle de restauration DR couvrent 15, 16, 17 et 18).
- **Outils clients alignés :** Installez `postgresql-client-<major>` afin que `pg_dump --version` et `pg_restore --version` correspondent à la version majeure du serveur PostgreSQL cible.
- **Modèle de rôles à moindre privilège :**
  - `--dsn` (rôle applicatif, ex. `olivares_app`) : doit être `NOSUPERUSER NOBYPASSRLS`. Le moteur refuse de démarrer avec un superutilisateur ou un rôle `BYPASSRLS`.
  - `--owner-dsn` (séparation optionnelle propriétaire/application, ex. `olivares_owner`) : doit être `NOSUPERUSER NOBYPASSRLS` ; possède les tables et exécute les migrations DDL.
  - `--admin-dsn` (rôle administratif multitenant, ex. `olivares_admin` ; Olivares AI Community en a besoin, ou de la routine d'inventaire des locataires, pour démarrer) : doit être `NOSUPERUSER BYPASSRLS` ; utilisé pour les sauvegardes DR, l'inventaire des locataires et les tâches multitenant.
- **Références DSN sécurisées :** Transmettez les DSN via `file:/etc/olivares/secrets/app.dsn` (`0600`) ou `env:DATABASE_URL`, jamais en clair dans les arguments de ligne de commande.

## 1. Dimensionner les pools de connexions PostgreSQL

Chaque nœud Olivares AI ouvre davantage que son seul pool applicatif. Dimensionnez `max_connections` dans PostgreSQL pour couvrir toutes les classes de connexions sur l'ensemble des nœuds :

| Classe de connexion | Contrôlée par | Empreinte par nœud | Rôle |
| --- | --- | --- | --- |
| Pool applicatif | `OLIVARES_DB_MAX_CONNS` (défaut `20`) | Jusqu'à `OLIVARES_DB_MAX_CONNS` | Lectures et écritures d'exécution isolées par locataire sous RLS |
| Verrou de leader HA | Session dédiée avec keepalive | `1` connexion persistante | Détient le verrou consultatif de session `olivares.leader.v1` |
| Pool d'administration multitenant | `--admin-dsn` | Pool d'administration borné | Inventaire des locataires en arrière-plan, sauvegardes DR, tâches transverses |
| Session DDL / migration | `--owner-dsn` (ou `--dsn` en mode rôle unique) | Transitoire au démarrage ou `migrate apply` | Exécute les migrations expand-contract sous verrou consultatif |
| Verrou de coordination DR | Session unique dédiée | Transitoire pendant `olivares dr` | Sérialise sauvegardes et restaurations sans concurrencer le pool applicatif |

Appliquez la formule de capacité suivante pour `max_connections` :

```text
max_connections >= (nœuds * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + marge_exploitation
```

Pour un déploiement HA actif-passif à deux nœuds utilisant la valeur par défaut `OLIVARES_DB_MAX_CONNS=20` et un petit pool admin, la valeur PostgreSQL par défaut `max_connections = 100` offre une marge suffisante. Pour les clusters multitenant à forte concurrence, augmentez `OLIVARES_DB_MAX_CONNS` dans l'environnement du service et relevez `max_connections` en conséquence :

```bash
# Exemple : fichier d'environnement du service (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

Si `OLIVARES_DB_MAX_CONNS` est absent, négatif, nul ou non numérique, Olivares AI journalise un avertissement et revient à `20` au lieu de laisser le pool sans limite.

## 2. Configurer les poolers externes en toute sécurité

Olivares AI fonctionne proprement derrière un pooler en mode session (tel que PgBouncer) sans dépendre de paramètres fragiles dans le paquet de démarrage :

1. **Imposez `pool_mode = session` :** Ne pointez jamais Olivares AI vers un pooler en mode transaction (`pool_mode = transaction`) ou requête.
   - **Ancrage fail-closed de `search_path` :** Sur chaque nouvelle connexion physique, Olivares AI fixe `search_path` sur le schéma du moteur via `SELECT pg_catalog.set_config('search_path', $1, false)` lors de la validation de connexion puis à l'admission dans le pool, et vérifie la valeur renvoyée. Le moteur n'ajoute volontairement rien à `RuntimeParams` dans le paquet de démarrage afin qu'aucun pooler ne rejette la connexion avec `FATAL: unsupported startup parameter`. En mode transaction, l'état de session `search_path` est perdu ou réinitialisé entre transactions.
   - **Verrous consultatifs de session :** L'élection de leader HA (`olivares.leader.v1`), la sérialisation des migrations et la coordination DR reposent sur des verrous consultatifs de session (`pg_try_advisory_lock`). Le pooling transactionnel multiplexe les sessions backend et brise la détention des verrous.
2. **Ne supprimez pas silencieusement les paramètres de démarrage :** Évitez les contournements `ignore_startup_parameters` visant à ignorer des réglages de sécurité ; Olivares AI vérifie `search_path` sur chaque connexion physique et rejette toute connexion réécrite par un intermédiaire.
3. **Préservez les keepalives TCP :** Vérifiez que les délais d'inactivité entre Olivares AI, le pooler et PostgreSQL ne coupent pas silencieusement la session du leader.

Extrait minimal de configuration PgBouncer pour Olivares AI :

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. Valider les rôles et gérer les migrations expand-contract

Avant toute mise à niveau du moteur ou de PostgreSQL, vérifiez la posture des rôles et l'historique des migrations appliquées.

### Vérifier la posture des rôles sans modifier la base

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- Code de sortie `0` : tous les rôles sondés satisfont les gardes de démarrage.
- Code de sortie `1` : un rôle enfreint une exigence (ex. `SUPERUSER`, `BYPASSRLS` sur `--dsn`/`--owner-dsn` ou absence de `BYPASSRLS` sur `--admin-dsn`).
- Code de sortie `6` : une erreur de connexion ou d'accès a empêché le diagnostic.

### Inspecter l'historique des migrations

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI suit un modèle de schéma **expand-contract** en ligne (`schema_migrations_core` plus les tables de suivi par module). Revenir à un binaire antérieur en franchissant une migration `contract` est dangereux ; consultez toujours `migrate status` avant un retour arrière.

### Satisfaire le précontrôle de privilèges en séparation propriétaire/application

En séparation propriétaire/application, le démarrage vérifie avant toute modification durable que `olivares_app` disposera des privilèges DML effectifs sur les nouvelles relations. Choisissez l'un des deux modes pris en charge :

```bash
# Option A : privilèges par défaut pour les futures tables (configuré par `olivares db init --owner-role`)
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# Option B : déploiement explicite en trois phases (migrate -> grant -> serve) pour les environnements à GRANT manuel
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` applique le schéma puis s'arrête sans ouvrir d'écoute réseau, sans élection de leader et sans accepter `--admin-dsn`.

## 4. Réaliser une montée de version majeure PostgreSQL (15 vers 16, 17 ou 18)

Lors d'un changement de version majeure PostgreSQL, tenez compte de trois spécificités d'Olivares AI :

1. **Contrat de contrôle de restauration DR :** Les contrôles DR inscrits sont liés à la version majeure PostgreSQL (contrats vérifiés : **15, 16, 17 et 18**). Un contrôle n'est jamais réparé automatiquement après un `pg_upgrade` sur place ; si son catalogue ou ses permissions ne correspondent plus à la nouvelle majeure, la vérification DR le rejette.
2. **Garde `pg_maintain` de PostgreSQL 17+ :** À partir de PostgreSQL 17, le rôle prédéfini `pg_maintain` accorde des privilèges `MAINTAIN`. Olivares AI inspecte `server_version_num` et rejette les rôles applicatifs disposant de privilèges effectifs `MAINTAIN` / `pg_maintain`. Veillez à ne jamais attribuer `pg_maintain` à `olivares_app`.
3. **Parité des binaires clients :** Vérifiez que `pg_dump` et `pg_restore` sur l'hôte Olivares AI correspondent à la nouvelle version majeure avant d'exécuter de nouvelles sauvegardes.

### Procédure étape par étape

1. **Exécuter les contrôles préalables :**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **Effectuer et vérifier une sauvegarde DR chiffrée avant toute opération sur PostgreSQL :**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Drainer et arrêter proprement les nœuds Olivares AI :**
   Arrêtez d'abord les nœuds standby, puis le leader actif. Le leader libère son verrou consultatif dans le délai de 5 secondes afin qu'aucune session active ne reste ouverte.
4. **Mettre à niveau PostgreSQL (recommandé : nouveau cluster cible + restauration logique, ou `pg_upgrade` contrôlé) :**
   - **Nouveau cluster cible (recommandé pour un saut majeur) :** Déployez la nouvelle version majeure PostgreSQL, initialisez les rôles avec `olivares db init`, installez `postgresql-client-<major>` et restaurez l'archive DR vérifiée (en définissant `--owner-dsn file:/etc/olivares/secrets/owner.dsn` en séparation propriétaire/application).
   - **`pg_upgrade` sur place :** Suivez la procédure officielle `pg_upgrade`, exécutez `VACUUM ANALYZE`, mettez à jour `postgresql-client-<major>` sur l'hôte et revalidez votre posture de restauration DR avant de reprendre les sauvegardes planifiées.
5. **Revalider les rôles, redémarrer Olivares AI et contrôler l'état post-migration :**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # Démarrer le service puis vérifier la disponibilité et le schéma
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **Réaliser une nouvelle sauvegarde DR de référence sur la nouvelle version majeure** et la contrôler avec `olivares dr verify --scratch-dsn ...`.

## Dépannage

| Symptôme | Cause probable | Résolution |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × nœuds plus connexions leader/admin/exploitation dépassent `max_connections` | Réduisez `OLIVARES_DB_MAX_CONNS` ou augmentez `max_connections` selon la formule de capacité |
| Échec au démarrage avec `search_path reads back as ...` ou instabilité des verrous | Pooler configuré en mode `transaction` ou `statement`, ou intermédiaire réécrivant `search_path` | Passez PgBouncer en `pool_mode = session` et désactivez la réécriture de session |
| `olivares db check --strict` renvoie `1` après mise à niveau | `olivares_app` a reçu `SUPERUSER`, `BYPASSRLS` ou (PostgreSQL 17+) `pg_maintain` | Révoquez les privilèges excessifs sur `olivares_app` et relancez `olivares db check --strict` |
| Refus au démarrage sur précontrôle de privilèges (`SQLSTATE 42501` évité) | Privilèges par défaut ou `GRANT` manuels manquants en séparation propriétaire/application | Exécutez `ALTER DEFAULT PRIVILEGES` ou la séquence `migrate apply` → `GRANT` → `serve` |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | Version majeure hors 15-18, ou `pg_upgrade` sur place ayant laissé un contrôle obsolète | Passez à PostgreSQL 15-18 et validez un cycle complet sauvegarde/restauration DR sur la cible |
| `pg_dump: server version mismatch` lors de la sauvegarde | Le paquet `postgresql-client` de l'hôte est plus ancien que le serveur PostgreSQL | Installez `postgresql-client-<major>` aligné sur le serveur et vérifiez `pg_dump --version` |

## Sécurité et gouvernance

- **Intégrité de la sécurité au niveau des lignes :** Ne relâchez jamais `NOSUPERUSER NOBYPASSRLS` sur `--dsn` ou `--owner-dsn` pour contourner une erreur de mise à niveau : cela neutralise silencieusement `FORCE ROW LEVEL SECURITY`.
- **Hygiène des secrets :** Maintenez les fichiers DSN en mode `0600` appartenant à l'utilisateur du service et n'inscrivez jamais de mots de passe bruts dans les arguments shell ou les unités systemd.
- **Continuité d'audit :** Associez toujours une montée de version majeure à une sauvegarde `olivares dr` chiffrée et conservez séparément la clé de signature d'audit (`OLIVARES_AUDIT_SIGNING_KEY_FILE`) et la KEK.

## Foire aux questions

### Puis-je utiliser PgBouncer en mode transaction pooling avec Olivares AI ?

Non. Olivares AI fixe `search_path` par connexion physique avec vérification fail-closed et utilise des verrous consultatifs de session PostgreSQL pour l'élection de leader HA (`olivares.leader.v1`), la sérialisation des migrations et la coordination DR. Utilisez `pool_mode = session` ou connectez-vous directement à PostgreSQL avec `OLIVARES_DB_MAX_CONNS` adapté à votre budget `max_connections`.

### Que se passe-t-il si `OLIVARES_DB_MAX_CONNS` n'est pas défini ?

Olivares AI plafonne automatiquement le pool applicatif PostgreSQL à `20` connexions par nœud. Une valeur non positive ou invalide émet un avertissement et revient à `20`.

### Quelles versions majeures de PostgreSQL sont prises en charge pour les contrôles de restauration DR ?

PostgreSQL 15, 16, 17 et 18 disposent de contrats vérifiés de contrôle de restauration DR. Maintenez toujours `pg_dump` et `pg_restore` alignés avec la version majeure du serveur et effectuez un test de vérification sur base temporaire après chaque montée majeure.
