---
title: Autorisations de session
description: Les autorisations sous lesquelles une session peut s’exécuter, ce que chacune remet à Claude Code, Codex, OpenCode, Grok Build et Antigravity, et où un outil demande à la place.
---

Chaque session s’exécute sous une autorisation. Choisissez-la par son nom dans le formulaire
Nouvelle session, sous **Paramètres → Autorisations**, ou avec
`olivares session start --permission <name>`. Les noms sont les mêmes partout.

## La valeur par défaut

Une session démarre sous **Modifier les fichiers et exécuter des commandes** : l’agent lit,
modifie des fichiers et exécute des commandes dans le dossier de la session sans demander, et tout
autre outil est refusé. Aucune valeur par défaut n’est jamais **Accès complet**. Accès complet se
choisit délibérément, pour une seule session, et seulement par une personne qui administre les
sessions.

## Une valeur par défaut pour un dossier

Un dossier peut mémoriser l’autorisation sous laquelle ses sessions démarrent. Ouvrez le dossier
dans **Espaces de travail**, choisissez **Autorisation par défaut** et enregistrez. Le formulaire
Nouvelle session et `olivares session start` l’utilisent lorsque vous ne nommez aucune
autorisation, et le disent. Nommer vous-même une autorisation, ou un modèle avec `--template`,
l’emporte. Faire d’**Accès complet** la valeur par défaut d’un dossier exige la même autorité que
d’exécuter en Accès complet, et chaque changement est consigné dans le registre d’audit. Le
formulaire Nouvelle session présente une valeur par défaut Accès complet dans le style
d’avertissement ; une ligne de commande n’a pas d’écran pour l’afficher, de sorte que
`olivares session start` ne démarre en Accès complet depuis un dossier qu’avec
`--permission full`.

## Ce que fait chaque autorisation

Le tableau indique ce que chaque outil reçoit au démarrage de la session, dans les mots propres de
l’outil. Il est écrit à partir du code qui construit le lancement, c’est donc le lancement.

<!-- permission-table:start -->
| Autorisation | Ce qu’elle fait | Claude Code | Codex | OpenCode | Grok Build | Antigravity |
|---|---|---|---|---|---|---|
| **Lecture seule**<br>`read-only` | Lit et planifie. Toute modification est refusée. | `--permission-mode plan` | `sandbox read-only`, `approval on-request` | `permission deny` | `sandbox read-only`, `mode plan` | `mode default` |
| **Supervisé**<br>`supervised` | Demande avant toute action qui n’est pas une lecture. | `--permission-mode default` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Accepter les modifications automatiquement**<br>`auto-accept-edits` | Lit et modifie les fichiers sans demander. Tout le reste demande. | `--permission-mode acceptEdits` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Modifier les fichiers et exécuter des commandes** (par défaut)<br>`edits-and-commands` | Lit, modifie les fichiers et exécute des commandes sans demander. Les autres outils sont refusés. | `--permission-mode dontAsk`, `--allowedTools Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Automatique**<br>`auto` | Le mode automatique examiné de l’outil lui-même décide. Un outil qui n’en a pas demande, comme en Supervisé. Nécessite l’administration des exécutions. | `--permission-mode auto` | Pas de mode automatique : demande, comme en Supervisé (`sandbox workspace-write`, `approval untrusted`) | Pas de mode automatique : demande, comme en Supervisé (`permission ask`) | Pas de mode automatique : demande, comme en Supervisé (`sandbox workspace`, `mode default`) | Pas de mode automatique : demande, comme en Supervisé (`mode default`) |
| **Accès complet**<br>`full` | Rien ne demande. Olivares AI confine toujours la session et enregistre chaque action. Nécessite l’administration des exécutions. | `--permission-mode bypassPermissions` | `sandbox danger-full-access`, `approval untrusted` | `permission ask` | `mode default` | `mode default` |
<!-- permission-table:end -->

## Lire le tableau

- **Les anciens noms continuent de fonctionner.** `ask` est `supervised`, et `edits-only` est
  `auto-accept-edits`.
- **Automatique** est le mode automatique examiné de l’outil lui-même. Seul Claude Code en a un.
  Une session sur un autre outil demande avant chaque action, comme en Supervisé, et le tableau le
  dit dans sa cellule. Automatique démarre comme toutes les autorisations sauf Accès complet, sans
  approbation propre : l’examen de l’outil, votre politique en direct, l’interrupteur d’arrêt
  d’urgence et le registre d’audit s’appliquent à ce qu’il fait.
- **Accès complet** supprime toute demande. Olivares AI confine toujours la session, applique votre
  politique et enregistre chaque action. Les outils qui ont leur propre bac à sable s’exécutent sans
  lui en Accès complet, parce qu’Olivares AI les confine de l’extérieur.
- **Les outils autres que Claude Code** reçoivent leurs approbations d’Olivares AI. Lorsque l’un
  d’eux demande à faire quelque chose, Olivares AI répond selon l’autorisation : par un refus en
  Lecture seule et, en Modifier les fichiers et exécuter des commandes, pour tout ce qui n’est ni
  une lecture, ni une modification de fichier, ni une commande ; par une question posée à une
  personne lorsque l’autorisation prévoit de demander ; et sinon par la décision de votre
  politique en direct. Ainsi, un `ask` natif dans une cellule, comme pour Accepter les
  modifications automatiquement ou Accès complet sur Codex, ne signifie pas qu’on vous demande :
  Olivares AI y répond.
- **Le bac à sable de Codex** est celui que montre le tableau sur un hôte où Codex peut l’exécuter.
  Sur un hôte où il ne le peut pas, Olivares AI confine lui-même la session et démarre Codex sans
  son propre bac à sable ; le tableau ne le montre pas.
- **Antigravity** n’a pas de mode de lecture seule qui lui soit propre : sa cellule indique donc
  `mode default` en Lecture seule aussi. Olivares AI refuse les modifications qu’il demande, et la
  session ne peut pas écrire dans son dossier.
