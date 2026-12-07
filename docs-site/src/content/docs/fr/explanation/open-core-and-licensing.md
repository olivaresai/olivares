---
title: Open core et licences
description: >-
  Open core : Olivares AI Community est sous AGPL-3.0-only, le SDK et les connecteurs
  sont sous Apache-2.0, et les éditions Olivares AI Engineer et Olivares AI Business sont commerciales. La
  build AGPL ne limite personne par nombre de personnes,
  mais elle n'inclut pas les capacités des éditions payantes. Ce que cela implique pour l'auto-hébergement et les auteurs de connecteurs.
---

Olivares AI est **open core**. Olivares AI Community est publié sous la GNU Affero General
Public License : sessions et chat, vos propres fournisseurs, un terminal, des fichiers, des
modifications et Git, avec des utilisateurs illimités, des comptes locaux et des rôles intégrés.
Olivares AI Engineer et Olivares AI Business ajoutent des capacités qu'une licence sur votre serveur active.
Leurs modules sont dans l'arborescence publique `modules/`, et le binaire Olivares AI Community les refuse en dessous de leur édition ; le reste du code commercial ne figure pas dans le dépôt public. Olivares AI Business
inclut quatre familles de capacités dans un seul abonnement. Olivares AI Enterprise couvre un périmètre négocié.
Une licence commerciale offre l'exception légale au copyleft.

## La frontière de licence

Les licences suivent l'arborescence des sources. Chaque fichier porte un en-tête
SPDX, et la frontière est appliquée en CI (un connecteur ne peut jamais importer le
moteur) :

| Chemin | Licence | Ce que c'est |
|---|---|---|
| `core/` | **AGPL-3.0-only** | le moteur : ingestion, bus d'événements, modèle de données, runtime des modules, API, authz, audit |
| `modules/` | **AGPL-3.0-only** | les 33 paquets de modules derrière les 37 modules sélectionnables (inventaire, la carte R/RW, FinOps, évaluations, garde-fous, …) |
| `web/` | **AGPL-3.0-only** | l'interface React |
| `sdk/` | **Apache-2.0** | les interfaces connecteur/module, le contrat gRPC et les types partagés |
| `connectors/` | **Apache-2.0** | les connecteurs (Claude, OpenAI, pgAudit, eBPF, cloud, Slack, SIEM, …) |
| overlay privé | **commercial** | le code commercial au-delà des modules d'Engineer et de Business dans `modules/`, livré sous forme de binaires sous licence et absent de ce dépôt (`LicenseRef-Olivares-Commercial`) |

Le site de documentation que vous lisez fait partie du produit AGPL. Quelle capacité relève de quelle édition n'est écrit qu'à un seul endroit, `docs/editions.md` du dépôt ; cette page ne le répète pas.

## Ce que cela signifie pour vous

- **Auto-héberger le produit (AGPL).** Vous pouvez exécuter, étudier, modifier et
  redistribuer Olivares AI Community sous l'AGPL. La clause d'usage en réseau de l'AGPL
  s'applique : si vous proposez une version modifiée à des tiers via un réseau, vous
  devez leur proposer vos sources modifiées. Pour un auto-hébergement interne, c'est
  rarement un problème ; si vous voulez construire un produit *par-dessus* Olivares AI
  sans cette obligation, la licence commerciale existe précisément pour cela.
- **Construire des connecteurs (Apache-2.0).** Le SDK et les connecteurs sont sous
  **Apache-2.0** — permissive, sans copyleft. Vous pouvez écrire un connecteur, le
  garder propriétaire et le distribuer comme bon vous semble. La frontière
  architecturale qui rend cela sûr est appliquée : un connecteur Apache-2.0
  **n'importe jamais le moteur AGPL** ; il ne dépend que du SDK. Cela maintient
  l'écosystème de connecteurs libre de toute friction copyleft.
- **Une licence commerciale.** Les organisations qui ont besoin d'une exception
  aux obligations de l'AGPL peuvent contacter **enterprise@olivares.ai**.
  Olivares AI Business comprend les quatre familles de capacités ci-dessous dans un
  abonnement. Les conditions Olivares AI Enterprise sont négociées ; les familles ne sont pas vendues séparément.

## Éditions et tarifs

Les trois éditions sont Olivares AI Community, Olivares AI Engineer et Olivares AI Business.

| Édition | Prix | Périmètre |
| --- | --- | --- |
| Olivares AI Community | Gratuit, AGPL-3.0-only | Utilisateurs illimités ; comptes locaux et rôles intégrés. Aucune licence. |
| Olivares AI Engineer | 19 USD/mois ou 190 USD/an | Utilisateurs illimités ; un serveur actif à la fois. Tout Olivares AI Community, plus ce que gère une personne avancée ou une petite équipe : le cockpit, l'access map, les règles, les skills, la connaissance, les serveurs MCP, l'usage et les limites, les fournisseurs partagés et les secrets que les agents utilisent. |
| Olivares AI Business | 99 USD/mois ou 990 USD/an | Utilisateurs illimités ; une entité légale ; une instance active à la fois. Tout Olivares AI Engineer, plus ce dont une entreprise a besoin : connexion avec l'identité de l'organisation, départements, supervision des autres personnes, export et conservation du registre, conformité et la flotte. |

Avec Olivares AI Enterprise, l’entreprise convient par contrat des fonctionnalités et des services qui complètent Olivares AI Business. Le contrat peut couvrir plusieurs entités, davantage de déploiements, miroirs air-gap, LTS personnalisé et identifiants amont délimités émis par échange de jetons OAuth 2.0 (RFC 8693).

Olivares AI Server est l’image d’installation qui configure une machine avec Olivares AI Community.

Olivares AI Business comprend **Regulated Operations**, **AI Runtime Security**,
**Compliance Packs** et **Identity & Scale**. Une licence Business donne droit aux quatre.
Vous pouvez activer ou désactiver chaque famille ; aucune n'est vendue séparément.
Les modules de Business sont dans l'arborescence publique `modules/`, et le binaire Community
les refuse en dessous de leur édition ; l'implémentation privée est distribuée sous forme
de binaires commerciaux, en dehors du dépôt public.

### Puis-je acheter une famille de capacités séparément ?

Non. Les quatre familles nommées sont incluses dans l'abonnement Olivares AI Business.
Choisissez la facturation mensuelle ou annuelle sur [Tarifs](https://olivares.ai/pricing).

### Et si j'ai besoin de plusieurs instances actives à la fois ?

Contactez **enterprise@olivares.ai** pour un périmètre Olivares AI Enterprise. Une licence
Olivares AI Engineer ou Olivares AI Business est active sur un serveur à la fois ; vous pouvez libérer un serveur dans le portail client pour transférer la licence vers un autre serveur après l'expiration du bail actuel de 72 heures de l'ancien serveur (voir les [Conditions d'achat](https://olivares.ai/legal/terms-of-purchase)). Olivares AI Enterprise couvre
plusieurs instances actives à la fois.


## Ce qui est ouvert et ce qui est commercial

Le binaire ouvert est Olivares AI Community ; les éditions payantes ajoutent des capacités qu'il n'inclut pas. Le cockpit, l'access map,
l'inventaire, les skills, la connaissance, les évals et le sandbox sont Engineer : la build ouverte répond
`403 edition_required` en nommant Olivares AI Engineer, et ce que vous avez stocké reste lisible là où la page du module
le dit. Les budgets et l'analyse des dépenses FinOps, les frameworks et rapports de conformité, l'envoi vers le SIEM et le
routage de leader HA actif-passif sont Business : la build ouverte les refuse et nomme Business (une route d'API répond
`403 edition_required` ou `501 business_required`, une commande CLI se termine avec le code 9, un commutateur de routage de leader HA empêche le serveur de démarrer).
Deux limites méritent d'être signalées, car la build ouverte y répond honnêtement au lieu de les simuler :

- **SSO** — configurer la connexion avec un fournisseur d'identité OIDC ou SAML 2.0 relève de **Olivares AI Business**
  (socle) ; en dessous de Olivares AI Business, elle répond `403 edition_required`. Le build Community ne connecte personne par SSO (une connexion répond `501 sso_not_configured`) ; un fournisseur d'identité stocké auparavant reste lisible et peut encore être supprimé. Les IdP actifs
  multiples (par tenant / par domaine), le mappage de groupes à la connexion, l'exigence de SSO et le serveur
  SCIM entrant relèvent aussi de Olivares AI Business ; activer un second IdP actif renvoie `multi_idp_requires_enterprise`.
- **Comptes utilisateurs** — **illimités dans toutes les éditions**. Ni la build
  communautaire ni les builds commerciales n'imposent de limite de sièges : aucun état de
  licence (valide, expirée, absente) ne plafonne, ne désactive ni ne supprime un compte.

Voir [Limites](/fr/start/honesty-and-limits/) pour le tableau complet de
ce qui est ouvert et de ce qui est commercial.

## La clé de licence ne bride jamais le produit ouvert

C'est important et délibéré : dans le binaire ouvert (AGPL), la validation de licence est
**une simple attestation**. Le moteur enregistre qui détient une licence et son statut ; il **ne
désactive, ne dégrade et ne bloque jamais** aucune requête, aucun module ni le démarrage sur la base d'un contrôle
de licence, et il fonctionne **hors ligne** (une signature Ed25519, aucun serveur de licences), ce qui explique que le
produit ouvert fonctionne en air-gap. Le seul endroit où la licence est *consommée* plutôt qu'affichée est la build sous licence,
pour habiliter les capacités couvertes par la licence commerciale : une licence Olivares AI Engineer ou Olivares AI Business achetée en ligne vérifie localement sa signature Ed25519, active le serveur en ligne auprès de `licenses.olivares.ai` (approuvé une fois dans le portail client) et renouvelle un bail de 72 heures toutes les 12 heures, tandis qu'une licence contractuelle hors ligne Olivares AI Enterprise n'effectue aucun appel au service de licences. Aucune des deux n'est jamais un contrôle dans le binaire ouvert. Elle ne plafonne jamais les utilisateurs : les comptes
sont illimités dans toutes les éditions. La build ouverte n'est donc pas plafonnée par la licence ; ce qui diffère dans l'édition
sous licence, ce sont les capacités qu'elle exécute en plus de Community, pas une clé de licence qui désactiverait des fonctions de Community
dans le même binaire.
Les réponses `403 edition_required` décrites plus haut ne sont pas une vérification de licence : le binaire
ouvert est construit comme Olivares AI Community, qui n'inclut pas les capacités d'Olivares AI Engineer et
d'Olivares AI Business, et une licence installée dessus ne les ajoute pas.

## Pourquoi ce modèle

L'édition ouverte fait ce dont une personne a besoin pour travailler avec un agent sur un
dossier, et aucune édition ne la limite par nombre de personnes. Le tout-permissif (MIT/Apache sur le cœur)
offrirait le cœur sans assise commerciale. Les licences source-available non OSS (BSL, SSPL et similaires) tueraient
l'adoption open source qui est tout l'intérêt d'un écosystème de connecteurs extensible. Le modèle est donc **open core** :
un produit copyleft crédible par lui-même, un SDK permissif qui garde l'écosystème de connecteurs sans friction, et des éditions
commerciales qui ajoutent des capacités que Community n'inclut pas, plus une exception commerciale nette.

## Contribuer

Les contributions sont acceptées selon les conditions de contribution du projet (le
dépôt fournit à la fois un DCO et un CLA, ainsi qu'une politique de marques). Voir le
guide `CONTRIBUTING` du dépôt pour le processus en vigueur.

## Voir aussi

- [Installer une licence et passer à Olivares AI Business](/fr/how-to/install-a-license/) — où placer
  une licence achetée et comment effectuer sur place le passage de Olivares AI Community à Olivares AI Business.
  Cette page explique le modèle ; l'autre détaille les étapes.
- [Modèle de sécurité](/fr/explanation/security/security-model/) — pourquoi une licence
  par simple attestation compte pour un serveur en environnement isolé.
