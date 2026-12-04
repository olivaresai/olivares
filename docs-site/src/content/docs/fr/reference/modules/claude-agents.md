---
title: Confirmations des agents Claude
description: Événements de fil des agents gérés, et approbation ou rejet par une personne des confirmations d’outil en attente.
---

**Édition :** toutes les éditions, à partir d’Olivares AI Community.

`claude-agents` fournit le backend de confirmation d’outils des agents gérés. Il est
**désactivé par défaut** sur une installation neuve et nécessite la
[gouvernance](/fr/reference/modules/vi-governance/). Son descripteur est
`olivares.claude-agents`, avec des routes d’API sous `/v1/m/claude-agents/`.

Le module lit les événements de fil d’une session et permet à une personne d’approuver ou de
rejeter une confirmation d’outil en attente. Il utilise la machine à états d’approbation de la
gouvernance ; activer ce module ne démarre aucun agent et n’approuve pas automatiquement ses
outils. Les décisions sont auditées sur une empreinte masquée de la session et de l’usage de
l’outil, au lieu de stocker la charge utile brute de l’outil dans l’enregistrement de la décision.

La lecture des événements exige `governance:approval:read`. Les confirmations exigent
`governance:approval:admin` et une identité d’utilisateur humaine stable ; un jeton système ne peut
pas confirmer un outil. Sans source d’événements de fil, la liste d’événements est vide ; une
erreur d’une source connectée est signalée comme une défaillance en amont (upstream).

Utilisez **Paramètres > Modules** dans la console, ou la CLI :

```sh
olivares modules ls
olivares modules on claude-agents
olivares modules off claude-agents
```

Voir la [gouvernance](/fr/reference/modules/vi-governance/) pour le modèle d’approbation et
[l’exploitation en direct et les sessions](/fr/reference/modules/ii-sessions/) pour l’exécution des sessions.
