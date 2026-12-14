---
title: Outils pris en charge et profondeur d’intégration
description: Ce que chaque outil peut faire dans Olivares AI, ses limites, et des recettes pour le travail en parallèle et la revue avant livraison.
---

Choisissez un outil selon l’intégration dont vous avez besoin. Être visible dans l’inventaire ne
signifie pas qu’un outil a une conversation gérée. Ces tableaux décrivent les adaptateurs
Olivares AI selon les éditions (chaque colonne ci-dessous précise ce qui relève d’Olivares AI
Community ou d’Olivares AI Engineer) ; une version installée peut être antérieure à un adaptateur
listé. Commencez par
[Votre première heure](/fr/how-to/first-hour/), puis
[exploitez une session de fournisseur](/fr/how-to/operate-provider-sessions/).

## Conversations gérées

**Oui** signifie qu’un adaptateur Olivares AI existe ; l’outil doit tout de même être installé,
connecté ou lié à un fournisseur, et prêt sur l’hôte du moteur.
**Hooks** désigne les hooks de politique d’appel d’outil d’Olivares AI à l’intérieur de l’outil.
**Approbations** signifie que le pilote géré peut suspendre un appel d’outil pour une décision ; cela
ne signifie pas que chaque action sous chaque préréglage d’autorisation demande une permission.
**MCP** désigne la livraison du **serveur MCP de session** gouverné d’Olivares AI (Community),
sous réserve de ses octrois et, pour les outils ACP, de la prise en charge annoncée du MCP HTTP ;
les **serveurs MCP gérés par l’administrateur** sont dans **Engineer**.
**Skills** (**Engineer**) désigne la livraison de skills épinglés du catalogue dans le dossier de
découverte de l’outil pour une nouvelle conversation. La livraison exige un confinement natif du
système de fichiers ; les lancements en conteneur ne peuvent pas recevoir de skills attribués. Elle
ne promet pas l’exécution d’un skill.
**Fenêtres d’usage du compte** signifie que les fenêtres de limite de 5 heures et hebdomadaires de
vos propres comptes sont affichées dans **Community** ; la **page Usage** complète, les quotas et
les limites de comptes partagés sont dans **Engineer**.

| Outil (`--tool`) | Profondeur | Session gérée | Hooks | Approbations | MCP | Skills | Reprise | Transfert de conversation | Fenêtres d’usage du compte |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Flux natif + hooks | Oui | Oui | Oui | Oui | Oui | Oui | Oui | Oui, lorsqu’elle est signalée |
| Codex (`codex`) | Serveur d’application natif | Oui | Non | Oui | Oui | Oui | Oui | Oui | Oui, lorsqu’elle est signalée |
| Grok Build (`grok`) | ACP | Oui | Non | Oui | Oui | Oui | Négociée | Non | Non |
| OpenCode (`opencode`) | ACP | Oui | Non | Oui | Oui | Oui | Négociée | Oui | Non |
| Cursor CLI (`cursor`) | ACP | Oui | Non | Oui | Non | Non | Négociée | Non | Non |
| Antigravity (`antigravity`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Oui | Négociée | Non | Non |
| Mistral Vibe (`mistral-vibe`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Non | Non | Négociée | Non | Non |
| Muse Code (`muse-code`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Non | Négociée | Non | Non |
| Qwen Code (`qwen-code`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Non | Négociée | Non | Non |
| Kimi Code (`kimi-code`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Non | Négociée | Non | Non |
| GLM Agent (`glm-agent`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Non | Négociée | Non | Non |
| GitHub Copilot (`github-copilot`) | ACP (registre ACP, pilote générique) | Oui | Non | Oui | Oui | Non | Négociée | Non | Non |

Qwen Code, Kimi Code, GLM Agent et GitHub Copilot sont des paquets npm du registre ACP : ils s’exécutent avec le Node.js de l’hôte, dans la plage que chaque paquet déclare dans son package.json (`engines`) ; un Node.js hors de cette plage est refusé en la citant. Muse Code, Antigravity et Mistral Vibe sont des programmes autonomes. Qwen Code, Mistral Vibe, Kimi Code et GLM Agent peuvent s’exécuter avec un fournisseur lié dans Olivares AI (**Outils → Clés d’API**) : Qwen Code avec une clé OpenAI, un point de terminaison compatible OpenAI ou un modèle local (Ollama) ; Mistral Vibe avec une clé Mistral ou compatible OpenAI ; Kimi Code avec une clé Kimi Code, Anthropic ou compatible OpenAI ; GLM Agent avec une clé Z.ai, compatible OpenAI ou compatible Anthropic. GitHub Copilot se connecte via Olivares AI avec un code d’appareil de github.com. Muse Code s’exécute uniquement avec la connexion que le dossier personnel de son profil contient déjà : le connecter via Olivares AI n’est pas encore dans cette version. Sans fournisseur lié, sans connexion via Olivares AI et sans connexion dans ce dossier, Muse Code, Qwen Code, Mistral Vibe, Kimi Code et GitHub Copilot refusent d’ouvrir une session et demandent une connexion. GLM Agent ouvre une session sans connexion : sa clé est alors celle que `glm-acp-agent --setup` enregistre dans ce dossier.

ACP est l’Agent Client Protocol. La reprise utilise la capacité de reprise/chargement annoncée par
l’outil ; un outil sans la capacité requise refuse au lieu de démarrer silencieusement une nouvelle
conversation. Claude Code et Codex utilisent leurs identifiants natifs de session et de fil. Un
transfert exporte la conversation stockée comme contexte d’une nouvelle session ; il ne transfère ni
le raisonnement privé ni les identifiants de l’outil d’origine. La conversation source doit être
disponible dans le répertoire personnel autorisé de l’outil.

Les fenêtres d’usage sont des limites de compte, distinctes des observations de jetons et de coût par
session. Une valeur absente est inconnue, jamais zéro. La livraison de skills pour Cursor n’est pas
prise en charge, car le contrat de découverte de la CLI et son répertoire personnel de connexion ne
peuvent pas être combinés en toute sécurité par l’adaptateur actuel. Cursor n’a pas non plus de
livraison de MCP de session gouverné.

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
| Codex | Oui, point de terminaison lié | Oui, les hôtes documentés par l’éditeur |
| Grok Build | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| OpenCode | Oui, point de terminaison lié ; preuve d’inventaire seulement | Oui, hôtes de connexion du fournisseur de modèles reconnu |
| Cursor CLI | Pas de liaison de clé de fournisseur | Oui, hôtes déclarés par l’éditeur ; aucun tour connecté n’a encore été mesuré derrière le proxy |
| Antigravity | Oui, point de terminaison de Google avec clé détenue par le serveur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Mistral Vibe | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Muse Code | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Qwen Code | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| Kimi Code | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| GLM Agent | Oui, point de terminaison lié | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |
| GitHub Copilot | Pas de liaison de clé de fournisseur | Aucun hôte déclaré ; ses hôtes ne sont pas mesurés |

Les sessions avec clé de fournisseur sur l'ensemble des huit outils liés ci-dessus (et le pilote hérité `gemini-cli`) épinglent l'en-tête d'identifiant (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key`, ainsi que les vérifications du paramètre `?key=`) sur le jeton de la session, et le proxy ne substitue la clé détenue par le serveur que sur le point de terminaison lié.
OpenCode refuse un lancement avec compte dont le modèle n’identifie pas d’hôtes de fournisseur pris
en charge. Une session récupère des dépendances et contacte des dépôts distants git par le réseau de
votre organisation ; la publication vers la forge de l’organisation avec son identifiant passe par le
chemin de publication côté serveur. Un worktree git sépare les modifications mais partage les
métadonnées du dépôt ; ce n’est pas un bac à sable de sécurité.

## Services de modèles et intégrations plus légères

Les autres outils nommés dans le README ne fournissent pas tous un agent géré. Dans ce tableau,
**Non** s’applique aux fonctions gérées par Olivares AI, et non aux fonctions qu’un outil autonome
peut offrir lui-même.

| Outil | Profondeur | Session gérée | Hooks / approbations | MCP de session | Skills | Reprise | Transfert | Fenêtres d’usage | Confinement de session |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Ollama | Service de modèles local installable ; à utiliser via Codex ou OpenCode | Non | Non | Non | Non | Non | Non | Non | Non |
| llama.cpp (`llama-cpp`) | Démarrer/arrêter un serveur de modèles installé | Non | Non | Non | Non | Non | Non | Non | Non |
| vLLM (`vllm`) | Démarrer/arrêter un serveur de modèles installé | Non | Non | Non | Non | Non | Non | Non | Non |
| OpenHands | Connecteur / inventaire | Non | Non | Non | Non | Non | Non | Non | Non |
| Autres agents CLI | Pas d’adaptateur générique de session gérée | Non | Non | Non | Non | Non | Non | Non | Non |

Une connexion à un modèle local hérite des capacités de l’agent qui la pilote. Sélectionnez le point
de terminaison joignable et le modèle testé sous **Outils → Clés d’API** ; Ollama n’a besoin
d’aucune clé. Voir [Ajouter un fournisseur](/fr/how-to/add-a-provider/).

## Recette : mettre trois agents en compétition sur une tâche

Utilisez-la quand vous voulez trois solutions indépendantes. Vous payez trois exécutions. Sur l’hôte
du moteur, connectez-vous avec `olivares login`, puis vérifiez `olivares tool ls` et
`olivares tool providers`. Installez Claude Code, Codex et OpenCode et connectez-les sous
**Outils d’IA**, ou configurez leurs fournisseurs. Avec plusieurs comptes, ajoutez
`--account <account-name>` à chaque démarrage. Les lancements avec clé de fournisseur qui ont besoin
d’un modèle exigent aussi une valeur par défaut enregistrée ou `--model <tested-model-id>`.

Utilisez le dossier racine d’un dépôt git propre ayant au moins un commit. Remplacez
`/path/to/project` ci-dessous par son chemin **sur l’hôte du moteur**. Tous les worktrees doivent
partir du même commit ; ces démarrages n’ont pas de prompt, donc rien n’est modifié avant que les
trois worktrees existent. Approuvez d’abord la commande de configuration d’un dossier s’il en a une.
Avec Compose, exécutez les commandes dans le conteneur du moteur comme décrit dans
[Exploiter une session de fournisseur](/fr/how-to/operate-provider-sessions/).

```sh
olivares session start /path/to/project --tool claude --name race-claude --worktree --permission supervised
olivares session start /path/to/project --tool codex --name race-codex --worktree --permission supervised
olivares session start /path/to/project --tool opencode --name race-opencode --worktree --permission supervised
```

Choisissez des noms inutilisés. Définissez une tâche avec un critère d’acceptation observable, puis
envoyez-la à chaque session. `--detach` rend la main après l’acceptation pour que les tours puissent
se chevaucher.

```sh
prompt='Fix the failing parser case. Reproduce it first, make the smallest fix, run the affected tests, and report the commands and results. Do not commit or push.'
olivares session send race-claude "$prompt" --detach
olivares session send race-codex "$prompt" --detach
olivares session send race-opencode "$prompt" --detach
```

Ouvrez **Sessions** et sa vue parallèle pour suivre les conversations et répondre aux approbations.
Ou utilisez `olivares session follow <name>` dans des terminaux séparés. Lorsque chaque tour se
termine, comparez `olivares session diff <name>`, les preuves de test et le coût de la session.
Choisissez une solution selon sa justesse et sa maintenabilité. Arrêtez les autres avec
`olivares session stop <name>` ; l’arrêt conserve leur travail pour la revue. Ne jetez pas un
worktree perdant avant d’avoir vérifié s’il contient du travail utile non validé. Cette recette
utilise des démarrages séparés ; elle n’exige pas de commande de fan-out et ne fusionne pas
automatiquement le premier agent à finir.

## Recette : relire et livrer la solution retenue

Par exemple, si `race-codex` l’emporte :

1. Inspectez `olivares session diff race-codex`. Dans la console, ouvrez le fichier modifié et
   renvoyez un commentaire de ligne à cette conversation, ou envoyez une demande précise avec
   `olivares session send race-codex "Handle empty input and rerun the parser test."`.
2. Faites relire le diff obtenu et la sortie réelle des tests par une deuxième personne. Pour une
   revue par un agent, démarrez une session distincte en lecture seule sur le dossier du worktree
   gagnant indiqué dans le détail de la session. Donnez-lui les critères d’acceptation ; ne la
   laissez pas modifier les fichiers du gagnant. Traitez les constats dans la session d’origine,
   puis répétez les vérifications concernées.
3. Configurez une cible de publication pour l’espace de travail de la session, avec un identifiant de
   dépôt autorisé à pousser et à ouvrir une PR. Le serveur a besoin de `git` ; votre profil
   d’utilisateur Olivares AI a besoin d’un nom et d’un e-mail pour le commit. L’abonnement aux
   modèles de l’outil n’est pas un identifiant de dépôt. Sélectionnez la cible avec
   `--target <target-id>` lorsqu’il en existe plusieurs.
4. Arrêtez la session gagnante avec `olivares session stop race-codex` afin qu’aucun tour ne puisse
   modifier pendant le commit. Ship valide uniquement les modifications de cette session (à partir de
   l’instantané évalué) et laisse toutes les autres modifications du dossier non validées, en listant
   ce qui est écarté et pourquoi ; une correction manuelle dans le dossier se valide depuis le panneau
   Git. Une modification effectuée hors d’Olivares (par exemple dans un éditeur externe ou votre propre
   terminal) pendant un tour, ou juste avant la fin de l’instantané de fin de tour, compte comme
   modification de ce tour. Avant de pousser, Ship indique le commit de cet envoi ainsi que les commits
   déjà présents sur la branche qui ne proviennent pas de cette session. Lancez la commande ship. Si la politique exige une approbation de
   publication, elle se termine avec le code de sortie 11 ; une deuxième personne approuve dans
   **Approbations**, puis vous relancez la même commande ship. Un dépôt, une branche, un identifiant
   ou une cible manquant est un refus à corriger, et non une permission de contourner la politique.

```sh
olivares session ship race-codex --title "Fix parser empty input" --body "Reproduces the empty-input failure, fixes it, and passes the parser tests."
```

Utilisez un titre et un corps qui correspondent à votre modification réelle et à vos preuves. Ship
valide, pousse et ouvre une PR ; il ne la fusionne pas. Ouvrez la PR renvoyée, terminez la revue et
les vérifications du dépôt, puis fusionnez par son processus habituel. Seulement ensuite, nettoyez
les worktrees de session. Le nettoyage refuse de jeter du travail non validé ou non fusionné, sauf si
vous autorisez explicitement cette perte.

## Sources et maintenance

Cette page est propriétaire de la comparaison de la profondeur d’intégration. Le README et la page
d’accueil de la documentation y renvoient. Revérifiez les tableaux chaque fois que l’enregistrement
des pilotes, la découverte des skills, les lecteurs de transfert, les sondes d’usage ou la politique
de lancement réseau changent :

- `core/driverfacts/facts.go` : outils, installateurs, liaisons et répertoires de skills.
- `cmd/olivares/sessionruntime.go` et `modules/sessions/driver_*.go` : pilotes enregistrés,
  approbations et négociation de la reprise.
- `modules/sessions/child_launch.go` et `session_mcp_launch.go` : hooks, politique réseau et
  livraison du MCP gouverné.
- `modules/sessions/session_skills.go` et `session_handoff.go` : livraison des skills et ensemble
  explicite des exporteurs de conversation.
- `cmd/olivares/internal/agenttoolsapi/providers_probe.go` : sondes d’usage du compte.
- [Référence CLI](/fr/reference/cli/#command-olivares-session-start) et
  [API d’exécution de session](/fr/reference/session-runtime-api/) : options des commandes,
  autorisations et contrats de cycle de vie. Pour les cibles de publication, voir
  [Publication Git gouvernée](/fr/reference/modules/gitpublish/).
