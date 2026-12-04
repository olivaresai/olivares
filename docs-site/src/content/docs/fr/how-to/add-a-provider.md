---
title: Ajouter un fournisseur et lancer Claude Code, Codex, Antigravity ou OpenCode
description: >-
  Enregistrez une clé d'API auprès du serveur, testez la connexion sans
  rien dépenser, liez-la à un profil de fournisseur et lancez la première
  session — depuis la console et depuis la CLI.
---

Cette page est la première heure du plan **fournisseur** : où va votre clé d'API,
comment vous savez qu'elle fonctionne, et comment une session démarre avec elle.

Une variable d'environnement du serveur reste une réponse à la première question, et ces
variables fonctionnent toujours. Elles ne sont plus le seul
chemin, et ce n'est plus ainsi qu'une nouvelle opératrice commence.

## Ce que veulent dire les trois mots

Une phrase pour chacun, parce que le produit les confondait et que les refus qu'il
vous donne les nomment séparément.

| Mot | Ce que c'est |
|---|---|
| **Fournisseur** | Une clé d'API ou un point de terminaison de modèle local, une `base_url` facultative et son type (`anthropic`, `openai`, `xai`, `gemini`, `openai_compatible`, `ollama`). |
| **Profil de fournisseur** | Une identité sur cette machine : quelle CLI officielle tourne, et sous quel répertoire de configuration et quel répertoire personnel. |
| **Session** | Un processus enfant lancé, sous un profil, avec l'identifiant d'un fournisseur. |

## Première session depuis la console

Sur une installation neuve, un administrateur peut ajouter une clé Anthropic ou OpenAI, ou un
point de terminaison Ollama, dans **Fournisseurs** sous **Outils**. Une fois le test de
connexion réussi, Olivares AI prépare respectivement Claude Code, Codex ou OpenCode : il
installe l'outil si nécessaire et résout son profil en utilisant des répertoires situés dans le
volume de données. Choisissez **Nouvelle session**, saisissez un prompt et démarrez. Aucun
chemin du système de fichiers n'est requis.

Si la préparation échoue, le fournisseur reste enregistré. **Réessayer la configuration**
réutilise l'outil installé et le profil correspondant ; la clé n'est pas redemandée.
L'installation d'un outil exige toujours l'autorisation d'administration système, et la
résolution de profil exige l'autorisation d'écriture sur les profils. L'enregistrement de
répertoires existants reste disponible pour les configurations avancées. Les connexions d'outils
existantes et les règles de sélection de profil continuent de s'appliquer.

## 1. Ajoutez le fournisseur

### Depuis la console

1. Ouvrez **Outils** dans la barre supérieure et choisissez **Fournisseurs**.
2. Choisissez **Ajouter une clé d’API** dans l’en-tête de la page.
3. Choisissez le fournisseur, donnez-lui un nom que vous reconnaîtrez dans un
   sélecteur, et collez la clé. Laissez le point de terminaison vide sauf si vous
   pointez vers votre propre passerelle ; un fournisseur `openai_compatible` en exige
   un, car il n'y a aucun point de terminaison officiel à supposer.
4. Confirmez.

Le moteur scelle la clé au repos et renvoie un indice de quatre caractères. **La clé
n'est plus jamais renvoyée**, pas même juste après l'avoir écrite. Si vous la perdez,
changez-la : aucune lecture ne la récupère.

### Depuis la CLI

```sh
# La clé est lue sur stdin. Elle n'est jamais la valeur d'un flag : un flag dépose
# l'identifiant dans l'historique du shell et dans la table des processus.
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# Ou depuis une variable d'environnement de votre propre shell :
ANTHROPIC_KEY=sk-ant-... olivares provider add \
  --kind openai --name "Codex" --key-env ANTHROPIC_KEY
```

## 2. Testez la connexion

```sh
olivares provider test prv_01J8ABCDEF
```

Le test demande au fournisseur quels modèles il sert. **Il n'envoie aucune complétion
et ne dépense rien.**

Il répond l'une de trois choses, et ce sont trois questions différentes :

| Résultat | Ce que cela veut dire | Que faire |
|---|---|---|
| `ok` | Le fournisseur a répondu et a accepté l'identifiant. | Rien. Liez-le. |
| `refused` | Le fournisseur a répondu et a rejeté l'identifiant. | Changez la clé. |
| `unreachable` | Aucune réponse n'a été obtenue. | Vérifiez le point de terminaison, le réseau et tout proxy. **Cela ne dit rien sur la clé** : ne la régénérez pas. |

Un fournisseur que vous n'avez pas testé est affiché comme **non testé**, jamais comme
fonctionnel. Enregistrer un identifiant est une intention ; un test est un fait.

### Vérifier un modèle auto-hébergé

Pour un fournisseur `openai_compatible` auto-hébergé sans préréglage éditeur, exécutez
`olivares provider test <ref> --deep`. L'équivalent API est
`POST /v1/m/sessions/providers/{ref}/test?deep=true`. Cette vérification facultative génère des
jetons et peut entraîner une consommation : trois requêtes, plafonnées chacune à 64 jetons de
sortie, dans le délai maximal de dix secondes de la sonde. Définissez d'abord un modèle par
défaut si le serveur en annonce plusieurs.

L'observation `capabilities` enregistrée indique le modèle testé et renseigne `tools`,
`streaming`, `usage` et `max_context`. La longueur de contexte provient des métadonnées
`max_model_len` ou `context_length` du serveur ; zéro signifie inconnu. Il ne s'agit pas d'un
maximum mesuré. La console affiche ces résultats à côté du modèle par défaut. Un échec de la
vérification de capacités renvoie le code de sortie 7. L'absence de résultats sur un moteur plus
ancien renvoie le code de sortie 8. Les tests ordinaires conservent leurs codes de sortie de
connexion existants et n'envoient aucune complétion. Relancer le test, changer le modèle par
défaut, renouveler la clé ou modifier le point de terminaison efface l'observation de capacités
précédente.

Le test d'outils demande au modèle d'appeler une fonction inoffensive avec `tool_choice: auto`.
Forcer un outil nommé peut contourner l'analyseur automatique de vLLM et masquer l'oubli d'une
option de démarrage. Si aucun appel d'outil exploitable n'est observé, vérifiez
`--enable-auto-tool-choice` et `--tool-call-parser` pour le modèle sélectionné. Consultez la
[documentation vLLM sur les appels d'outils](https://docs.vllm.ai/en/latest/features/tool_calling/).
Aucune fonction renvoyée n'est exécutée.

## 3. Enregistrez un profil et liez le fournisseur

Les chemins de répertoires que vous indiquez doivent déjà exister sur la machine
qui exécute le serveur. Le serveur les valide là-bas et ne crée pas les
répertoires indiqués qui manquent : un répertoire vide de secours donnerait à une
session une identité de fournisseur que personne n'a configurée.

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` décide d'où vient l'identité de fournisseur de l'enfant, et les deux
valeurs ne forment pas une chaîne de repli :

- `provider_account_home` : la connexion déjà enregistrée dans les répertoires du
  profil. Olivares AI n'injecte rien et ne lit jamais ce fichier.
- `managed_injection` : un identifiant fourni par le moteur. Avec un fournisseur lié,
  c'est celui de ce fournisseur.

Le raccourci combine la détection, l'enregistrement et la liaison au fournisseur.
Si ni `--config-home` ni `--user-home` n'est fourni, le moteur gère les répertoires
du profil. Sans `--provider`, il choisit le profil qu'une nouvelle session du pilote
utiliserait ; avec `--provider`, il crée un profil avec ses propres répertoires :

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

Installez l’outil dans **Outils d’IA** avant d’utiliser ce raccourci. Il ne vous
connecte pas à votre compte fournisseur.

Pour lier (ou relier) plus tard :

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

Le moteur refuse un identifiant que le pilote du profil ne peut pas lire. Une clé
OpenAI sur un profil Claude est un refus qui nomme les deux, au moment de la liaison
puis de nouveau au lancement — pas une session qui échoue au milieu d'une poignée de
main.

| Type de fournisseur | Pilotes qui le lisent | Avec une `base_url` personnalisée |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build fonctionne uniquement avec sa propre connexion. Il ne peut pas utiliser une clé de **Fournisseurs** : la clé reste sur le serveur et les requêtes de Grok Build ne passent pas par le serveur. Utilisez OpenCode avec une clé `xai` à l’adresse propre de xAI, ou connectez Grok Build dans **Outils d’IA**. Dans cette version, aucun outil ne fonctionne avec une clé `xai` dotée d’une `base_url` personnalisée.

Pour `anthropic`, `openai` et `xai`, OpenCode accepte uniquement le point de terminaison du fournisseur : laissez `base_url` vide. Utilisez `codex` pour une passerelle `openai_compatible` ; utilisez `codex` ou `opencode` pour `ollama` et pour un serveur local `openai_compatible` dont la `base_url` est en `http` simple sur une adresse de bouclage ou privée, comme `http://127.0.0.1:8080/v1` (vLLM, llama.cpp). La `base_url` inclut `/v1`.

Antigravity, l'outil de Google, utilise une clé de fournisseur `gemini` à l'adresse d'API
de Google elle-même ; il n'accepte aucun point de terminaison personnalisé. Installez-le
sous **Outils d’IA** ou avec `olivares tool install antigravity` : il provient de
l'ACP Registry, tel que Google le publie. Avec sa propre connexion, il propose un compte
Google (`--method oauth-personal`, par défaut), Gemini Enterprise sur Google Cloud
(`oauth-business`) et Vertex AI / Agent Platform (`agent-platform`). Les deux méthodes Google Cloud demandent aussi `--gcp-project <project>`
et `--gcp-location <region>` (par exemple `us-central1` ou `global`). Une fois la connexion
faite par le lien qu'il affiche, `olivares tool login antigravity --account <name>` demande
l'URL de redirection de la barre d'adresse de votre navigateur.

Gemini CLI utilise lui aussi une clé de fournisseur `gemini` à l'adresse d'API propre à Google ;
il n'accepte aucun point de terminaison personnalisé. Installez-le sous **Outils d’IA** ou avec
`olivares tool install gemini`. L'archive portable officielle nécessite Node.js 20 ou ultérieur
sur l'hôte du moteur. Commencez par une clé d'API. Depuis le 18 juin 2026, Gemini CLI fonctionne avec une clé d'API Gemini payante ou avec un compte Gemini Code Assist Standard ou Enterprise ; les comptes Google personnels gratuits, Google AI Pro et Google AI Ultra ne fonctionnent plus. Pour un compte Google Code Assist, créez un profil Gemini et utilisez `olivares tool login gemini --account <name>` ; chaque profil a son propre répertoire d'authentification `.gemini` natif. Les profils à clé d'API refusent les réglages Google, Vertex ou passerelle natifs en conflit plutôt que de sélectionner une autre identité.

## 4. Lancez la première session

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp deny
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--provider-profile` sélectionne explicitement un profil. Lorsque les lancements
avec profil sont activés, son omission laisse le moteur résoudre un profil pour
Claude Code, l'outil par défaut : il réutilise ou crée un profil pour la connexion
propre à l'outil ou, à défaut, pour un enregistrement de fournisseur compatible.
Cela nécessite `sessions:profile:write` ; sans cette permission, sélectionnez un
profil explicitement. Les refus lors de la résolution du profil et du lancement
restent applicables.

Depuis la console, le même chemin est **Prise en main → Agents et première session**,
ou **Sessions → Nouvelle session**.

## Rotation et révocation

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # rescelle sur place
olivares provider rm prv_01J8ABCDEF --yes               # irréversible
```

La rotation remplace la valeur sous la même référence, donc tous les profils liés
continuent de fonctionner et le **prochain** lancement utilise la nouvelle clé. Une
session déjà en cours garde l'identifiant avec lequel elle a démarré. Le test de
connexion précédent est effacé : un verdict mesuré sur un identifiant qui n'existe plus
ne prouve rien sur celui qui le remplace.

La révocation détruit la valeur scellée et refuse **en le nommant** tout lancement
futur. L'enregistrement et les liaisons sont conservés exprès : un profil qui cesserait
silencieusement de nommer quoi que ce soit se lirait comme un profil que personne n'a
configuré. Révoquer ici ne révoque pas la clé chez le fournisseur ; faites-le dans sa
propre console.

## Un runtime de modèle local sur le serveur Olivares AI

Sur le serveur Olivares AI (l'appliance, SELinux en mode enforcing), une session liée à un fournisseur sur une adresse de bouclage ne peut l'atteindre que sur un port que la politique étiquette pour les runtimes de modèles locaux : 11434 (Ollama), 1234 (LM Studio), 8000 (vLLM) et 8080 (`llama-server` de llama.cpp). Pour un runtime sur un autre port, étiquetez-le une fois, en root :

```bash
semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
# If the base policy already labels that port (semanage port -l | grep -w 11435), modify it instead:
semanage port -m -t olivares_model_runtime_port_t -p tcp 11435
```

Tant que ce n'est pas fait, la session ne démarre pas, et son erreur nomme cette commande.

## Ce que le moteur refuse, et pourquoi

| Vous voyez | Cela veut dire |
|---|---|
| `provider credentials cannot be stored on this deployment` | Aucun coffre scellé n'est câblé. Le moteur refuse de stocker une clé plutôt que d'en stocker une qu'il ne peut pas protéger. |
| `the provider connection test is not available` | Aucune sonde n'est câblée. **Le lancement n'est pas affecté.** |
| `a … credential is not readable by driver …` | Le type et le pilote ne correspondent pas. Voir le tableau ci-dessus. |
| `the provider this profile is bound to is revoked` | Liez un fournisseur actif. |
| `this launch has two endpoints` | La passerelle d'inférence du déploiement et le `base_url` propre du fournisseur s'appliquent tous les deux. Retirez-en un ; le moteur ne choisit pas. |
| `the registered provider credential could not be opened` | Le lancement est refusé. **Il ne retombe pas sur un identifiant de l'hôte** : cela ferait tourner votre session sur un compte que vous n'avez pas choisi. |

## Les variables d'environnement, et où elles s'appliquent encore

Pour les profils Claude avec `managed_injection` qui ne désignent aucun fournisseur,
`OLIVARES_SESSION_RUNTIME_WIF` ou `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` fournit
l’identifiant d’inférence de l’hôte. Un profil lié à un fournisseur utilise son
identifiant ; en cas d’échec, le lancement est refusé sans repli vers celui de l’hôte.
Un profil avec `provider_account_home` utilise la connexion autorisée de l’outil
et n’a besoin d’aucune des deux variables.

## Voir aussi

- [Fournisseurs et outils](/reference/providers-and-tools/)
- [Exploiter une session fournisseur](/fr/how-to/operate-provider-sessions/)
- [Votre première heure](/fr/how-to/first-hour/)
- [Référence de la CLI](/fr/reference/cli/)
