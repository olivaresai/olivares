---
title: "Gouverner les agents IA avec des rôles SQL en lecture seule"
description: "Associez des rôles SQL en lecture seule, les portes d'approbation Olivares AI et l'audit signé pour sécuriser vos migrations de schéma."
draft: false
---

Les agents IA de développement diagnostiquent des requêtes lentes, inspectent des schémas et rédigent des migrations SQL en quelques minutes, mais un seul `DROP TABLE`, `TRUNCATE` ou verrouillage de table non revu en production peut provoquer une panne. Le modèle opérationnel le plus sûr sépare le travail sur base de données en deux phases strictes : **l'investigation en lecture seule** avec un rôle à privilège minimal, et **l'exécution des migrations approuvée par des humains**, consignée dans un registre d'audit infalsifiable.

Ce guide explique comment combiner l'isolation des rôles PostgreSQL avec les contrôles de gouvernance d'Olivares AI dans les éditions Community, Engineer et Business.

:::note[Répartition par édition]
Chaque édition d'Olivares AI (Community, Engineer et Business) inclut les sessions confinées par le système d'exploitation, le RBAC deny-by-default, le moteur d'approbation avec son plancher de deux personnes distinctes pour les actions critiques, l'arrêt d'urgence, les contrôles fail-closed sur les hooks et appels MCP, l'approbation de publication Git, le coffre scellé de secrets et la vérification locale du registre (`olivares audit verify`). Les serveurs MCP gérés, les secrets de session, le connecteur PostgreSQL en lecture seule et la carte d'accès nécessitent **Olivares AI Engineer**. Les connexions gérées aux bases de données, les politiques d'approbation personnalisées, les moteurs externes Cedar/OPA et l'export d'audit hors serveur nécessitent **Olivares AI Business**.
:::

## Architecture : séparer investigation et mutation

Ne donnez jamais à une session interactive d'agent IA des identifiants d'écriture directe sur une base de production ou de préproduction. Imposez une frontière stricte entre la lecture de l'état et la modification du schéma :

| Phase | Privilège base de données | Contrôle Olivares AI | Édition |
|---|---|---|---|
| **1. Investigation de schéma et d'incident** | Rôle SQL en lecture seule (`SELECT` uniquement, `default_transaction_read_only = on`, `statement_timeout` borné) | Session confinée par l'OS, coffre scellé de secrets, contrôles fail-closed hook et MCP | Community, Engineer, Business |
| **2. Contexte gouverné et détection de dérive** | Connecteur PostgreSQL en lecture seule (`olivares.pg-content`) et observation des accès via `pgaudit` | Recherche documentaire gouvernée, serveurs MCP gérés, carte d'accès (autorisé vs observé) | Engineer, Business |
| **3. Rédaction et revue des migrations** | Aucune connexion d'écriture active dans la session de l'agent | Approbation de publication Git (`push`, pull request, merge) pour les fichiers SQL de migration | Community, Engineer, Business |
| **4. Exécution des migrations** | Rôle de migration dédié hors des sessions interactives | Demande d'approbation liée au hash du plan et limitée dans le temps, séparation des tâches côté serveur, plancher de deux humains pour les actions critiques | Community (plancher fixe), Business (politiques personnalisées, connexions DB gérées) |
| **5. Vérification post-changement** | Requêtes de contrôle en lecture seule | Registre d'audit signé Ed25519 (`olivares audit verify`) ; export pull vers SIEM | Community (vérification locale), Business (export hors serveur) |

## 1. Créer un rôle SQL en lecture seule à privilège minimal

Commencez au niveau de la base de données afin qu'aucun prompt ni appel d'outil mal configuré ne puisse modifier les données. Dans PostgreSQL, créez un rôle dédié en lecture seule et verrouillez les transactions en lecture seule ainsi que les délais d'expiration directement sur le rôle :

```sql
-- À exécuter en tant qu'administrateur sur la base cible.
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- Empêcher toute écriture accidentelle ou requête analytique incontrôlée.
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- Restreindre explicitement l'accès au schéma ; ne jamais accorder CREATE sur public.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

Vérifiez que le rôle ne peut pas écrire avant d'enregistrer ses identifiants :

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL doit renvoyer `on` pour `default_transaction_read_only` et rejeter `CREATE TEMP TABLE` avec `ERROR: cannot execute CREATE TABLE in a read-only transaction`.

Si vous souhaitez que les agents interrogent des lignes opérationnelles comme documents gouvernés plutôt que d'exécuter du SQL ad hoc, connectez la base via le connecteur PostgreSQL en lecture seule (`olivares.pg-content`, Olivares AI Engineer). Il impose la validation `SELECT`, le contrôle de session `READ ONLY` au démarrage et un rôle à privilège minimal. Voir Postgres comme source de contexte gouvernée (Olivares AI Engineer).

## 2. Garder les identifiants hors des transcriptions

Ne collez jamais de chaînes de connexion dans les prompts, les fichiers `.env` d'un dépôt partagé ou l'historique du shell.

- **Community :** Enregistrez les identifiants dans le coffre scellé du serveur et vos secrets personnels dans votre coffre privé. Aucun secret détenu par Olivares AI n'est écrit en clair dans les journaux, transcriptions, le registre d'audit ou les sauvegardes.
- **Engineer :** Déclarez les identifiants en lecture seule comme secrets de session accordés à des personnes précises et exposez les outils base de données via des serveurs MCP gérés par les administrateurs. Chaque utilisation est journalisée avec la personne et la session, jamais la valeur du secret.
- **Business :** Configurez des connexions gérées aux bases de données et des identifiants de session gérés attribués aux personnes, groupes ou départements afin que l'agent ne reçoive jamais directement le secret réel.

## 3. Faire passer les migrations par Git et les portes d'approbation

Lorsqu'un agent diagnostique un problème nécessitant un changement de schéma (ajout d'index, modification de colonne ou création d'un fichier de migration), conservez sa session strictement sur le rôle en lecture seule et exigez deux points de contrôle indépendants :

1. **Rédiger la migration comme code dans Git.** Demandez à l'agent d'écrire la migration SQL idempotente (par exemple `migrations/20261215_add_orders_idx.sql` avec `CREATE INDEX CONCURRENTLY`) et relisez le diff dans la session. Utilisez l'approbation de publication Git d'Olivares AI afin que le push et la pull request nécessitent une validation humaine explicite.
2. **Ouvrir une demande d'approbation liée au hash du plan.** Toute action gouvernée qui modifie l'infrastructure ou exécute une migration passe par le moteur d'approbation d'Olivares AI. Chaque demande est liée au hash exact du plan, ouverte en mode deny-closed et assortie d'une expiration.
3. **Appliquer la séparation des tâches.** Exécutez le composant qui ouvre les demandes sous un compte de service dédié qui n'appartient jamais au groupe des approbateurs humains. Olivares AI applique côté serveur la séparation des tâches, l'interdiction des doubles décideurs et l'expiration : le demandeur ne peut pas approuver sa propre demande, un jeton système ne peut jamais approuver et une demande expirée ne peut jamais s'appliquer.
4. **Appliquer le plancher de deux humains distincts pour les migrations critiques.** Dans chaque édition, les actions critiques et la réactivation de l'arrêt d'urgence exigent deux approbateurs humains distincts. Avec Olivares AI Business, vous pouvez également ajouter des politiques d'approbation personnalisées pour ajuster les niveaux de risque, lier les approbations à un ticket de changement ou superposer des règles restrictives Cedar/OPA (`OLIVARES_PDP_ENGINE=cedar` ou `opa`).

:::caution[Ne réutilisez jamais le rôle de migration pour l'investigation]
Gardez le rôle `ai_migrator` hors des sessions interactives d'agents. N'exécutez les migrations approuvées que depuis votre runner de déploiement contrôlé ou une étape opérateur auditée une fois la décision d'approbation enregistrée dans le registre.
:::

## 4. Surveiller la dérive et vérifier le registre d'audit

Après chaque migration, vérifiez l'état de la base de données ainsi que l'intégrité cryptographique du registre d'audit Olivares AI :

1. **Vérifier l'intégrité locale (chaque édition).** Exécutez le vérificateur local sur l'hôte Olivares AI pour confirmer que le registre append-only, chaîné par hash et signé Ed25519 n'a pas été altéré :

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **Analyser la dérive de moindre privilège (Olivares AI Engineer et Business).** Associez la journalisation PostgreSQL `pgaudit` à la carte d'accès Olivares AI pour comparer les accès R/RW autorisés et observés. Si une identité d'investigation tente une écriture inattendue, déclenchez l'arrêt d'urgence et révoquez l'identifiant.
3. **Archiver les preuves hors serveur (Olivares AI Business).** Extrayez le registre signé vers votre SIEM ou archive WORM via `GET /v1/audit/export` (`cef`, `leef`, `syslog`, `otlp` ou `ocsf`) pour permettre une vérification hors ligne par les auditeurs.

## Guides associés

- [Gouverner et approuver (human-in-the-loop)](/fr/how-to/govern-and-approve/) : rôles RBAC, interface restrictive Cedar/OPA et garanties du moteur d'approbation.
- Postgres comme source de contexte gouvernée (Olivares AI Engineer) : ingestion PostgreSQL en lecture seule sur trois couches avec mappage ACL et RLS.
- [Durcir un déploiement](/fr/how-to/security-hardening/) : valeurs sûres par défaut, comptes de service approbateurs et preuves hors serveur.
