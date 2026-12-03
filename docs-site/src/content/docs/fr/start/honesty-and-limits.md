---
title: Limites
description: >-
  Ce qu'Olivares AI fait aujourd'hui, ce qui est au stade de conception ou
  post-v1, et ce que le produit ne fait délibérément pas. Aucune capacité
  fabriquée.
---

:::note[Olivares AI Business]
L’export d’audit (`GET /v1/audit/export`, `olivares audit export`), les preuves d’arbre (`olivares audit tree verify`, `olivares audit tree prove`), les archives en répertoire et la vérification d’archives externes nécessitent Olivares AI Business. Toutes les éditions conservent le registre signé, sa lecture, `olivares dr backup` et la vérification de votre propre registre (`olivares audit verify`, `GET /v1/audit/verify`) ; dans les autres éditions, les routes et commandes Olivares AI Business renvoient HTTP 501 ou le code de sortie 9. Le transfert d’audit et les transferts DDIL contenant des segments d’audit nécessitent aussi Olivares AI Business.
:::

Olivares AI gouverne des outils d'IA qui s'exécutent sur vos hôtes. S'il exagère ce qu'il couvre, il donne un faux sentiment de sécurité — ce qui est
pire que pas d'outil du tout. Cette page est donc le contrat explicite sur **ce
qui tourne aujourd'hui, ce qui est prévu, et ce qui est délibérément hors
périmètre.** Le reste de la documentation s'y tient : les commandes des
tutoriels et des guides pratiques sont faites pour être exécutées telles
qu'écrites, et là où le produit ne couvre pas encore quelque chose, la page le
dit plutôt que de laisser entendre le contraire.

**Distribution des événements NATS :** Le pont Core NATS et NATS JetStream nécessitent Olivares AI Business Identity & Scale. Olivares AI Community distribue les événements dans le processus.

## Ce qui tourne aujourd'hui

- **Le binaire unique se construit, démarre et exécute une première session.** Le binaire `olivares` se compile en un seul artefact statique avec l'interface web embarquée. Le [tutoriel de la première heure](/fr/tutorials/zero-to-graph/) mène d'une installation neuve au premier administrateur, à une session sur un dossier et à un registre signé vérifié. Sa dernière section atteint l'access map, qui nécessite Olivares AI Engineer.
- **La configuration au premier lancement est sans identifiants.** Une
  installation neuve n'a **aucun identifiant par défaut** ; le moteur affiche un
  jeton de configuration à usage unique au premier démarrage.
- **Les CLI officielles Claude Code, Antigravity, Codex, Grok Build, OpenCode, Cursor CLI et les outils sélectionnés du registre ACP peuvent exécuter des sessions fournisseur.**
  Le moteur enregistre ces pilotes au démarrage. Au lancement d’une session, il
  utilise l’installation gérée vérifiée la plus récente, puis la CLI dans son `PATH`.
  `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`, `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN`,
  `OLIVARES_SESSION_RUNTIME_CODEX_BIN`, `OLIVARES_SESSION_RUNTIME_GROK_BIN`
  et `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` remplacent cette résolution.
  Si aucun exécutable n’est trouvé, le lancement est refusé. Les lancements passent par un
  [profil fournisseur](/how-to/operate-provider-sessions/).
  Grok Build fonctionne uniquement avec sa propre connexion (un code d’appareil sur
  `accounts.x.ai`, relayé dans **Outils d’IA**), jamais avec une clé de **Fournisseurs**.
- **L'API REST et l'audit ledger sont réels.** La
  [référence de l'API](/reference/api/) est rendue à partir du contrat
  OpenAPI 3.1 du produit lui-même. L'audit ledger est en append-only (ajout seul) et
  hash-chained (chaîné par hachage) avec des checkpoints signés en Ed25519, et
  peut être exporté dans plusieurs formats SIEM.
- **Les versions sont signées et vérifiables.** La signature, la provenance SLSA, le SBOM et l'OpenVEX peuvent tous être
  [vérifiés](/fr/how-to/verify-a-release/). Les vérifications sans clé contrôlent le matériel de racine de confiance Sigstore en ligne, tandis que les bundles air-gap prennent en charge la vérification hors ligne des mises à jour isolées. La version actuelle est **<!-- release -->1.0.0<!-- /release -->**.

## Open core — ce qui est ouvert vs commercial

Le produit est en **open core** : le binaire par défaut (AGPL) est Olivares AI Community, et une ligne commerciale **additive** (Olivares AI Engineer et Olivares AI Business ; code privé qui ne figure pas dans le dépôt public) regroupe les capacités des éditions payantes. Deux frontières comptent pour l'usage quotidien, et le build ouvert y répond honnêtement plutôt que de les feindre :

- **Le SSO relève de Olivares AI Business.** Configurer la connexion avec un fournisseur d'identité de l'organisation —
  **OIDC** (Authorization Code + PKCE) ou **SAML 2.0** (réponses signées, anti-rejeu) — relève de Olivares AI Business
  (Identity & Scale) ; en dessous de Olivares AI Business, les routes de configuration répondent par un refus d'édition
  (`403 edition_required`) qui nomme Olivares AI Business. Le build Community ne connecte personne par SSO : une connexion répond `501 sso_not_configured`, même si un fournisseur a été stocké auparavant. Un fournisseur d'identité stocké reste lisible, et un administrateur peut le supprimer. **Plus d'un IdP actif**
  (par tenant / par domaine), l'**application du SSO** (exiger le SSO / bloquer le login par mot de passe) et
  le serveur **SCIM** entrant relèvent aussi de Olivares AI Business ; activer un second IdP actif renvoie
  `multi_idp_requires_enterprise` — une limite produit explicite, jamais un faux 501.
- **Il n'y a aucun plafond d'utilisateurs — les comptes sont illimités dans toutes les
  éditions.** Olivares AI Community, Olivares AI Engineer et Olivares AI Business
  auto-hébergé admettent tous un nombre illimité de comptes utilisateurs, quel que soit
  l'état de la licence : valide, expirée ou absente. Le plafond de trois comptes actifs
  antérieur au 2026-07-27 a été supprimé (la couture de sièges reste dans le code, en
  no-op de compatibilité qui ne refuse rien), et l'expiration d'une licence ne
  plafonne, ne désactive ni ne supprime jamais un compte. Le modèle commercial est un
  droit à durée déterminée sur les modules, jamais une facturation par siège.
- **Ce que Community contient.** Sessions et chat, vos propres fournisseurs, un terminal, des fichiers, des modifications et Git, les rôles intégrés et les règles de refus, le ledger d'audit scellé avec `olivares audit verify` et les contrôles MCP deny-closed tournent dans le binaire ouvert. L'inventaire et l'access map R/RW relèvent d'Olivares AI Engineer : le build ouvert répond `403 edition_required` en nommant Engineer. Les budgets et l'analyse des dépenses FinOps, les frameworks et rapports de conformité, l'envoi vers le SIEM, le routage de leader HA actif-passif et le collecteur edge relèvent de Olivares AI Business. Le build ouvert les refuse et nomme Business : une route d'API répond `501`, une commande CLI se termine avec le code 9, et un serveur démarré avec un commutateur de routage de leader HA refuse de démarrer. L'édition est le build que vous exécutez, pas un contrôle de licence dans le binaire ouvert. Les capacités commerciales sont du code neuf qui n'a jamais été dans le produit ouvert, pas des fonctions retirées de celui-ci ; quelle capacité relève de quelle édition est écrit une seule fois, dans `docs/editions.md` du dépôt. La validation de licence dans le binaire ouvert est **une simple attestation** : elle n'active, ne désactive et ne bloque rien, sauf que l'installation d'un bundle de mise à jour qui ne déclare pas l'édition community exige une licence valide (voir [Open core et licences](/fr/explanation/open-core-and-licensing/)).


## Ce qui est au stade de conception

Les documents de conception du produit sont
explicites sur le fait qu'une grande partie de la plateforme est par endroits au
stade de conception, même là où le moteur tourne déjà. Considérez la profondeur
au niveau des modules comme **un travail en cours** sauf indication contraire
sur une page.

- **La couverture de la carte R/RW est par paliers, par conception.** La
  fidélité dépend de ce que la source peut prouver. Elle est **propre** sur les
  stores dotés d'un audit natif (SQL via pgAudit, stockage objet via CloudTrail,
  warehouses/lakes), **avec pertes** sur certains stores (document/vecteur), et
  **impossible à reconstruire passivement** sur d'autres (par ex. Redis, SQLite,
  D1) — là où lecture et écriture ne peuvent être distinguées, l'arête est
  marquée `unknown`. L'attribution est **ferme** quand une source porte une
  identité par agent et retombe à **`approximate`** quand un compte de service
  partagé la masque. Le produit le montre honnêtement ; il ne fabrique pas de
  certitude.
- **Les sources R/RW canoniques sont câblées dans le `serve` standard.** La
  racine de composition enregistre les observateurs de niveau hôte —
  `pgaudit`, `s3cloudtrail`, `ebpf`, `runtime` et la source d'introspection
  `mcp` — aux côtés des observateurs warehouse/lake
  (snowflake/databricks/bigquery/mssql/mongo/redshift/gcs/
  azure-blob/iceberg/openlineage/delta-sharing), tous configurables via
  `OLIVARES_SOURCES_CONFIG` (la [référence des connecteurs](/fr/reference/connectors/) montre la configuration de chaque type). Les **sources de documents** de
  connaissance (gdrive/notion/s3content) ne sont
  délibérément *pas* des sources runtime — elles sont chargées à la demande par
  les requêtes d'ingestion de connaissance. La
  [référence des connecteurs](/fr/reference/connectors/) marque chaque type.
- **Le défaut est un binaire unique ; le bus d'événements distribué existe et
  est honnête sur sa sémantique.** Le défaut tourne comme un seul binaire avec
  un bus d'événements **en processus**. Le **chemin de données collecteur
  distant → core est construit et livré** : des collecteurs edge exécutent les
  connecteurs de source localement et poussent les observations vers un core
  central sur du TLS mutuel à certificat client vérifié, sans listener entrant
  (le mode `collector`, une fonctionnalité Olivares AI Business). Le **bus d'événements distribué** a été livré avec le
  travail de scale-out : un hybride qui conserve le fan-out en
  processus pour la livraison locale (backpressure bloquante, pas de perte
  locale) et fait passer les événements entre nœuds via **NATS**, activé par
  `OLIVARES_BUS_CONFIG` (une configuration de bus mal formée **fait échouer le
  démarrage** plutôt que de partitionner silencieusement le bus). La livraison
  entre nœuds est documentée honnêtement comme **at-most-once** (au plus une
  fois) — les déconnexions et les pertes du pont sont comptées dans des
  métriques dédiées, jamais silencieuses
  ([monitoring](/fr/how-to/monitor-with-prometheus/)).
- **L'*actuation* gouvernée a trois états honnêtes : live, à la demande et
  seam.** Le produit observe et gouverne largement aujourd'hui. Un petit
  ensemble d'actuations est **live dans le binaire par défaut** sans
  provisionnement : l'application des budgets FinOps (un budget appliqué à son
  plafond refuse la dépense), le transport de distribution des notifications
  (il route une fois une destination configurée), les findings/guardrails
  détectives de sécurité, et le runner de sandbox synthétique en processus
  (isolé par construction). Créer des budgets fait partie d'Olivares AI Business ; le routage des notifications, les findings de sécurité et le sandbox font partie d'Olivares AI Engineer. Plusieurs autres sont **câblées à la demande** — le
  backend est construit et câblé, mais reste **deny-closed ou dégradé jusqu'à ce
  qu'un opérateur le provisionne** via la config d'environnement : le module VII
  (deploy) `apply`/`retire` (Olivares AI Business uniquement : `501` dans Olivares AI Community, puis un `503` jusqu'à ce qu'un exécuteur soit
  provisionné), l'orchestration module IV *fire* et la distribution voix module
  XVI (toutes deux deny-closed jusqu'à ce qu'un dispatcher soit configuré), le
  runtime de sandbox/red-team isolé par l'OS (synthétique / DÉGRADÉ jusqu'au
  provisionnement), la récupération **sémantique** appuyée sur modèle (lexicale
  et publique uniquement par défaut), et l'*exécution* de modèle dans le module
  X (`503` jusqu'à ce qu'un identifiant d'inférence soit provisionné). Ce qui
  reste un **seam déclaré, deny-closed** sans aucun backend du tout est la sonde
  de télémétrie voix dormante (le bus d'événements distribué a quitté cette
  liste quand le pont NATS a été livré — voir ci-dessus). Le
  [catalogue des modules](/fr/reference/modules/overview/) marque le statut
  Govern/Observe et Actuate de chaque module ; rien ne prétend agir là où il ne
  le fait pas.
- **L'air-gap s'applique au serveur, pas à l'inférence Claude.** Le
  serveur tourne entièrement self-hosted (auto-hébergé) et peut être
  air-gapped (isolé du réseau) (SQLite mononœud, version hors ligne signée,
  bundle air-gap). **Claude lui-même n'est pas auto-hébergeable** — Anthropic ne
  publie pas les poids — donc toute *inférence* Claude atteint l'API
  d'Anthropic, directement ou via Bedrock/Vertex/Foundry. « Air-gapped » signifie
  ici que le plan de *gouvernance et d'observation* et ses données restent à
  l'intérieur de votre périmètre ; cela ne signifie **pas** que Claude tourne
  hors ligne. Les modèles que vous auto-hébergez réellement (par ex. via
  vLLM/Ollama sous le module XXIII) peuvent tourner en air-gap ; les modèles
  frontier brokés ne le peuvent pas.
- **La plupart des routes de module sont un contrat séparé, en bêta.** Les opérations de module
  qu'utilisent les parcours de la 1.0<!-- release-fixed --> (exécutions de session, espaces de travail, fournisseurs,
  installations d'outils, approbations et publication) sont stables. Les autres endpoints de
  module (par exemple le graphe d'access map et la dérive) ne font pas partie du
  contrat de cœur stable ({{core-paths}} chemins de cœur) ; ils sont publiés comme un document
  **bêta** séparé — la
  [référence des routes de module](/reference/api-beta/) (servie sur
  `/openapi.beta.json`). Bêta signifie que les formes peuvent changer avec
  préavis, et le détail au niveau des champs vit toujours dans les interfaces
  typées du produit. La [référence de l'API de cœur](/reference/api/) documente la
  surface stable ; ce n'est pas l'intégralité de la surface du produit.

## Ce que le produit ne fait délibérément **pas**

- **Aucune fonctionnalité offensive.** Olivares AI **n'est pas** un framework de
  command-and-control et ne scanne **pas** les identifiants d'autrui. L'access
  map est un puissant outil de reconnaissance *destiné aux défenseurs pour
  gouverner leur propre estate* — la consulter est une action privilégiée,
  scopée au tenant et entièrement auditée. Cette ligne défensive est
  intentionnelle et maintenue explicite (voir le
  [modèle de menace](/fr/explanation/security/threat-model/)).
- **Aucun forwarder S2S Splunk natif.** Le transfert vers Splunk est une
  *posture* documentée — pointez un Universal Forwarder vers un fichier auquel le
  serveur ajoute, ou poussez via Splunk HEC — **et non** un émetteur
  Splunk-to-Splunk natif. Le
  guide pratique Splunk (Olivares AI Business) est explicite sur le
  flux dont il s'agit.
- **Aucun webhook sortant dans le contrat REST.** Le document OpenAPI ne définit
  aucun `webhooks`. Une livraison signée sortante existe en tant que *connecteur
  de destination* de notification interne, et l'endpoint SCIM
  Security-Event-Token est un récepteur *entrant* — aucun des deux n'est un
  webhook OpenAPI. Voir la [référence de l'API](/reference/api/).
- **Le fine-tuning de modèles (module XXIII) est post-v1.** Son absence est une
  décision, pas une lacune.

Si vous trouvez une commande qui ne se comporte pas comme documenté, c'est un
bug dans les docs ou le produit — merci de le signaler.
