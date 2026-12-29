---
title: "Hooks et application des règles dans Claude Code (le PEP)"
description: >-
  Une courte liste de règles avec laquelle le connecteur de Claude Code répond lui-même : refuser un
  appel d'outil ou interroger la personne qui utilise Claude Code.
sidebar:
  order: 5
---

Cette page concerne un Claude Code qu'une personne lance hors d'Olivares AI. Le connecteur `claude` peut
répondre à ses hooks selon une courte liste de règles. Toutes les éditions le contiennent.

Il existe une seconde méthode, le hook `olivares claude-hook` :

| | Le connecteur (cette page) | Le hook `olivares claude-hook` |
|---|---|---|
| Qui décide | Les règles du connecteur, les mêmes pour tous. | Le serveur, selon la personne qui utilise Claude Code. |
| Ce qu'il faut à chaque personne | Le hook dans les paramètres de Claude Code. | Un jeton et deux variables. |
| Approbations et coupe-circuit | Il ne les utilise pas. | Il les utilise. |
| Si rien ne répond | L'outil s'exécute, sauf si le hook indique `"onFailure": "block"`. | L'outil ne s'exécute pas. |

Pour une équipe, choisissez la seconde méthode. Les étapes sont dans
[Intégrer Claude Code](/fr/how-to/integrations/claude-code/). Ne combinez pas les deux : le fichier
qu'installe la seconde désactive les hooks que les personnes ajoutent.

## L'activer

1. Ajoutez le connecteur `claude`, comme dans [Intégrer Claude Code](/fr/how-to/integrations/claude-code/).
2. Modifiez le connecteur et sélectionnez **Ajouter un paramètre**. Le paramètre est `enforcement` et sa
   valeur contient vos règles :

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "Une personne décide des commandes shell" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "Cet ordinateur ne fait que lire"
       }
     ]
   }
   ```

3. Sélectionnez **Enregistrer le connecteur**. Si les règles ne sont pas correctes, le connecteur ne
   démarre pas et son **Statut** est **En échec**.
4. Ajoutez le hook à `settings.json`, dans le dossier `~/.claude`, pour une personne. Pour toutes
   celles de l'ordinateur, ajoutez-le au fichier de paramètres gérés,
   `/etc/claude-code/managed-settings.json` sous Linux.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` demande Claude Code 2.1.295 ou une version ultérieure. Sans lui, l'outil s'exécute quand le
connecteur ne répond pas. Si le connecteur a un `auth_token`, le hook doit l'envoyer. Consultez
[HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields) dans la documentation de
Claude Code.

Si vous configurez les connecteurs dans le fichier de `OLIVARES_SOURCES_CONFIG`, écrivez les règles sous
forme d'une seule chaîne dans `config.enforcement`.

## Les règles

La première règle qui correspond décide. Si aucune ne correspond, Claude Code continue avec ses propres
permissions.

| Champ | Ce qu'il contient |
|---|---|
| `tool` | Le nom d'un outil, ou son début et `*` : `Bash`, `mcp__*`. |
| `resource_kind` | Ce que l'outil touche : `file`, `shell`, `http.url`, `web.search`, `mcp.tool` ou `agent.task`. |
| `mode` | `read` ou `write`. Seuls les outils de fichiers et de web en ont un. |
| `decision` | `deny` ou `ask`. Avec `ask`, Claude Code pose la question à la personne qui l'utilise. |
| `reason` | Le texte qu'affiche Claude Code. |

Un champ que vous omettez dans une règle correspond à tout. Seul `decision` est obligatoire.

## Ce que vous voyez dans la console

Un administrateur ouvre la session dans **Sessions** et trouve chaque `deny` et chaque `ask` sous
**Vérifications**. La même liste signale une session qui appelle encore le hook mais n'envoie plus de
télémétrie depuis 2 minutes. Olivares AI Engineer réunit aussi ces constats dans **Sécurité**.

## Surveiller les fichiers de paramètres

Trois paramètres ne font que lire des fichiers sur l'ordinateur du serveur et signalent ce qu'ils
trouvent :

| Connecteur | Paramètre | Ce qu'il signale |
|---|---|---|
| `managed-settings` | `config_path` | Le fichier de paramètres gérés manque, n'est pas lisible ou diffère de `expected_policy`. |
| `claude` | `managed_mcp_path` | Un serveur MCP est autorisé par son nom seul. |
| `claude` | `sandbox_path` | Les paramètres du bac à sable laissent une commande s'exécuter hors du bac à sable. |

Ces constats apparaissent dans **Sécurité**, une page d'Olivares AI Engineer. Olivares AI Community n'a pas
de page pour eux. Olivares AI Engineer vérifie et écrit aussi le fichier de paramètres gérés depuis la
console, dans **Politique gérée**.

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="Politique gérée : deux règles de la politique absentes du fichier de réglages d’un ordinateur.">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="Politique gérée : deux règles de la politique absentes du fichier de réglages d’un ordinateur.">

## Limites

- Les règles n'atteignent qu'un Claude Code dont les paramètres contiennent le hook. Une personne peut le
  retirer de son propre fichier, mais pas du fichier de paramètres gérés.
- Une règle voit l'appel d'outil, pas ce que fait un programme après son lancement par Claude Code. Pour
  qu'un agent reste dans un dossier, démarrez la session dans Olivares AI.
