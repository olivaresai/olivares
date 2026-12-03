---
title: "Explication"
description: "Architecture, access map, sécurité, déploiement et licences d'Olivares AI."
---

Retrouvez ici les explications sur l'architecture, la sécurité et les licences.
Pour des instructions, utilisez le [tutoriel](/fr/tutorials/getting-started/single-node/) ou les
[guides pratiques](/fr/how-to/connect-claude-code/). Le détail des interfaces se trouve dans la
[référence](/fr/reference/) ; les types de pages sont expliqués dans
[Organisation de la documentation](/fr/start/how-the-docs-are-organized/).

:::note[Limites]
Certaines capacités sont partielles ou prévues. Consultez chaque page et les
[limites](/fr/start/honesty-and-limits/) avant de les utiliser.
:::

## Une plateforme modulaire : moteur + modules + connecteurs

Le binaire Go `olivares` embarque la console, servie depuis la même origine que l'API.
Le moteur fournit l'ingestion, un bus d'événements interne au processus, le SDK des connecteurs, le
runtime des modules, le stockage multi-locataire, les API REST et gRPC, l'authentification,
l'autorisation et le registre d'audit en ajout seul. Les modules utilisent ces services ; les
connecteurs les alimentent par le SDK et n'importent pas le cœur.

SQLite est le stockage par défaut pour un seul nœud et les environnements isolés. PostgreSQL ajoute
la sécurité au niveau des lignes pour les déploiements multi-locataires. NATS est une liaison
facultative du bus d'événements. Les 33 modules ont des degrés de maturité différents ; le registre
de modèles propres et le fine-tuning restent prévus.

La [vue d'ensemble de l'architecture](/fr/explanation/architecture/overview/) décrit le moteur, le
modèle de données et les topologies de déploiement.

## L'access map : read-first, minimal-data, Permitted-vs-Observed

L'access map R/RW montre quel agent lit ou écrit chaque ressource :

- **Read-first.** La carte observe par la télémétrie, les journaux d'audit natifs et un filet eBPF
  dans le noyau : elle reste hors du chemin des données, jamais dedans. Elle ne fait pas de proxy,
  n'intercepte pas et ne bloque pas le trafic en direct.
- **Minimal-data.** Elle ne conserve que la relation (agent → ressource, lecture ou écriture) avec la
  source du signal et un niveau de confiance. Elle ne conserve ni contenus, ni secrets, ni données
  personnelles.

Le diff Permitted-vs-Observed compare les accès déclarés avec l'activité observée. Le chemin
coopératif de haute fidélité est Claude Code via OpenTelemetry plus l'introspection MCP, corroboré
par l'audit natif du stockage (par exemple pgAudit, qui classe lectures et écritures, ou CloudTrail,
qui montre les accès en lecture seule au stockage d'objets) ; le filet non coopératif est eBPF dans
le noyau. Les annotations MCP sont traitées comme non fiables selon la spécification MCP et sont
corroborées, jamais crues seules.

:::caution[La couverture est échelonnée]
La fidélité dépend de la source. Elle est nette pour les bases SQL, le stockage d'objets et les
entrepôts de données, avec pertes pour des systèmes comme les bases documentaires et vectorielles,
et impossible à obtenir passivement pour certains stockages (par exemple Redis, SQLite ou D1). La
carte montre son niveau de confiance au lieu d'inventer une attribution qu'elle n'a pas.
:::

→ Lisez le [modèle de sécurité](/fr/explanation/security/security-model/) pour la posture et le
[modèle de menaces](/fr/explanation/security/threat-model/) pour les hypothèses et les limites.

## Auto-hébergé et open-core

Les collecteurs tournent sur l'infrastructure du client. Le moteur se déploie en un binaire, avec des
collecteurs distribués par gRPC et mTLS plus PostgreSQL, ou en environnement isolé avec une licence
hors ligne. Une offre gérée reste un travail futur.

Le moteur, les modules et la console sont sous AGPL-3.0-only. Le SDK et les connecteurs sont sous
Apache-2.0 ; les modules commerciaux sont à part.
[Open core et licences](/fr/explanation/open-core-and-licensing/) explique la frontière.

## Décisions d'architecture

## Réglementation

[Preuves pour l'EU AI Act](/fr/explanation/eu-ai-act-evidence/) décrit les preuves d'exécution pour la
documentation technique.
