---
title: "Planifier la reprise après sinistre et les exercices de restauration"
description: >-
  Planifiez des sauvegardes et vérifications automatisées, exécutez des
  exercices non destructifs sur un hôte de préproduction isolé ou une base
  jetable, vérifiez les chaînes d'audit et documentez RPO et RTO.
---

Les sauvegardes planifiées, la réplication hors site, `olivares dr verify`,
`olivares dr drill`, `olivares dr restore` et `olivares audit verify` sont
disponibles dans **chaque édition**: **Olivares AI Community**,
**Olivares AI Engineer** et **Olivares AI Business**. **Olivares AI Engineer**
ajoute les traces, métriques et vues de santé locales ; **Olivares AI Business**
ajoute l'export d'audit externe (`olivares audit export`,
`GET /v1/audit/export`), les preuves d'arbre, les rapports de conformité,
l'envoi SIEM/ITSM et les clés de signature scellées par KMS (CMEK, BYOK et HYOK).

Une sauvegarde non testée n'est pas une sauvegarde. Des exercices réguliers et
non destructifs prouvent que vos fichiers `.drbundle` chiffrés se déchiffrent
avec votre KEK stockée, se restaurent proprement et préservent un registre
d'audit continu dans le respect de vos objectifs RPO et RTO.

## Planifier les sauvegardes et vérifications automatisées

Configurez les sauvegardes automatisées depuis l'écran **Sauvegardes** de la
console (`/backups`) ou via `PUT /v1/console/dr/schedule` avec un jeton
d'administrateur système (`system:admin`). Le moteur exécute une tâche
périodique soumise à élection du leader (`dr-backup-schedule`, pilotée par
`OLIVARES_DR_SCHEDULE_INTERVAL`, `1m` par défaut ; `"0"` la désactive) qui
évalue les expressions cron à 5 champs et consigne les résultats dans le
registre d'audit.

| Champ de planification | Rôle | Notes |
|---|---|---|
| `enabled` et `cron` | Cadence de sauvegarde | Expression cron à 5 champs (par exemple `0 2 * * *`). |
| `retain_days` | Rétention locale | Entier positif ou nul régissant la rétention locale des paquets. |
| `local_target` | Répertoire de sauvegarde géré | Doit être monté et accessible en écriture ; exige un superadministrateur. |
| `verify_cron` | Cadence des tests de restauration | Vérifie automatiquement la sauvegarde planifiée la plus récente et enregistre `last_verify_rto_ms`. |
| `rpo_hours` et `rto_minutes` | Objectifs de reprise | Servent à calculer `rpo_exceeded` et `rto_exceeded`. |
| `offsite` | Copie hors site compatible S3 | Accepte `endpoint`, `bucket`, `region`, `prefix`, `credential_ref` et `gfs` (`daily`, `weekly`, `monthly`, `yearly`, `keep_last`). |
| `require_dual_control_restore` | Double contrôle de restauration console | Exige l'approbation d'un second compte administrateur pour restaurer depuis la console (activation immédiate ; désactivation différée). |

Consultez `GET /v1/console/dr/schedule` pour suivre `last_run`, `next_run`,
`last_run_status`, `last_run_error`, `last_backup`, `backup_age_seconds`,
`last_verify`, `last_verify_status`, `last_verify_rto_ms`, `rpo_exceeded`,
`rto_exceeded` et `offsite_lock` (`compliance`, `governance`, `no_default`,
`none` ou `unknown`).

Une sauvegarde ou un test de restauration planifié qu'un arrêt ou un redémarrage
du serveur interrompt se termine en `failed` avec la raison `interrupted`
(`last_run_failure_reason`, `last_verify_failure_reason`) et s'exécute une
nouvelle fois, quelques minutes après le démarrage suivant. Un serveur qui s'est
terminé sans prévenir (plantage, coupure de courant) l'enregistre à son
redémarrage. Si le second essai est interrompu lui aussi, le suivant s'exécute à
l'heure planifiée. Avec plusieurs nœuds sur une même base PostgreSQL, seul le nœud
actif l'exécute. Un serveur restauré depuis une sauvegarde planifiée démarre lui
aussi avec cette sauvegarde marquée `interrupted`, car la copie a été faite
pendant son exécution, et en crée une nouvelle.

Un test de restauration prévu avant la première sauvegarde planifiée n'a encore
rien à tester. Il n'enregistre aucun résultat, `olivares dr status` et la page des
sauvegardes l'indiquent, et il s'exécute après cette sauvegarde. Si une sauvegarde
était prévue et qu'il n'y en a aucune, ou si les sauvegardes planifiées sont
désactivées, le test se termine en `failed`.

## Exécuter des exercices de restauration non destructifs

### Exercice de continuité synthétique

Exécutez `olivares dr drill` pour initialiser un registre signé éphémère dans
un répertoire temporaire, le sauvegarder, détruire l'environnement éphémère, le
restaurer et vérifier toute la chaîne sans toucher aux données de production :

```bash
olivares dr drill --events 100
```

Pour les déploiements PostgreSQL, passez `--scratch-dsn` vers un DSN de
maintenance superutilisateur afin que `dr drill` exécute le même cycle sur des
bases jetables en parallèle du test SQLite :

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### Exercice sur un paquet SQLite réel (`--from`)

Pour tester un véritable `.drbundle` SQLite de production dans un répertoire
temporaire sans moteur ni réseau, revérifier tout son registre et sceller un
événement signé `dr.drill` dans le registre d'audit de cet environnement :

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

Ajoutez `--no-record` pour exécuter l'exercice sans inscrire d'événement
`dr.drill` dans le registre. Le code de sortie `7` signifie que la restauration
et la vérification de chaîne ont réussi, mais que le RPO ou le RTO mesuré a
dépassé la cible fournie.

### Vérification non destructive de paquet (`dr verify`)

Pour les paquets SQLite comme PostgreSQL, `olivares dr verify` extrait le
paquet dans un répertoire temporaire, l'authentifie, déchiffre ses clés et
restaure dans un emplacement temporaire :

```bash
# Paquet SQLite
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# Paquet PostgreSQL (avec base jetable)
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Sans `--scratch-dsn`, `dr verify` sur PostgreSQL contrôle uniquement
l'intégrité du paquet et le déchiffrement des clés, et signale que le registre
n'a pas été restauré ni revérifié.

### Exercice complet sur un hôte de préproduction isolé

Au moins chaque trimestre, restaurez un véritable `.drbundle` sur un hôte de
préproduction propre et isolé (jamais sur l'hôte de production actif) afin de
valider de bout en bout la préparation de l'hôte, le démarrage du service et les
procédures :

1. Sur une VM clonée, régénérez `/etc/machine-id` avant de restaurer afin que
   l'hôte de préproduction n'usurpe pas l'identité machine de production :

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. Arrêtez le service Olivares AI sur l'hôte de préproduction et exécutez
   `olivares dr restore` :

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   Passez `--force` pour remplacer un répertoire occupé, ou
   `--files-root <répertoire>` pour restaurer les dossiers enregistrés sous un
   autre chemin. Sur un autre hôte, la restauration aboutit sans licence
   commerciale active ; il est inutile de transférer la licence de production
   pour vérifier la base et le registre en préproduction.

3. Démarrez le moteur de préproduction (`sudo systemctl start olivares`) et
   vérifiez son état.

## Vérifier les chaînes d'audit restaurées et l'intégrité de la base

`olivares dr restore` authentifie le paquet (`hmac-sha256-kek-v1`), déchiffre
les clés de signature scellées, restaure le stockage SQLite ou PostgreSQL et
échoue avec un code non nul si le registre restauré n'est pas continu. Après
le démarrage du moteur de préproduction, exécutez ces deux contrôles :

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

Avec `olivares audit verify -o json`, archivez la sortie comme preuve
d'exercice (et joignez-la éventuellement à un paquet de support via
`--verify-report`).

## Documenter RPO et RTO

Consignez les indicateurs suivants après chaque vérification planifiée et
chaque exercice en préproduction :

1. **Métadonnées du paquet** : nom de fichier, horodatage (`taken_at`) et
   empreinte SHA-256 (`bundle_sha256`).
2. **RPO mesuré** : âge de la sauvegarde vérifiée la plus récente
   (`backup_age_seconds` ou `rpo_seconds` issu de `dr drill --from`) comparé à
   `rpo_hours` ou `--rpo-target`.
3. **RTO mesuré** : durée totale d'extraction, d'authentification, de
   déchiffrement, de restauration, de démarrage et de vérification du registre
   (`last_verify_rto_ms` ou `rto_ms` issu de `dr drill`) comparée à
   `rto_minutes` ou `--rto-target`.
4. **Preuve du registre** : `chain_ok`, nombre de locataires et d'événements,
   ainsi que le `ledger_seq` de l'événement d'audit scellé `dr.drill`.

Pour la création complète des sauvegardes, la garde des clés et les contrats de
restauration PostgreSQL, consultez
[Sauvegarde et restauration](/fr/how-to/backup-and-restore/) et
[Mise à niveau et retour arrière](/fr/how-to/upgrade-and-rollback/).
