---
title: Outils pris en charge et profondeur d’intégration
description: Ce que chaque outil d'IA peut faire dans Olivares AI, les comptes et les clés qu'il accepte, et deux recettes pour mettre plusieurs outils sur une même tâche.
---

Olivares AI fait fonctionner douze outils d'IA. Chacun est le programme de son éditeur, sans
modification. Cette page compare ce que vous pouvez faire avec chaque outil dans une session, et
les comptes et les clés qu'il accepte. Pour une première session, lisez
[Votre première heure](/fr/how-to/first-hour/).

## Ce que chaque outil peut faire

Avec chacun de ces outils, vous écrivez depuis la console ou la ligne de commande, et vous voyez
ce qu'il modifie. Chacun peut vous demander avant d'agir. La
[permission de la session](/fr/reference/permission-modes/) détermine quand il demande.

| Outil (`--tool`) | Outils d'Olivares AI | Skills | Transfert | Limites du compte |
| --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Oui | Oui | Oui | Oui |
| Antigravity (`antigravity`) | Oui | Oui | Non | Si communiquées |
| OpenCode (`opencode`) | Oui | Oui | Oui | Non |
| Kimi Code (`kimi-code`) | Oui | Non | Non | Non |
| Codex (`codex`) | Oui | Oui | Oui | Oui |
| Grok Build (`grok`) | Oui | Oui | Non | Si communiquées |
| Qwen Code (`qwen-code`) | Oui | Oui | Non | Non |
| Mistral Vibe (`mistral-vibe`) | Oui | Non | Non | Non |
| Cursor CLI (`cursor`) | Non | Non | Non | Si communiquées |
| Muse Code (`muse-code`) | Oui | Non | Non | Non |
| GLM Agent (`glm-agent`) | Oui | Non | Non | Non |
| GitHub Copilot (`github-copilot`) | Oui | Non | Non | Non |

- **Outils d'Olivares AI.** La session peut utiliser les outils MCP d'Olivares AI : elle peut
  lire vos autres sessions, en démarrer et leur envoyer des messages, suivre une pull request et
  vous demander un secret. Elle ne reçoit pas plus de droits que vous. Elle attend votre
  approbation avant de démarrer une session dans un autre dossier, ou de lire, d'interrompre ou
  d'arrêter une session qu'elle n'a pas démarrée. Cursor CLI ne les reçoit
  pas. Les serveurs MCP qu'un administrateur gère pour toutes les sessions sont dans Olivares AI
  Engineer.
- **Skills.** Ils sont dans Olivares AI Engineer. Les skills que vous attribuez arrivent dans
  l'outil quand une nouvelle conversation démarre sur le serveur lui-même, pas dans un conteneur.
- **Transfert.** Vous pouvez continuer une conversation de cet outil dans une nouvelle session de
  n'importe quel outil : `olivares session handoff <session> --account <compte>`. La nouvelle
  session reçoit un résumé et la transcription. Vous pouvez d'abord lire et modifier le résumé.
- **Limites du compte.** Olivares AI affiche ce que vous avez consommé des limites de votre
  compte, comme les limites de 5 heures et hebdomadaires de Claude Code et de Codex. Une limite
  que l'outil ne communique pas s'affiche comme non communiquée, jamais comme zéro.

Vous pouvez arrêter une session et la continuer plus tard si la version installée de l'outil peut
charger une conversation. Si elle ne le peut pas, Olivares AI le dit. Il ne démarre jamais une
conversation vide à la place.

Claude Code et Codex se connectent par leurs propres protocoles, et Claude Code interroge aussi
Olivares AI par ses hooks. Les autres outils utilisent l'Agent Client Protocol (ACP).

Olivares AI Engineer gère les serveurs MCP que les sessions utilisent :

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Extensions dans Olivares AI Engineer : les serveurs MCP des sessions, avec les outils qui s’exécutent sans approbation et ceux qui demandent d’abord.">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Extensions dans Olivares AI Engineer : les serveurs MCP des sessions, avec les outils qui s’exécutent sans approbation et ceux qui demandent d’abord.">

## Comptes et clés

Une session fonctionne avec votre propre compte de l'outil, ou avec une clé ou un modèle local
enregistré dans **Outils > Fournisseurs**. Connectez-vous à un outil dans **Outils > Outils d’IA**,
ou avec `olivares tool login <outil>`.

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="Outils d’IA : chaque outil installé avec sa version, et les comptes et les clés qu’il utilise.">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="Outils d’IA : chaque outil installé avec sa version, et les comptes et les clés qu’il utilise.">

| Outil | Votre propre compte | Une clé ou un modèle local |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google, Gemini Enterprise ou Vertex AI | Gemini API |
| OpenCode | OpenCode (Zen, Go ou les modèles gratuits) ou ChatGPT | Anthropic, OpenAI, xAI, OpenRouter, DeepSeek, Mistral, Moonshot, Z.ai, Ollama ou un serveur local avec une API compatible OpenAI |
| Kimi Code | Kimi | Kimi Code, Anthropic ou compatible OpenAI |
| Codex | ChatGPT | OpenAI, compatible OpenAI ou Ollama |
| Grok Build | xAI | Non |
| Qwen Code | Non | OpenAI, compatible OpenAI ou Ollama |
| Mistral Vibe | Non | Mistral ou compatible OpenAI |
| Cursor CLI | Cursor | Non |
| Muse Code | Meta | Non |
| GLM Agent | Non | Z.ai, compatible OpenAI ou compatible Anthropic |
| GitHub Copilot | GitHub | Non |

- **Non** signifie qu'Olivares AI n'a pas de connexion pour cet outil, ou qu'il ne lui donne pas
  de clé. Une connexion que l'outil a déjà dans son dossier sur le serveur fonctionne aussi.
- GLM Agent peut aussi utiliser la clé que `glm-acp-agent --setup` a enregistrée.
- Kimi Code, Qwen Code, GLM Agent et GitHub Copilot fonctionnent avec Node.js. Olivares AI
  l'installe avec l'outil. Sur Alpine Linux, c'est le paquet `olivares` qui l'installe.

## Le confinement dépend de la connexion

Chaque session s’exécute dans un espace de noms réseau qui lui est propre, derrière le proxy de
session, avec un filtre de sockets, de même qu’un terminal ouvert dans un dossier. Elle atteint le
réseau de votre organisation et Internet comme ce serveur les atteindrait (par tout protocole lorsque le moteur dispose de `/dev/net/tun` et de `pasta` ou `slirp4netns` ; HTTP et HTTPS uniquement via le proxy de session sur un hôte ou un conteneur sans `/dev/net/tun`), et jamais la boucle locale de ce serveur, ses propres adresses ni le service de métadonnées du cloud
(169.254.169.254), hormis les points de terminaison que déclare son lancement (la passerelle
d’inférence de ce serveur, un enregistrement de fournisseur ou un registre sur ce serveur) ; elle
n’ouvre aucun socket Unix. Un serveur qui ne peut pas donner cette frontière à une session ne la
démarre pas. Le tableau indique quels hôtes du fournisseur ou de l’éditeur le proxy de session
déclare pour une session : là, il vérifie l’identifiant et écrit une clé détenue par le serveur à la
place du jeton de la session. Ce n’est pas l’affirmation d’une isolation complète du système de
fichiers. L’isolation par conteneur est une option distincte, avec le réseau propre de
l’environnement d’exécution des conteneurs.

| Outil | Session avec clé de fournisseur | Session avec compte de l’outil |
| --- | --- | --- |
| Claude Code | Oui, point de terminaison lié | Oui, les hôtes documentés par l’éditeur ; une session Remote Control, et une dont l’inférence passe par la passerelle de ce serveur, ne déclarent aucun hôte de l’éditeur |
| Antigravity | Oui, point de terminaison de Google avec clé détenue par le serveur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| OpenCode | Oui, point de terminaison lié ; preuve d’inventaire seulement | Oui, hôtes de connexion du fournisseur de modèles reconnu |
| Kimi Code | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Codex | Oui, point de terminaison lié | Oui, les hôtes documentés par l’éditeur |
| Grok Build | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Qwen Code | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Mistral Vibe | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Cursor CLI | Pas de liaison de clé de fournisseur | Oui, hôtes déclarés par l’éditeur ; aucun tour connecté n’a encore été mesuré derrière le proxy |
| Muse Code | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| GLM Agent | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| GitHub Copilot | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |

Les sessions avec clé de fournisseur sur l'ensemble des huit outils liés ci-dessus épinglent l'en-tête d'identifiant (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key`, ainsi que les vérifications du paramètre `?key=`) sur le jeton de la session, et le proxy ne substitue la clé détenue par le serveur que sur le point de terminaison lié.
OpenCode refuse un lancement avec compte dont le modèle n’identifie pas d’hôtes de fournisseur pris
en charge. Une session récupère des dépendances et contacte des dépôts distants git par le réseau de
votre organisation ; la publication vers la forge de l’organisation avec son identifiant passe par le
chemin de publication côté serveur. Un worktree git sépare les modifications mais partage les
métadonnées du dépôt ; ce n’est pas un bac à sable de sécurité.

## Modèles locaux et autres outils

- **Ollama** fait fonctionner des modèles sur le serveur et ne demande pas de clé. Olivares AI
  l'installe, le démarre et télécharge des modèles : `olivares tool install ollama`,
  `olivares tool start ollama` et `olivares tool pull <modèle>`. Codex, OpenCode et Qwen Code
  peuvent l'utiliser.
- **llama.cpp** et **vLLM** font aussi fonctionner des modèles sur le serveur. Vous les installez,
  et `olivares tool start llama-cpp --model <modèle>` ou
  `olivares tool start vllm --model <modèle>` les démarre. Le modèle est un chemin sur le serveur
  ou un dépôt Hugging Face. OpenCode peut les utiliser.
- **OpenHands** n'a pas de session dans Olivares AI. Un connecteur lit sa configuration pour
  l'inventaire, qui est dans Olivares AI Engineer.
- Les autres outils d'IA n'ont pas de session dans Olivares AI.

Pour enregistrer une clé ou un modèle local, lisez [Ajouter un fournisseur](/fr/how-to/add-a-provider/).

## Recette : plusieurs outils sur la même tâche

`olivares session race` donne une tâche à plusieurs outils. Chacun travaille dans son propre
worktree Git, et tous partent du même commit. Vous comparez les résultats et vous en gardez un.
Chaque outil utilise son propre compte ou sa propre clé : trois outils coûtent trois exécutions.

1. Écrivez la tâche dans un fichier et dites comment le résultat doit être testé :

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. Connectez-vous sur le serveur avec `olivares login`, puis lancez la course. Le dossier est le
   dossier racine d'un dépôt Git avec au moins un commit, et chaque outil est installé et
   connecté :

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   Les sessions s'appellent `race-claude`, `race-antigravity` et `race-opencode`. Pour que l'outil
   vous demande avant chaque modification, ajoutez `--permission supervised`. Avec Docker Compose,
   écrivez `docker compose exec -T olivares` devant la commande, et `--prompt - < task.md` à la
   place de `--prompt task.md`.

3. Ouvrez le lien que la commande affiche. La page **Comparer les sessions** montre les commits et
   le coût de chaque session. Sous **Modifications non committées et Git**, lisez ce qui n'est pas
   encore dans un commit, et créez un commit avec ce que vous voulez garder.

4. Un administrateur peut ensuite choisir **Garder celle-ci**. Olivares AI arrête les sessions,
   fusionne cette branche dans le dossier et supprime les autres worktrees. Si le dossier a changé
   et que Git ne peut pas l'avancer (fast-forward), rien n'est fusionné ni supprimé.

Si un outil ne démarre pas, les sessions qui ont démarré restent, et la commande affiche leur lien.
Pour choisir un compte ou un modèle pour chaque outil, démarrez chaque session avec
`olivares session start <dossier> --tool <outil> --worktree` et ajoutez `--account` ou `--model`.

## Recette : relire le résultat et ouvrir une pull request

Cet exemple continue avec `race-claude`.

1. Lisez les modifications dans la session, sous **Modifications**. Un commentaire sur une ligne
   est envoyé à la session. Vous pouvez aussi demander autre chose depuis la ligne de commande :

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. Pour un deuxième avis, démarrez un autre outil sur la même branche avec la permission
   **Lecture seule**. Il ne voit que ce qui est dans un commit. `olivares session show race-claude`
   affiche la branche :

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <branche> --permission read-only
   ```

3. Indiquez où le dossier publie. Vous le faites une seule fois : ouvrez le dossier dans
   **Fichiers**, choisissez **Dépôt distant**, puis entrez le dépôt et un jeton qui peut y faire un
   push. Pour un dossier partagé, c'est un administrateur qui le fait. Le compte d'un outil d'IA ne
   donne accès à aucun dépôt.

4. Quand la session a fini son travail, publiez-le :

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   La commande crée un commit avec ce que cette session a modifié, avec le nom et l'adresse e-mail
   de votre profil. Elle liste ce qu'elle laisse de côté. Ensuite, le push attend une approbation,
   et la commande se termine avec le code de sortie 11. Approuvez-le dans
   **Règles > Approbations** et relancez la même commande : elle fait le push de la branche et ouvre
   la pull request. Elle ne la fusionne pas. Si une
   [politique d'approbation](/fr/how-to/cookbook/hitl-approvals/) couvre le push, un administrateur
   doit l'approuver.

5. Après la fusion, `olivares session rm race-claude` supprime la session, son worktree et sa
   branche. Pour supprimer un résultat que vous n'avez pas gardé, ajoutez `--discard-worktree`.
