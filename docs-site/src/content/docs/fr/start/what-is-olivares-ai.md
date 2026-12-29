---
title: Qu'est-ce qu'Olivares AI ?
description: >-
  Olivares AI est un serveur d’IA pour plusieurs personnes : les outils d’IA officiels et des
  modèles locaux sur une machine Linux à vous, depuis le navigateur. Ce que contient chaque édition.
---

Olivares AI est un serveur d’IA pour plusieurs personnes : une famille, une petite équipe ou une
entreprise. Installez-le une fois sur une machine Linux : chacun travaille avec Claude Code,
Antigravity, OpenCode, Codex ou un modèle local depuis le navigateur. Le serveur et sa console web forment un seul programme.

Il n’envoie pas de télémétrie. Vous choisissez les fournisseurs de modèles, et s’il envoie des
journaux, des webhooks ou du texte à vectoriser à un autre service.

<img class="light:sl-hidden" src="/overview/01-hero-now-dark.webp" alt="Vue d’ensemble : ce qui attend votre réponse, ce qui est en cours et vos comptes.">
<img class="dark:sl-hidden" src="/overview/01-hero-now-light.webp" alt="Vue d’ensemble : ce qui attend votre réponse, ce qui est en cours et vos comptes.">

## Les trois éditions

Aucune édition ne limite le nombre de personnes. Une licence est active sur un serveur à la fois.

- **Olivares AI Community** est gratuit (AGPL-3.0). Il exécute les outils d'IA officiels sur votre
  propre serveur et vous laisse travailler avec eux depuis le navigateur : sessions, chat, vos
  propres fournisseurs, un terminal, des fichiers, des modifications et Git. Les sessions sont
  confinées par le système d'exploitation, et le registre signé peut être vérifié avec
  `olivares audit verify`.
- **Olivares AI Engineer** ajoute ce que gère une personne avancée ou une petite équipe : le cockpit
  de nombreuses sessions, l'access map, les règles, les skills, la connaissance, les serveurs MCP,
  l'usage et les limites, les dossiers accordés à des personnes, les fournisseurs partagés et les
  secrets que vos agents utilisent.
- **Olivares AI Business** ajoute ce dont une entreprise a besoin : chaque personne se connecte avec
  l'identité de l'organisation et retrouve ce que l'informatique lui a attribué, à elle ou à son
  département, avec la supervision des autres personnes, l'export et la conservation du registre, la
  conformité et la flotte. Ses quatre familles sont des interrupteurs qu'un administrateur active.

Une licence sur le serveur active Engineer ou Business
([installer une licence](/fr/how-to/install-a-license/)). Quelle capacité relève de quelle édition
est écrit en un seul endroit, `docs/editions.md` dans le dépôt. Chaque page de ce site qui décrit une
capacité payante nomme son édition.

Le cockpit d’Olivares AI Engineer montre plusieurs sessions en même temps :

<img class="light:sl-hidden" src="/overview/02-cockpit-dark.webp" alt="Le cockpit : plusieurs sessions côte à côte, chacune avec son outil, son état et son coût.">
<img class="dark:sl-hidden" src="/overview/02-cockpit-light.webp" alt="Le cockpit : plusieurs sessions côte à côte, chacune avec son outil, son état et son coût.">

Sa vue **Conversations** montre jusqu’à quatre conversations côte à côte, et une seule zone de message écrit à la session que vous sélectionnez :

<img class="light:sl-hidden" src="/overview/13-cockpit-parallel-dark.webp" alt="Cockpit (Olivares AI Engineer) : plusieurs sessions côte à côte, chacune avec sa propre conversation.">
<img class="dark:sl-hidden" src="/overview/13-cockpit-parallel-light.webp" alt="Cockpit (Olivares AI Engineer) : plusieurs sessions côte à côte, chacune avec sa propre conversation.">

La vue d’ensemble pour la direction d’Olivares AI Business montre le coût, l’utilisation, les risques et la conformité sur une seule page :

<img class="light:sl-hidden" src="/overview/12-executive-overview-dark.webp" alt="La vue d’ensemble pour la direction d’Olivares AI Business : coût, utilisation, risques et conformité sur une seule page.">
<img class="dark:sl-hidden" src="/overview/12-executive-overview-light.webp" alt="La vue d’ensemble pour la direction d’Olivares AI Business : coût, utilisation, risques et conformité sur une seule page.">

## L'access map (Olivares AI Engineer)

L'access map fait partie d'Olivares AI Engineer et d'Olivares AI Business.
C'est une capacité parmi plusieurs, pas le produit tout entier.

<img class="light:sl-hidden" src="/overview/08-access-map-dark.webp" alt="La carte des accès d’un dossier : les personnes, leurs sessions et ce que chaque session lit ou écrit.">
<img class="dark:sl-hidden" src="/overview/08-access-map-light.webp" alt="La carte des accès d’un dossier : les personnes, leurs sessions et ce que chaque session lit ou écrit.">

Parmi ces capacités figure la **carte d'accès L/L-É**. Pour chaque origine qu'une
source a observée (un agent, une identité non-humaine, une session), elle construit
une arête vers chaque ressource que ce signal montre qu'elle touche, classée
**read**, **write**, **read-write** ou **unknown**, et étiquetée avec :

- **d'où provient le signal** (`SignalSource`) — OpenTelemetry depuis un agent coopératif,
  une classification READ/WRITE pgAudit Postgres, un enregistrement AWS CloudTrail, un
  filet de sécurité eBPF/Tetragon au niveau noyau, une annotation MCP (traitée comme
  **non fiable** et corroborée, jamais crue seule), une autorisation de politique déclarée,
  ou un signal agent-à-agent (A2A) ; et
- **à quel point faire confiance à l'attribution** (`Confidence`) — `attributed` quand elle
  est fermement liée à une identité par-agent, `approximate` quand elle est déduite (un
  compte de service partagé, ou un store à perte).

En son centre se trouve le diff : **Permis vs Observé**. Les arêtes permises proviennent
d'autorisations déclarées ; les arêtes observées proviennent de la télémétrie réelle et de
l'audit. Les comparer fait ressortir les *accès inattendus* (un agent lisant une table qui
ne lui a jamais été accordée), les *autorisations inutilisées* (une permission qu'aucun
agent n'a jamais exercée), et les arêtes *en attente de réconciliation* (un accès que le
système ne peut pas encore attribuer avec fermeté).

Le produit est **honnête sur la fidélité**. La couverture est **par niveaux** : clean sur
les stores avec audit natif (SQL, stockage objet, entrepôts), lossy sur certains stores
(document/vectoriel), et impossible à reconstruire passivement sur d'autres (par ex. Redis,
SQLite, D1). Là où la nature lecture/écriture ne peut être déterminée, le mode est
`unknown` — le produit ne fabrique jamais une classification.

## Ce que couvrent les modules

Les 33 modules couvrent l'inventaire, les sessions, l'accès aux ressources, l'orchestration (en
développement), MCP et les skills, l'identité, le déploiement, la connaissance, la sécurité, les
modèles et fournisseurs, les coûts, les évals, le sandboxing, le red-teaming, la conformité, les
catalogues, les intégrations de sortie, la voix et la santé. L'API appartient au moteur dans toutes
les éditions. Le manage-as-code et les tableaux de bord exécutifs font partie d'Olivares AI
Business, et plusieurs organisations dans un même déploiement font partie d'Olivares AI Enterprise,
un contrat. Il existe 135 intégrations ; ce décompte n'établit pas la maturité de chacune. Certaines
capacités sont partielles, prévues ou demandent une configuration.

Olivares AI Community couvre les sessions et le chat, les fournisseurs, les fichiers, les modifications, Git, les
utilisateurs locaux, la sauvegarde et la mise à jour, et le registre signé. Les traces et métriques
locales, les webhooks et les alertes font partie d'Olivares AI Engineer. L'envoi vers SIEM et ITSM,
l'export de posture, les rapports et la conformité font partie d'Olivares AI Business.


Voir le [catalogue des modules](/fr/reference/modules/overview/) pour la liste complète, et
l'[aperçu de l'architecture](/fr/explanation/architecture/overview/) pour comprendre comment
le moteur et les modules s'assemblent.

## Comment il observe : lecture-d'abord, données-minimales

La carte d'accès observe les logs, OpenTelemetry et eBPF hors du chemin des
données. La défaillance d'un collecteur d'observation crée une lacune de visibilité
sans bloquer le trafic des agents. Le graphe d'accès stocke des relations — origine
→ ressource, lecture/écriture, source, confiance, horodatage — jamais de charges
utiles, corps SQL, secrets ou données personnelles.

Les points d'application sont inline et refusent l'accès en cas d'échec.
Les sessions Claude Code gérées installent des hooks d'appel d'outil qui contactent
le point d'application de politique (PEP) du moteur. Le moteur expose ce PEP par
défaut. S'il est inaccessible pendant une panne ou un redémarrage du moteur, tout
appel d'outil gouverné est refusé. Planifiez la disponibilité du moteur en conséquence.
Le proxy d'inférence inline, le gate MCP tools/call et le gate de délégation A2A
appliquent les règles au trafic qui les traverse ; les appels aux modèles ne passent
pas par le proxy d'inférence par défaut.

C'est aussi pourquoi il est auto-hébergeable et compatible air-gap : il n'y a pas de
télémétrie obligatoire et, par défaut, aucun appel sortant vers l'éditeur. Ne franchit votre
périmètre que ce que **vous** configurez à cette fin — les appels à vos API de modèles, les
sorties SIEM/webhook que vous raccordez et, si vous en provisionnez un, un fournisseur
externe d'embeddings. Olivares AI n'est pas sur cette liste : l'éditeur n'est jamais dans le
chemin des données. Il n'est contacté que lorsque vous lui demandez quelque chose —
`olivares upgrade`, ou un téléchargement par abonnement des modules commerciaux et de leurs
mises à jour — jamais comme effet de bord de l'exécution. Et `olivares upgrade --endpoint` dirige même cela vers votre propre miroir.
C'est un argument solide pour la résidence des données, le RGPD et les environnements air-gapped.

## Où aller ensuite

- **L'essayer :** le [tutoriel de la première heure](/fr/tutorials/zero-to-graph/) démarre le binaire
  unique, crée le premier administrateur et exécute une session sur un dossier. Sa dernière section
  atteint le graphe Permis-vs-Observé, qui nécessite Olivares AI Engineer.
- **Le comprendre :** l'[aperçu de l'architecture](/fr/explanation/architecture/overview/) et
  le [modèle de sécurité & de menaces](/fr/explanation/security/threat-model/).
- **L'exploiter :** [auto-hébergement](/fr/how-to/self-hosting/) et
  [installation air-gapped](/fr/how-to/air-gap-install/).

:::note[Statut]
Plusieurs capacités restent au stade de la conception ou prévues.
Consultez [Limites](/fr/start/honesty-and-limits/) pour leur état.
:::
