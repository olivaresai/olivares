---
title: "Protéger les dépôts Git et les règles de branches contre les agents IA"
description: >-
  Empêchez les agents de code autonomes de faire des force-push, de contourner
  la protection des branches, de modifier les workflows CI ou d'empoisonner
  .git/config et les hooks grâce aux git guards, worktrees isolés et à la
  publication Git gouvernée d'Olivares AI.
---

Pour protéger vos dépôts Git et vos règles de branches contre les agents de code autonomes, combinez quatre contrôles appliqués par le moteur Olivares AI : isolez les modifications de l'agent dans des worktrees Git dédiés (`olivares session start --worktree`) avec des modes de montage restreints sur l'espace de travail, maintenez le `gitguard` intégré actif pour empêcher l'empoisonnement de `.git/config` et des hooks Git, vérifiez les configurations d'agent non fiables portées par le dépôt (`olivares agent workspace project-config`), et acheminez tous les pushs distants, pull requests et fusions via le module `gitpublish` afin que les jetons de forge restent scellés sur le serveur et que force-pushs, écritures sur branches protégées, modifications de workflows CI et fuites de secrets soient refusés avant l'envoi.

## Capacités par édition pour la protection des dépôts et branches

| Capacité | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| Modes de montage d'espace de travail (`rw`, `ro`, `write_no_delete`) et `--subpath` | Inclus | Inclus | Inclus |
| Classification du contenu de l'espace de travail (`--dlp label`, `--dlp deny`) | Non inclus | Inclus | Inclus |
| Worktrees Git isolés (`--worktree`, `--worktree-from`) et revue du diff commité (`olivares session diff`) | Inclus | Inclus | Inclus |
| Interception `gitguard` (liste autorisée `.git/config`, isolation des hooks, `olivares git trust`) | Inclus | Inclus | Inclus |
| Revue de configuration d'agent non fiable du dépôt (`project-config`, `approve-project-config`) | Inclus | Inclus | Inclus |
| Publication Git gouvernée (module `gitpublish` : push préfixé, bail compare-and-swap, garde de chemins CI, scan de secrets, PR, fusion) | Inclus | Inclus | Inclus |
| Dérive de la carte d'accès et constats de sécurité sur les connecteurs Git | Non inclus | Inclus | Inclus |
| Politiques externes Cedar/OPA uniquement restrictives sur les actions `gitpublish`, niveaux d'approbation personnalisés et export SIEM | Non inclus | Non inclus | Inclus |

## 1. Isoler les modifications d'agent en worktrees et restreindre les chemins sensibles

Commencez par borner ce qu'un agent peut toucher sur disque avant même qu'il n'exécute une commande.

### Enregistrer les espaces de travail avec des modes de montage à moindre privilège

Lors de l'enregistrement d'un dossier de dépôt, empêchez la suppression et limitez l'API fichiers aux sous-chemins non sensibles :

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

Les valeurs `label` et `deny` de `--dlp` activent la classification du contenu, qui fait partie d'Olivares AI Engineer et d'Olivares AI Business. Dans Olivares AI Community, les dossiers sont enregistrés sans elle, avec `--dlp off`.

- `--mode write_no_delete` autorise la création et la modification de fichiers mais refuse suppressions, renommages et déplacements. Utilisez `--mode ro` pour l'analyse en lecture seule.
- `--subpath` restreint l'API fichiers de l'espace de travail aux sous-chemins relatifs indiqués (répétable), laissant les répertoires sensibles hors de portée.
- `--dlp deny` bloque les lectures correspondant aux règles DLP de l'espace de travail et audite chaque tentative.

### Exécuter les sessions d'écriture dans des worktrees Git isolés

Lancez toujours les sessions qui modifient du code avec `--worktree` (et éventuellement `--worktree-from <commit-or-branch>`) :

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

Le moteur crée un worktree dédié sur une nouvelle branche sans déplacer le checkout enregistré ni la branche cible. Inspectez le diff commité du worktree depuis la CLI ou l'API avant publication :

```bash
olivares session diff <session-ref>
```

## 2. Bloquer `.git/config`, les hooks et les configurations d'agent empoisonnés

Comme plusieurs sessions et utilisateurs peuvent partager un même compte système sur le serveur, le contrôle natif `safe.directory` de Git n'empêche pas un agent d'écrire dans `.git/config` un filtre malveillant, un alias, un credential helper ou un hook qui s'exécutera au prochain `git` lancé par un humain.

### Comment `gitguard` protège chaque invocation Git

Dans Olivares AI Community et les éditions supérieures, chaque commande `git` dans le terminal d'une personne et dans les opérations Git internes du moteur passe par le binaire `gitguard` (placé en tête du `PATH` et monté sur le vrai `git` ainsi que sur le chemin d'exécution Git dans le mount namespace).

| Catégorie | Comportement de `gitguard` |
| --- | --- |
| **Autorisé sans acceptation** | Clés standard de format de dépôt, identité de commit (`user.name`, `user.email`), suivi de branches, `core.worktree` dans le dossier enregistré, entrées exactes de filtre de `git lfs install --local`, et dépôts distants utilisant `http`, `https`, `ssh`, `git` ou des chemins locaux simples. |
| **Refusé jusqu'à acceptation humaine** | Filtres personnalisés, alias, hooks, assistants de transport `file://` ou `ext::`, URL/hôtes/chemins distants commençant par `-`, réécritures d'URL ou fichiers de configuration illisibles. |
| **Bloqué de façon permanente** | Tout `.git/config` qui inclut un autre fichier (`include.path` / `includeIf.*`). Aucune acceptation ne peut l'autoriser (`409 git_repository_cannot_be_accepted`). |
| **Épinglé à portée de commande (`GIT_CONFIG_COUNT`)** | `core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper`, `http.proxy`, `http.extraHeader` et `protocol.ext.allow=never` sont forcés aux valeurs propres de la personne. Dans les dossiers partagés modifiables, `core.hooksPath` est fixé à `/dev/null`. |

Lorsque `gitguard` refuse un dépôt, inspectez les clés ou hooks signalés et n'acceptez l'empreinte SHA-256 exacte que depuis un compte humain connecté :

```bash
olivares git trust /srv/projects/app/.git
# Révoquer l'acceptation plus tard si nécessaire :
olivares git trust /srv/projects/app/.git --undo
```

Les jetons API, identifiants de session, identifiants délégués et identités d'agent sont refusés avec `403 git_trust_person_only`. Toute modification ultérieure de `.git/config` ou des hooks change l'empreinte et révoque immédiatement la confiance (`409 git_repository_changed`), en consignant `sessions.git_trust.accept` et `sessions.git_trust.undo` dans le ledger d'audit.

### Examiner les configurations d'agent non fiables du dépôt

Avant le démarrage d'une session, le moteur inspecte les configurations d'agent présentes dans le dépôt (`settings.json` dans le dossier `.claude`, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/`, `opencode.json`, `.opencode/`) à la recherche de clés pouvant exécuter des programmes ou rediriger le trafic. Si une clé est signalée, le démarrage renvoie `409` tant qu'un humain n'a pas vérifié et approuvé le hash exact :

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

L'approbation refuse les identités d'agent et consigne `sessions.workspace.approve-project-config` dans le ledger d'audit.

## 3. Empêcher les force-pushs et contournements de branches avec `gitpublish`

Ne placez jamais de jetons de push de forge dans les sessions d'agent ni dans l'environnement des runners. Utilisez le module `gitpublish` (inclus dans Olivares AI Community et activé par défaut sur les nouvelles installations ; activez-le avec `olivares modules on gitpublish` s'il est désactivé).

### Sceller l'identifiant de la forge sur le serveur

Liez un dépôt distant à l'espace de travail afin que le jeton soit scellé dans le moteur et n'entre jamais dans une session :

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

Les valeurs prises en charge pour `--kind` sont `github`, `gitlab`, `gitea`, `forgejo` et `git` (push uniquement).

### Protections de branches et d'historique appliquées côté serveur par `gitpublish`

Avant d'expédier une écriture distante, `gitpublish` évalue l'autorité de l'appelant, les règles de la cible et les contrôles preflight sur l'hôte en mode fail-closed :

| Protection | Comportement d'application | Code de refus |
| --- | --- | --- |
| **Protection de la branche par défaut** | Refuse les pushs visant la branche par défaut de la forge. | `422 default_branch_refused` |
| **Contrôle de branche protégée** | Interroge la forge sur la protection de branche ; refuse les branches protégées et échoue en fail-closed si la vérification échoue. | `422 protected_branch_refused` |
| **Confinement par préfixe de branche** | Les pushs ne peuvent atterrir que sous le `push_prefix` de la cible (par exemple `olivares/`) et jamais sur les `merge_bases` configurées. | `422 ref_not_allowed` |
| **Bail anti-force-push** | Exige `--expected-old` correspondant au SHA actuel de la branche (vide réserve uniquement une branche absente), empêchant les réécritures aveugles d'historique. | `409 stale_lease` |
| **Garde des chemins de workflows CI** | Refuse les pushs ou pull requests qui modifient des chemins CI protégés (tels que `.github/workflows/` ou `.gitlab-ci.yml`). | `422 workflow_change_refused` |
| **Scan de secrets dans les commits** | Analyse chaque commit que le push enverrait, et pas seulement le dernier, à la recherche d'identifiants (`secret.credential`), avant de demander une approbation. Le refus nomme chaque fichier et chaque commit. Corrigez ou réécrivez ce commit : retirer l'identifiant dans un commit ultérieur le laisse dans l'historique. Laissez tel quel un commit que le dépôt distant a déjà, et mettez la branche à jour avec le dépôt distant. | `403 secret_detected` |
| **Épinglage de SHA à la fusion et SoD** | `olivares gitpublish merge` exige `--expected-head` égal au SHA revu, `gitpublish:merge:admin` en AAL3 et refuse de fusionner une PR que la propre session de l'appelant a publiée après une approbation. | `409 head_mismatch`, `403 separation_of_duty` |

### Publier, ouvrir une pull request et fusionner par intents gouvernés

```bash
# 1. Pousser un commit et un arbre exacts vers une branche préfixée avec bail compare-and-swap
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. Ouvrir une pull request vers une base de fusion approuvée
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. Après revue humaine par une seconde personne, fusionner le SHA exact revu
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

Sous Olivares AI Business, vous pouvez superposer des règles Cedar `forbid` ou des politiques OPA sur `publication:push`, `publication:open_pull_request` et `publication:merge`.

## 4. Vérifier les protections de dépôt et de branche

1. **Tester le refus de `gitguard` :** Ajoutez un `core.fsmonitor` non accepté ou un hook de test dans un dépôt de test au sein d'un dossier enregistré et lancez `git status` dans le terminal. Confirmez que `gitguard` refuse l'exécution et affiche l'invite `olivares git trust`. Confirmez qu'un jeton API ne peut pas appeler `POST /workspaces/{ref}/git-trust` (`403 git_trust_person_only`).
2. **Tester les gardes de branche et de bail de `gitpublish` :** Tentez un push vers `refs/heads/main` et confirmez le refus (`422 ref_not_allowed` / `default_branch_refused`). Tentez un push avec un `--expected-old` erroné et confirmez `409 stale_lease`.
3. **Auditer les intents de publication et l'intégrité du ledger :**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## Questions fréquentes

### Un agent peut-il exécuter `olivares git trust` pour approuver un hook qu'il vient d'écrire ?

Non. `POST /workspaces/{ref}/git-trust` et `olivares git trust` exigent une identité humaine connectée. Les identités d'agent, jetons API, identifiants de session et identifiants délégués sont refusés avec `403 git_trust_person_only`.

### `gitpublish` remplace-t-il les règles de protection de branches sur GitHub, GitLab, Gitea ou Forgejo ?

Non. Conservez la protection de branches et les revues humaines obligatoires activées sur la forge. `gitpublish` ajoute une défense en profondeur côté Olivares AI en confinant les pushs sous un préfixe non-base (`olivares/`), en isolant les identifiants hors de l'agent, en bloquant les modifications de workflows CI et les fuites de secrets, et en imposant la séparation des tâches à la fusion.

### Que se passe-t-il si un push distant expire et que son résultat reste incertain ?

`gitpublish` enregistre séparément les demandes, les observations et les accusés de réception et ne relance jamais à l'aveugle un intent incertain. Utilisez `olivares gitpublish intents get <intent-id>` et `olivares gitpublish intents reconcile <intent-id>` pour relire l'hôte distant avant d'agir.

### `gitguard` protège-t-il les commandes `git` manuelles lancées en dehors d'Olivares AI ?

Non. `gitguard` protège les commandes `git` exécutées dans les terminaux, sessions et opérations de worktree du moteur Olivares AI. Les commandes `git` lancées manuellement sur l'hôte hors d'Olivares AI ne sont pas interceptées par `gitguard`.

## Étapes suivantes

- [Référence de publication Git gouvernée](/fr/reference/modules/gitpublish/)
- [API d'exécution des sessions (worktrees, configuration de projet et git guard)](/fr/reference/session-runtime-api/)
- [Recette : approbations human-in-the-loop](/fr/how-to/cookbook/hitl-approvals/)
- [Recette : politiques deny-closed (Cedar / OPA)](/fr/how-to/cookbook/deny-closed-policies/)
