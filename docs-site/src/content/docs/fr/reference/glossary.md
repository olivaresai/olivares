---
title: Glossaire
description: >-
  Les mots qu'Olivares AI utilise dans la console, sur la ligne de commande et dans cette
  documentation, chacun expliqué en une ou deux phrases.
---

Voici les mots de la console, de la ligne de commande et de cette documentation. La première liste
contient les mots du travail quotidien. La seconde contient ceux de la carte des accès et des
connecteurs.

## Travail quotidien

### Session

Une conversation avec un outil d'IA dans un espace de travail. Elle continue sur le serveur quand
vous fermez le navigateur. Voir [Sessions](/fr/reference/modules/ii-sessions/).

### Espace de travail

Un dossier du serveur dans lequel travaillent les sessions. Vous l'enregistrez une fois dans
**Espaces de travail**, puis vous le choisissez pour chaque session.

### Outil d'IA

Un programme officiel qui fait le travail dans une session, comme Claude Code, Antigravity ou
OpenCode. Voir [Outils pris en charge](/fr/reference/supported-tools/).

### Agent

L'IA qui agit dans une session : elle lit des fichiers, exécute des commandes et fait des
modifications.

### Fournisseur

Celui qui exécute le modèle d'IA : une entreprise, comme Anthropic, Google ou OpenAI, ou un
programme sur votre propre machine, comme Ollama.

### Profil de fournisseur

Un outil d'IA avec ses propres paramètres et sa propre connexion sur le serveur. Avec deux profils,
le même outil peut travailler avec deux comptes.

### Autorisation

Ce qu'une session peut faire sans vous demander, de **Lecture seule** à **Accès complet**. Voir
[Autorisations de session](/fr/reference/permission-modes/).

### Approbation

Votre réponse quand un agent demande avant d'agir : approuver une fois, approuver pour cette session
ou refuser. Voir [Approbations](/fr/how-to/cookbook/hitl-approvals/).

### Coupe-circuit (kill switch)

Il arrête les agents immédiatement : tous, un seul, ou ceux d'une personne, d'un groupe, d'un
fournisseur ou d'un serveur. Voir [Coupe-circuit](/fr/how-to/cookbook/kill-switch-drill/).

### Registre signé (ledger)

La liste signée de ce qui s'est passé sur le serveur : qui a fait quoi, et quand. La console
l'appelle **Registre**. `olivares audit verify` montre si quelqu'un l'a modifié.

### Rôle

Ce qu'une personne peut faire sur le serveur. Un **Lecteur** lit. Un **Membre** (Olivares AI
Business) travaille seulement dans les dossiers qui lui sont confiés, avec des sessions et
l'explorateur de fichiers. Un **Développeur** lit et écrit dans toute l'organisation. Un
**Administrateur** gère aussi les personnes et les paramètres. Un **Propriétaire** a toutes les
permissions.

### Organisation

Les personnes, les espaces de travail, les clés et le registre qui vont ensemble. L'API l'appelle
`tenant`. Plusieurs organisations sur un même serveur font partie d'Olivares AI Enterprise.

### Clé d'accès (passkey)

Une connexion avec votre empreinte, votre visage ou le code PIN de votre appareil, sans mot de
passe.

### Jeton de configuration

Le code qui crée le premier administrateur. Le serveur l'affiche à son premier démarrage. Il
commence par `olst_` et ne sert qu'une fois.

### Clé d'API

Un secret qu'un script utilise à la place d'un mot de passe. Elle commence par `olvk_`, et vous
pouvez la révoquer à tout moment. Voir [Clés
d'API](/fr/how-to/manage-service-account-api-keys-scopes-and-zero-downtime-rotation/).

### Worktree

Une seconde copie de travail d'un dépôt Git, sur sa propre branche. Deux sessions dans deux
worktrees ne modifient pas les mêmes fichiers.

### Module

Une partie du serveur qu'un administrateur active ou désactive dans **Paramètres > Modules**. Voir
[Modules](/fr/reference/modules/).

### Édition

Ce que contient votre serveur : Olivares AI Community, Engineer, Business ou Enterprise. Voir [Open
core et licences](/fr/explanation/open-core-and-licensing/).

### Archive de sauvegarde (bundle)

Un fichier chiffré avec les données et les clés du serveur. Personne ne peut l'ouvrir sans sa clé de
récupération : gardez donc cette clé ailleurs. Voir [Sauvegarder et
restaurer](/fr/how-to/backup-and-restore/).

## La carte des accès et les connecteurs

### Carte des accès

Elle montre quel agent lit ou écrit quelle ressource, comme un fichier, une base de données ou un
service. Elle fait partie d'Olivares AI Engineer.

### Attribution

Avec quelle certitude la carte des accès sait quel agent a agi. **Exacte** : l'agent a sa propre
identité. **Approximative** : le compte est partagé. **Inconnue** : la ressource n'enregistre pas
qui l'a utilisée.

### Dérive (drift)

La différence entre ce que les agents peuvent faire et ce qu'ils ont fait : un accès inattendu, un
accès autorisé mais jamais utilisé, ou un accès sur lequel le serveur ne peut pas encore se
prononcer.

### Identité

Une personne, ou un programme avec ses propres identifiants, comme un compte de service. La seconde
sorte s'appelle aussi identité non humaine (NHI).

### Parc (estate)

Tout ce que le serveur connaît : agents, identités, modèles, ressources et la façon dont ils
dépendent les uns des autres. La console le montre dans **Ressources**.

### Constat

Quelque chose que le serveur a remarqué et qu'une personne devrait regarder, comme un secret dans
une commande.

### Connecteur

Un programme qui relie le serveur à un autre système. Une source y lit, par exemple le journal
d'audit d'une base de données. Une destination (`sink`) y envoie, par exemple un message vers Slack.

### Couverture

La part des lectures et écritures réelles qu'une source peut voir. **Propre** : toutes. **Avec
perte** : une partie. **Opaque** : aucune. **Mixte** : plusieurs sources, chacune en voit une partie
différente.

### Collecteur

Un programme, `olivares collector`, qui tourne à côté des systèmes que vous observez et envoie au
serveur ce qu'il voit. Il n'ouvre aucun port. Il fait partie d'Olivares AI Business.

### Serveur MCP

Un programme qui donne plus d'outils aux agents par le Model Context Protocol. Ce qu'il dit de ses
propres outils, comme `readOnlyHint`, est un indice et non une preuve.

### Accès d'urgence (break-glass)

Une permission qu'une personne reçoit pour peu de temps et avec un motif. Elle ne peut pas relancer
les agents après un coupe-circuit. Elle fait partie d'Olivares AI Business.
