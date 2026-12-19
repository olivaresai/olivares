---
title: "Mettre à niveau Olivares AI en toute sécurité"
description: >-
  Mises à niveau contrôlées sur DEB, RPM, Docker Compose et Olivares AI
  Server, instantanés et sauvegardes DR préalables, vérification de santé, retour
  arrière sûr et transitions d'édition entre Community, Engineer et Business.
---

Une mise à niveau d'Olivares AI remplace le binaire du moteur tout en conservant votre répertoire de données, les clés de signature d'audit et le matériel TLS. Le moteur applique automatiquement les migrations de schéma vers l'avant au démarrage. Comme un binaire plus ancien refuse un schéma central plus récent, prenez toujours une sauvegarde vérifiée avant de mettre à niveau.

Pour les détails sur les canaux et les paquets hors ligne, consultez [Mettre à jour et revenir en arrière](/fr/how-to/upgrade-and-rollback/).

## 1. Bonnes pratiques d'instantané et de sauvegarde avant mise à niveau

Avant toute mise à niveau, y compris les correctifs courants, effectuez une sauvegarde de reprise après sinistre avec la version **actuellement installée** :

Pendant que le moteur tourne, `olivares dr backup` inscrit la sauvegarde dans le
registre d'audit via le moteur. Connectez la CLI une fois sous le même compte que
celui qui lance la sauvegarde (`sudo` s'exécute en `root` ; une connexion sous
votre propre compte non root ne suffit pas), ou passez `--token-file <file>` (ou
`OLIVARES_TOKEN`) :

```bash
sudo olivares login
```

Connectez-vous avec un compte superadmin, ou utilisez le jeton d'un compte superadmin (`olivares tokens issue --superadmin`) : l'entrée de la sauvegarde dans le ledger concerne tout le serveur, donc le jeton d'une organisation, quel que soit son rôle, est refusé avant que la sauvegarde ne commence.

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <votre-fichier-passphrase-dr>
```

Pour les déploiements PostgreSQL, passez `--engine postgres` avec `--dsn`, `--owner-dsn` et `--admin-dsn` (requis par `pg_dump` sur les tables `FORCE ROW LEVEL SECURITY`). Vérifiez le bundle avant de modifier le binaire :

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<horodatage>.drbundle \
  --passphrase-file <votre-fichier-passphrase-dr>
```

Conservez le fichier de phrase secrète ou la clé KMS (`--kek-key-file`) hors de l'hôte. Sur les hôtes DEB et RPM sous systemd, les mises à jour de paquets capturent également un instantané local pré-migration sous `/var/lib/olivares/backups/pre-upgrade/` (en conservant les 3 derniers) ; les hôtes PostgreSQL nécessitent `--admin-dsn` dans `/etc/olivares/olivares.env` et `pg_dump`.

## 2. Mettre à niveau selon la méthode d'installation

### Debian et Ubuntu (DEB)

Community :

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer ou Business (depuis le canal sous licence configuré par `olivares activate`) :

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL, AlmaLinux, Rocky Linux et Fedora (RPM)

Community ou éditions payantes (met à jour `olivares` ou `olivares-business` avec `olivares-selinux` sur les hôtes SELinux targeted) :

```sh
sudo dnf upgrade 'olivares*'
```

Les mises à jour par paquet redémarrent un service `olivares` actif sur la nouvelle version après l'instantané pré-migration, et laissent un service arrêté à l'arrêt.

### Docker et Docker Compose

Téléchargez l'étiquette d'image cible et recréez le conteneur sur le même volume de données persistant :

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

Les conteneurs activés pour Engineer ou Business téléchargent automatiquement la build sous licence correspondante dans `ota/` au sein du volume de données avant de servir. N'exécutez pas `olivares upgrade` sur un binaire `/usr/bin/olivares` géré par paquet (il quitte avec le code `2` par conception).

### Olivares AI Server (appliance) et binaires autonomes

Sur Olivares AI Server, déclenchez l'unité de mise à jour de l'appliance :

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

Sur les installations par binaire autonome (`install.sh`), prévisualisez d'abord le plan puis appliquez :

```sh
olivares upgrade --check
sudo olivares upgrade
```

Pour les binaires autonomes sous licence, précisez l'édition active (`--edition engineer` ou `--edition business`) afin de ne pas interroger le canal public réservé à Community.

## 3. Vérifier la santé après la mise à niveau

Confirmez la version en cours d'exécution, l'état du canal et les contrôles de l'hôte :

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

Vérifiez les points de terminaison de vivacité et de disponibilité sur l'écouteur HTTPS du moteur :

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` confirme que le serveur HTTP répond (`200 {"status":"ok"}`) ; `/readyz` confirme que le magasin (et le leadership HA le cas échéant) est sain avant de rediriger le trafic vers le nœud.

## 4. Retour arrière sûr

`olivares upgrade --force-rollback` autorise l'installation d'un exécutable antérieur et enregistre une entrée d'audit, **mais un binaire plus ancien refuse un schéma central plus récent** (y compris les migrations additives). Ne modifiez jamais l'historique des migrations.

Pour revenir en arrière après une avancée de schéma :

1. Arrêtez le moteur (`sudo systemctl stop olivares` ou arrêtez le conteneur).
2. Conservez le répertoire de données mis à niveau, la configuration, le matériel TLS et les clés de scellement externes pour réconciliation.
3. Utilisez le **binaire de la version précédente** pour restaurer le `.drbundle` pré-mise à niveau créé à l'étape 1 (voir [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)).
4. Confirmez le succès de la continuité du ledger et de la vérification de la clé d'audit, puis démarrez la version précédente et revérifiez `/readyz`.

## 5. Transitions d'édition (Community → Engineer → Business)

Selon le modèle d'éditions :

- **Community** (gratuit, AGPL-3.0) fournit l'essentiel pour une personne ou un petit serveur : sessions, chat, fournisseurs personnels, terminal, fichiers, Git, utilisateurs locaux, sauvegarde, mise à jour, confinement OS et journal d'audit signé.
- **Engineer** (19 US$/mois ou 190 US$/an, 1 serveur actif) inclut tout Community plus le cockpit multi-sessions, la carte d'accès, les règles, skills, connaissances, serveurs MCP, usage et limites, partages de dossiers par personne, fournisseurs partagés et secrets utilisés par les agents.
- **Business** (99 US$/mois ou 990 US$/an, 1 serveur actif) inclut tout Engineer plus l'identité d'organisation (SSO/LDAP), groupes et départements, fournisseurs et limites attribués par l'administration, portail membre, supervision entre personnes, connexions, export/rétention du registre, conformité et gestion de flotte. Les quatre familles Business sont incluses sans limite d'utilisateurs.

Pour passer directement de Community à Engineer ou Business :

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

Sur les hôtes DEB et RPM, `olivares activate` configure le canal sous licence et bascule le paquet vers `olivares-business` (qui porte Engineer et Business). Si le canal sous licence ne propose pas encore votre version actuelle du moteur, exécutez `sudo olivares edition-switch` dès publication. Pour déplacer une licence vers un autre serveur, exécutez `sudo olivares deactivate` sur l'ancien hôte (ou `sudo olivares activate --transfer` sur le nouveau, jusqu'à 3 transferts par période de 30 jours).

Si une licence est désactivée ou expire, les données stockées restent lisibles, exportables et supprimables ; les routes payantes répondent `403 edition_required` jusqu'à réactivation.
