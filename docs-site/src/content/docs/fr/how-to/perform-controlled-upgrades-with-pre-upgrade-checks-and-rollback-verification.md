---
title: Effectuer des mises à niveau contrôlées avec vérifications préalables et validation du retour arrière
description: >-
  Guide d'entreprise de mise à niveau et de retour arrière pour Olivares AI
  auto-hébergé : contrôles préalables avec doctor et canal, vérification des
  sauvegardes DR chiffrées, sémantique de drainage gracieux de 90 secondes,
  mises à niveau binaire/paquet/Docker Compose, vérifications de migration
  PostgreSQL et récupération répétée.
---

## Résumé exécutif

Réaliser une mise à niveau contrôlée d'Olivares AI s'articule en cinq phases séquentielles : valider la posture de l'hôte et l'éligibilité avec `olivares doctor`, `olivares migrate status` et `olivares upgrade --check` ; capturer et vérifier une archive chiffrée de reprise après sinistre (DR) avec le binaire **actuellement installé** avant toute modification ; respecter la fenêtre d'arrêt gracieux et de drainage de 90 secondes lors de la bascule ; exécuter la mise à niveau adaptée au déploiement (gestionnaire de paquets, `olivares upgrade` ou déploiement Docker Compose épinglé par digest) ; et prouver la disponibilité post-mise à niveau en parallèle d'un retour arrière répété.

Comme un ancien binaire Olivares AI **refuse de démarrer sur une version de schéma principal plus récente que celle qu'il prend en charge**, revenir uniquement à l'ancien binaire ne constitue jamais un retour arrière des données. Une archive DR préalable vérifiée ainsi que sa phrase secrète ou KEK sont obligatoires dès qu'une version fait évoluer le schéma principal.

## Architecture et prérequis

Olivares AI propose cinq chemins de mise à niveau qui préservent tous le répertoire de données (`/var/lib/olivares`), les clés de signature d'audit et le matériel TLS tout en appliquant au démarrage des migrations idempotentes expand-contract en ligne :

| Type de déploiement | Voie de mise à niveau prise en charge | Comportement d'instantané préalable |
|---|---|---|
| Paquet natif `deb`, `rpm`, `apk` ou Arch | Gestionnaire de paquets de l'hôte (`olivares upgrade` quitte avec le code `2` sur les installations par paquet) | Sur les hôtes systemd `deb` et `rpm`, les mises à niveau capturent un instantané local dans `/var/lib/olivares/backups/pre-upgrade/` (3 derniers conservés ; PostgreSQL nécessite `--admin-dsn` dans `/etc/olivares/olivares.env` et `pg_dump`) |
| Binaire autonome sous systemd | `olivares upgrade` suivi de `systemctl restart olivares` | Conserve une copie horodatée de l'exécutable à côté du binaire ; ne réalise **pas** de sauvegarde de base de données - exécutez d'abord `olivares dr backup` |
| Olivares AI Engineer ou Business sous licence | Canal de paquets sous licence sur `deb`/`rpm` ; `olivares upgrade --edition engineer` ou `--edition business` sur binaire autonome | Un simple `olivares upgrade` est refusé sur une édition sous licence afin d'empêcher le canal public Community de rétrograder l'édition |
| Docker ou Docker Compose | Télécharger l'image vérifiée épinglée par digest et recréer le conteneur sur le même volume `olivares-data` | Les conteneurs sous licence téléchargent la version licenciée correspondante dans `ota/` au sein du volume de données avant de servir |
| Kubernetes / Helm (Olivares AI Business) | Mise à jour déclarative d'image (`helm upgrade` ou `spec.image` du `ControlPlane`) | N'exécutez jamais `olivares upgrade` dans un pod ; le déploiement suivant l'annulerait |

### Budget d'arrêt gracieux et de drainage (90 secondes)

Les fichiers `packaging/systemd/olivares.service` (`TimeoutStopSec=90s`, `KillMode=mixed`) et `deploy/compose/docker-compose.yml` (`stop_grace_period: 90s`) accordent tous deux une fenêtre de **90 secondes**. Lors d'un arrêt contrôlé, le moteur exécute une séquence pouvant durer jusqu'à 89 secondes :

1. Draine les écouteurs HTTP/gRPC principaux (jusqu'à 20 s) et les écouteurs auxiliaires d'édition (jusqu'à 5 s).
2. Écrit le point de contrôle final du journal d'audit (jusqu'à 10 s).
3. Ferme les outils d'agent gérés (jusqu'à 5 s).
4. Attend l'arrêt des boucles d'exécution, des sessions actives et la révocation de leurs identifiants (jusqu'à 30 s).
5. Cède le leadership HA (jusqu'à 5 s) et libère les ressources d'édition (jusqu'à 2 s).
6. Vide les traces et ferme le bus d'événements ainsi que les pools (jusqu'à 5 s).
7. Ferme proprement le stockage (jusqu'à 7 s).

Ne réduisez pas `TimeoutStopSec` ou `stop_grace_period` sous `90s`. Le délai par défaut de 10 secondes de Docker envoie `SIGKILL` en plein drainage et transforme les mises à niveau courantes en arrêts brutaux.

## Étape 1 : Exécuter les vérifications préalables de santé, schéma et canal

Contrôlez l'état de référence, l'état des migrations et le plan de la version cible avant toute action d'écriture :

```bash
# 1. Confirmer la posture hôte/conteneur et le confinement des sessions
olivares doctor

# 2. Confirmer la disponibilité locale (code 0 = prêt)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. Inspecter l'état actuel des migrations de schéma (lecture seule)
olivares migrate status --data-dir /var/lib/olivares

# 4. Prévisualiser le plan de mise à niveau sans modifier aucun fichier
olivares upgrade --check
```

Lisez attentivement la ligne de statut de `olivares upgrade --check` :

- `up to date` ou `upgrade available` : prêt à poursuivre.
- `DOWNGRADE (blocked unless --force-rollback)` : arrêtez-vous et vérifiez le canal ciblé (`--channel stable` ou `--channel security`).
- `UNKNOWN` : la version installée n'a pas pu être mesurée (montage `noexec` ou compilation personnalisée). Indiquez `--current-version <installed-version>` afin que les gardes anti-retour arrière et version minimale restent actifs.

Pour les déploiements isolés (l'installation hors ligne nécessite Olivares AI Enterprise ; Community autorise `--check` en lecture seule) :

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## Étape 2 : Créer et vérifier une sauvegarde DR préalable

Capturez une archive DR chiffrée garantissant la continuité du journal d'audit avec la version **actuellement installée** avant toute mise à niveau. Lorsque le moteur fonctionne, `olivares dr backup` enregistre la sauvegarde dans le journal d'audit ; connectez-vous en superadministrateur (`sudo olivares login`) ou passez `--token-file <file>`.

### Déploiement SQLite sur hôte

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Déploiement PostgreSQL (séparation owner/app/admin)

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Déploiement Docker Compose

```bash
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

Copiez l'archive `.drbundle` vérifiée hors site et assurez-vous que le fichier de phrase secrète est sauvegardé en dehors de l'hôte avant de continuer.

## Étape 3 : Exécuter la mise à niveau contrôlée

### Voie A : Binaire autonome systemd (`olivares upgrade`)

`olivares upgrade` télécharge le manifeste signé du canal, vérifie sa signature Ed25519 hors ligne, applique les gardes anti-retour arrière et version minimale, lie l'artefact au SHA-256 signé, teste `version` sur le candidat, bascule atomiquement en gardant une copie horodatée de l'ancien binaire et laisse le processus actif intact jusqu'au redémarrage :

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

Utilisez `--channel security` pour suivre les correctifs de sécurité hors cycle, ou `--if-eligible --yes` pour les cohortes de déploiement progressif.

### Voie B : Paquet natif (`deb`, `rpm`, `apk`, Arch)

Utilisez le gestionnaire de paquets de l'hôte pour installer le nouveau paquet (`apt-get install --only-upgrade olivares`, `dnf upgrade` ou `apk upgrade`). Sur les hôtes systemd `deb` et `rpm`, le script du paquet enregistre un instantané préalable dans `/var/lib/olivares/backups/pre-upgrade/` et redémarre proprement le service dans la limite `TimeoutStopSec=90s`.

### Voie C : Docker Compose (déploiement épinglé par digest)

Vérifiez la nouvelle image avec `cosign verify`, mettez à jour `OLIVARES_IMAGE` dans `deploy/compose/.env` avec le nouveau `@sha256:<digest>`, puis téléchargez avant de recréer :

```bash
# SQLite mono-nœud :
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# Surchargeur PostgreSQL multi-locataire :
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### Voie D : PostgreSQL avec droits manuels (`migrate -> grant -> serve`)

Si votre déploiement PostgreSQL sépare `olivares_owner` et `olivares_app` avec attribution manuelle des droits (sans `ALTER DEFAULT PRIVILEGES`), le démarrage refuse d'appliquer des migrations que le rôle applicatif ne peut lire. Appliquez d'abord le schéma explicitement, accordez les droits DML, puis démarrez le moteur :

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## Étape 4 : Vérifier le déploiement mis à niveau

Exécutez tous les contrôles post-mise à niveau avant de clôturer la fenêtre de maintenance :

```bash
# 1. Confirmer que la version active correspond à la cible
olivares version

# 2. Confirmer que le canal indique up to date
olivares upgrade --check

# 3. Confirmer la disponibilité HTTP 200 (code 0)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. Inspecter les migrations appliquées (lecture seule)
olivares migrate status --data-dir /var/lib/olivares

# 5. Relancer doctor pour confirmer le confinement et la santé du service
olivares doctor
```

Sous Docker Compose, exécutez ces commandes via `docker compose -f deploy/compose/docker-compose.yml exec olivares ...`.

## Étape 5 : Répéter et exécuter la vérification du retour arrière

### Répétition de récupération avant production

Avant de mettre à niveau la production, vérifiez dans un répertoire jetable que l'ancien binaire restaure l'archive DR préalable :

```bash
# PREVIOUS et CANDIDATE pointent vers les binaires vérifiés précédent et candidat.
# DATA, RESTORED, BUNDLE et PASSPHRASE sont des chemins temporaires (RESTORED absent au départ).
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# Démarrez CANDIDATE sur DATA, connectez-vous puis arrêtez-le.
# Si le schéma principal a avancé, démarrer PREVIOUS sur DATA doit échouer avec :
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Exigez le code de sortie `0` et la vérification de continuité du journal, démarrez `$PREVIOUS` sur `$RESTORED`, connectez-vous avec le compte d'origine et vérifiez que la clé publique d'audit et les données sont intactes. Vous pouvez également lancer `olivares dr drill` (et `--scratch-dsn` sur PostgreSQL) pour des exercices RTO non destructifs.

### Procédure de retour arrière en production

Si la nouvelle version échoue aux contrôles post-mise à niveau :

1. **Arrêtez chaque moteur** connecté au stockage et préservez le répertoire de données mis à niveau, la configuration, le matériel TLS et les clés de scellement externes pour réconciliation.
2. **Restaurez l'archive DR préalable à l'aide du binaire de la version précédente** :
   - **SQLite :** restaurez dans un répertoire neuf (`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`) ou utilisez `--in-place --operator <name> --reason <ticket>` pour remplacer le répertoire d'origine.
   - **PostgreSQL :** provisionnez une base cible vide avec `olivares db init` et exécutez `olivares dr restore` avec `--engine postgres`, `--dsn`, `--owner-dsn`, `--admin-dsn` et un répertoire neuf pour les clés de signature.
3. **Vérifiez la continuité du journal et des clés d'audit** (exigez la sortie `0` de `dr restore`).
4. **Pointez le service ou le volume Compose** vers le stockage restauré, rétablissez le binaire ou le digest précédent, démarrez le service et validez avec `olivares readyz` et `olivares doctor`.

## Dépannage

| Symptôme | Cause racine | Résolution |
|---|---|---|
| `olivares upgrade` quitte avec le code `2` sur un serveur Linux | Le binaire est géré par `deb`, `rpm`, `apk` ou Arch (`/usr/bin/olivares`) | Utilisez le gestionnaire de paquets de l'hôte ; `olivares upgrade --check` affiche toujours le plan |
| `olivares upgrade` quitte avec le code `5` (« another olivares upgrade is already installing ») | Un autre processus détient le verrou exclusif de mise à niveau | Patientez et relancez ; si l'ancien processus a planté, le noyau a déjà libéré le verrou |
| `olivares upgrade --check` affiche `UNKNOWN` | Version installée non mesurable (montage `noexec` ou build depuis les sources) | Relancez avec `--current-version <installed-version>` pour conserver les gardes anti-retour arrière et `min_ver` |
| L'ancien binaire refuse de démarrer après retour arrière (`core schema version newer than this binary supports`) | La nouvelle version a avancé le schéma principal ; changer seul le binaire n'annule pas les migrations | Restaurez l'archive DR préalable avec l'ancien binaire ; ne modifiez jamais l'historique des migrations |
| Le moteur quitte avec le code `15` sans redémarrage systemd | `RestartPreventExitStatus=15` bloque les boucles de redémarrage sur refus de configuration ou stockage | Consultez `journalctl -u olivares`, corrigez le refus puis redémarrez l'unité |
| `olivares.service` saute le démarrage via `ExecCondition` | Un retour arrière interrompu a laissé `/var/lib/olivares-snapshots/rollback-in-progress` | Relancez le retour arrière pour terminer la restauration et supprimer le marqueur |

## Notes de sécurité et de gouvernance

- **Aucun correctif à chaud :** Olivares AI ne patche jamais un binaire en cours d'exécution. Les mises à jour à chaud concernent les données, sources, connecteurs, secrets, politiques et licences ; les changements de binaire passent toujours par un drainage et un redémarrage contrôlés.
- **Traçabilité de `--force-rollback` :** `--force-rollback` autorise l'installation d'un exécutable plus ancien en consignant une entrée d'audit, mais ne contourne jamais le plafond de version de schéma ni la barrière `min_ver` d'un manifeste.
- **Un seul agent de mise à niveau par binaire :** ne planifiez pas de minuteries concurrentes sur plusieurs canaux ; installez au plus un timer (`olivares upgrade --install-timer`) et modifiez `--channel` sur cette unité unique.

## Questions fréquentes

### `olivares upgrade` sauvegarde-t-il automatiquement ma base de données ?

Non. `olivares upgrade` conserve uniquement une copie horodatée de l'exécutable remplacé. Exécutez toujours `olivares dr backup` et `olivares dr verify` avant toute mise à niveau.

### Qu'advient-il des écritures effectuées après la sauvegarde préalable en cas de retour arrière ?

La restauration d'une archive DR préalable ramène le stockage et le journal d'audit exactement au point de cette sauvegarde. Conservez le stockage mis à niveau avant de restaurer afin de réconcilier séparément les écritures ultérieures.

### Comment savoir si un simple changement d'image suffit pour revenir en arrière ?

Inspectez `olivares migrate status --data-dir /var/lib/olivares` avant et après la mise à niveau et testez toujours la version candidate sur une copie jetable. Dès qu'une version avance le schéma principal, un binaire plus ancien refuse d'ouvrir la base et le retour arrière impose la restauration de l'archive DR préalable.
