---
title: Intégrer Claude Code
description: >-
  Pour un Claude Code qu'une personne lance hors d'Olivares AI : enregistrez sur votre serveur ce
  qu'il fait, et faites-lui interroger le serveur avant chaque appel d'outil.
---

Une session que vous démarrez dans Olivares AI n'a besoin de rien sur cette page. Consultez
[Exécuter Claude Code avec Olivares AI](/fr/how-to/run-claude-code-with-olivares/).

Cette page concerne un Claude Code qu'une personne lance dans son propre terminal, sur l'ordinateur
où tourne le serveur. Elle a deux parties. Chacune fonctionne sans l'autre, et toutes les éditions
contiennent les deux.

| Partie | Ce qu'elle fait | Ce qu'elle ne fait pas |
|---|---|---|
| Le connecteur `claude` | Il enregistre chaque session : les outils, les fichiers lus et écrits, les tokens et le coût. | Il n'arrête rien. |
| Le hook `olivares claude-hook` | Il interroge le serveur avant chaque appel d'outil. Sans réponse, l'outil ne s'exécute pas. | Il ne suit pas un programme que Claude Code a lancé. |

## Enregistrer ce que fait Claude Code

1. Dans la console, ouvrez **Personnes > Administration > Connecteurs** et sélectionnez **Ajouter un
   connecteur**. Il vous faut un compte qui administre toute l'installation.
2. Choisissez le connecteur `claude`, saisissez un nom et choisissez votre organisation dans
   **Organisation**. Laissez le reste tel quel.
3. Sélectionnez **Enregistrer le connecteur**. Le connecteur démarre sans redémarrage du serveur.
4. Chaque personne ajoute ceci à `settings.json` dans `~/.claude`, sous son propre dossier personnel.
   Si le fichier contient déjà un bloc `env`, ajoutez les lignes à ce bloc.

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. Lancez Claude Code et donnez-lui une tâche. Un administrateur voit la session dans **Sessions**
   comme **Observée**.

Le connecteur conserve les noms d'outils, les chemins, les nombres de tokens et les coûts. Il ne
conserve ni les prompts, ni les sorties d'outils, ni les contenus de l'API.

Il écoute uniquement sur cet ordinateur : `127.0.0.1:4317` pour gRPC et `127.0.0.1:4318` pour HTTP.
Deux cas demandent d'autres paramètres, que vous saisissez avec **Ajouter un paramètre** :

- **Vous utilisez aussi le connecteur de Codex ou celui de Grok.** Ils peuvent aussi utiliser le port
  4318. Donnez à chaque connecteur sa propre adresse : `http_addr` dans celui-ci, `otlp_http_addr`
  dans les deux autres.
- **Claude Code tourne sur d'autres ordinateurs.** Donnez à `grpc_addr` une adresse de ce serveur, à
  `allow_public_bind` la valeur `true` et à `auth_token` un secret. Chaque Claude Code envoie ce secret
  dans `OTEL_EXPORTER_OTLP_HEADERS`. Le récepteur ne chiffre pas les données : placez devant lui un VPN
  ou un proxy avec TLS.

## Interroger le serveur avant chaque appel d'outil

Ces étapes concernent les paquets Linux. Exécutez les commandes sur le serveur, connecté comme
administrateur avec `olivares login`.

1. Écrivez les règles dans `/etc/olivares/claude-rules.json`. L'identifiant de votre organisation
   figure sur la ligne `TENANT` de `olivares auth status`. Cet exemple refuse les pages web et autorise
   le reste :

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<id-de-l-organisation>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "Les pages web ne sont pas autorisées ici"
             }
           ]
         }
       }
     ]
   }
   ```

2. Indiquez le fichier au serveur et redémarrez-le. Si le fichier manque ou n'est pas correct, le
   serveur ne démarre pas, et `journalctl -u olivares` dit pourquoi.

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. Créez un jeton pour chaque personne. La commande l'affiche une seule fois.

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. La personne garde le jeton dans un fichier qu'elle seule peut lire et définit deux variables avant
   de lancer Claude Code :

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. Installez le hook pour tout le monde sur cet ordinateur. La commande remplace le fichier :
   sauvegardez d'abord votre propre version si vous en avez une. Les deux délais laissent le temps de
   répondre aux approbations des sessions qui tournent dans Olivares AI.

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

Désormais, tout Claude Code de cet ordinateur interroge le serveur avant chaque appel d'outil.
Personne ne peut désactiver cela dans ses propres paramètres. Les hooks ajoutés par une personne ou
par un projet ne s'exécutent plus, et un Claude Code sans les deux variables n'exécute aucun outil.

Pour tester, exécutez ceci dans le shell de la personne :

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

La réponse contient `"permissionDecision":"deny"` et le motif de votre règle. Si le motif est
`governed PEP endpoint not configured (deny-closed)`, les variables ne sont pas définies.

### Les règles

La première règle qui correspond décide. Redémarrez le serveur après chaque modification du fichier.

| Champ | Ce qu'il contient |
|---|---|
| `tool` | Le nom d'un outil, ou son début et `*` : `Bash`, `mcp__*`. |
| `resource_kind`, `mode` | Ce que l'outil touche (`file`, `shell`, `http.url`, `mcp.tool`) et s'il lit ou écrit (`read`, `write`). |
| `subtree`, `paths` | Le dossier, ou la liste des chemins, que couvre la règle. Les deux sont absolus. |
| `decision` | `allow`, `ask` ou `deny`. |
| `reason` | Le texte que lisent l'agent et la personne. |
| `default` | La décision quand aucune règle ne correspond. Si elle manque, la décision est `deny`. |

- **Elles s'appliquent aussi dans Olivares AI.** Les sessions qu'Olivares AI démarre dans cette
  organisation suivent les mêmes règles. Une session qui reçoit 3 refus de suite, ou 20 au total,
  s'arrête et attend une personne. `denial_budget` change ces nombres.
- **`ask` attend une personne.** Dans une session qu'Olivares AI démarre, la session affiche la demande.
  Pour un Claude Code lancé hors d'Olivares AI, Claude Code pose la question à la personne qui
  l'utilise, et la demande apparaît aussi dans **Règles > Approbations**.
- **Les chemins sont stricts.** Avec une règle pour des chemins, un appel dont le serveur ne peut pas
  déterminer le chemin devient un `ask`. Par exemple, une commande shell qui construit son chemin.
- **Vous pouvez d'abord essayer les règles.** À côté de `policy`, écrivez `"enforcement": "observe"` et
  `"observe_until": "2027-01-31T00:00:00Z"`. Jusqu'à cette date, le serveur enregistre ce qu'il
  refuserait et le laisse s'exécuter.
- **Coupe-circuit.** Après **Arrêter tous les agents**, le serveur refuse tout appel d'outil.

## Ce que vous voyez dans la console

Le registre signé contient chaque réponse du serveur, et **Sessions** montre aux administrateurs les
sessions enregistrées. Olivares AI Engineer ajoute la **Carte des accès**, les constats dans
**Sécurité** et l'état du connecteur dans **Santé**. Olivares AI Business ajoute les budgets et les
rapports de coût dans **Coût et FinOps**.

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Coût et FinOps dans Olivares AI Business : les dépenses du mois, leur évolution et leur répartition.">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Coût et FinOps dans Olivares AI Business : les dépenses du mois, leur évolution et leur répartition.">

## Limites

- Le hook voit les appels d'outils de Claude Code, pas ce que fait un programme après son lancement
  par Claude Code. Pour qu'un agent reste dans un dossier, démarrez la session dans Olivares AI.
  Consultez
  [ce dont dépend le confinement de chaque outil](/fr/reference/supported-tools/#le-confinement-dépend-de-la-connexion).
- L'enregistrement dépend des paramètres de chaque personne, qui peut retirer le bloc. Un autre
  programme de l'ordinateur peut envoyer de fausses données tant que vous ne définissez pas
  `auth_token`.
