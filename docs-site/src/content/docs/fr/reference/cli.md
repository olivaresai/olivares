---
title: "Référence CLI : olivares"
description: "Sous-commandes et drapeaux vérifiés du binaire unique olivares, y compris les options de serve sécurisées par défaut."
---

:::note[Olivares AI Business]
L’export d’audit (`GET /v1/audit/export`, `olivares audit export`), les archives en répertoire et la vérification d’archives externes nécessitent Olivares AI Business. Chaque édition conserve le registre signé, sa lecture, `olivares dr backup` et la vérification de votre propre registre (`olivares audit verify`, `GET /v1/audit/verify`) ; les routes et commandes de preuve qui nécessitent Olivares AI Business renvoient HTTP 501 ou le code de sortie 9 dans les autres éditions. Le transfert d’audit et les transferts DDIL contenant des segments d’audit nécessitent aussi Olivares AI Business.
:::

:::note[Éditions et approbations (0.1)]
Olivares AI Community conserve le moteur d’approbation, le minimum de deux personnes distinctes pour les actions CRITICAL, le double contrôle du kill-switch et les politiques qui imposent la revue d’une action. Les politiques d’approbation qui modifient le niveau de risque ou le nombre d’approbations, ainsi que l’accès d’urgence break-glass, font partie de la base Olivares AI Business. Les politiques stockées qui augmentent le niveau de risque ou le nombre d’approbations continuent de s’appliquer ; les politiques d’abaissement stockées et les accès d’urgence restent lisibles et exportables, mais ne peuvent ni abaisser les valeurs par défaut de Olivares AI Community ni autoriser un accès d’urgence.
`olivares governance breakglass` — Olivares AI Business.
:::

L’exécution red team, la création de budgets et l’analyse FinOps nécessitent Olivares AI Business. Olivares AI Community continue d’appliquer les budgets enregistrés lorsque FinOps est actif et permet de les lire et de les supprimer. Les évaluations et l’exécution en sandbox font partie d’Olivares AI Engineer et Olivares AI Business. La gestion des serveurs MCP (`olivares mcp`), les dossiers réseau (`olivares netfolder`) et la gestion des fichiers de politique (`olivares codex managed-config`, `olivares grok managed-config`) requièrent aussi Olivares AI Engineer (code de sortie 9 sur Olivares AI Community).

Olivares AI est livré sous la forme d'un unique binaire Go statique nommé `olivares`. Le même artefact est le moteur, l'interface web embarquée (servie depuis la même origine que l'API) et le collecteur de périphérie — le rôle est sélectionné par la sous-commande que vous exécutez. Cette page documente la surface de commandes du build communautaire (AGPL). Les sections ci-dessous expliquent les commandes que vous rencontrerez d'abord ; la [Référence complète des commandes](#complete-command-reference) à la fin est générée à partir du binaire et couvre chaque commande de ce build. La surface bouge encore (voir [Stabilité](#stability) à la fin).

Pour savoir comment obtenir et exécuter le binaire, voir [Auto-hébergement](/fr/how-to/self-hosting/). Pour la configuration qui vit dans les variables d'environnement plutôt que dans les drapeaux, voir [Configuration](/fr/reference/configuration/).

## Recettes pour la première semaine

Chaque bloc fait depuis un terminal ce que fait une page de la console, dans l'ordre où une nouvelle installation en a besoin. Ils ont été exécutés dans cet ordre sur une installation neuve de la 0.6. `$DATA` est le répertoire de données (`~/.local/share/olivares` par défaut) et `$TENANT` la ligne `TENANT` de `olivares auth status`. Les secrets viennent de fichiers ou de l'entrée standard, jamais de flags. [Les recettes de la CLI par résultat](https://github.com/olivaresai/olivares/blob/main/docs/CLI-RECIPES-BY-OUTCOME.md) montrent ce qu'affiche chaque commande.

```sh
# Démarrer le moteur, puis créer le premier administrateur sans navigateur (console : page de configuration initiale).
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
olivares auth bootstrap --server https://127.0.0.1:8443 --ca-cert $DATA/tls.crt --setup-token-file ./setup.token --email emma.carter@larkspur.example --password-file ./admin.pw --save-context

# Connecter la CLI (console : page de connexion). Sur l'hôte du moteur, `olivares login` seul pose les questions.
olivares login --server https://127.0.0.1:8443 --ca-cert $DATA/tls.crt --email emma.carter@larkspur.example --password-file - < admin.pw
olivares auth status

# Installer un outil d'IA et s'y connecter (console : Outils d’IA).
olivares tool ls -o json
olivares tool install claude
olivares tool login claude

# Ajouter une personne avec un rôle (console : Identité et accès, Inviter des personnes).
olivares users create --email olivia.hayes@larkspur.example --display-name "Olivia Hayes" --password-file ./ann.pw --member-of $TENANT --role editor
olivares members ls -o json
olivares members invites ls

# Tenir un coffre-fort personnel (console : Coffre-fort).
olivares vault put bank --username olivia.hayes --url https://bank.example --generate
olivares vault get bank --field username

# Ajouter un serveur MCP, puis l'activer (console : Extensions, Serveurs MCP).
olivares mcp add files -- npx -y @modelcontextprotocol/server-filesystem /srv/projects/platform-api
olivares mcp enable files
olivares mcp ls -o json

# Sauvegarder, tester le bundle et restaurer dans un répertoire de données, moteur arrêté (console : Sauvegardes).
olivares dr backup --data-dir $DATA --out /srv/backups/first.drbundle --passphrase-file ./dr.pass
olivares dr verify --in /srv/backups/first.drbundle --passphrase-file ./dr.pass
olivares dr restore --in /srv/backups/first.drbundle --data-dir /srv/olivares-restored --passphrase-file ./dr.pass

# Mettre à jour : lire le plan, puis l'appliquer (console : Mises à jour).
olivares upgrade --check -o json
olivares upgrade --yes

# Contrôler l'hôte (pas de page dans la console).
olivares doctor
```

| Quand | Sortie | Remède |
| --- | --- | --- |
| Une commande est lancée avant toute connexion | `2` | `olivares login`. |
| Le token de configuration est réutilisé, ou un mot de passe est faux | `3` | Connectez-vous avec `olivares login` ; tant qu'aucun administrateur n'existe, `olivares first-boot --new-token` crée un nouveau token (sur une installation par paquet, `sudo olivares first-boot --data-dir /var/lib/olivares --new-token`). |
| `tool install` nomme un outil qu'il ne peut pas installer | `1` | Utilisez l'un des noms que l'erreur énumère. |
| `tool login` se termine sans le code de la page de connexion | `2` | Relancez-le et collez le code. |
| `users create` nomme une adresse e-mail qui a déjà un compte | `5` | `olivares members grant --user <id> --role <role>`. |
| `vault get` nomme un élément qui n'existe pas | `4` | `olivares vault ls`. |
| Un serveur MCP ne démarre pas (`olivares mcp` demande Olivares AI Engineer ; se termine avec `9` sur Community) | `1` | Il reste désactivé ; corrigez sa commande, puis `olivares mcp test <name>`. |
| `dr backup`, `dr verify` ou `dr restore` ne peut pas écrire dans le ledger, n'a pas de passphrase ou trouve un bundle non sûr | `1` | Moteur en marche, connectez-vous avec le compte qui lance `dr backup` (avec `sudo`, lancez `sudo olivares login` en tant que superadmin, ou passez `--token-file` avec le token d'un superadmin) ; passez `--passphrase-file` ; remplacer un estate existant demande aussi `--operator` et `--reason`. |
| `dr backup` trouve dans le répertoire de données un fichier ou un dossier qu'aucune version du serveur ne déclare | `7` | Le bundle est écrit sans lui et la commande nomme chaque chemin. Sortez-le du répertoire de données, ou gardez-en une copie avec le bundle. `dr verify` et `dr drill --from` de ce bundle se terminent aussi avec `7`. |
| `dr backup` reçoit un identifiant que le moteur refuse pour cela (la connexion ou le token d'un owner ou d'un administrateur) | `3` | Connectez-vous en tant que superadmin (`sudo olivares login`), passez `--token-file` avec le token d'un superadmin, ou lancez-le avec le compte du service. Il s'arrête avant de lire quoi que ce soit. |
| `dr restore` s'arrête avant d'écrire quoi que ce soit : un dossier hors du répertoire de données qu'il ne peut pas créer ou écrire, un label que seul root peut donner, un système de fichiers sans place pour ce qui doit y arriver, ou un dossier ou le répertoire de données sous un point de montage où rien n'est monté | `5` | Lancez les commandes qu'il affiche, libérez de la place ou montez le disque qu'il nomme, ou restaurez les dossiers sous un autre répertoire avec `--files-root <directory>` ; puis relancez-le. Le répertoire de données est comme il était. |
| `doctor` ne peut pas mesurer un contrôle obligatoire | `2` | Démarrez le moteur, ou passez `--data-dir` si le répertoire de données n'est pas celui par défaut (sur une installation par paquet, lancez `sudo olivares doctor`). |

## Sessions dans un pipeline

Un pipeline peut exécuter un prompt jusqu'au bout et recevoir un seul document JSON :

```sh
olivares session start /srv/project "run the tests" --wait --json --timeout 10m --cost-cap-micro-usd 500000
olivares session start "review the code" --repository https://github.com/example/project.git --repository-ref main --wait --json --timeout 10m
```

Avec `--repository`, l'argument positionnel facultatif est le prompt. Le moteur récupère cette branche, ce tag ou ce commit par HTTPS dans un nouveau répertoire de session. Aucun dossier n'a besoin d'exister avant sur le runner ou sur le moteur. Cette voie n'utilise pas d'identifiants Git de l'environnement : l'URL doit être accessible sans authentification et ne doit contenir ni identifiants, ni requête, ni fragment. Les redirections, les transports locaux et les sous-modules sont désactivés. Le checkout passe quand même les contrôles de la configuration de projet de la session avant le démarrage de l'outil.

`--wait` supprime l'enregistrement de lancement et la sortie en continu. Son résultat contient `run_ref`, `state`, `last_message`, `input_tokens`, `output_tokens` et `cost_micro_usd`. Un usage inconnu est le `null` de JSON, jamais l'affirmation que rien n'a été dépensé. Une attente d'approbation porte aussi `approval_ref`. Un tour terminé arrête sa session ; une attente d'approbation garde la session pour qu'une personne puisse répondre.

| Sortie | État | Signification |
| --- | --- | --- |
| 0 | `finished` | Le tour est terminé et la session s'est arrêtée. |
| 10 | `failed` | L'outil ou le tour a échoué. |
| 11 | `waiting_approval` | Une personne doit approuver le lancement ou l'action de l'outil. |
| 12 | `timed_out` | L'échéance demandée pour l'exécution a mis fin au processus. |
| 13 | `cost_cap` | La dépense rapportée a atteint le plafond de l'exécution. |
| 14 | `limited` ou `stopped` | Une autre limite de l'outil, un plafond du modèle de session ou un arrêt a mis fin à l'exécution. |

Les autres erreurs de requête, d'authentification et de réseau gardent les codes de sortie généraux de la CLI. Une exécution plafonnée dont les tokens rapportés n'ont pas de prix connu s'arrête avec la sortie 8 (`cost_unavailable`), au lieu de traiter une dépense inconnue comme gratuite.

Un `--timeout` explicite avec `--wait` fixe dans le moteur une échéance positive de 30 jours au plus ; les attentes d'approbation et la récupération du dépôt consomment ce temps. Sans `--wait`, `--timeout` garde son sens pour la requête HTTP. Un modèle de session peut raccourcir l'échéance. `--cost-cap-micro-usd` est un plafond appliqué par le moteur, en millionièmes de dollar américain, y compris sur un moteur Olivares AI Community ; zéro signifie que l'appelant ne fixe pas de plafond. Le plafond et l'échéance absolue survivent à l'arrêt et à la reprise de la session et au redémarrage du moteur. Un plafond épuisé ou une échéance passée refuse la reprise. Les rapports de coût du fournisseur peuvent arriver après la dépense ; le plafond arrête donc la suite du travail quand le coût rapporté l'atteint, sans pouvoir annuler ce qui est déjà dépensé. Utilisez aussi une échéance pour borner un outil qui ne rapporte plus rien.

## Aperçu

```
olivares <subcommand> [flags]
```

La commande racine trie ses sous-commandes dans les sections qu'affiche
`olivares --help` : configuration initiale et configuration, exploitation,
gouvernance, observation et diagnostic, sécurité, puis release et mise à niveau.

Les sections suivantes expliquent les commandes que vous rencontrerez d'abord — ce
qu'elles font à votre installation et ce qu'il est sûr d'exposer —, ce qu'un tableau
ne peut pas transmettre. Pour la liste exhaustive, la
[Référence complète des commandes](#complete-command-reference) à la fin de cette page
est **générée à partir du binaire** et couvre chaque commande du build avec ses
drapeaux, ses codes de sortie et son contrat de sortie. Le générateur parcourt l'arbre
de commandes du binaire communautaire (`TestCLIRefDump`) et écrit ce parcours dans la
région marquée. Le gate de push et la CI exécutent cette vérification via
`lint:public-counts`, qui invoque `scripts/check-cli-ref-docs.sh` : il redérive les
drapeaux, les valeurs par défaut, les codes de sortie et les contrats de sortie à
partir du binaire et échoue lorsque cette page ou l'une des six copies localisées
diverge. Une vérification distincte, `lint:cli-coverage`, vérifie seulement que les
noms de commandes déclarés dans la source sont mentionnés quelque part dans cette
référence ; elle ne redérive pas les drapeaux. Les noms de commandes, les noms de
drapeaux, les textes d'aide, les valeurs par défaut et les significations des codes
de sortie dans la région générée sont les chaînes anglaises originales du binaire —
y compris sur les copies localisées de cette page, où ce bloc n'est pas une
traduction humaine. Lorsque le binaire déployé et cette page divergent,
`olivares <subcommand> --help` sur ce binaire fait foi.

:::note[Binaire unique, plusieurs rôles]
Il n'y a pas de téléchargement « serveur » et « agent » séparés. `olivares serve` est le moteur ; `olivares collector` est le collecteur du plan de données pour la topologie distribuée. Tous deux chargent les mêmes connecteurs de source de la même manière — seul l'endroit où vont les observations diffère. Voir [Architecture](/fr/explanation/architecture/overview/).
:::

## olivares version

Affiche la version et l'édition, le commit, la date de build, l'OS/arch et la version du runtime Go sur la sortie standard. Le build Community affiche Community. Le build d'Olivares AI Engineer et Business affiche l'édition que nomme la licence de cet hôte et l'état de cette licence, tels que `olivares license status` les rapporte hors ligne : par exemple `Engineer, license valid`, `Business, license expired` ou, sans licence, `Community, license none`. Si le compte qui l'exécute ne peut pas lire la licence, il affiche `Olivares AI Engineer or Olivares AI Business (its license is not readable here), license unknown` : exécutez-le avec `sudo` pour savoir laquelle. `olivares --version` affiche la même édition.

```sh
olivares version
```

La chaîne de version est injectée au moment du build. Un build issu d'un arbre de travail qui n'a pas été produit par une release taguée rapporte une version de développement (par exemple `dev`), donc ne traitez pas la chaîne de version comme une garantie de provenance — vérifiez plutôt les releases avec les artefacts signés. Voir [Vérifier une release](/fr/how-to/verify-a-release/).

## olivares serve

Exécute le moteur : le serveur HTTP (API REST plus l'interface web embarquée sur la même origine) et le serveur gRPC. **TLS est activé par défaut**, les écouteurs se lient à **toutes les interfaces par défaut**, et il n'y a **aucun identifiant par défaut**.

```sh
olivares serve [flags]
```

### Valeurs par défaut sécurisées

Ce sont des propriétés de `serve`, pas des options à activer :

- **TLS est activé par défaut.** Si aucun certificat n'est fourni, le moteur génère un certificat auto-signé dans le répertoire de données et journalise à la fois l'empreinte SHA-256 du certificat et, sous `pin_sha256`, le pin SPKI du certificat feuille ; les clients approuvent le certificat ou passent cette valeur `pin_sha256` à `--pin-sha256`. Ce sont deux condensats différents d'octets différents — l'empreinte du certificat n'est PAS un pin. Le serveur gRPC échoue en mode fermé (fail closed) : hors `--insecure`, il ne démarrera pas en texte clair.
- **Toutes les interfaces par défaut.** Les écouteurs HTTP et gRPC se lient par défaut au joker — `--listen :8443` et `--grpc-listen :8444`, c'est-à-dire `0.0.0.0` et, lorsque le noyau a IPv6, `::` — parce que la console est un serveur ; `quickstart` partage ce défaut. Le changement délibéré consiste à la restreindre à cet hôte : `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`, ou `OLIVARES_BIND=127.0.0.1` pour la pile Compose. Les garde-fous ne bougent pas avec la liaison : TLS reste activé, la première configuration reste derrière le jeton à usage unique, `--insecure` est toujours refusé hors de l'hôte sauf si `--insecure-allow-public-bind` déclare une terminaison TLS en amont, et `--seed-demo` reste réservé à la boucle locale.
- **Aucun identifiant par défaut.** Sur une installation neuve sans utilisateurs, le moteur émet un **jeton de configuration à usage unique** (préfixe `olst_`) et l'affiche sur la **sortie standard uniquement** (jamais dans les journaux). Vous créez le premier administrateur en envoyant ce jeton à l'endpoint de configuration, puis vous vous connectez. Voir [Configuration au premier démarrage](#configuration-au-premier-démarrage).

### Drapeaux

Tous les drapeaux acceptés par `serve`, avec leur type et leur valeur par défaut,
figurent sous [`olivares serve`](#command-olivares-serve) dans la référence générée
ci-dessous. Cette section ne couvre que les quatre qui modifient ce que l'installation
expose : `--listen` et `--grpc-listen` (où elle se lie), `--insecure` (si le transport
est chiffré) et `--seed-demo` (si les données sont réelles).

Le stockage par défaut est SQLite (pur-Go, mono-nœud, adapté aux installations en environnement isolé). Sélectionner `postgres` est ce que vous faites pour les déploiements multi-tenant ou à montée en charge, où la sécurité au niveau des lignes (row-level security) assure le filet de sécurité par tenant. Voir [Configuration](/fr/reference/configuration/) et [Auto-hébergement](/fr/how-to/self-hosting/).

:::caution[`--insecure` est réservé au développement localhost]
`--insecure` sert HTTP et gRPC en texte clair. Les jetons bearer transitent en clair sur un transport en texte clair, donc n'utilisez jamais ce drapeau sur une adresse joignable au-delà de l'hôte local. Hors `--insecure`, le serveur gRPC refuse de démarrer sans TLS plutôt que de se rétrograder silencieusement. La seule exception est un conteneur que seul un proxy qui termine TLS peut joindre : définissez-y `OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true` ([Le proxy s'exécute dans un conteneur](/fr/how-to/docker-deployment/#le-proxy-sexécute-dans-un-conteneur)).
:::

### `--seed-demo` est réservé à la démo et refuse la non-boucle-locale

`--seed-demo` provisionne un parc **synthétique et fabriqué** avec un administrateur de démo dont le mot de passe est **public** (il vit dans l'arbre des sources). Il existe uniquement pour faire afficher l'interface web et les tests de bout en bout contre des données ayant la forme du réel.

Parce que l'identifiant de démo est public, `serve` **refuse de démarrer avec `--seed-demo` sur toute liaison non-boucle-locale** et se termine sur une erreur vous invitant à vous lier à `127.0.0.1` ou à exécuter une vraie installation sans le drapeau. Traitez `--seed-demo` comme jetable : utilisez un répertoire de données jetable, et ne le pointez jamais vers des données qui vous importent.

:::danger[N'exécutez jamais `--seed-demo` comme vraie installation]
L'administrateur de démo a un mot de passe publiquement connu. Une vraie installation, c'est `serve` **sans** `--seed-demo`, où le moteur émet un jeton de configuration à usage unique et où vous créez votre propre administrateur. Ne mélangez pas les deux : un répertoire de données de démo n'est pas un répertoire de données de production.
:::

### Configuration au premier démarrage

Au premier démarrage d'une installation qui n'a aucun utilisateur, `serve` affiche un bloc sur la sortie standard contenant le jeton de configuration à usage unique (préfixe `olst_`) et la requête dont vous avez besoin pour amorcer le premier administrateur. Le flux est :

1. Lisez le jeton `olst_` depuis la sortie standard du moteur (avec le déploiement en conteneur, lisez-le depuis les journaux du conteneur), ou choisissez-le avant le premier démarrage avec `OLIVARES_SETUP_TOKEN`.
2. Créez le premier administrateur en envoyant le jeton, un e-mail et un mot de passe à l'endpoint de configuration (`POST /v1/setup`).
3. Connectez-vous (`POST /v1/auth/login`) pour obtenir un jeton de session (préfixe `olvs_`).

Le jeton de configuration est affiché une seule fois et est à usage unique ; une fois qu'un utilisateur existe, aucun jeton n'est émis. Olivares AI utilise des jetons bearer **opaques** (pas des JWT) ; les clés d'API portent le préfixe `olvk_`. Pour le contrat d'authentification complet et les règles de résolution de tenant, voir le [Modèle de sécurité](/fr/explanation/security/security-model/) et la [Référence de l'API](/reference/api/).

### Le lancer

```sh
# Build, puis exécution (il n'y a pas de cible "task serve" / "task run").
task build
./bin/olivares serve
# Lisez le jeton de configuration olst_ à usage unique sur la sortie standard de ce processus.
```

Ou exécutez le déploiement en conteneur et lisez le jeton de configuration depuis les journaux ; voir [Auto-hébergement](/fr/how-to/self-hosting/).

## olivares collector

Exécute le binaire comme un **collecteur de périphérie** pour la topologie distribuée. Un collecteur charge localement les connecteurs de source nommés dans votre configuration de sources et **pousse** leurs observations vers un cœur distant via gRPC. Il n'ouvre **aucun écouteur entrant** — le collecteur est le plan de données sécurisé par défaut : il compose vers l'extérieur, il n'accepte pas de connexions.

Le collecteur est une fonctionnalité Olivares AI Business. Une version Olivares AI Community masque la commande et répond avec le code de sortie 9.

```sh
olivares collector --core-addr host:port [flags]
```

Le collecteur s'authentifie auprès du cœur sur deux couches : un jeton bearer portant un principal d'ingestion, et — lorsque le cœur impose le TLS mutuel — un certificat client de collecteur. C'est ainsi que le plan de données s'exécute sur l'infrastructure du client tandis qu'un cœur central agrège : un collecteur en panne ne se trouve jamais dans le chemin de données d'un agent.

:::note[Quelles sources un collecteur charge]
`serve` et `collector` câblent tous deux leurs connecteurs de source à partir de la même configuration, lue depuis l'environnement avant le démarrage du runtime. Une source non configurée ou vide avertit honnêtement plutôt que de faire échouer le processus. La configuration des sources est traitée dans [Connecter une source](/fr/how-to/connect-a-source/) et [Connecter Claude Code](/fr/how-to/connect-claude-code/) ; le mécanisme de configuration est dans [Configuration](/fr/reference/configuration/).
:::

La sous-commande collector est le **mécanisme** du chemin distribué. Le packaging qui l'entoure (une flotte de collecteurs, des charts signés, des images OCI) fait partie de l'histoire du déploiement plutôt que de cette page CLI — voir [Architecture](/fr/explanation/architecture/overview/) et [Auto-hébergement](/fr/how-to/self-hosting/).

## olivares openapi

Affiche le document OpenAPI 3.1 du moteur sur la sortie standard, sans avoir besoin d'un serveur en cours d'exécution.

```sh
olivares openapi > openapi.json            # stable contract: the core and the stable module operations
olivares openapi --beta > openapi.beta.json  # beta module-route document
```

Par défaut, la commande émet le même contrat que le moteur sert sur
`GET /openapi.json` (les chemins stables du cœur et les opérations de module qui sont stables), indenté de façon déterministe
pour que la sortie produise des diffs propres ; c'est la source de vérité pour la
[Référence de l'API](/reference/api/) rendue et pour la génération de code typé du
client web. `--beta` émet le document **bêta** des routes de module
(les routes de module qui ne sont pas stables, `/v1/m/<ns>/…`, servi sur `GET /openapi.beta.json`, rendu dans la
[référence des routes de module](/reference/api-beta/)), reflété à partir des routes
enregistrées par les modules, dont les formes au niveau des champs restent exprimées
comme des interfaces typées (voir aussi l'[Aperçu des modules](/fr/reference/modules/overview/)).

:::note[La référence générée reste en anglais]
Le bloc technique suivant, marqueurs compris, est régénéré depuis le même dump du binaire
que la page anglaise, et le gate le compare à chaque push. Les noms de commandes, les
descriptions d'aide, les flags, les codes de sortie et les contrats de sortie restent
volontairement en anglais : ce sont exactement les chaînes qu'émet le binaire, pas une
traduction humaine. Le guide éditorial qui les entoure est localisé.
:::

<!-- BEGIN GENERATED olivares-cli-reference -->
<!-- Generated from the olivares command tree by `bash scripts/check-cli-ref-docs.sh --write`.
     Do not edit inside this region: the push gate compares it against the binary. -->

## Complete command reference

This section is generated from the command tree of the community (AGPL) build of the `olivares` binary at this commit. It covers 468 command nodes: the root command and 467 subcommands, of which 83 are groups that carry subcommands and 32 are hidden diagnostics, together with the 2566 flags they declare. It is regenerated from the binary rather than kept by hand, so a command or flag added without a documentation change fails the push gate.

Nothing here is a stability promise: see [Stability](#stability) below for what may still change.

### Exit codes

Every command in the tree exits with one of these codes. Scripts and CI pipelines branch on them, so an existing code is never renumbered, only appended to.

| Code | Name | Meaning |
|---|---|---|
| `0` | `OK` | the command succeeded. From `activate` it means that the license is in place on this server: when the licensed build still has to follow (a restart, or a package channel that does not give it yet), the output names the next step. |
| `1` | `Err` | generic failure with no more specific classification. |
| `2` | `Usage` | the invocation itself is wrong (unknown flag, bad arguments). |
| `3` | `Auth` | the server rejected the caller (401/403). |
| `4` | `NotFound` | the addressed entity does not exist (404). |
| `5` | `Conflict` | the request contradicts current state (409). |
| `6` | `Server` | a required server, service, or store failed or could not be accessed. `db check --strict` also uses this code when connection or authentication failure prevents a role verdict. Resolve the reported dependency failure before retrying; a proven role refusal uses code 1. |
| `7` | `Degraded` | the command succeeded but reports a degraded condition (`status` when the engine is not fully ok; `security check` on an affected version; `activate` when the activation is stored but its license waits for this server's clock or has already ended at it, or the server keeps another license; `deactivate` when the key is released and the server still uses a license or keeps an add-on on; `license uninstall` when the license is removed and the add-ons it turned on could not be turned off; `dr backup`, `dr verify`, and `dr drill --from` when the data directory or bundle contains undeclared content omitted from the bundle). |
| `8` | `Indeterminate` | the command could not reach a verdict because an input it needs is UNKNOWN, as distinct from a verdict of "fine" (0) or "bad" (7) and from a failure to run (1). `security check` returns it when the build declares no usable version, so no advisory range can be evaluated against it: a clean answer there would be an artifact, not a measurement. A fleet sweep must treat this as "not yet answered", never as "clean". |
| `9` | `Edition` | the capability asked for is a feature of Olivares AI Engineer or Olivares AI Business that this build or its license does not include. It is not a failure of the request or of the engine; the answer names where the capability is described. |
| `10` | `SessionFailed` | SessionFailed is a pipeline turn or session that failed. |
| `11` | `ApprovalRequired` | ApprovalRequired means the session is waiting for a human decision. |
| `12` | `RunTimeout` | RunTimeout means the run reached its requested deadline. |
| `13` | `CostCap` | CostCap means the engine stopped the run at its requested cost ceiling. |
| `14` | `SessionLimit` | SessionLimit means another tool or policy limit stopped the run. |
| `15` | `Refused` | Refused means the engine refused to boot on a configuration or a store that only an operator can change: a store whose core or module schema a newer release wrote, a permanent store-guard refusal (incompatible edition or guard history, invalid bootstrap receipts, divergent control-plane shape or function, broken or operator-blocked guard gate, receipt conflict, or unsupported PostgreSQL major), a PostgreSQL package upgrade without the --admin-dsn its pre-migration snapshot needs, or an audit signing key that a key transition in the ledger retired. Applies to `serve` and commands that start the engine's store, such as `audit` (excluding `audit verify`), `dr`, `eventing`, `admin`, `keys`, `secrets`, `sources`, `superadmin`, `support`, and `ddil import`. Starting the same binary again fails the same way, so the systemd unit does not restart `serve` on it; after fixing the cause, start the unit explicitly. |

### Flags every command accepts

`-h`, `--help` prints the command's own help and exits `0`. The flags below are declared on the root command and inherited by every command in the tree.

| Flag | Type | Default | Description |
|---|---|---|---|
| `-o`, `--output` | `string` | `text` | **inherited**. global output format: text or json (report commands keep json unless -o is given) |

Command groups declare further flags that their own subcommands inherit. A flag marked **inherited** in any table below is declared there and taken by everything under it, so it is listed once, at the command that declares it, rather than repeated on each of its subcommands.

### Command index

All 468 commands, in alphabetical order.

| Command | Summary |
|---|---|
| [`olivares`](#command-olivares) | Olivares AI: one AI server for several people |
| `olivares __cpu-floor` | internal: start the container image's init on a processor of its level _(hidden)_ |
| `olivares __extract` | internal: extract text from a rich document on stdin (sandboxed re-exec target) _(hidden)_ |
| `olivares __man` | internal: write the man pages of every visible command into DIR _(hidden)_ |
| `olivares __place-install-manifest` | internal: place the install manifest inside the data directory (package script) _(hidden)_ |
| `olivares __repair-license-owner` | internal: repair root-owned license and activation lock files before service start _(hidden)_ |
| [`olivares account`](#command-olivares-account) | Manage your own account |
| [`olivares account password`](#command-olivares-account-password) | Change your own password and sign out your other sessions |
| [`olivares account show`](#command-olivares-account-show) | Show the account this CLI is signed in as |
| [`olivares activate`](#command-olivares-activate) | Activate a paid edition with one activation key and switch this server in place |
| [`olivares admin`](#command-olivares-admin) | Host-local repairs: a way back for a lost passkey or password, or an unreachable console |
| [`olivares admin address`](#command-olivares-admin-address) | Show the server's address, set its port back or serve its own authority again |
| [`olivares admin password`](#command-olivares-admin-password) | Give a person a one-time password and end their sessions |
| [`olivares admin passwordless`](#command-olivares-admin-passwordless) | List the active accounts that have no password |
| [`olivares admin recover`](#command-olivares-admin-recover) | Remove a person's passkeys and end their sessions so they can add a new passkey |
| [`olivares agent`](#command-olivares-agent) | Expert settings behind sessions: profiles, registered folders, managed settings |
| [`olivares agent deploy`](#command-olivares-agent-deploy) | Find an official CLI on this host and register the profile a session launches under |
| [`olivares agent managed-settings`](#command-olivares-agent-managed-settings) | Render the Claude Code managed-settings.json that enforces policy on operated sessions (PEP hook) |
| [`olivares agent profile`](#command-olivares-agent-profile) | Register and inspect provider profiles (which home an official CLI runs under) |
| [`olivares agent profile create`](#command-olivares-agent-profile-create) | Register a provider profile on this node |
| [`olivares agent profile get`](#command-olivares-agent-profile-get) | Show one provider profile |
| [`olivares agent profile ls`](#command-olivares-agent-profile-ls) | List the provider profiles this tenant has registered |
| [`olivares agent profile rm`](#command-olivares-agent-profile-rm) | Retire a provider profile for good |
| [`olivares agent profile update`](#command-olivares-agent-profile-update) | Change a profile's label, state, authorization or session policy |
| [`olivares agent quick-command`](#command-olivares-agent-quick-command) | Save prompts under a name, for yourself or for a folder's people |
| [`olivares agent quick-command add`](#command-olivares-agent-quick-command-add) | Save a prompt under a name |
| [`olivares agent quick-command ls`](#command-olivares-agent-quick-command-ls) | List the saved commands |
| [`olivares agent quick-command rm`](#command-olivares-agent-quick-command-rm) | Delete a saved command |
| [`olivares agent quick-command show`](#command-olivares-agent-quick-command-show) | Print the prompt of a saved command |
| [`olivares agent quick-command update`](#command-olivares-agent-quick-command-update) | Change the name or the prompt of a saved command |
| [`olivares agent session`](#command-olivares-agent-session) | Manage the lifecycle of governed provider sessions _(hidden)_ |
| [`olivares agent session attach`](#command-olivares-agent-session-attach) | Stream a live session's I/O (server-sent events) to stdout |
| [`olivares agent session cleanup`](#command-olivares-agent-session-cleanup) | Release a stopped session (mark cleaned) |
| [`olivares agent session create`](#command-olivares-agent-session-create) | Launch a governed Claude Code session |
| [`olivares agent session events`](#command-olivares-agent-session-events) | Show a session's lifecycle ledger |
| [`olivares agent session get`](#command-olivares-agent-session-get) | Show one session |
| [`olivares agent session input`](#command-olivares-agent-session-input) | Send one line or driver text to a live session |
| [`olivares agent session interrupt`](#command-olivares-agent-session-interrupt) | Cancel the active provider turn without stopping the session |
| [`olivares agent session ls`](#command-olivares-agent-session-ls) | List operated sessions |
| [`olivares agent session resume`](#command-olivares-agent-session-resume) | Resume a stopped session |
| [`olivares agent session rm`](#command-olivares-agent-session-rm) | Delete a cleaned session's record |
| [`olivares agent session stop`](#command-olivares-agent-session-stop) | Stop a running session |
| [`olivares agent tool`](#command-olivares-agent-tool) | Install and inventory official provider CLIs (Claude Code, Codex, Grok Build) |
| [`olivares agent tool detect`](#command-olivares-agent-tool-detect) | Report provider CLI executables on this host: managed releases, vendor default paths and PATH |
| [`olivares agent tool install`](#command-olivares-agent-tool-install) | Verify, download, probe and place one signed release of a provider CLI |
| [`olivares agent tool list`](#command-olivares-agent-tool-list) | List installed provider CLI releases under the tools root and re-check their bytes |
| [`olivares agent tool plan`](#command-olivares-agent-tool-plan) | Resolve and verify what install would fetch and where it would place it, without changing anything |
| [`olivares agent workspace`](#command-olivares-agent-workspace) | Manage governed workspaces and their files (browse/read/write/move/delete) |
| [`olivares agent workspace add`](#command-olivares-agent-workspace-add) | Register a host directory as a governed workspace |
| [`olivares agent workspace approve-project-config`](#command-olivares-agent-workspace-approve-project-config) | Approve the SHA-256 of the exact project agent configuration you reviewed |
| [`olivares agent workspace approve-setup`](#command-olivares-agent-workspace-approve-setup) | Approve the SHA-256 of the exact setup command you reviewed |
| [`olivares agent workspace archive`](#command-olivares-agent-workspace-archive) | Download files and folders as one zip (DLP-governed) |
| [`olivares agent workspace files`](#command-olivares-agent-workspace-files) | List one directory level in a workspace |
| [`olivares agent workspace get`](#command-olivares-agent-workspace-get) | Read a file's content to stdout (DLP-governed) |
| [`olivares agent workspace ls`](#command-olivares-agent-workspace-ls) | List registered workspaces |
| [`olivares agent workspace mkdir`](#command-olivares-agent-workspace-mkdir) | Create a directory (and parents) |
| [`olivares agent workspace mv`](#command-olivares-agent-workspace-mv) | Move/rename a path within the workspace |
| [`olivares agent workspace project-config`](#command-olivares-agent-workspace-project-config) | List the folder's repo-resident agent configuration that runs programs or redirects traffic |
| [`olivares agent workspace put`](#command-olivares-agent-workspace-put) | Write a file from --from (a local file or '-' for stdin) |
| [`olivares agent workspace remote`](#command-olivares-agent-workspace-remote) | Show, set or remove a folder's own remote (where its Changes publish) |
| [`olivares agent workspace remote rm`](#command-olivares-agent-workspace-remote-rm) | Remove a folder's remote and destroy its sealed token |
| [`olivares agent workspace remote set`](#command-olivares-agent-workspace-remote-set) | Set a folder's remote and the token the server publishes with |
| [`olivares agent workspace remote show`](#command-olivares-agent-workspace-remote-show) | Show a folder's remote (never its credential) |
| [`olivares agent workspace rename`](#command-olivares-agent-workspace-rename) | Rename a registered folder (its path and files stay as they are) |
| [`olivares agent workspace rm`](#command-olivares-agent-workspace-rm) | Delete a file or (with --recursive) a directory subtree |
| [`olivares agent workspace rm-workspace`](#command-olivares-agent-workspace-rm-workspace) | Deregister a workspace (does NOT delete host files) |
| [`olivares agent workspace setup`](#command-olivares-agent-workspace-setup) | Read or store a folder's setup command (empty --command clears it) |
| [`olivares agent workspace stat`](#command-olivares-agent-workspace-stat) | Show metadata for one path |
| [`olivares airgap`](#command-olivares-airgap) | Offline Air-Gap Kit v1 verification, status, and lifecycle |
| [`olivares airgap bundle`](#command-olivares-airgap-bundle) | Assemble and sign an Air-Gap Kit v1 (requires Olivares AI Enterprise) |
| [`olivares airgap import`](#command-olivares-airgap-import) | Verify and stage an Air-Gap Kit v1 on an air-gapped host (requires Olivares AI Enterprise) |
| [`olivares airgap lease`](#command-olivares-airgap-lease) | Manage hardware-anchored offline leases (requires Olivares AI Enterprise) |
| [`olivares airgap lease install`](#command-olivares-airgap-lease-install) | Verify and install a signed Olivares AI Enterprise offline lease (requires Olivares AI Enterprise) |
| [`olivares airgap lease request`](#command-olivares-airgap-lease-request) | Generate an external-anchored offline lease challenge (requires Olivares AI Enterprise) |
| [`olivares airgap lease status`](#command-olivares-airgap-lease-status) | Inspect offline lease status (requires Olivares AI Enterprise) |
| [`olivares airgap mirror`](#command-olivares-airgap-mirror) | Verify and load OCI images and Helm chart into a private registry (requires Olivares AI Enterprise) |
| [`olivares airgap status`](#command-olivares-airgap-status) | Report air-gap mode, zero-egress fence, and local mirror status |
| [`olivares airgap verify`](#command-olivares-airgap-verify) | Verify an Air-Gap Kit v1 offline without mutating host state |
| [`olivares audit`](#command-olivares-audit) | Read and maintain the signed audit ledger |
| [`olivares audit archive`](#command-olivares-audit-archive) | Export and verify the immutable ledger archive _(hidden)_ |
| [`olivares audit archive export`](#command-olivares-audit-archive-export) | Export a tenant's ledger as verifiable archive segments to a directory |
| [`olivares audit archive verify`](#command-olivares-audit-archive-verify) | Verify an exported archive directory offline (no store, no network) |
| [`olivares audit checkpoint`](#command-olivares-audit-checkpoint) | Write a signed checkpoint (all tenants, or one with --tenant) |
| [`olivares audit export`](#command-olivares-audit-export) | Export a tenant's ledger to a SIEM format (cef\|leef\|syslog\|otlp\|otlp_envelope\|otlp_log_record\|ocsf) _(hidden)_ |
| [`olivares audit key-transition`](#command-olivares-audit-key-transition) | Record the off-box-signed signing-key epoch boundary after `keys rotate` _(hidden)_ |
| [`olivares audit ls`](#command-olivares-audit-ls) | Show the most recent audit events, newest first |
| [`olivares audit recover`](#command-olivares-audit-recover) | Seal a corrupt audit tail and start a governed recovery epoch |
| [`olivares audit tree`](#command-olivares-audit-tree) | Publish signed Merkle checkpoints of the audit ledger |
| [`olivares audit tree checkpoint`](#command-olivares-audit-tree-checkpoint) | Print the signed C2SP checkpoint of a tenant's Merkle tree |
| [`olivares audit tree prove`](#command-olivares-audit-tree-prove) | Prove one event is inside a saved checkpoint (JSON proof on standard output) _(hidden)_ |
| [`olivares audit tree verify`](#command-olivares-audit-tree-verify) | Verify a saved checkpoint, offline, against the ledger or an inclusion proof _(hidden)_ |
| [`olivares audit verify`](#command-olivares-audit-verify) | Verify a tenant's chain and its signed checkpoints |
| [`olivares auth`](#command-olivares-auth) | Sign-in details: status, saved contexts, first-boot setup |
| [`olivares auth bootstrap`](#command-olivares-auth-bootstrap) | Redeem the one-time first-boot token: create the first organization and superadmin |
| [`olivares auth login`](#command-olivares-auth-login) | Sign in to an engine and keep the sign-in for the next commands |
| [`olivares auth logout`](#command-olivares-auth-logout) | Sign out: end the sign-in on the engine and remove it from this computer |
| [`olivares auth os-account`](#command-olivares-auth-os-account) | Bind a product account to an immutable native OS account |
| [`olivares auth os-account begin`](#command-olivares-auth-os-account-begin) | Start as an administrator; the subject completes its own proof |
| [`olivares auth os-account complete`](#command-olivares-auth-os-account-complete) | Prove native account control from the subject's own sign-in |
| [`olivares auth os-account get`](#command-olivares-auth-os-account-get) | Read administrative mapping metadata |
| [`olivares auth os-account revoke`](#command-olivares-auth-os-account-revoke) | Revoke authority and retain the immutable account reservation |
| [`olivares auth sessions`](#command-olivares-auth-sessions) | List your sign-ins and end another one |
| [`olivares auth sessions accept`](#command-olivares-auth-sessions-accept) | Read a one-time pairing link from stdin and save this device's sign-in |
| [`olivares auth sessions end`](#command-olivares-auth-sessions-end) | End one of your other sign-ins |
| [`olivares auth sessions ls`](#command-olivares-auth-sessions-ls) | List your live sign-ins |
| [`olivares auth sessions pair`](#command-olivares-auth-sessions-pair) | Create a one-time sign-in link for another device |
| [`olivares auth status`](#command-olivares-auth-status) | Show the effective CLI identity and authentication context |
| [`olivares auth totp-policy`](#command-olivares-auth-totp-policy) | Read or set the require-TOTP-for-administrators policy (system:admin) |
| [`olivares auth totp-policy get`](#command-olivares-auth-totp-policy-get) | Read the policy |
| [`olivares auth totp-policy set`](#command-olivares-auth-totp-policy-set) | Set the policy |
| [`olivares auth use-context`](#command-olivares-auth-use-context) | Select the current CLI client context |
| [`olivares certificate`](#command-olivares-certificate) | Show or replace the certificate the server serves |
| [`olivares certificate acme`](#command-olivares-certificate-acme) | Have the server obtain and renew its certificate by ACME DNS-01 |
| [`olivares certificate acme remove`](#command-olivares-certificate-acme-remove) | Stop obtaining and renewing by ACME |
| [`olivares certificate acme retire-legacy-token`](#command-olivares-certificate-acme-retire-legacy-token) | List the nodes that read the deployment-wide DNS token, then retire it |
| [`olivares certificate acme set`](#command-olivares-certificate-acme-set) | Save the ACME settings and obtain a certificate now |
| [`olivares certificate acme show`](#command-olivares-certificate-acme-show) | Show what is saved for ACME and how the last attempt went |
| [`olivares certificate replace-authority`](#command-olivares-certificate-replace-authority) | Give the server a new authority and a new key; every device must trust it again |
| [`olivares certificate revert`](#command-olivares-certificate-revert) | Serve the certificate of the server's own authority again |
| [`olivares certificate show`](#command-olivares-certificate-show) | Show the certificate the server serves |
| [`olivares certificate upload`](#command-olivares-certificate-upload) | Serve the company's own certificate |
| [`olivares claude-agents`](#command-olivares-claude-agents) | Read a managed agent session's thread events and answer its tool confirmations |
| [`olivares claude-agents sessions`](#command-olivares-claude-agents-sessions) | Inspect and answer one managed agent session |
| [`olivares claude-agents sessions events`](#command-olivares-claude-agents-sessions-events) | List one managed session's thread events |
| [`olivares claude-agents sessions tool-confirmation`](#command-olivares-claude-agents-sessions-tool-confirmation) | Answer a managed agent's pending tool use (allow or deny) |
| [`olivares claude-hook`](#command-olivares-claude-hook) | Governed PEP hook client: forward a Claude Code hook to the engine and relay the decision (deny-closed) _(hidden)_ |
| [`olivares codex-hook`](#command-olivares-codex-hook) | Governed PEP hook client for Codex: forward a Codex hook to the engine and relay the decision (deny-closed) _(hidden)_ |
| [`olivares commands`](#command-olivares-commands) | Print the full command tree of this binary (diagnostic) _(hidden)_ |
| [`olivares completion`](#command-olivares-completion) | Generate shell autocompletion scripts |
| [`olivares completion bash`](#command-olivares-completion-bash) | Generate bash autocompletion script |
| [`olivares completion fish`](#command-olivares-completion-fish) | Generate fish autocompletion script |
| [`olivares completion powershell`](#command-olivares-completion-powershell) | Generate PowerShell autocompletion script |
| [`olivares completion zsh`](#command-olivares-completion-zsh) | Generate zsh autocompletion script |
| [`olivares config`](#command-olivares-config) | Generate validated engine configuration (the non-interactive setup) |
| [`olivares config effective`](#command-olivares-config-effective) | Print configured OLIVARES_* values with secrets redacted |
| [`olivares config generate`](#command-olivares-config-generate) | Compose a validated /etc/olivares/olivares.env (or k8s snippet) from flags |
| [`olivares config session-idle`](#command-olivares-config-session-idle) | Read or change optional idle session stops |
| [`olivares config session-idle get`](#command-olivares-config-session-idle-get) | Read the saved instance idle-stop setting |
| [`olivares config session-idle set`](#command-olivares-config-session-idle-set) | Save the idle-stop window; 0 turns it off |
| [`olivares config tracing`](#command-olivares-config-tracing) | Read or change saved tracing settings without restarting the engine |
| [`olivares config tracing get`](#command-olivares-config-tracing-get) | Read saved and effective tracing choices and environment overrides |
| [`olivares config tracing set`](#command-olivares-config-tracing-set) | Save tracing choices and apply them now |
| [`olivares config validate`](#command-olivares-config-validate) | Validate configured OLIVARES_* environment keys and the files they name |
| [`olivares connector`](#command-olivares-connector) | Scaffold out-of-tree connector projects |
| [`olivares connector init`](#command-olivares-connector-init) | Generate a connector repository from an archetype template |
| [`olivares consoleviews`](#command-olivares-consoleviews) | Manage saved console views (filter and parameter sets) |
| [`olivares consoleviews create`](#command-olivares-consoleviews-create) | Save a new view |
| [`olivares consoleviews get`](#command-olivares-consoleviews-get) | Show one saved view in full |
| [`olivares consoleviews ls`](#command-olivares-consoleviews-ls) | List the views you can see |
| [`olivares consoleviews rm`](#command-olivares-consoleviews-rm) | Delete your own saved view |
| [`olivares consoleviews update`](#command-olivares-consoleviews-update) | Replace the writable fields of your own view |
| [`olivares db`](#command-olivares-db) | Prepare and verify the database before serving (Postgres roles, RLS posture) |
| [`olivares db activate-directory-writer`](#command-olivares-db-activate-directory-writer) | Activate the User authority writer protocol on a stopped store (reopen required) |
| [`olivares db check`](#command-olivares-db-check) | Probe a DSN's role posture and report whether the engine will accept it (read-only) |
| [`olivares db init`](#command-olivares-db-init) | Provision the least-privilege Postgres roles + database idempotently (no psql by hand) |
| [`olivares db pg-service-file`](#command-olivares-db-pg-service-file) | Write a private PostgreSQL service file for the internal client bridge _(hidden)_ |
| [`olivares ddil`](#command-olivares-ddil) | Air-gap DDIL bundles: export, verify and import governance state across a disconnected gap _(hidden)_ |
| [`olivares ddil export`](#command-olivares-ddil-export) | Assemble and sign a DDIL bundle from the local governance store |
| [`olivares ddil import`](#command-olivares-ddil-import) | Verify, reconcile and apply a DDIL courier bundle fail-closed |
| [`olivares ddil keygen`](#command-olivares-ddil-keygen) | Generate an Ed25519 DDIL transport keypair |
| [`olivares ddil verify`](#command-olivares-ddil-verify) | Verify and inspect a DDIL courier bundle without applying it |
| [`olivares deactivate`](#command-olivares-deactivate) | Free this server's activation slot so the key can be used on another server |
| [`olivares doctor`](#command-olivares-doctor) | Check this host's installation and say what to fix |
| [`olivares dr`](#command-olivares-dr) | Disaster recovery: ledger-continuity-safe backup and restore |
| [`olivares dr backup`](#command-olivares-dr-backup) | Write a ledger-continuity-safe DR bundle |
| [`olivares dr drill`](#command-olivares-dr-drill) | Drill synthetic-ledger continuity and print measured RTO |
| [`olivares dr inspect`](#command-olivares-dr-inspect) | Print a DR bundle's manifest (no KEK needed; no secrets shown) |
| [`olivares dr ls`](#command-olivares-dr-ls) | List DR bundles (local, or --offsite for the S3/R2 mirror) |
| [`olivares dr prune`](#command-olivares-dr-prune) | Apply GFS retention to the offsite S3/R2 mirror with its own credential |
| [`olivares dr pull`](#command-olivares-dr-pull) | Download a DR bundle from the offsite S3/R2 target |
| [`olivares dr push`](#command-olivares-dr-push) | Upload an existing DR bundle to the offsite S3/R2 target |
| [`olivares dr restore`](#command-olivares-dr-restore) | Restore a DR bundle and verify ledger continuity (non-zero exit if not safe) |
| [`olivares dr restore-folder`](#command-olivares-dr-restore-folder) | Get one folder's files back from a backup, into a new subfolder of it |
| [`olivares dr restore-status`](#command-olivares-dr-restore-status) | Read the destination's restore controls without opening the engine |
| [`olivares dr status`](#command-olivares-dr-status) | Show the engine's backup schedule, last backup, last restore test and where the copies are |
| [`olivares dr target`](#command-olivares-dr-target) | Register the backup disk the scheduled backups write to |
| [`olivares dr tree-pack`](#command-olivares-dr-tree-pack) | internal: pack the accounts tree of a backup (the engine's child) _(hidden)_ |
| [`olivares dr tree-unpack`](#command-olivares-dr-tree-unpack) | internal: restore the accounts tree of a backup (the engine's child) _(hidden)_ |
| [`olivares dr verify`](#command-olivares-dr-verify) | Test a DR bundle WITHOUT touching the live data dir (the DR drill) |
| [`olivares edition-switch`](#command-olivares-edition-switch) | Verify local activation credentials and switch or refresh the entitled OS package |
| [`olivares enterprise`](#command-enterprise) | Turn off Olivares AI Business add-ons left on in this server's data directory |
| [`olivares enterprise disable`](#command-enterprise-disable) | Turn off Olivares AI Business add-ons in the activation manifest; it turns none on |
| [`olivares exit-codes`](#command-olivares-exit-codes) | What the exit codes of olivares mean _(hidden)_ |
| [`olivares files`](#command-olivares-files) | Convert local documents to Markdown |
| [`olivares files convert`](#command-olivares-files-convert) | Create Markdown beside a document, preserving the original |
| [`olivares first-boot`](#command-olivares-first-boot) | Show this installation's console address and the state of first setup |
| [`olivares firstparty-bins`](#command-olivares-firstparty-bins) | List the first-party connector plugins embedded in this binary (diagnostic) _(hidden)_ |
| [`olivares git`](#command-olivares-git) | Git repositories in your folders: accept one whose configuration can run programs |
| [`olivares git trust`](#command-olivares-git-trust) | Show a Git repository on the server and accept its configuration as it is now |
| [`olivares gitpublish`](#command-olivares-gitpublish) | Publish through governed git targets: push, pull request, merge |
| [`olivares gitpublish intents`](#command-olivares-gitpublish-intents) | Follow, reconcile and close publication requests |
| [`olivares gitpublish intents abandon`](#command-olivares-gitpublish-intents-abandon) | Take responsibility for an intent that cannot resolve |
| [`olivares gitpublish intents get`](#command-olivares-gitpublish-intents-get) | Show one publication intent |
| [`olivares gitpublish intents ls`](#command-olivares-gitpublish-intents-ls) | List the publication intents of one target |
| [`olivares gitpublish intents observations`](#command-olivares-gitpublish-intents-observations) | List every observation of one publication intent |
| [`olivares gitpublish intents reconcile`](#command-olivares-gitpublish-intents-reconcile) | Read the host again for one uncertain intent |
| [`olivares gitpublish merge`](#command-olivares-gitpublish-merge) | Merge a pull request whose head is still the reviewed sha |
| [`olivares gitpublish pull-request`](#command-olivares-gitpublish-pull-request) | Open a pull request from a prefixed branch into a merge base |
| [`olivares gitpublish push`](#command-olivares-gitpublish-push) | Push one exact commit to a branch under the target's prefix |
| [`olivares gitpublish targets`](#command-olivares-gitpublish-targets) | Read publication targets |
| [`olivares gitpublish targets get`](#command-olivares-gitpublish-targets-get) | Show one publication target |
| [`olivares gitpublish targets ls`](#command-olivares-gitpublish-targets-ls) | List publication targets |
| [`olivares governance`](#command-olivares-governance) | Inspect the governance plane: what is stopped, and why |
| [`olivares governance approvals`](#command-olivares-governance-approvals) | The approval queue: what is waiting on a human, and who decided what |
| [`olivares governance approvals approve`](#command-olivares-governance-approvals-approve) | Approve a request that waits for a person |
| [`olivares governance approvals decisions`](#command-olivares-governance-approvals-decisions) | Who voted which way on one approval, and why |
| [`olivares governance approvals get`](#command-olivares-governance-approvals-get) | Show one approval |
| [`olivares governance approvals ls`](#command-olivares-governance-approvals-ls) | List approvals, pending and decided |
| [`olivares governance approvals reject`](#command-olivares-governance-approvals-reject) | Reject a request that waits for a person |
| [`olivares governance breakglass`](#command-olivares-governance-breakglass) | Break-glass grants (requires Olivares AI Business) _(hidden)_ |
| [`olivares governance breakglass get`](#command-olivares-governance-breakglass-get) | Show a break-glass grant (requires Olivares AI Business) |
| [`olivares governance breakglass ls`](#command-olivares-governance-breakglass-ls) | List break-glass grants (requires Olivares AI Business) |
| [`olivares governance breakglass uses`](#command-olivares-governance-breakglass-uses) | Show actions under a break-glass grant (requires Olivares AI Business) |
| [`olivares governance killswitch`](#command-olivares-governance-killswitch) | The estate-wide and per-scope stops that deny work while they are active |
| [`olivares governance killswitch ls`](#command-olivares-governance-killswitch-ls) | List kill switches, active and historical |
| [`olivares governance killswitch state`](#command-olivares-governance-killswitch-state) | Whether the estate is stopped, and every kill switch active right now |
| [`olivares governance nhi`](#command-olivares-governance-nhi) | Agent identity lifecycle requires Olivares AI Business _(hidden)_ |
| [`olivares governance pdp`](#command-olivares-governance-pdp) | The policy decision point: which revision is actually deciding, and is it in force |
| [`olivares governance pdp active`](#command-olivares-governance-pdp-active) | Which policy this process is deciding with, and whether it is fully in force |
| [`olivares governance pdp get-version`](#command-olivares-governance-pdp-get-version) | One stored revision, with the policy document itself |
| [`olivares governance pdp tests`](#command-olivares-governance-pdp-tests) | The stored test results for a policy revision |
| [`olivares governance pdp versions`](#command-olivares-governance-pdp-versions) | Every stored policy revision, both surfaces, metadata only |
| [`olivares governance rbac`](#command-olivares-governance-rbac) | Who can do what: the grant vocabulary, the custom roles and the scoped grants |
| [`olivares governance rbac catalog`](#command-olivares-governance-rbac-catalog) | The vocabulary a grant can be built from |
| [`olivares governance rbac delegation-authority`](#command-olivares-governance-rbac-delegation-authority) | What the calling principal may delegate, and where |
| [`olivares governance rbac filters`](#command-olivares-governance-rbac-filters) | Inheritance filters: where rights from above a node stop applying |
| [`olivares governance rbac filters get`](#command-olivares-governance-rbac-filters-get) | One inheritance filter |
| [`olivares governance rbac filters ls`](#command-olivares-governance-rbac-filters-ls) | List every inheritance filter |
| [`olivares governance rbac filters rm`](#command-olivares-governance-rbac-filters-rm) | Remove an inheritance filter |
| [`olivares governance rbac filters set`](#command-olivares-governance-rbac-filters-set) | Stop rights from above a node for one resource class |
| [`olivares governance rbac grants`](#command-olivares-governance-rbac-grants) | The scoped grants in force: who holds what, where |
| [`olivares governance rbac grants add`](#command-olivares-governance-rbac-grants-add) | Grant a folder to a person, a group or a department |
| [`olivares governance rbac grants get`](#command-olivares-governance-rbac-grants-get) | One scoped grant |
| [`olivares governance rbac grants ls`](#command-olivares-governance-rbac-grants-ls) | List every scoped grant |
| [`olivares governance rbac grants rm`](#command-olivares-governance-rbac-grants-rm) | Remove a scoped grant |
| [`olivares governance rbac permission-groups`](#command-olivares-governance-rbac-permission-groups) | Named bundles of permissions that roles reuse |
| [`olivares governance rbac permission-groups get`](#command-olivares-governance-rbac-permission-groups-get) | One permission group, with its members |
| [`olivares governance rbac permission-groups ls`](#command-olivares-governance-rbac-permission-groups-ls) | List the permission groups |
| [`olivares governance rbac rights`](#command-olivares-governance-rbac-rights) | Which trustee rights a subject holds at a node, and the node's path |
| [`olivares governance rbac roles`](#command-olivares-governance-rbac-roles) | Custom roles: what each one grants, and what it takes away |
| [`olivares governance rbac roles get`](#command-olivares-governance-rbac-roles-get) | One custom role, with its full permission set |
| [`olivares governance rbac roles ls`](#command-olivares-governance-rbac-roles-ls) | List the custom roles |
| [`olivares governance restrictions`](#command-olivares-governance-restrictions) | Stored restrictions below their edition, and how an administrator lifts them |
| [`olivares governance restrictions lift`](#command-olivares-governance-restrictions-lift) | Lift a stored restriction for the organization, below its edition |
| [`olivares governance restrictions show`](#command-olivares-governance-restrictions-show) | What is in force, and exactly what a lift would open and to whom |
| [`olivares grok-hook`](#command-olivares-grok-hook) | Governed PEP hook client for Grok Build: forward a Grok hook to the engine and relay the decision (deny-closed) _(hidden)_ |
| [`olivares help`](#command-olivares-help) | Help about any command |
| [`olivares hookpep`](#command-olivares-hookpep) | Author and inspect PDP policy through the engine |
| [`olivares hookpep dry-run`](#command-olivares-hookpep-dry-run) | Evaluate a request against a candidate policy without publishing it |
| [`olivares hookpep explain`](#command-olivares-hookpep-explain) | Explain a request decision against a candidate policy without publishing it |
| [`olivares hookpep publish`](#command-olivares-hookpep-publish) | Compile, publish, and activate an authored policy revision |
| [`olivares hookpep rollback`](#command-olivares-hookpep-rollback) | Re-activate a prior immutable policy revision |
| [`olivares hookpep tests`](#command-olivares-hookpep-tests) | Show the stored compile-validation artifact for a policy revision |
| [`olivares hookpep validate`](#command-olivares-hookpep-validate) | Compile and validate a candidate policy without publishing it |
| [`olivares hookpep versions`](#command-olivares-hookpep-versions) | List immutable authored policy revisions |
| [`olivares hooks`](#command-olivares-hooks) | Hooks-hardening add-on: fleet deployed-verified attestation + conformance cert (Olivares AI Business: AI Runtime Security) _(hidden)_ |
| [`olivares hooks attest`](#command-olivares-hooks-attest) | Attest a fleet's deployed managed-settings against the canonical PEP-hook bundle (deployed-verified) |
| [`olivares hooks conform`](#command-olivares-hooks-conform) | Certify conformance of the managed-settings + PEP hook against the real claude binary |
| [`olivares host`](#command-olivares-host) | Read the host the engine runs on |
| [`olivares host status`](#command-olivares-host-status) | Show host load, CPU, memory, filesystems and session-folder disk use |
| [`olivares identity`](#command-olivares-identity) | Read identity connection state |
| [`olivares identity external-keys`](#command-olivares-identity-external-keys) | External key inventory requires Olivares AI Business _(hidden)_ |
| [`olivares identity residency`](#command-olivares-identity-residency) | Residency posture requires Olivares AI Business _(hidden)_ |
| [`olivares identity sso`](#command-olivares-identity-sso) | Report the SSO connection state |
| [`olivares identity wif`](#command-olivares-identity-wif) | Workload identity federation requires Olivares AI Business _(hidden)_ |
| [`olivares keys`](#command-olivares-keys) | Inspect signing-key custody |
| [`olivares keys reset-sealer`](#command-olivares-keys-reset-sealer) | Start over with a new sealer key when the old one is lost (engine stopped) |
| [`olivares keys reset-store`](#command-olivares-keys-reset-store) | Remove the stored secrets a lost store key sealed (engine stopped) |
| [`olivares keys rotate-erasure`](#command-olivares-keys-rotate-erasure) | Change the key of the log of erasures (engine stopped) |
| [`olivares keys rotate-store`](#command-olivares-keys-rotate-store) | Change the key every stored secret is sealed under (engine stopped) |
| [`olivares keys rotate-totp`](#command-olivares-keys-rotate-totp) | Change the key of the authenticator app enrollments (engine stopped) |
| [`olivares keys status`](#command-olivares-keys-status) | Show the key-custody posture (declared vs configured, envelopes, FIPS mode) |
| [`olivares license`](#command-olivares-license) | See, install and remove the license that turns on Olivares AI Engineer or Olivares AI Business |
| [`olivares license connect`](#command-olivares-license-connect) | Bind this deployment to its purchase with an owner-approved key, and refresh, rotate, recover or deactivate it |
| [`olivares license connect abandon`](#command-olivares-license-connect-abandon) | Discard the pending connect operation of this data directory |
| [`olivares license connect apt-refresh`](#command-olivares-license-connect-apt-refresh) | Obtain the APT download credential by proof of possession and write the entitled repository, or hand it to the appliance helper |
| [`olivares license connect deactivate`](#command-olivares-license-connect-deactivate) | Deactivate a deployment by proof of possession, or with the owner's approval |
| [`olivares license connect dnf-refresh`](#command-olivares-license-connect-dnf-refresh) | Obtain the DNF download credential by proof of possession and write the entitled repository, or hand it to the appliance helper |
| [`olivares license connect reactivate`](#command-olivares-license-connect-reactivate) | Reactivate an explicitly deactivated deployment with a new key and the owner's approval |
| [`olivares license connect recover`](#command-olivares-license-connect-recover) | Bind a new key to an existing deployment whose key is lost, with the owner's approval |
| [`olivares license connect refresh`](#command-olivares-license-connect-refresh) | Refresh the installed credential and download token by proof of possession |
| [`olivares license connect rotate-key`](#command-olivares-license-connect-rotate-key) | Replace this deployment's key, proving possession of both the bound and the new key |
| [`olivares license connect start`](#command-olivares-license-connect-start) | Request owner approval for this deployment's key and complete the binding once approved |
| [`olivares license connect status`](#command-olivares-license-connect-status) | Show this data directory's connected identity, binding, pending operation and last credential |
| [`olivares license install`](#command-olivares-license-install) | Install a license into the data dir (verify + persist; JSON by default, -o text for a concise summary) |
| [`olivares license keygen`](#command-olivares-license-keygen) | Generate one Ed25519 keypair for a license or OTA trust domain |
| [`olivares license sign`](#command-olivares-license-sign) | Sign a license (requires an explicit key in a release build; uses the dev key only in dev/test builds) |
| [`olivares license status`](#command-olivares-license-status) | Show the license and its status (the signed-in engine's, else offline from --license &gt; env &gt; data-dir) |
| [`olivares license trust`](#command-olivares-license-trust) | Show or change which license signing keys this deployment trusts (current, verify-only, revoked, epoch fence) |
| [`olivares license trust fence`](#command-olivares-license-trust-fence) | Set the minimum key_epoch this deployment accepts in license credentials |
| [`olivares license trust set`](#command-olivares-license-trust-set) | Add a license public key or change a trusted key's state, epoch or retirement window |
| [`olivares license trust status`](#command-olivares-license-trust-status) | Show the effective license trust keyring of a data directory |
| [`olivares license uninstall`](#command-olivares-license-uninstall) | Remove the installed license from the data dir (the offline half of DELETE /v1/console/license) |
| [`olivares license verify`](#command-olivares-license-verify) | Verify a license against a public key (default: embedded key), with profile/grace and optional CRL status |
| [`olivares login`](#command-olivares-login) | Sign in to an engine and keep the sign-in for the next commands |
| [`olivares logout`](#command-olivares-logout) | Sign out: end the sign-in on the engine and remove it from this computer |
| [`olivares members`](#command-olivares-members) | People in an organization and their roles |
| [`olivares members grant`](#command-olivares-members-grant) | Grant an existing account a role in a tenant |
| [`olivares members invites`](#command-olivares-members-invites) | List and revoke the tenant's pending invitations |
| [`olivares members invites ls`](#command-olivares-members-invites-ls) | List the tenant's pending, unexpired invitations |
| [`olivares members invites revoke`](#command-olivares-members-invites-revoke) | Revoke a pending invitation |
| [`olivares members ls`](#command-olivares-members-ls) | List the resolved tenant's member roster |
| [`olivares migrate`](#command-olivares-migrate) | Inspect migration state or explicitly apply the PostgreSQL schema |
| [`olivares migrate apply`](#command-olivares-migrate-apply) | Apply the PostgreSQL schema and stop WITHOUT serving (migrate → grant → serve) |
| [`olivares migrate manifest`](#command-olivares-migrate-manifest) | Print this binary's registered schema manifest (deterministic; the Community≡Olivares AI Business parity oracle) |
| [`olivares migrate status`](#command-olivares-migrate-status) | List applied schema migrations and their expand/contract phase (read-only) |
| [`olivares modules`](#command-olivares-modules) | List, turn on and turn off optional modules |
| [`olivares modules ls`](#command-olivares-modules-ls) | List selected and running modules |
| [`olivares modules off`](#command-olivares-modules-off) | Turn off a module in the saved selection |
| [`olivares modules on`](#command-olivares-modules-on) | Turn on a module in the saved selection |
| [`olivares observability`](#command-olivares-observability) | Inspect ingestion health, ledger traces and binary attestation |
| [`olivares observability attestation`](#command-olivares-observability-attestation) | Show the measured attestation of the running binary |
| [`olivares observability supply-chain`](#command-olivares-observability-supply-chain) | Show binary provenance, SBOM digest, advisories and AI supply-chain evidence |
| [`olivares openapi`](#command-olivares-openapi) | Print an OpenAPI 3.1 document (stable core, or --beta module routes) for client codegen |
| [`olivares orchestration`](#command-olivares-orchestration) | Orchestration requires Olivares AI Business _(hidden)_ |
| [`olivares policy`](#command-olivares-policy) | Manage governance policies and reconstruct historical decisions |
| [`olivares policy create`](#command-olivares-policy-create) | Create a governance policy |
| [`olivares policy get`](#command-olivares-policy-get) | Read a governance policy |
| [`olivares policy ls`](#command-olivares-policy-ls) | List governance policies |
| [`olivares policy replay`](#command-olivares-policy-replay) | Replay a past authorization from the ledger, never from the live policy |
| [`olivares policy rm`](#command-olivares-policy-rm) | Remove a governance policy |
| [`olivares policy update`](#command-olivares-policy-update) | Replace a governance policy |
| [`olivares port`](#command-olivares-port) | Show or change the port the console listens on |
| [`olivares port set`](#command-olivares-port-set) | Save the port the console should listen on at its next start |
| [`olivares port show`](#command-olivares-port-show) | Show the port the console listens on |
| [`olivares provider`](#command-olivares-provider) | API-key accounts sessions can use instead of a tool's own sign-in |
| [`olivares provider account`](#command-olivares-provider-account) | Create, list, read, edit and adopt the named provider accounts sessions launch under |
| [`olivares provider account add`](#command-olivares-provider-account-add) | Create a provider account and the home it launches under: exit 5 when the name is taken, 6 when this node builds no homes |
| [`olivares provider account adopt`](#command-olivares-provider-account-adopt) | Make an existing provider profile a named account: exit 4 for an unknown profile, 5 when it is already an account or the name is taken |
| [`olivares provider account edit`](#command-olivares-provider-account-edit) | Rename an account or edit its label and color without changing its home |
| [`olivares provider account get`](#command-olivares-provider-account-get) | Show one provider account: exit 4 when no account has that reference |
| [`olivares provider account ls`](#command-olivares-provider-account-ls) | List the named provider accounts: exit 3 when the caller may not read them |
| [`olivares provider add`](#command-olivares-provider-add) | Register a provider credential with the engine |
| [`olivares provider bind`](#command-olivares-provider-bind) | Make a provider profile launch with this credential |
| [`olivares provider get`](#command-olivares-provider-get) | Show one registered provider |
| [`olivares provider ls`](#command-olivares-provider-ls) | List the registered provider credentials |
| [`olivares provider mine`](#command-olivares-provider-mine) | Manage your own personal API keys for known cloud vendors |
| [`olivares provider mine add`](#command-olivares-provider-mine-add) | Add a personal API key for a known vendor (reads key from stdin or --key-env) |
| [`olivares provider mine ls`](#command-olivares-provider-mine-ls) | List your own personal vendor API keys |
| [`olivares provider mine rm`](#command-olivares-provider-mine-rm) | Permanently remove one of your personal vendor API keys |
| [`olivares provider mine rotate`](#command-olivares-provider-mine-rotate) | Replace the secret of one of your personal vendor API keys |
| [`olivares provider mine test`](#command-olivares-provider-mine-test) | Test one of your personal vendor API keys |
| [`olivares provider mine vendors`](#command-olivares-provider-mine-vendors) | List server-known cloud vendors eligible for personal API keys |
| [`olivares provider rm`](#command-olivares-provider-rm) | Withdraw a provider credential for good |
| [`olivares provider rotate`](#command-olivares-provider-rotate) | Replace a provider's credential in place |
| [`olivares provider set`](#command-olivares-provider-set) | Choose the default model for new sessions on this provider |
| [`olivares provider test`](#command-olivares-provider-test) | Ask the provider which models it serves, with the registered credential: exit 7 when the provider REFUSES it or --deep finds a missing capability, 8 when the endpoint is unreachable |
| [`olivares quickstart`](#command-olivares-quickstart) | Start the engine for the first time and open the console |
| [`olivares readyz`](#command-olivares-readyz) | Probe this host's local engine readiness without curl |
| [`olivares release`](#command-olivares-release) | Release/OTA tooling (manifest generation), ops use _(hidden)_ |
| [`olivares release export-mirror`](#command-olivares-release-export-mirror) | Export an offline mirror (requires Olivares AI Enterprise) _(hidden)_ |
| [`olivares release install-trust`](#command-olivares-release-install-trust) | Install the installation's signed release receipt and its pin under /etc/olivares/trust |
| [`olivares release manifest`](#command-olivares-release-manifest) | Build (and optionally sign) a per-channel OTA update manifest from a release directory |
| [`olivares release sign-manifest`](#command-olivares-release-sign-manifest) | Sign an existing OTA manifest during the off-box release ceremony |
| [`olivares release verify-channel-advance`](#command-olivares-release-verify-channel-advance) | Refuse a channel publication that would not move the LIVE channel forward |
| [`olivares release verify-manifest`](#command-olivares-release-verify-manifest) | Cross-check an OTA manifest against the cosign-verified checksums.txt (and, with --dir, the published bytes) |
| [`olivares secrets`](#command-olivares-secrets) | Manage the runtime secret store (sealed; referenced from configs as store:&lt;name&gt;) |
| [`olivares secrets grants`](#command-olivares-secrets-grants) | Grant the secrets that agents use to people, groups and departments |
| [`olivares secrets grants add`](#command-olivares-secrets-grants-add) | Grant a secret to a person, or to a group or a department |
| [`olivares secrets grants ls`](#command-olivares-secrets-grants-ls) | List the secrets that agents use and who they are granted to (never a value) |
| [`olivares secrets grants register`](#command-olivares-secrets-grants-register) | Make a stored secret something that can be granted, with its variable and the address where it is used |
| [`olivares secrets grants rm`](#command-olivares-secrets-grants-rm) | Remove a grant; the sessions started under it are stopped |
| [`olivares secrets grants unregister`](#command-olivares-secrets-grants-unregister) | Remove a secret's registration and every grant on it |
| [`olivares secrets ls`](#command-olivares-secrets-ls) | List stored secrets (names, kinds and non-secret hints; never the value) |
| [`olivares secrets put`](#command-olivares-secrets-put) | Create or update a secret (seals the value at rest) |
| [`olivares secrets rm`](#command-olivares-secrets-rm) | Delete a secret (a reference to it then fails closed) |
| [`olivares secrets rotate`](#command-olivares-secrets-rotate) | Replace a secret's value (a new value is required) |
| [`olivares security`](#command-olivares-security) | Security self-checks (advisory feed verification and affected-version reporting) |
| [`olivares security check`](#command-olivares-security-check) | Check a product version against a signed advisories feed |
| [`olivares serve`](#command-olivares-serve) | Run the engine (REST + gRPC + embedded console), TLS-on-by-default |
| [`olivares session`](#command-olivares-session) | Start, follow, send to, stop and resume agent sessions |
| [`olivares session approve`](#command-olivares-session-approve) | Allow the tool request a session is waiting on |
| [`olivares session archive`](#command-olivares-session-archive) | Archive a session, or unarchive it with --undo |
| [`olivares session deny`](#command-olivares-session-deny) | Refuse the tool request a session is waiting on |
| [`olivares session diff`](#command-olivares-session-diff) | Show what a worktree session's branch changed |
| [`olivares session done`](#command-olivares-session-done) | Mark a session done in your list |
| [`olivares session events`](#command-olivares-session-events) | Show a session's lifecycle record (start, stop, failures) |
| [`olivares session follow`](#command-olivares-session-follow) | Show a session's output as it happens |
| [`olivares session give-up-mask`](#command-olivares-session-give-up-mask) | Give up the mask of a session's tool files that cannot complete |
| [`olivares session handoff`](#command-olivares-session-handoff) | Continue a session in another tool or account as a new, linked session |
| [`olivares session interrupt`](#command-olivares-session-interrupt) | Cancel the current turn and keep the session running |
| [`olivares session ls`](#command-olivares-session-ls) | List sessions, pinned first, then newest first |
| [`olivares session mask-forwarded`](#command-olivares-session-mask-forwarded) | Mask the values of variables forwarded to sessions by hand in shared homes |
| [`olivares session messages`](#command-olivares-session-messages) | List, search and find messages of a session |
| [`olivares session move`](#command-olivares-session-move) | Move a stopped session to another account of the same tool |
| [`olivares session peers`](#command-olivares-session-peers) | Choose which sessions a session may message |
| [`olivares session pin`](#command-olivares-session-pin) | Pin a session to the top of your list |
| [`olivares session race`](#command-olivares-session-race) | Compare one prompt across tools in separate worktrees |
| [`olivares session rename`](#command-olivares-session-rename) | Rename a session |
| [`olivares session resume`](#command-olivares-session-resume) | Resume a stopped session |
| [`olivares session rm`](#command-olivares-session-rm) | Remove a stopped session |
| [`olivares session send`](#command-olivares-session-send) | Send a message to a session and show the reply |
| [`olivares session ship`](#command-olivares-session-ship) | Commit a session's work, push it and open a pull request |
| [`olivares session show`](#command-olivares-session-show) | Show one session |
| [`olivares session snooze`](#command-olivares-session-snooze) | Hide a session from your list until a moment |
| [`olivares session start`](#command-olivares-session-start) | Start an agent session in a folder, optionally with a first prompt |
| [`olivares session status`](#command-olivares-session-status) | Report a one-line status and optional phase from inside this session |
| [`olivares session stop`](#command-olivares-session-stop) | Stop a session |
| [`olivares session title`](#command-olivares-session-title) | Make a session's title from its first message |
| [`olivares session unpin`](#command-olivares-session-unpin) | Unpin a session |
| [`olivares session unread`](#command-olivares-session-unread) | Mark a session unread in your list |
| [`olivares setup`](#command-olivares-setup) | Guided, validated first-run configuration (profiles, Postgres onboarding, no SQL by hand) |
| [`olivares sources`](#command-olivares-sources) | Manage the durable source roster (connectors the engine ingests from) |
| [`olivares sources get`](#command-olivares-sources-get) | Show one source's definition, including the config `ls` cannot render |
| [`olivares sources ls`](#command-olivares-sources-ls) | List the source roster (name, kind, tenant, mode, poll, enabled) |
| [`olivares sources plan`](#command-olivares-sources-plan) | Show what a `sources set` with these flags WOULD change; no source is written or opened |
| [`olivares sources rm`](#command-olivares-sources-rm) | Delete a source from the roster |
| [`olivares sources set`](#command-olivares-sources-set) | Create or update a source (only the flags you pass are changed on an existing source) |
| [`olivares sources test`](#command-olivares-sources-test) | Open the source with its settings, then close it, and say whether it was contacted; nothing is wired or written |
| [`olivares sources validate`](#command-olivares-sources-validate) | Check a source definition is coherent by itself: offline, no network, no writes |
| [`olivares status`](#command-olivares-status) | Show whether the engine is up and which parts are configured |
| [`olivares superadmin`](#command-olivares-superadmin) | Enable/disable internal superadmin accounts (never deletes) |
| [`olivares superadmin disable`](#command-olivares-superadmin-disable) | Disable an internal superadmin (marks it inactive and revokes its sessions and tokens; never deletes) |
| [`olivares superadmin enable`](#command-olivares-superadmin-enable) | Re-enable a previously disabled internal superadmin |
| [`olivares superadmin status`](#command-olivares-superadmin-status) | List internal superadmin accounts and their active/inactive status |
| [`olivares support`](#command-olivares-support) | Collect redacted diagnostics for support and incident response |
| [`olivares support bundle`](#command-olivares-support-bundle) | Build a redacted diagnostic tarball with an integrity manifest |
| [`olivares tenants`](#command-olivares-tenants) | Organization management requires Olivares AI Enterprise _(hidden)_ |
| [`olivares tokens`](#command-olivares-tokens) | API tokens for scripts: issue, list, rotate, revoke |
| [`olivares tokens issue`](#command-olivares-tokens-issue) | Issue an API token and print its secret ONCE |
| [`olivares tokens ls`](#command-olivares-tokens-ls) | List the API tokens the caller may see |
| [`olivares tokens revoke`](#command-olivares-tokens-revoke) | Revoke an API token |
| [`olivares tokens rotate`](#command-olivares-tokens-rotate) | Rotate an API token: issue a replacement with the same spec and revoke the old one |
| [`olivares tool`](#command-olivares-tool) | Install the AI tools that sessions run, and sign in to them (Claude Code, Antigravity, OpenCode, Codex and others) |
| [`olivares tool install`](#command-olivares-tool-install) | Install an official or catalog-admitted tool on the engine's host |
| [`olivares tool login`](#command-olivares-tool-login) | Sign an agent tool in with its own login (Claude, ChatGPT, xAI, Google or OpenCode account) |
| [`olivares tool ls`](#command-olivares-tool-ls) | List the agent tools on the engine's host and whether each is signed in |
| [`olivares tool pin`](#command-olivares-tool-pin) | Select a session tool version for a workspace, an agent or the organization |
| [`olivares tool providers`](#command-olivares-tool-providers) | Show each tool's own login: email, plan, usage windows and models |
| [`olivares tool pull`](#command-olivares-tool-pull) | Download an Ollama or public Hugging Face GGUF model on the engine's host |
| [`olivares tool rm`](#command-olivares-tool-rm) | Remove an installed tool version when no session uses it |
| [`olivares tool start`](#command-olivares-tool-start) | Start Ollama, llama.cpp or vLLM on the engine's host as the engine's own service |
| [`olivares tool stop`](#command-olivares-tool-stop) | Stop Ollama, llama.cpp or vLLM, the engine's own service |
| [`olivares tool update`](#command-olivares-tool-update) | Update an agent tool with the installer that owns it |
| [`olivares ui`](#command-olivares-ui) | Open the interactive main menu on a terminal |
| [`olivares ui session`](#command-olivares-ui-session) | Follow, message, interrupt and stop one session on a terminal |
| [`olivares uninstall`](#command-olivares-uninstall) | Plan or remove a local installation without crossing its signed-release layout |
| [`olivares upgrade`](#command-olivares-upgrade) | Upgrade this binary in place to a newer signed release (verified, atomic, reversible) |
| [`olivares upgrade rollback`](#command-olivares-upgrade-rollback) | On Olivares AI Server: return the product to its data and packages before the last update |
| [`olivares users`](#command-olivares-users) | User accounts: list, create, disable, enable, reset a member's password |
| [`olivares users create`](#command-olivares-users-create) | Create a global user account (superadmin) |
| [`olivares users disable`](#command-olivares-users-disable) | Disable a superadmin account (reversible) |
| [`olivares users enable`](#command-olivares-users-enable) | Re-enable a disabled superadmin account |
| [`olivares users ls`](#command-olivares-users-ls) | List the global user accounts |
| [`olivares users reset-password`](#command-olivares-users-reset-password) | Reset a member's forgotten password to a temporary one |
| [`olivares users superadmins`](#command-olivares-users-superadmins) | List the superadmin accounts and whether each is active |
| [`olivares users totp`](#command-olivares-users-totp) | Show an account's TOTP second factor (non-secret) |
| [`olivares users totp-reset`](#command-olivares-users-totp-reset) | Reset an account's TOTP factor (destructive) |
| [`olivares vault`](#command-olivares-vault) | Your personal vault: logins, notes and authenticator codes only you can read back |
| [`olivares vault export`](#command-olivares-vault-export) | Write every item of your vault to a file, to move it or keep a copy |
| [`olivares vault generate`](#command-olivares-vault-generate) | Print a random password |
| [`olivares vault get`](#command-olivares-vault-get) | Print one part of an item of your vault |
| [`olivares vault import`](#command-olivares-vault-import) | Add the items of another password manager's export to your vault |
| [`olivares vault ls`](#command-olivares-vault-ls) | List your vault items (names and kinds; never a value) |
| [`olivares vault put`](#command-olivares-vault-put) | Add or replace an item of your vault |
| [`olivares vault rm`](#command-olivares-vault-rm) | Delete an item of your vault |
| [`olivares vault shared`](#command-olivares-vault-shared) | Shared vaults: secrets people read, shared with people, groups and departments |
| [`olivares vault shared create`](#command-olivares-vault-shared-create) | Make a shared vault; you are its owner |
| [`olivares vault shared ls`](#command-olivares-vault-shared-ls) | List the shared vaults you hold a role at |
| [`olivares vault shared share`](#command-olivares-vault-shared-share) | Share a vault with a person, a group or a department |
| [`olivares vault shared shares`](#command-olivares-vault-shared-shares) | Whom a shared vault is shared with |
| [`olivares vault shared unshare`](#command-olivares-vault-shared-unshare) | End a vault's share with a person, a group or a department |
| [`olivares vault totp`](#command-olivares-vault-totp) | Print the current authenticator code of an item |
| [`olivares version`](#command-olivares-version) | Print the olivares version, build metadata and FIPS 140-3 mode |
| [`olivares webui-files`](#command-olivares-webui-files) | List the web UI assets embedded in this binary (diagnostic) _(hidden)_ |
| [`olivares workspaces`](#command-olivares-workspaces) | Workspaces: list, show |
| [`olivares workspaces get`](#command-olivares-workspaces-get) | Show one workspace and what it holds |
| [`olivares workspaces ls`](#command-olivares-workspaces-ls) | List the workspaces of the tenant |

### Command detail

#### Command: olivares

Olivares AI: one AI server for several people

```
olivares
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-o`, `--output` | `string` | `text` | **inherited**. global output format: text or json (report commands keep json unless -o is given) |

#### Command: olivares __cpu-floor

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: start the container image's init on a processor of its level

```
olivares __cpu-floor LEVEL PROGRAM [ARG...]
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares __extract

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: extract text from a rich document on stdin (sandboxed re-exec target)

```
olivares __extract
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--kind` | `string` | none | rich-document kind (ooxml) |

#### Command: olivares __man

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: write the man pages of every visible command into DIR

```
olivares __man DIR
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares __place-install-manifest

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: place the install manifest inside the data directory (package script)

```
olivares __place-install-manifest STAGE TARGET
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares __repair-license-owner

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: repair root-owned license and activation lock files before service start

```
olivares __repair-license-owner
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | Data directory whose root-owned license and lock files to repair |

#### Command: olivares account

Manage your own account

```
olivares account
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares account password

Change your own password and sign out your other sessions

```
olivares account password
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--current-password-file` | `string` | none | read your current password from a file, or - for stdin |
| `--password-file` | `string` | none | read your new password from a file, or - for stdin |

#### Command: olivares account show

Show the account this CLI is signed in as

```
olivares account show
```

Declares no flags of its own; it takes those of [`olivares account`](#command-olivares-account) and the root command.

#### Command: olivares activate

Activate a paid edition with one activation key and switch this server in place

```
olivares activate [-]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory of the service (default /var/lib/olivares on package installs) |
| `--key-file` | `string` | none | read the activation key from a file instead of prompting |
| `--transfer` | `bool` | `false` | move the license here from another server (at most 3 times in 30 days) |

#### Command: olivares admin

Host-local repairs: a way back for a lost passkey or password, or an unreachable console

```
olivares admin
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |

#### Command: olivares admin address

Show the server's address, set its port back or serve its own authority again

```
olivares admin address [--port <n>] [--revert-certificate]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--port` | `int` | `0` | save this console port; 0 goes back to the deployment's (8443 by default) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--revert-certificate` | `bool` | `false` | set an uploaded certificate aside and serve the server's own authority again |
| `--yes` | `bool` | `false` | confirm the change |

#### Command: olivares admin password

Give a person a one-time password and end their sessions

```
olivares admin password
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--email` | `string` | none | REQUIRED: the email of the person who needs a password |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--yes` | `bool` | `false` | confirm setting that person's password and ending their sessions |

#### Command: olivares admin passwordless

List the active accounts that have no password

```
olivares admin passwordless
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |

#### Command: olivares admin recover

Remove a person's passkeys and end their sessions so they can add a new passkey

```
olivares admin recover
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--email` | `string` | none | REQUIRED: the email of the person who lost their passkey |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--yes` | `bool` | `false` | confirm removing that person's passkeys and ending their sessions |

#### Command: olivares agent

Expert settings behind sessions: profiles, registered folders, managed settings

```
olivares agent
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares agent deploy

Find an official CLI on this host and register the profile a session launches under

```
olivares agent deploy <claude|codex|grok|opencode>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--config-home` | `string` | none | the CLI's configuration home (default: the engine makes and keeps it) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--install` | `bool` | `false` | install the official CLI from its signed release when none is found |
| `--name` | `string` | none | label for the profile (default: the driver's name) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--provider` | `string` | none | registered provider to bind; without it the host's own credential variables decide |
| `--root` | `string` | none | absolute directory that owns installed tools (default &lt;data-dir&gt;/tools, with data-dir from $OLIVARES_DATA_DIR or the installation default) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--user-home` | `string` | none | the child's user home (default: the engine makes and keeps it; with --config-home, $HOME) |
| `--yes` | `bool` | `false` | with --install, approve the installation plan without a second prompt |

#### Command: olivares agent managed-settings

Render the Claude Code managed-settings.json that enforces policy on operated sessions (PEP hook)

```
olivares agent managed-settings
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--gateway-base-url` | `string` | none | _hidden_. managed ANTHROPIC_BASE_URL pin for the governed Olivares inference gateway |
| `--matcher` | `string` | none | tool-name matcher for the PEP hook ("" = all tools) |
| `--no-hook` | `bool` | `false` | _hidden_. render env/telemetry only, no PEP hook |
| `--otel-endpoint` | `string` | none | _hidden_. managed OTEL collector endpoint (enables the sanctioned telemetry env) |
| `--out` | `string` | `-` | output path ('-' = stdout) |
| `--pep-command` | `string` | `olivares claude-hook` | the managed PEP-client command (explicit custom commands are preserved) |
| `--pin-hook-events` | `bool` | `false` | pin each hook's event; for longer approvals use --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 |
| `--redact` | `bool` | `true` | also install the paired PostToolUse output-redaction hook |
| `--timeout` | `int` | `5` | outer hook timeout in seconds (explicit: published 5s client shortened if needed) |

#### Command: olivares agent profile

Register and inspect provider profiles (which home an official CLI runs under)

```
olivares agent profile
```

Declares no flags of its own; it takes those of [`olivares agent`](#command-olivares-agent) and the root command.

#### Command: olivares agent profile create

Register a provider profile on this node

```
olivares agent profile create
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--auth-source` | `string` | none | provider_account_home (the login saved in the homes) or managed_injection (a credential the engine supplies) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--config-home` | `string` | none | the CLI's configuration home, an absolute path on the engine host; only an administrator of the organization names it (default: the engine makes and keeps it) |
| `--driver` | `string` | none | **required**. official CLI this profile launches: claude, codex, grok or opencode |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--name` | `string` | none | your own label for this profile |
| `--permission-mode` | `string` | none | permission mode those sessions run under: default \| acceptEdits \| plan \| auto \| dontAsk \| bypassPermissions |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--provider` | `string` | none | registered provider reference to bind in the same call (needs --auth-source managed_injection) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--tools` | `stringSlice` | `[]` | the built-in tools sessions under this profile may use (repeatable or comma-separated; --tools "" declares NONE). Undeclared launches the tool's default set |
| `--user-home` | `string` | none | the child's user home, an absolute path on the engine host, named with --config-home (default: the engine makes and keeps it) |

#### Command: olivares agent profile get

Show one provider profile

```
olivares agent profile get <profile-ref>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent profile ls

List the provider profiles this tenant has registered

```
olivares agent profile ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | only profiles in this state (active, disabled or retired) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent profile rm

Retire a provider profile for good

```
olivares agent profile rm <profile-ref>
```

Aliases: `retire`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--yes` | `bool` | `false` | confirm the irreversible retirement |

#### Command: olivares agent profile update

Change a profile's label, state, authorization or session policy

```
olivares agent profile update <profile-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--auth-source` | `string` | none | provider_account_home, managed_injection, or "" to withdraw the authorization |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--device` | `stringArray` | `[]` | a device allowance those sessions get: name=&lt;name&gt;[,node=/dev/...][,cdi=&lt;vendor/class=device&gt;], node= and cdi= repeatable (repeatable; --device "" withdraws them all; needs tenant administration) |
| `--egress-host` | `stringSlice` | `[]` | a host to declare to the session proxy, such as github.com; it does not limit where those sessions can go (repeatable or comma-separated; --egress-host "" withdraws them all; needs tenant administration) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--name` | `string` | none | your own label for this profile |
| `--npm-registry` | `stringArray` | `[]` | an npm registry those sessions install from: url=&lt;https URL&gt;[,scope=@name][,secret=env/&lt;vault secret&gt;] (repeatable; --npm-registry "" withdraws them all) |
| `--permission-mode` | `string` | none | permission mode those sessions run under, or "" to withdraw the declaration |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--program` | `stringSlice` | `[]` | an installed program put first on those sessions' PATH (repeatable; --program "" withdraws them all) |
| `--provider` | `string` | none | registered provider reference this profile's managed launches use |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | active or disabled (a disabled profile refuses new launches; running children keep theirs) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--tools` | `stringSlice` | `[]` | the built-in tools sessions under this profile may use (repeatable or comma-separated; --tools "" declares NONE) |
| `--unbind-provider` | `bool` | `false` | clear the bound provider record only (the auth source stays; provider bind --unbind also returns the profile to the tool's own sign-in) |

#### Command: olivares agent quick-command

Save prompts under a name, for yourself or for a folder's people

```
olivares agent quick-command
```

Declares no flags of its own; it takes those of [`olivares agent`](#command-olivares-agent) and the root command.

#### Command: olivares agent quick-command add

Save a prompt under a name

```
olivares agent quick-command add <name> [prompt]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--workspace` | `string` | none | the commands shared in this registered folder (its reference, from agent workspace ls), not your own |

#### Command: olivares agent quick-command ls

List the saved commands

```
olivares agent quick-command ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--workspace` | `string` | none | the commands shared in this registered folder (its reference, from agent workspace ls), not your own |

#### Command: olivares agent quick-command rm

Delete a saved command

```
olivares agent quick-command rm <id|name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--workspace` | `string` | none | the commands shared in this registered folder (its reference, from agent workspace ls), not your own |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares agent quick-command show

Print the prompt of a saved command

```
olivares agent quick-command show <id|name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--workspace` | `string` | none | the commands shared in this registered folder (its reference, from agent workspace ls), not your own |

#### Command: olivares agent quick-command update

Change the name or the prompt of a saved command

```
olivares agent quick-command update <id|name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--name` | `string` | none | the new name |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--prompt` | `string` | none | the new prompt; - reads it from standard input |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--workspace` | `string` | none | the commands shared in this registered folder (its reference, from agent workspace ls), not your own |

#### Command: olivares agent session

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Manage the lifecycle of governed provider sessions

```
olivares agent session
```

Declares no flags of its own; it takes those of [`olivares agent`](#command-olivares-agent) and the root command.

#### Command: olivares agent session attach

Stream a live session's I/O (server-sent events) to stdout

```
olivares agent session attach <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--from` | `int64` | `0` | replay from this output sequence number |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session cleanup

Release a stopped session (mark cleaned)

```
olivares agent session cleanup <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session create

Launch a governed Claude Code session

```
olivares agent session create
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--credential` | `stringArray` | `[]` | managed credential the session may use, by name, sealed for the tenant (Olivares AI Business; repeatable, at most 8) |
| `--effort` | `string` | none | low\|medium\|high\|xhigh\|max |
| `--env-allow` | `stringSlice` | `[]` | host env var NAMES to forward to the session (allowlist; nothing else is inherited) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--isolation` | `string` | `native` | native (a governed host process) \| container (podman or Docker on this server) \| sandbox: a value the node cannot run is refused before launch with HTTP 422 |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--model` | `string` | none | model alias (opus) or id (claude-opus-4-8) |
| `--name` | `string` | none | display name for the session |
| `--permission-mode` | `string` | `default` | default\|acceptEdits\|plan\|auto\|dontAsk\|bypassPermissions |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--provider-profile` | `string` | none | provider profile reference to launch under (default: the profile the engine resolves for Claude Code, for a caller who may write profiles) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--transport` | `string` | `stream-json` | transport: stream-json (governed) \| remote-control (lifecycle-only) |
| `--workspace` | `string` | none | workspace reference (the session's working directory) |

#### Command: olivares agent session events

Show a session's lifecycle ledger

```
olivares agent session events <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session get

Show one session

```
olivares agent session get <run-ref>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session input

Send one line or driver text to a live session

```
olivares agent session input <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--line` | `string` | none | raw NDJSON line (empty or '-' reads stdin; mutually exclusive with --text) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--text` | `string` | none | driver text (use '-' to read stdin; mutually exclusive with --line) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--work-lease-fence` | `int64` | `0` | positive work-lease fence; omitted from the request when unset |

#### Command: olivares agent session interrupt

Cancel the active provider turn without stopping the session

```
olivares agent session interrupt <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--work-lease-fence` | `int64` | `0` | positive work-lease fence; omitted from the request when unset |

#### Command: olivares agent session ls

List operated sessions

```
olivares agent session ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | filter by state (pending\|running\|idle\|stopped\|failed\|cleaned) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session resume

Resume a stopped session

```
olivares agent session resume <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session rm

Delete a cleaned session's record

```
olivares agent session rm <run-ref>
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent session stop

Stop a running session

```
olivares agent session stop <run-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent tool

Install and inventory official provider CLIs (Claude Code, Codex, Grok Build)

```
olivares agent tool
```

Declares no flags of its own; it takes those of [`olivares agent`](#command-olivares-agent) and the root command.

#### Command: olivares agent tool detect

Report provider CLI executables on this host: managed releases, vendor default paths and PATH

```
olivares agent tool detect
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--driver` | `string` | `claude` | provider tool to look for |
| `--manifest` | `string` | none | a vendor release manifest to corroborate candidates against (verified with --manifest-sig under the pinned key) |
| `--manifest-sig` | `string` | none | the detached OpenPGP signature of --manifest |
| `--probe` | `bool` | `false` | run '--version' for registered and manifest-corroborated candidates only, from an empty temporary home (an observed path is not permission to run it) |
| `--probe-path` | `stringArray` | `[]` | exact absolute path of one candidate to run '--version' on (repeatable); required for unregistered-observed paths; damaged releases are never run |
| `--root` | `string` | none | absolute directory that owns installed tools (default &lt;data-dir&gt;/tools, with data-dir from $OLIVARES_DATA_DIR or the installation default) |

#### Command: olivares agent tool install

Verify, download, probe and place one signed release of a provider CLI

```
olivares agent tool install
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--driver` | `string` | `claude` | provider tool to install: claude, codex, grok, opencode, gemini-cli, cursor, antigravity, muse-code, qwen-code, mistral-vibe, kimi-code, glm-agent, github-copilot or ollama |
| `--plan` | `string` | none | execute this plan file written by 'plan --out'; it is the approval, so no prompt is shown |
| `--platform` | `string` | none | target platform key: linux-x64, linux-arm64, linux-x64-musl, linux-arm64-musl (default: this host) |
| `--root` | `string` | none | absolute directory that owns installed tools (default &lt;data-dir&gt;/tools, with data-dir from $OLIVARES_DATA_DIR or the installation default) |
| `--source` | `string` | none | http(s) base URL of a mirror carrying the vendor's release layout (default: the official origin); the pinned signing key is required either way |
| `--version` | `string` | `latest` | exact version (X.Y.Z) or the vendor pointer latest or stable |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares agent tool list

List installed provider CLI releases under the tools root and re-check their bytes

```
olivares agent tool list
```

Aliases: `ls`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--root` | `string` | none | absolute directory that owns installed tools (default &lt;data-dir&gt;/tools, with data-dir from $OLIVARES_DATA_DIR or the installation default) |

#### Command: olivares agent tool plan

Resolve and verify what install would fetch and where it would place it, without changing anything

```
olivares agent tool plan
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--driver` | `string` | `claude` | provider tool to install: claude, codex, grok, opencode, gemini-cli, cursor, antigravity, muse-code, qwen-code, mistral-vibe, kimi-code, glm-agent, github-copilot or ollama |
| `--out` | `string` | none | write the plan JSON (with its digest) to this new file for a later 'install --plan' |
| `--platform` | `string` | none | target platform key: linux-x64, linux-arm64, linux-x64-musl, linux-arm64-musl (default: this host) |
| `--root` | `string` | none | absolute directory that owns installed tools (default &lt;data-dir&gt;/tools, with data-dir from $OLIVARES_DATA_DIR or the installation default) |
| `--source` | `string` | none | http(s) base URL of a mirror carrying the vendor's release layout (default: the official origin); the pinned signing key is required either way |
| `--version` | `string` | `latest` | exact version (X.Y.Z) or the vendor pointer latest or stable |

#### Command: olivares agent workspace

Manage governed workspaces and their files (browse/read/write/move/delete)

```
olivares agent workspace [ref]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--read-only-folder` | `stringArray` | `[]` | additional server folder for native sessions (repeatable; replaces the list; empty clears it) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace add

Register a host directory as a governed workspace

```
olivares agent workspace add <root-path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--dlp` | `string` | `label` | DLP posture on reads: label\|deny\|off |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--max-read` | `int64` | `0` | per-read size cap in bytes (0 = default 5 MiB) |
| `--mode` | `string` | `rw` | mount mode: rw\|ro\|write_no_delete (write_no_delete: sessions create and change files but cannot delete, rename or move them) |
| `--name` | `string` | none | display name |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--subpath` | `stringSlice` | `[]` | restrict the file API to these relative subpaths (repeatable) |
| `--target` | `string` | `/workspace` | container mount target path |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace approve-project-config

Approve the SHA-256 of the exact project agent configuration you reviewed

```
olivares agent workspace approve-project-config <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--sha256` | `string` | none | **required**. SHA-256 of the exact configuration reviewed (shown by workspace project-config) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace approve-setup

Approve the SHA-256 of the exact setup command you reviewed

```
olivares agent workspace approve-setup <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--sha256` | `string` | none | **required**. SHA-256 of the exact command text reviewed (shown by workspace setup) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace archive

Download files and folders as one zip (DLP-governed)

```
olivares agent workspace archive <ref> <path>...
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--out` | `string` | `-` | destination: a local file path, or '-' for stdout |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace files

List one directory level in a workspace

```
olivares agent workspace files <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--path` | `string` | none | relative directory path (default: workspace root) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace get

Read a file's content to stdout (DLP-governed)

```
olivares agent workspace get <ref> <path>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--etag` | `bool` | `false` | print the file's version (its etag, for put --if-match and mv --if-match) instead of its content |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace ls

List registered workspaces

```
olivares agent workspace ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace mkdir

Create a directory (and parents)

```
olivares agent workspace mkdir <ref> <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace mv

Move/rename a path within the workspace

```
olivares agent workspace mv <ref> <from> <to>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--if-match` | `string` | none | replace an existing destination only at this version (the etag get --etag prints for it) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace project-config

List the folder's repo-resident agent configuration that runs programs or redirects traffic

```
olivares agent workspace project-config <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace put

Write a file from --from (a local file or '-' for stdin)

```
olivares agent workspace put <ref> <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--create` | `bool` | `false` | create only: refuse when the path already exists |
| `--from` | `string` | `-` | source: a local file path, or '-' for stdin |
| `--if-match` | `string` | none | replace the existing file only at this version (the etag get --etag prints) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace remote

Show, set or remove a folder's own remote (where its Changes publish)

```
olivares agent workspace remote
```

Declares no flags of its own; it takes those of [`olivares agent workspace`](#command-olivares-agent-workspace) and the root command.

#### Command: olivares agent workspace remote rm

Remove a folder's remote and destroy its sealed token

```
olivares agent workspace remote rm <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace remote set

Set a folder's remote and the token the server publishes with

```
olivares agent workspace remote set <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--base` | `string` | `main` | the branch a pull request goes into |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--credential-file` | `string` | none | read the token from a file, or - for stdin (for --kind git: &lt;user&gt;:&lt;token or password&gt;) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--kind` | `string` | `git` | the remote's server: github, gitlab, gitea, forgejo or git (push only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--remote` | `string` | none | the repository's https address, such as https://git.example.com/team/app.git |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace remote show

Show a folder's remote (never its credential)

```
olivares agent workspace remote show <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace rename

Rename a registered folder (its path and files stay as they are)

```
olivares agent workspace rename <ref> <name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace rm

Delete a file or (with --recursive) a directory subtree

```
olivares agent workspace rm <ref> <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--recursive` | `bool` | `false` | delete a directory and its contents |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares agent workspace rm-workspace

Deregister a workspace (does NOT delete host files)

```
olivares agent workspace rm-workspace <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace setup

Read or store a folder's setup command (empty --command clears it)

```
olivares agent workspace setup <ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--command` | `string` | none | store this exact setup command; does not approve or execute it |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares agent workspace stat

Show metadata for one path

```
olivares agent workspace stat <ref> <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares airgap

Offline Air-Gap Kit v1 verification, status, and lifecycle

```
olivares airgap
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares airgap bundle

Assemble and sign an Air-Gap Kit v1 (requires Olivares AI Enterprise)

```
olivares airgap bundle
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--apt-gpg` | `string` | none | APT repository GPG public key file to bind in trust/apt-gpg.asc |
| `--channel` | `string` | `stable` | release channel (stable, security, lts) |
| `--chart` | `string` | none | Helm chart path or .tgz |
| `--chart-prov` | `string` | none | optional Helm GPG provenance file (.prov) |
| `--chart-sig` | `string` | none | detached cosign signature for Helm chart (default &lt;chart&gt;.sig) |
| `--collector-image` | `stringArray` | `[]` | collector OCI image reference (repeatable) |
| `--cosign-pubkey` | `string` | none | cosign public key file to bind in trust/cosign.pub |
| `--deb-dir` | `string` | none | local DEB repository directory (Release + *.deb) |
| `--edition` | `string` | `enterprise` | kit edition (enterprise, business, community) |
| `--expires-in` | `duration` | `2160h0m0s` | anti-freeze kit expiry window |
| `--fips-image` | `stringArray` | `[]` | FIPS OCI image reference (repeatable) |
| `--force` | `bool` | `false` | replace existing non-empty --out |
| `--image` | `stringArray` | `[]` | standard OCI image reference (repeatable) |
| `--license-key-epoch` | `int64` | `0` | minimum accepted license key epoch |
| `--min-version` | `string` | none | minimum installed version for anti-rollback |
| `--ota-dir` | `string` | none | local OTA artifacts directory |
| `--out` | `string` | none | output kit path (.tar.zst, .tar.gz, or directory) |
| `--packages-dir` | `string` | none | local RPM/DEB packages directory |
| `--provenance-dir` | `string` | none | SLSA provenance artifacts directory |
| `--revoke-holder` | `stringArray` | `[]` | license holder to revoke in offline CRL (repeatable) |
| `--revoke-serial` | `stringArray` | `[]` | license serial to revoke in offline CRL (repeatable) |
| `--rpm-dir` | `string` | none | local RPM repository directory (repodata/repomd.xml + *.rpm) |
| `--rpm-gpg` | `string` | none | RPM repository GPG public key file to bind in trust/rpm-gpg.asc |
| `--sbom-dir` | `string` | none | SBOM artifacts directory |
| `--set` | `string` | none | entitled set slug |
| `--sign-key` | `string` | none | Ed25519 OTA signing key (base64 or @file) |
| `--stig-image` | `stringArray` | `[]` | STIG OCI image reference (repeatable) |
| `--tools-dir` | `string` | none | pinned AI tool tarballs directory |
| `--version` | `string` | none | release version (X.Y.Z) |
| `--vex-dir` | `string` | none | OpenVEX artifacts directory |

#### Command: olivares airgap import

Verify and stage an Air-Gap Kit v1 on an air-gapped host (requires Olivares AI Enterprise)

```
olivares airgap import
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-downgrade` | `bool` | `false` | permit importing a kit older than installed-kit.json |
| `--apply` | `bool` | `false` | apply binary upgrade after staging |
| `--bundle` | `string` | none | path to Air-Gap Kit v1 |
| `--cosign-pubkey` | `string` | none | optional external cosign public key file |
| `--data-dir` | `string` | none | service data directory |
| `--dry-run` | `bool` | `false` | verify and plan without mutating host state |
| `--installed-version` | `string` | none | optional installed version to check against kit min_version |
| `--license` | `string` | none | path to local offline Olivares AI Enterprise license.key |
| `--pubkey` | `string` | none | Ed25519 OTA public key (base64 or @file) |
| `--repo-dir` | `string` | none | root-owned local package repository directory |
| `--require-fips` | `bool` | `false` | fail unless the kit contains a FIPS OCI image variant |
| `--require-stig` | `bool` | `false` | fail unless the kit contains a STIG OCI image variant |
| `--require-tools` | `bool` | `false` | fail unless the kit contains verified AI tool tarballs |
| `--switch-edition` | `bool` | `false` | run offline Server edition switch after staging |
| `--yes` | `bool` | `false` | skip confirmation prompt |

#### Command: olivares airgap lease

Manage hardware-anchored offline leases (requires Olivares AI Enterprise)

```
olivares airgap lease
```

Declares no flags of its own; it takes those of [`olivares airgap`](#command-olivares-airgap) and the root command.

#### Command: olivares airgap lease install

Verify and install a signed Olivares AI Enterprise offline lease (requires Olivares AI Enterprise)

```
olivares airgap lease install
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-software-anchor` | `bool` | `false` | permit courier_counter anchor when authorized by contract |
| `--data-dir` | `string` | none | Olivares data directory |
| `--file` | `string` | none | alias for --lease: path to signed offline lease file ('-' for stdin) |
| `--lease` | `string` | none | path to signed offline lease file ('-' for stdin) |
| `--pkcs11-key-id` | `string` | none | Key identifier inside the PKCS#11 HSM |
| `--pkcs11-socket` | `string` | none | Unix socket path for the PKCS#11 HSM agent |
| `--tpm-ak-handle` | `string` | none | TPM 2.0 persistent Attestation Key handle |
| `--tpm-device` | `string` | `/dev/tpmrm0` | TPM 2.0 resource manager device path |
| `--tpm-nv-index` | `string` | none | TPM 2.0 NV monotonic counter index |

#### Command: olivares airgap lease request

Generate an external-anchored offline lease challenge (requires Olivares AI Enterprise)

```
olivares airgap lease request
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--anchor` | `string` | `auto` | anchor type: auto \| tpm2_nv \| pkcs11_hsm \| courier_counter |
| `--data-dir` | `string` | none | Olivares data directory |
| `--out` | `string` | `-` | output path for the challenge JSON |
| `--pkcs11-key-id` | `string` | none | Key identifier inside the PKCS#11 HSM |
| `--pkcs11-socket` | `string` | none | Unix socket path for the PKCS#11 HSM agent |
| `--tpm-ak-handle` | `string` | none | TPM 2.0 persistent Attestation Key handle |
| `--tpm-device` | `string` | `/dev/tpmrm0` | TPM 2.0 resource manager device path |
| `--tpm-nv-index` | `string` | none | TPM 2.0 NV monotonic counter index |
| `--validity` | `duration` | `2160h0m0s` | requested offline lease validity |

#### Command: olivares airgap lease status

Inspect offline lease status (requires Olivares AI Enterprise)

```
olivares airgap lease status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | Olivares data directory |
| `--pkcs11-key-id` | `string` | none | override PKCS#11 HSM key identifier |
| `--pkcs11-socket` | `string` | none | override PKCS#11 HSM agent Unix socket path |
| `--tpm-ak-handle` | `string` | none | override TPM 2.0 persistent Attestation Key handle |
| `--tpm-device` | `string` | none | override TPM 2.0 device path or TCTI spec |
| `--tpm-nv-index` | `string` | none | override TPM 2.0 NV monotonic counter index |

#### Command: olivares airgap mirror

Verify and load OCI images and Helm chart into a private registry (requires Olivares AI Enterprise)

```
olivares airgap mirror
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--bundle` | `string` | none | path to Air-Gap Kit v1 |
| `--cosign-pubkey` | `string` | none | optional external cosign public key file |
| `--insecure` | `bool` | `false` | allow plain HTTP or self-signed TLS on the private registry |
| `--pubkey` | `string` | none | Ed25519 OTA public key (base64 or @file) |
| `--registry` | `string` | none | target private OCI registry host[:port][/prefix] |
| `--require-fips` | `bool` | `false` | fail unless the kit contains a FIPS OCI image variant |
| `--require-stig` | `bool` | `false` | fail unless the kit contains a STIG OCI image variant |
| `--values-out` | `string` | none | optional path to write install-by-digest Helm values YAML |

#### Command: olivares airgap status

Report air-gap mode, zero-egress fence, and local mirror status

```
olivares airgap status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | service data directory (default $OLIVARES_DATA_DIR or /var/lib/olivares) |

#### Command: olivares airgap verify

Verify an Air-Gap Kit v1 offline without mutating host state

```
olivares airgap verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--bundle` | `string` | none | **required**. path to Air-Gap Kit v1 (.tar.zst, .tar.gz, .tar, or directory) |
| `--cosign-pubkey` | `string` | none | optional external cosign public key file |
| `--installed-version` | `string` | none | optional installed version to check against kit min_version |
| `--now` | `string` | none | override UTC verification clock (RFC3339) |
| `--pubkey` | `string` | none | Ed25519 OTA public key (base64 or @file; default: embedded OTA key) |
| `--require-fips` | `bool` | `false` | fail unless the kit contains a FIPS OCI image variant |
| `--require-stig` | `bool` | `false` | fail unless the kit contains a STIG OCI image variant |
| `--require-tools` | `bool` | `false` | fail unless the kit contains verified AI tool tarballs |

#### Command: olivares audit

Read and maintain the signed audit ledger

```
olivares audit
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares audit archive

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Export and verify the immutable ledger archive

```
olivares audit archive
```

Declares no flags of its own; it takes those of [`olivares audit`](#command-olivares-audit) and the root command.

#### Command: olivares audit archive export

Export a tenant's ledger as verifiable archive segments to a directory

```
olivares audit archive export
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--from-seq` | `int64` | `1` | first sequence number to export (resume an earlier export at its last to_seq+1) |
| `--out` | `string` | none | **required**. output directory (files are written read-only; WORM when the substrate is) |
| `--segment-events` | `int` | `10000` | maximum events per segment |
| `--tenant` | `string` | none | tenant id to export (default $OLIVARES_TENANT) |

#### Command: olivares audit archive verify

Verify an exported archive directory offline (no store, no network)

```
olivares audit archive verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | `string` | none | **required**. archive directory to verify (the export's --out) |
| `--event-pubkey` | `stringArray` | `[]` | per-event Ed25519 public key pin, repeatable (raw base64), optionally epoch-FENCED as "&lt;base64&gt;@&lt;last_seq&gt;" (retired generation, valid only up to that sequence) or "&lt;base64&gt;@&lt;lo&gt;:&lt;hi&gt;" (explicit window); a bare key is the current generation. Pins REPLACE the archive's advisory keys.json. Pin EVERY generation with its boundary (the audit.key.rotation marker's prior_last_seq) for the attacker-resistant fenced check; without a boundary a retired key is trusted for every sequence |
| `--pubkey` | `stringArray` | `[]` | checkpoint public key pin, repeatable: raw base64 Ed25519, or "&lt;alg&gt;:&lt;base64 DER SPKI&gt;" for an off-box key. Pins REPLACE the archive's advisory keys.json (docs/SECURITY-HARDENING.md §5) |
| `--pubkey-alg` | `string` | none | algorithm of a SINGLE bare --pubkey (compat form, as in 'audit verify') |
| `--strict` | `bool` | `false` | exit non-zero if the archive fails to verify; for on-call cron/CI. The default exits 0 and reports status only in the JSON |

#### Command: olivares audit checkpoint

Write a signed checkpoint (all tenants, or one with --tenant)

```
olivares audit checkpoint
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--tenant` | `string` | none | tenant id (empty = all tenants) |

#### Command: olivares audit export

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Export a tenant's ledger to a SIEM format (cef\|leef\|syslog\|otlp\|otlp_envelope\|otlp_log_record\|ocsf)

```
olivares audit export
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--format` | `string` | `cef` | export format: cef\|leef\|syslog\|otlp\|otlp_envelope\|otlp_log_record\|ocsf (this selects the SIEM export format and is fully supported; it is not the deprecated -o/--output alias other commands spell the same way) |
| `--tenant` | `string` | none | tenant id to export (default $OLIVARES_TENANT) |

#### Command: olivares audit key-transition

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Record the off-box-signed signing-key epoch boundary after `keys rotate`

```
olivares audit key-transition
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: DSN of the dedicated NOSUPERUSER BYPASSRLS role used for the cross-tenant org enumeration. Without it the default (every tenant) sweep CANNOT enumerate the estate and this command fails closed rather than fencing a short list; --tenant needs no enumeration and so needs no admin pool |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--prior-pubkey` | `string` | none | retired key (raw base64 Ed25519); default: the most recent prior generation in the sealed envelope |
| `--tenant` | `string` | none | record only this tenant's boundary (default: every tenant + the system chain) |
| `--yes` | `bool` | `false` | skip the confirmation prompt |

#### Command: olivares audit ls

Show the most recent audit events, newest first

```
olivares audit ls
```

Aliases: `list`, `recent`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--all` | `bool` | `false` | include the ledger's own read events (audit.read) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--limit` | `int` | `20` | how many events (1 to 200) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--system` | `bool` | `false` | the system ledger (installs, sign-ins, deployment-wide actions) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares audit recover

Seal a corrupt audit tail and start a governed recovery epoch

```
olivares audit recover
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--archive-dir` | `string` | none | optional off-box archive directory that must verify and cover the trusted prefix |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dry-run` | `bool` | `true` | run every deny-closed check and print the plan without appending the recovery marker |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--pubkey` | `stringArray` | `[]` | **required**. required pinned off-box checkpoint public key, repeatable: raw base64 Ed25519 or "&lt;alg&gt;:&lt;base64 DER SPKI&gt;" |
| `--pubkey-alg` | `string` | none | algorithm of a SINGLE bare --pubkey (compat form, as in 'audit verify') |
| `--reason` | `string` | none | operator reason recorded in the signed recovery evidence |
| `--requested-by` | `string` | none | non-secret requester identity recorded in the signed recovery evidence |
| `--tenant` | `string` | none | tenant id whose corrupt audit tail will be sealed (default $OLIVARES_TENANT) |

#### Command: olivares audit tree

Publish signed Merkle checkpoints of the audit ledger

```
olivares audit tree
```

Declares no flags of its own; it takes those of [`olivares audit`](#command-olivares-audit) and the root command.

#### Command: olivares audit tree checkpoint

Print the signed C2SP checkpoint of a tenant's Merkle tree

```
olivares audit tree checkpoint
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--tenant` | `string` | none | tenant id |

#### Command: olivares audit tree prove

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Prove one event is inside a saved checkpoint (JSON proof on standard output)

```
olivares audit tree prove
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--checkpoint` | `string` | none | saved checkpoint file, or - for stdin (required) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | PostgreSQL owner DSN, when the application role cannot read the ledger |
| `--pubkey` | `string` | none | base64 Ed25519 public key that signed the checkpoint (required) |
| `--seq` | `int64` | `0` | audit sequence number of the event (required) |
| `--tenant` | `string` | none | tenant id |

#### Command: olivares audit tree verify

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Verify a saved checkpoint, offline, against the ledger or an inclusion proof

```
olivares audit tree verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--checkpoint` | `string` | none | saved checkpoint file, or - for stdin (required) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | PostgreSQL owner DSN, when the application role cannot read the ledger |
| `--proof` | `string` | none | inclusion proof file from 'tree prove' (offline; no ledger is read) |
| `--pubkey` | `string` | none | base64 Ed25519 public key that signed the checkpoint (required) |
| `--tenant` | `string` | none | tenant id |

#### Command: olivares audit verify

Verify a tenant's chain and its signed checkpoints

```
olivares audit verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--event-pubkey` | `stringArray` | `[]` | per-event Ed25519 public key pin, repeatable (raw base64), optionally epoch-FENCED as "&lt;base64&gt;@&lt;last_seq&gt;" (retired generation, valid only up to that sequence) or "&lt;base64&gt;@&lt;lo&gt;:&lt;hi&gt;" (explicit window); a bare key is the current key. Pins REPLACE the advisory defaults. Pin EVERY generation with its boundary ('keys status' lists prior_public_keys; the boundary is the audit.key.rotation marker's prior_last_seq). Without a boundary a retired key is trusted for every sequence |
| `--from` | `int64` | `1` | first sequence of the structural walk (a recovered epoch begins at its recover_seq; genesis remains the default) |
| `--owner-dsn` | `string` | none | Postgres owner-role DSN for topology verification (accepts file:/env: references; never runs DDL) |
| `--pubkey` | `stringArray` | `[]` | checkpoint public key pin, repeatable (key rotation): raw base64 Ed25519, or "&lt;alg&gt;:&lt;base64 DER SPKI&gt;" for an off-box key (default: the engine's own keys, advisory only; pin OFF-BOX keys for an attacker-resistant check, docs/SECURITY-HARDENING.md §5) |
| `--pubkey-alg` | `string` | none | algorithm of a SINGLE bare --pubkey (compat form): ed25519 (raw, default) \| ecdsa-p256-sha256 \| ecdsa-p384-sha384 \| rsa-pkcs1-sha256 \| rsa-pss-sha256 (DER SubjectPublicKeyInfo); with multiple --pubkey use the "&lt;alg&gt;:&lt;base64&gt;" form |
| `--strict` | `bool` | `false` | also exit non-zero when the ledger is not attested yet (8: no signed checkpoint) or carries a recovered incident (1); for on-call cron/CI. A corrupt ledger exits 1 with or without --strict |
| `--tenant` | `string` | none | tenant id to verify (default $OLIVARES_TENANT, else the only organization of a SQLite installation; required on PostgreSQL) |

#### Command: olivares auth

Sign-in details: status, saved contexts, first-boot setup

```
olivares auth
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares auth bootstrap

Redeem the one-time first-boot token: create the first organization and superadmin

```
olivares auth bootstrap
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--context` | `string` | none | context name to create or update with --save-context (default: server hostname) |
| `--email` | `string` | none | email address of the first superadmin (required) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--name` | `string` | none | the first superadmin's name, shown where they invite or act (default: "Administrator") |
| `--organization` | `string` | none | name of the first organization (default: "Default Organization") |
| `--password` | `string` | none | password of the first superadmin (prefer --password-file) |
| `--password-file` | `string` | none | read the first superadmin's password from a file, or - for stdin |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--save-context` | `bool` | `false` | log in as the new superadmin and save the session in a client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--setup-token` | `string` | none | the one-time first-boot token (prefer --setup-token-file: this form is visible in the process table) |
| `--setup-token-file` | `string` | none | read the one-time first-boot token from a file, or - for stdin |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares auth login

Sign in to an engine and keep the sign-in for the next commands

```
olivares auth login
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | PEM file containing an additional trusted root CA (default: current context) |
| `--context` | `string` | none | context name to create or update (default: server hostname) |
| `--email` | `string` | none | sign in with this account's password instead of a bearer token |
| `--insecure` | `bool` | `false` | skip TLS certificate verification (DANGEROUS; development only) |
| `--password` | `string` | none | password for --email (prefer --password-file: this form is visible in the process table) |
| `--password-file` | `string` | none | read the password for --email from a file, or - for stdin |
| `--pin-sha256` | `stringArray` | `[]` | trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | read the API bearer token from a file, or - for stdin |
| `--totp-code` | `string` | none | the code of the account's authenticator app, or one of its recovery codes, when it signs in with a second factor |
| `--totp-code-file` | `string` | none | read the second-factor code from a file, or - for stdin |

#### Command: olivares auth logout

Sign out: end the sign-in on the engine and remove it from this computer

```
olivares auth logout
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--context` | `string` | none | context to log out (default: current context) |
| `--insecure` | `bool` | `false` | skip TLS certificate verification (DANGEROUS; development only) |
| `--purge` | `bool` | `false` | delete the entire context instead of only its token |

#### Command: olivares auth os-account

Bind a product account to an immutable native OS account

```
olivares auth os-account
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares auth os-account begin

Start as an administrator; the subject completes its own proof

```
olivares auth os-account begin <user-id> <os-account>
```

Declares no flags of its own; it takes those of [`olivares auth os-account`](#command-olivares-auth-os-account) and the root command.

#### Command: olivares auth os-account complete

Prove native account control from the subject's own sign-in

```
olivares auth os-account complete <ceremony-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--password-file` | `string` | none | read the native password from a file, or - for stdin |

#### Command: olivares auth os-account get

Read administrative mapping metadata

```
olivares auth os-account get <user-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares auth os-account`](#command-olivares-auth-os-account) and the root command.

#### Command: olivares auth os-account revoke

Revoke authority and retain the immutable account reservation

```
olivares auth os-account revoke <user-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares auth sessions

List your sign-ins and end another one

```
olivares auth sessions
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares auth sessions accept

Read a one-time pairing link from stdin and save this device's sign-in

```
olivares auth sessions accept
```

Declares no flags of its own; it takes those of [`olivares auth sessions`](#command-olivares-auth-sessions) and the root command.

#### Command: olivares auth sessions end

End one of your other sign-ins

```
olivares auth sessions end <session-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares auth sessions ls

List your live sign-ins

```
olivares auth sessions ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares auth sessions`](#command-olivares-auth-sessions) and the root command.

#### Command: olivares auth sessions pair

Create a one-time sign-in link for another device

```
olivares auth sessions pair <device-name>
```

Declares no flags of its own; it takes those of [`olivares auth sessions`](#command-olivares-auth-sessions) and the root command.

#### Command: olivares auth status

Show the effective CLI identity and authentication context

```
olivares auth status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares auth totp-policy

Read or set the require-TOTP-for-administrators policy (system:admin)

```
olivares auth totp-policy
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares auth totp-policy get

Read the policy

```
olivares auth totp-policy get
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares auth totp-policy`](#command-olivares-auth-totp-policy) and the root command.

#### Command: olivares auth totp-policy set

Set the policy

```
olivares auth totp-policy set
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--require-for-admins` | `bool` | `false` | administrators must hold a TOTP factor to finish a password login |

#### Command: olivares auth use-context

Select the current CLI client context

```
olivares auth use-context <name>
```

Declares no flags of its own; it takes those of [`olivares auth`](#command-olivares-auth) and the root command.

#### Command: olivares certificate

Show or replace the certificate the server serves

```
olivares certificate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares certificate acme

Have the server obtain and renew its certificate by ACME DNS-01

```
olivares certificate acme
```

Declares no flags of its own; it takes those of [`olivares certificate`](#command-olivares-certificate) and the root command.

#### Command: olivares certificate acme remove

Stop obtaining and renewing by ACME

```
olivares certificate acme remove --yes
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--yes` | `bool` | `false` | confirm that the certificate is no longer renewed |

#### Command: olivares certificate acme retire-legacy-token

List the nodes that read the deployment-wide DNS token, then retire it

```
olivares certificate acme retire-legacy-token [--yes]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--yes` | `bool` | `false` | confirm that the listed nodes can no longer use the token |

#### Command: olivares certificate acme set

Save the ACME settings and obtain a certificate now

```
olivares certificate acme set --email <address> --provider <name> [--fields-file <path>|-]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--directory` | `string` | none | the https URL of the ACME directory (default: Let's Encrypt) |
| `--email` | `string` | none | the ACME account's contact address |
| `--fields-file` | `string` | none | JSON file containing the DNS provider fields, or - for standard input |
| `--provider` | `string` | none | the DNS provider (acme show lists them) |
| `--token-file` | `string` | none | file holding the DNS provider's API token, or - for standard input |

#### Command: olivares certificate acme show

Show what is saved for ACME and how the last attempt went

```
olivares certificate acme show
```

Declares no flags of its own; it takes those of [`olivares certificate acme`](#command-olivares-certificate-acme) and the root command.

#### Command: olivares certificate replace-authority

Give the server a new authority and a new key; every device must trust it again

```
olivares certificate replace-authority --reason <why> --yes
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--reason` | `string` | none | why the authority is replaced, for the audit record |
| `--yes` | `bool` | `false` | confirm that every device must trust the server again |

#### Command: olivares certificate revert

Serve the certificate of the server's own authority again

```
olivares certificate revert --yes
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--yes` | `bool` | `false` | confirm serving the server's own authority again |

#### Command: olivares certificate show

Show the certificate the server serves

```
olivares certificate show
```

Declares no flags of its own; it takes those of [`olivares certificate`](#command-olivares-certificate) and the root command.

#### Command: olivares certificate upload

Serve the company's own certificate

```
olivares certificate upload --cert <chain.pem> --key <key.pem>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cert` | `string` | none | PEM file with the server's certificate, then the intermediate certificates |
| `--key` | `string` | none | PEM file with the certificate's private key, no passphrase |

#### Command: olivares claude-agents

Read a managed agent session's thread events and answer its tool confirmations

```
olivares claude-agents
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares claude-agents sessions

Inspect and answer one managed agent session

```
olivares claude-agents sessions
```

Declares no flags of its own; it takes those of [`olivares claude-agents`](#command-olivares-claude-agents) and the root command.

#### Command: olivares claude-agents sessions events

List one managed session's thread events

```
olivares claude-agents sessions events <session-id>
```

Declares no flags of its own; it takes those of [`olivares claude-agents sessions`](#command-olivares-claude-agents-sessions) and the root command.

#### Command: olivares claude-agents sessions tool-confirmation

Answer a managed agent's pending tool use (allow or deny)

```
olivares claude-agents sessions tool-confirmation <session-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--deny-message` | `string` | none | why the tool was denied, shown to the agent |
| `--result` | `string` | none | **required**. allow or deny (required) |
| `--tool-use-id` | `string` | none | **required**. the pending tool use to answer (required) |

#### Command: olivares claude-hook

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Governed PEP hook client: forward a Claude Code hook to the engine and relay the decision (deny-closed)

```
olivares claude-hook
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | account identity hint (default $OLIVARES_HOOK_PEP_ACCOUNT) |
| `--agent` | `string` | none | agent identity hint (default $OLIVARES_HOOK_PEP_AGENT) |
| `--endpoint` | `string` | none | governed PEP URL (default $OLIVARES_HOOK_PEP_URL); --server is the canonical spelling |
| `--hook-event` | `string` | none | invoking event pinned by managed settings for deadline refusals |
| `--org` | `string` | none | org identity hint (default $OLIVARES_HOOK_PEP_ORG) |
| `--server` | `string` | none | engine address (default $OLIVARES_SERVER_URL; the canonical spelling of --endpoint) |
| `--tenant` | `string` | none | the tenant the agent acts in (default $OLIVARES_HOOK_PEP_TENANT) |
| `--timeout` | `duration` | `5s` | whole hook deadline, including stdin and filesystem resolution |
| `--token` | `string` | none | the agent's PEP bearer credential (default $OLIVARES_HOOK_PEP_TOKEN) |

#### Command: olivares codex-hook

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Governed PEP hook client for Codex: forward a Codex hook to the engine and relay the decision (deny-closed)

```
olivares codex-hook
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | account identity hint (default $OLIVARES_CODEX_HOOK_ACCOUNT) |
| `--agent` | `string` | none | agent identity hint (default $OLIVARES_CODEX_HOOK_AGENT) |
| `--endpoint` | `string` | none | governed PEP URL (default $OLIVARES_CODEX_HOOK_URL); --server is the canonical spelling |
| `--org` | `string` | none | org identity hint (default $OLIVARES_CODEX_HOOK_ORG) |
| `--server` | `string` | none | engine address (default $OLIVARES_SERVER_URL; the canonical spelling of --endpoint) |
| `--tenant` | `string` | none | the tenant the agent acts in (default $OLIVARES_CODEX_HOOK_TENANT) |
| `--timeout` | `duration` | `5s` | PEP request timeout |
| `--token` | `string` | none | the agent's PEP bearer credential (default $OLIVARES_CODEX_HOOK_TOKEN) |

#### Command: olivares commands

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Print the full command tree of this binary (diagnostic)

```
olivares commands
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares completion

Generate shell autocompletion scripts

```
olivares completion
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares completion bash

Generate bash autocompletion script

```
olivares completion bash
```

Declares no flags of its own; it takes those of [`olivares completion`](#command-olivares-completion) and the root command.

#### Command: olivares completion fish

Generate fish autocompletion script

```
olivares completion fish
```

Declares no flags of its own; it takes those of [`olivares completion`](#command-olivares-completion) and the root command.

#### Command: olivares completion powershell

Generate PowerShell autocompletion script

```
olivares completion powershell
```

Declares no flags of its own; it takes those of [`olivares completion`](#command-olivares-completion) and the root command.

#### Command: olivares completion zsh

Generate zsh autocompletion script

```
olivares completion zsh
```

Declares no flags of its own; it takes those of [`olivares completion`](#command-olivares-completion) and the root command.

#### Command: olivares config

Generate validated engine configuration (the non-interactive setup)

```
olivares config
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares config effective

Print configured OLIVARES_* values with secrets redacted

```
olivares config effective
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |
| `--strict` | `bool` | `false` | fail if any unrecognized OLIVARES_* environment key is present |

#### Command: olivares config generate

Compose a validated /etc/olivares/olivares.env (or k8s snippet) from flags

```
olivares config generate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | cross-tenant admin-role DSN or reference |
| `--allow-privileged-db-role` | `bool` | `false` | permit a superuser/BYPASSRLS Postgres role (DANGEROUS; disables the RLS backstop) |
| `--audit-signing-key-file` | `string` | none | operator-provisioned Ed25519 audit signing key file, a PKCS#8 PEM (openssl genpkey -algorithm ed25519) or the base64 of the 64-byte key (required external BYOK custody for postgres-prod) |
| `--checkpoint-interval` | `string` | none | audit checkpoint cadence override (e.g. 30m; default 1h) |
| `--data-dir` | `string` | none | data directory override (default the unit's /var/lib/olivares) |
| `--dsn` | `string` | none | store DSN or a file:/env: reference (required for postgres) |
| `--engine` | `string` | none | store engine override: sqlite or postgres (profile default: postgres for postgres-prod, sqlite otherwise) |
| `--force` | `bool` | `false` | overwrite --out if it already exists |
| `--grpc-client-ca` | `string` | none | PEM bundle of CAs for collector mTLS |
| `--grpc-listen` | `string` | `:8444` | gRPC listen address; the default is every interface, bind 127.0.0.1:8444 to restrict it |
| `--insecure` | `bool` | `false` | serve plaintext (loopback dev only) |
| `--known-regions` | `stringSlice` | `[]` | deployment-wide region codes (comma-separated; home region added implicitly) |
| `--license` | `string` | none | path to a commercial license file |
| `--listen` | `string` | `:8443` | HTTP (REST + console) listen address; the default is every interface (0.0.0.0), bind 127.0.0.1:8443 to restrict it |
| `--max-conns` | `int` | `0` | OLIVARES_DB_MAX_CONNS: Postgres app-pool cap per node (0 = engine default) |
| `--out` | `string` | `-` | output path (default - = stdout); for systemd use /etc/olivares/olivares.env |
| `--owner-dsn` | `string` | none | owner-role DSN or reference (enables the least-privilege owner/app split) |
| `--profile` | `string` | `single-node-prod` | install profile: eval \| single-node-prod \| postgres-prod \| k8s |
| `--region` | `string` | none | data-residency home region of this instance (e.g. eu) |
| `--tls-cert` | `string` | none | TLS certificate PEM path (with --tls-key) |
| `--tls-key` | `string` | none | TLS private key PEM path (with --tls-cert) |

#### Command: olivares config session-idle

Read or change optional idle session stops

```
olivares config session-idle
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares config session-idle get

Read the saved instance idle-stop setting

```
olivares config session-idle get
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares config session-idle`](#command-olivares-config-session-idle) and the root command.

#### Command: olivares config session-idle set

Save the idle-stop window; 0 turns it off

```
olivares config session-idle set
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--minutes` | `int` | `0` | minutes in idle before stopping (0 is off; enabled: 6–10080) |

#### Command: olivares config tracing

Read or change saved tracing settings without restarting the engine

```
olivares config tracing
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares config tracing get

Read saved and effective tracing choices and environment overrides

```
olivares config tracing get
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares config tracing`](#command-olivares-config-tracing) and the root command.

#### Command: olivares config tracing set

Save tracing choices and apply them now

```
olivares config tracing set
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--collector-insecure` | `bool` | `false` | allow a plaintext collector on a trusted network |
| `--enabled` | `bool` | `false` | record and export tracing |
| `--endpoint` | `string` | none | OTLP collector host or HTTP(S) URL (no credentials) |
| `--genai-compat` | `bool` | `false` | also emit legacy GenAI attributes |
| `--protocol` | `string` | `grpc` | grpc or http/protobuf |
| `--sample-ratio` | `float64` | `1` | root trace sampling ratio from 0 to 1 |
| `--service-name` | `string` | `olivares` | service name reported to the collector |

#### Command: olivares config validate

Validate configured OLIVARES_* environment keys and the files they name

```
olivares config validate
```

Declares no flags of its own; it takes those of [`olivares config`](#command-olivares-config) and the root command.

#### Command: olivares connector

Scaffold out-of-tree connector projects

```
olivares connector
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares connector init

Generate a connector repository from an archetype template

```
olivares connector init <name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | `string` | none | target directory (default ./&lt;connector part&gt;; non-empty dirs are refused) |
| `--module` | `string` | none | **required**. Go module path of the generated repository |
| `--plugin` | `bool` | `true` | emit cmd/&lt;vendor-connector&gt;/main.go and the sdk/plugin dependency |
| `--sdk-path` | `string` | none | DEV: path to a local checkout of the upstream repo's sdk/ for replace directives |
| `--template` | `string` | none | **required**. archetype template: content-source \| access-edge-source \| output-sink \| agent-surface \| model-provider |

#### Command: olivares consoleviews

Manage saved console views (filter and parameter sets)

```
olivares consoleviews
```

Aliases: `views`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares consoleviews create

Save a new view

```
olivares consoleviews create
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--description` | `string` | none | an optional description |
| `--feature-id` | `string` | none | the console feature this view belongs to (lowercase slug, required) |
| `--name` | `string` | none | the view's name, unique per feature and owner (required) |
| `--params` | `string` | none | the view's parameters as a JSON object |
| `--params-file` | `string` | none | read the parameters JSON from a file; '-' reads stdin |
| `--shared` | `bool` | `false` | make the view visible to the whole tenant (only you can still change it) |

#### Command: olivares consoleviews get

Show one saved view in full

```
olivares consoleviews get <view-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares consoleviews`](#command-olivares-consoleviews) and the root command.

#### Command: olivares consoleviews ls

List the views you can see

```
olivares consoleviews ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--feature-id` | `string` | none | only views belonging to this console feature |

#### Command: olivares consoleviews rm

Delete your own saved view

```
olivares consoleviews rm <view-id>
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares consoleviews update

Replace the writable fields of your own view

```
olivares consoleviews update <view-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--description` | `string` | none | the description; omitting it CLEARS the stored one |
| `--name` | `string` | none | the view's name (required: this is a replace, not a patch) |
| `--params` | `string` | none | the view's parameters as a JSON object |
| `--params-file` | `string` | none | read the parameters JSON from a file; '-' reads stdin |
| `--shared` | `bool` | `false` | share with the tenant; omitting it makes the view private again |

#### Command: olivares db

Prepare and verify the database before serving (Postgres roles, RLS posture)

```
olivares db
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |

#### Command: olivares db activate-directory-writer

Activate the User authority writer protocol on a stopped store (reopen required)

```
olivares db activate-directory-writer
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | who performs the ceremony (recorded in the engine log); explicit, never taken from the environment |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--expected-generation` | `int64` | `0` | the predecessor generation (1 on a fresh estate); activates staged or enforced legacy to target generation+1, or verifies that exact completed retry |
| `--owner-dsn` | `string` | none | Postgres only: owner-role DSN used at boot (accepts a file:/env: reference); leave empty for the single-role setup |
| `--reason` | `string` | none | why the rollout is complete (recorded in the engine log) |
| `--writers-drained` | `bool` | `false` | assert that NO old writer transaction is in flight (every engine on this store is stopped) |
| `--writers-upgraded` | `bool` | `false` | assert that EVERY writer process runs a binary carrying the directory writer wrapper |

#### Command: olivares db check

Probe a DSN's role posture and report whether the engine will accept it (read-only)

```
olivares db check
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | cross-tenant admin-role DSN to probe (must be BYPASSRLS, NOT a superuser). Accepts a file:/env: reference |
| `--dsn` | `string` | none | application-role DSN to probe (must be NOSUPERUSER NOBYPASSRLS). Accepts a file:/env: reference |
| `--engine` | `string` | `postgres` | store engine the DSNs target: postgres or sqlite |
| `--owner-dsn` | `string` | none | owner-role DSN to probe (must be NOSUPERUSER NOBYPASSRLS). Accepts a file:/env: reference |
| `--strict` | `bool` | `false` | exit 1 for a proven boot refusal, or 6 when store access prevents a verdict |

#### Command: olivares db init

Provision the least-privilege Postgres roles + database idempotently (no psql by hand)

```
olivares db init
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-password` | `string` | none | admin role password (prefer --admin-password-file) |
| `--admin-password-file` | `string` | none | read the admin role password from a file, or - for stdin |
| `--admin-role` | `string` | none | cross-tenant admin role for --admin-dsn (NOSUPERUSER BYPASSRLS), which the server needs at every start to list the tenants unless the tenant inventory is installed. Empty = not provisioned; with --data-dir on a new installation a name is generated when the superuser DSN can create it |
| `--app-password` | `string` | none | application role password (prefer --app-password-file) |
| `--app-password-file` | `string` | none | read the application role password from a file, or - for stdin |
| `--app-role` | `string` | none | application role (runtime traffic; NOSUPERUSER NOBYPASSRLS; default olivares_app; with --data-dir, generated) |
| `--data-dir` | `string` | none | prepare quickstart's PostgreSQL for this installation data directory: names generated for it, private DSN files saved under it (without --data-dir, db init keeps the classic result: database olivares, role olivares_app, nothing saved) |
| `--database` | `string` | none | application database name to create/own (default olivares; with --data-dir, generated for that installation) |
| `--install-directory-inventory` | `bool` | `false` | install ONLY (no provisioning, no grants): install and attest the closed tenant inventory on a database the engine has already migrated, so retention, legal hold and audit checkpoints cover every tenant without --admin-dsn; the database and role names come from --data-dir's saved configuration unless named |
| `--owner-password` | `string` | none | owner role password (prefer --owner-password-file) |
| `--owner-password-file` | `string` | none | read the owner role password from a file, or - for stdin |
| `--owner-role` | `string` | none | SEPARATE owner role that owns the schema and runs DDL (enables the least-privilege split). Empty = the app role owns the schema; with --data-dir a separate owner is generated unless this is passed empty. Use on a FRESH database; adopting the split on an existing single-role db needs a manual REASSIGN OWNED first (see deploy/postgres/README.md) |
| `--print-sql` | `bool` | `false` | print the provisioning SQL (passwords redacted) and exit, without connecting |
| `--sslmode` | `string` | none | libpq sslmode (default verify-full for the printed DSN hints; with --data-dir, prefer for local hosts/sockets and verify-full for remote hosts; preserves an explicit DSN mode) |
| `--superuser-dsn` | `string` | none | superuser / maintenance DSN used ONLY to provision (e.g. postgres://postgres@host:5432/postgres). Accepts a file:/env: reference |

#### Command: olivares db pg-service-file

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Write a private PostgreSQL service file for the internal client bridge

```
olivares db pg-service-file <file>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dsn` | `string` | none | **required**. connection reference for the internal PostgreSQL client bridge |

#### Command: olivares ddil

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Air-gap DDIL bundles: export, verify and import governance state across a disconnected gap

```
olivares ddil
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares ddil export

Assemble and sign a DDIL bundle from the local governance store

```
olivares ddil export
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--evidence` | `stringArray` | `[]` | evidence file as name=path (repeatable) |
| `--expires` | `duration` | `0s` | bundle lifetime from creation (zero means no expiry) |
| `--from-seq` | `int64` | `1` | first ledger sequence number to include |
| `--max-staleness` | `duration` | `0s` | per-tenant policy freshness bound carried with the snapshot |
| `--no-policy` | `bool` | `false` | omit the active policy snapshot plane |
| `--notes` | `string` | none | optional bundle notes |
| `--out` | `string` | none | **required**. output DDIL bundle file |
| `--segment-events` | `int` | `10000` | maximum events per audit segment |
| `--sign-key` | `string` | none | **required**. Ed25519 private key (base64 key/seed, or @file) |
| `--tenant` | `string` | none | tenant id to export (default $OLIVARES_TENANT) |

#### Command: olivares ddil import

Verify, reconcile and apply a DDIL courier bundle fail-closed

```
olivares ddil import
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--audit-out` | `string` | none | local WORM archive directory for carried audit segments |
| `--bundle` | `string` | none | **required**. DDIL courier bundle file |
| `--checkpoint-pubkey` | `stringArray` | `[]` | checkpoint public key pin for staged archive verification (repeatable; raw Ed25519 or &lt;alg&gt;:&lt;base64 DER SPKI&gt;) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--event-pubkey` | `stringArray` | `[]` | per-event Ed25519 public key pin for staged archive verification (repeatable), optionally epoch-FENCED as "&lt;base64&gt;@&lt;last_seq&gt;" or "&lt;base64&gt;@&lt;lo&gt;:&lt;hi&gt;"; a bare key is the current generation (pin every retired generation with its boundary to fence it) |
| `--evidence-out` | `string` | none | directory under which carried evidence is extracted read-only |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pubkey` | `string` | none | **required**. pinned raw Ed25519 bundle public key (base64, or @file) |
| `--source-tenant` | `string` | none | tenant that exported the bundle, when it is another one than --tenant |
| `--tenant` | `string` | none | tenant that is allowed to receive the bundle (default $OLIVARES_TENANT) |

#### Command: olivares ddil keygen

Generate an Ed25519 DDIL transport keypair

```
olivares ddil keygen
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--out` | `string` | none | write the base64 private seed to this 0600 file |

#### Command: olivares ddil verify

Verify and inspect a DDIL courier bundle without applying it

```
olivares ddil verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--bundle` | `string` | none | **required**. DDIL courier bundle file |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pubkey` | `string` | none | **required**. pinned raw Ed25519 public key (base64, or @file) |

#### Command: olivares deactivate

Free this server's activation slot so the key can be used on another server

```
olivares deactivate [-]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory of the service (default /var/lib/olivares on package installs) |
| `--key-file` | `string` | none | read the activation key from a file instead of prompting |

#### Command: olivares doctor

Check this host's installation and say what to fix

```
olivares doctor
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--airgap` | `bool` | `false` | verify air-gap zero-egress posture (fail-closed mode, allowlist syntax, offline repos) |
| `--audit-tenant` | `string` | none | also run strict local audit verification for this tenant |
| `--binary` | `string` | none | installed olivares binary (default: this executable) |
| `--ca-cert` | `string` | none | PEM trust anchor (default &lt;data-dir&gt;/tls.crt) |
| `--check-updates` | `bool` | `false` | also run the signed channel check (network; may record fresh CRL observations) |
| `--config` | `string` | none | service env file (default follows --mode) |
| `--data-dir` | `string` | none | service data directory (default $OLIVARES_DATA_DIR, else follows --mode) |
| `--dsn` | `string` | none | store DSN, as serve is given it (a file:&lt;path&gt; or env:&lt;VAR&gt; reference too); default the store of the service, else the one the data directory records |
| `--engine` | `string` | `sqlite` | store engine, as serve is given it: sqlite or postgres |
| `--init` | `string` | `auto` | init adapter: auto \| systemd \| openrc \| launchd |
| `--mode` | `string` | `auto` | service scope: auto \| user \| system (auto: system as root, else this account's installation or the host's only one) |
| `--server` | `string` | `https://127.0.0.1:8443` | local engine origin (default: the bind the running engine recorded in &lt;data-dir&gt;/console.json, else https://127.0.0.1:8443). Passing it wins over the recording and must be an https origin |
| `--timeout` | `duration` | `10s` | deadline for each init/network subprocess |
| `--unit` | `string` | none | service unit/plist path (default follows --mode and --init) |

#### Command: olivares dr

Disaster recovery: ledger-continuity-safe backup and restore

```
olivares dr
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares dr backup

Write a ledger-continuity-safe DR bundle

```
olivares dr backup
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql |
| `--allow-cleartext` | `bool` | `false` | _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--allow-unverified` | `bool` | `false` | capture even if a tenant chain fails verification at backup time (NOT recommended) |
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--gfs-daily` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N days (0 = tier off) |
| `--gfs-keep-last` | `int` | `0` | GFS retention: always keep the N newest bundles regardless of period |
| `--gfs-monthly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N months |
| `--gfs-weekly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N ISO weeks |
| `--gfs-yearly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N years |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--notes` | `string` | none | free-form operator note recorded in the manifest (no secrets) |
| `--offsite-access-key-id-file` | `string` | none | file holding the offsite access key id (credential by reference; falls back to $AWS_ACCESS_KEY_ID) |
| `--offsite-bucket` | `string` | none | offsite bucket for DR bundles (set to enable offsite replication) |
| `--offsite-endpoint` | `string` | none | S3-compatible endpoint for offsite replication (R2/MinIO/Wasabi); empty = AWS S3 from --offsite-region |
| `--offsite-immutable` | `bool` | `false` | append-only offsite writer: lock the replicated bundle in S3 Object Lock COMPLIANCE mode for the finest --gfs-* period and never delete offsite (prune with dr prune --offsite and a separate credential) |
| `--offsite-path-style` | `bool` | `false` | force path-style S3 addressing (implied by a custom --offsite-endpoint) |
| `--offsite-prefix` | `string` | none | key prefix within the offsite bucket |
| `--offsite-region` | `string` | none | offsite region (default us-east-1; Cloudflare R2 uses 'auto') |
| `--offsite-secret-access-key-file` | `string` | none | file holding the offsite secret access key (credential by reference; falls back to $AWS_SECRET_ACCESS_KEY) |
| `--offsite-session-token-file` | `string` | none | optional file holding an STS session token (falls back to $AWS_SESSION_TOKEN) |
| `--out` | `string` | none | **required**. path to write the DR bundle to (required) |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--pg-dump` | `string` | `pg_dump` | pg_dump executable (Postgres engine only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--pitr-ref` | `string` | none | Postgres only: build a keys+manifest companion bundle for a point-in-time-recovery archive (no store bytes); the value is a human pointer to the WAL archive |
| `--retain-days` | `int` | `0` | after a successful write, prune sibling *.drbundle files older than N days in the --out directory (0 = keep all). The offsite mirror keeps longer (3-2-1) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--snapshot-file` | `string` | none | Postgres only: use this pre-made dump as the store snapshot instead of running pg_dump (e.g. produced by a postgres-client sidecar) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares dr drill

Drill synthetic-ledger continuity and print measured RTO

```
olivares dr drill
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--events` | `int` | `500` | ledger events to seed in the ephemeral estate |
| `--from` | `string` | none | drill this real SQLite DR bundle in a throwaway directory instead of a synthetic ledger, and seal the report in the audit ledger |
| `--keep-artifacts` | `bool` | `false` | keep the scratch dir instead of removing it (debugging) |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--no-record` | `bool` | `false` | with --from: a dry run, do not seal the report in the audit ledger |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--pg-dump` | `string` | `pg_dump` | pg_dump executable (with --scratch-dsn only) |
| `--pg-restore` | `string` | `pg_restore` | pg_restore executable (with --scratch-dsn only) |
| `--rpo-target` | `duration` | `0s` | with --from: the oldest restore point you accept, for example 24h (0 sets none) |
| `--rto-target` | `duration` | `0s` | with --from: the RTO the restore must meet, for example 30m (0 sets none) |
| `--scratch-dsn` | `string` | none | also run the drill on PostgreSQL: a superuser maintenance DSN of the server (the role olivares setup uses), where throwaway databases and roles are created and dropped and the tenant inventory is restored; accepts a file:/env: reference only |

#### Command: olivares dr inspect

Print a DR bundle's manifest (no KEK needed; no secrets shown)

```
olivares dr inspect
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--in` | `string` | none | **required**. DR bundle to inspect (required) |

#### Command: olivares dr ls

List DR bundles (local, or --offsite for the S3/R2 mirror)

```
olivares dr ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | `string` | none | local backup directory (default &lt;data-dir&gt;/backups) |
| `--max-age` | `duration` | `0s` | with --offsite: exit 7 when the newest offsite bundle is older than this (missing-backup alert; 0 = off) |
| `--offsite` | `bool` | `false` | list the offsite mirror instead of the local directory |
| `--offsite-access-key-id-file` | `string` | none | file holding the offsite access key id (credential by reference; falls back to $AWS_ACCESS_KEY_ID) |
| `--offsite-bucket` | `string` | none | offsite bucket for DR bundles (set to enable offsite replication) |
| `--offsite-endpoint` | `string` | none | S3-compatible endpoint for offsite replication (R2/MinIO/Wasabi); empty = AWS S3 from --offsite-region |
| `--offsite-path-style` | `bool` | `false` | force path-style S3 addressing (implied by a custom --offsite-endpoint) |
| `--offsite-prefix` | `string` | none | key prefix within the offsite bucket |
| `--offsite-region` | `string` | none | offsite region (default us-east-1; Cloudflare R2 uses 'auto') |
| `--offsite-secret-access-key-file` | `string` | none | file holding the offsite secret access key (credential by reference; falls back to $AWS_SECRET_ACCESS_KEY) |
| `--offsite-session-token-file` | `string` | none | optional file holding an STS session token (falls back to $AWS_SESSION_TOKEN) |

#### Command: olivares dr prune

Apply GFS retention to the offsite S3/R2 mirror with its own credential

```
olivares dr prune
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--gfs-daily` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N days (0 = tier off) |
| `--gfs-keep-last` | `int` | `0` | GFS retention: always keep the N newest bundles regardless of period |
| `--gfs-monthly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N months |
| `--gfs-weekly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N ISO weeks |
| `--gfs-yearly` | `int` | `0` | GFS retention: keep the newest bundle of each of the last N years |
| `--offsite` | `bool` | `false` | prune the offsite mirror (required: this command never touches local bundles) |
| `--offsite-access-key-id-file` | `string` | none | file holding the offsite access key id (credential by reference; falls back to $AWS_ACCESS_KEY_ID) |
| `--offsite-bucket` | `string` | none | offsite bucket for DR bundles (set to enable offsite replication) |
| `--offsite-endpoint` | `string` | none | S3-compatible endpoint for offsite replication (R2/MinIO/Wasabi); empty = AWS S3 from --offsite-region |
| `--offsite-path-style` | `bool` | `false` | force path-style S3 addressing (implied by a custom --offsite-endpoint) |
| `--offsite-prefix` | `string` | none | key prefix within the offsite bucket |
| `--offsite-region` | `string` | none | offsite region (default us-east-1; Cloudflare R2 uses 'auto') |
| `--offsite-secret-access-key-file` | `string` | none | file holding the offsite secret access key (credential by reference; falls back to $AWS_SECRET_ACCESS_KEY) |
| `--offsite-session-token-file` | `string` | none | optional file holding an STS session token (falls back to $AWS_SESSION_TOKEN) |

#### Command: olivares dr pull

Download a DR bundle from the offsite S3/R2 target

```
olivares dr pull
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--name` | `string` | none | **required**. offsite bundle name to download (required) |
| `--offsite-access-key-id-file` | `string` | none | file holding the offsite access key id (credential by reference; falls back to $AWS_ACCESS_KEY_ID) |
| `--offsite-bucket` | `string` | none | offsite bucket for DR bundles (set to enable offsite replication) |
| `--offsite-endpoint` | `string` | none | S3-compatible endpoint for offsite replication (R2/MinIO/Wasabi); empty = AWS S3 from --offsite-region |
| `--offsite-path-style` | `bool` | `false` | force path-style S3 addressing (implied by a custom --offsite-endpoint) |
| `--offsite-prefix` | `string` | none | key prefix within the offsite bucket |
| `--offsite-region` | `string` | none | offsite region (default us-east-1; Cloudflare R2 uses 'auto') |
| `--offsite-secret-access-key-file` | `string` | none | file holding the offsite secret access key (credential by reference; falls back to $AWS_SECRET_ACCESS_KEY) |
| `--offsite-session-token-file` | `string` | none | optional file holding an STS session token (falls back to $AWS_SESSION_TOKEN) |
| `--out` | `string` | none | **required**. local path to write the bundle to (required) |

#### Command: olivares dr push

Upload an existing DR bundle to the offsite S3/R2 target

```
olivares dr push
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--in` | `string` | none | **required**. local DR bundle to upload (required) |
| `--offsite-access-key-id-file` | `string` | none | file holding the offsite access key id (credential by reference; falls back to $AWS_ACCESS_KEY_ID) |
| `--offsite-bucket` | `string` | none | offsite bucket for DR bundles (set to enable offsite replication) |
| `--offsite-endpoint` | `string` | none | S3-compatible endpoint for offsite replication (R2/MinIO/Wasabi); empty = AWS S3 from --offsite-region |
| `--offsite-path-style` | `bool` | `false` | force path-style S3 addressing (implied by a custom --offsite-endpoint) |
| `--offsite-prefix` | `string` | none | key prefix within the offsite bucket |
| `--offsite-region` | `string` | none | offsite region (default us-east-1; Cloudflare R2 uses 'auto') |
| `--offsite-secret-access-key-file` | `string` | none | file holding the offsite secret access key (credential by reference; falls back to $AWS_SECRET_ACCESS_KEY) |
| `--offsite-session-token-file` | `string` | none | optional file holding an STS session token (falls back to $AWS_SESSION_TOKEN) |

#### Command: olivares dr restore

Restore a DR bundle and verify ledger continuity (non-zero exit if not safe)

```
olivares dr restore
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql |
| `--allow-legacy-unsigned` | `bool` | `false` | accept a separately authenticated bundle without the keyed manifest signature (migration exception) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--files-root` | `string` | none | restore the registered folders under this directory (one subdirectory each) instead of their registered paths, for a new host |
| `--folder` | `string` | none | restore only one registered folder (by ref, tree ID, or registered path) atomically without touching the store, signing keys, or other workspaces |
| `--force` | `bool` | `false` | overwrite existing keys / store file in the data dir. Postgres: also replace the objects of an occupied target database, in one transaction (needs --operator and --reason; without it an occupied target is refused) |
| `--in` | `string` | none | **required**. DR bundle to restore (required) |
| `--in-place` | `bool` | `false` | replace a LIVE data dir safely: stage + verify BEFORE promoting, auto-preserving the current store/keys as *.pre-restore-&lt;ts&gt; (sqlite only) |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--operator` | `string` | none | who is performing this restore (required when the restore REPLACES an existing estate; recorded in the restored ledger). A declaration, not an authentication: the console's dual-control gate does not reach this path |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--pg-dump` | `string` | `pg_dump` | pg_dump executable for the safety copy taken before --force replaces an occupied Postgres database (needs --admin-dsn) |
| `--pg-restore` | `string` | `pg_restore` | pg_restore executable (Postgres engine only) |
| `--reason` | `string` | none | why this restore is being performed: an incident id or change reference (required when the restore REPLACES an existing estate; recorded in the restored ledger) |
| `--superuser-dsn` | `string` | none | Postgres logical restore only: explicit DBA connection to the target database, used solely to restore isolated directory inventory authority; accepts a file:/env: reference |

#### Command: olivares dr restore-folder

Get one folder's files back from a backup, into a new subfolder of it

```
olivares dr restore-folder
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql |
| `--allow-cleartext` | `bool` | `false` | _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--folder` | `string` | none | **required**. the folder's reference, or its registered path (required) |
| `--in` | `string` | none | **required**. the DR bundle: a file, or the name of one of the engine's own backups (required) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--to` | `string` | none | the new subfolder to restore into, relative to the folder; it must not exist (default restored-&lt;YYYYMMDD&gt;) |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares dr restore-status

Read the destination's restore controls without opening the engine

```
olivares dr restore-status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: NOSUPERUSER BYPASSRLS role DSN. REQUIRED to run pg_dump directly (it keeps row_security=off and ABORTS as the application role under FORCE RLS); also used for the cross-tenant org list, without which a backup may MISS tenants; see deploy/postgres/01-app-role.sql |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE). It runs the migrations AND is the pg_restore target, so the restored objects are owned by the owner exactly as the source's are. Accepts a file:/env: reference |

#### Command: olivares dr status

Show the engine's backup schedule, last backup, last restore test and where the copies are

```
olivares dr status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares dr target

Register the backup disk the scheduled backups write to

```
olivares dr target (<mountpoint> | --default)
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--default` | `bool` | `false` | write the scheduled backups to the engine's own backup directory again |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares dr tree-pack

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: pack the accounts tree of a backup (the engine's child)

```
olivares dr tree-pack
```

Declares no flags of its own; it takes those of [`olivares dr`](#command-olivares-dr) and the root command.

#### Command: olivares dr tree-unpack

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

internal: restore the accounts tree of a backup (the engine's child)

```
olivares dr tree-unpack
```

Declares no flags of its own; it takes those of [`olivares dr`](#command-olivares-dr) and the root command.

#### Command: olivares dr verify

Test a DR bundle WITHOUT touching the live data dir (the DR drill)

```
olivares dr verify
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-legacy-unsigned` | `bool` | `false` | accept a separately authenticated bundle without the keyed manifest signature (migration exception) |
| `--in` | `string` | none | **required**. DR bundle to verify (required) |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--pg-restore` | `string` | `pg_restore` | pg_restore executable (PostgreSQL bundle with --scratch-dsn only) |
| `--scratch-dsn` | `string` | none | PostgreSQL bundle only: a superuser maintenance DSN of the server (the role olivares setup uses), where a throwaway database and roles are created and dropped and the tenant inventory is restored, to restore the bundle there and verify the full chain; accepts a file:/env: reference only |

#### Command: olivares edition-switch

Verify local activation credentials and switch or refresh the entitled OS package

```
olivares edition-switch
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory of the service (default /var/lib/olivares) |
| `--from-unit` | `bool` | `false` | _hidden_. invoked by olivares-edition-switch.service |

<h4 id="command-enterprise">Command: olivares enterprise</h4>

Turn off Olivares AI Business add-ons left on in this server's data directory

```
olivares enterprise
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

<h4 id="command-enterprise-disable">Command: olivares enterprise disable</h4>

Turn off Olivares AI Business add-ons in the activation manifest; it turns none on

```
olivares enterprise disable <add-on|full>...
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | who the audit record names (default: current user@host) |
| `--data-dir` | `string` | none | the engine's data directory (default: the platform's) |
| `-y`, `--yes` | `bool` | `false` | disable without the confirmation prompt |

#### Command: olivares exit-codes

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

What the exit codes of olivares mean

```
olivares exit-codes
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares files

Convert local documents to Markdown

```
olivares files
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares files convert

Create Markdown beside a document, preserving the original

```
olivares files convert <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--json` | `bool` | `false` | Print the Markdown path as JSON |
| `--ocr-endpoint` | `string` | none | Local OCR base URL (loopback or this host) |
| `--ocr-model` | `string` | none | Declared model alias Unlimited-OCR-2@sha256:&lt;digest&gt; (weights are not verified) |

#### Command: olivares first-boot

Show this installation's console address and the state of first setup

```
olivares first-boot
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--new-token` | `bool` | `false` | mint a replacement one-time setup token and print it once; refused after an administrator exists |

#### Command: olivares firstparty-bins

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

List the first-party connector plugins embedded in this binary (diagnostic)

```
olivares firstparty-bins
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--require` | `stringSlice` | `[]` | comma-separated plugin binary names that MUST be embedded (exit non-zero otherwise) |

#### Command: olivares git

Git repositories in your folders: accept one whose configuration can run programs

```
olivares git
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares git trust

Show a Git repository on the server and accept its configuration as it is now

```
olivares git trust <path>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--folder` | `string` | none | the folder that holds the repository (its ref) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--session` | `string` | none | the session whose own folder holds the repository (its ref) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--undo` | `bool` | `false` | end your acceptance of the repository |
| `-y`, `--yes` | `bool` | `false` | accept without asking |

#### Command: olivares gitpublish

Publish through governed git targets: push, pull request, merge

```
olivares gitpublish
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `4m15s` | **inherited**, _hidden_. request timeout (covers the engine's full publication budget: admission, the 2m dispatch deadline, settle and release) |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares gitpublish intents

Follow, reconcile and close publication requests

```
olivares gitpublish intents
```

Declares no flags of its own; it takes those of [`olivares gitpublish`](#command-olivares-gitpublish) and the root command.

#### Command: olivares gitpublish intents abandon

Take responsibility for an intent that cannot resolve

```
olivares gitpublish intents abandon <intent-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--reason` | `string` | none | bounded note (256 bytes) recorded with the abandonment |

#### Command: olivares gitpublish intents get

Show one publication intent

```
olivares gitpublish intents get <intent-id>
```

Aliases: `show`, `status`

Declares no flags of its own; it takes those of [`olivares gitpublish intents`](#command-olivares-gitpublish-intents) and the root command.

#### Command: olivares gitpublish intents ls

List the publication intents of one target

```
olivares gitpublish intents ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--target` | `string` | none | the target whose intents to list |

#### Command: olivares gitpublish intents observations

List every observation of one publication intent

```
olivares gitpublish intents observations <intent-id>
```

Declares no flags of its own; it takes those of [`olivares gitpublish intents`](#command-olivares-gitpublish-intents) and the root command.

#### Command: olivares gitpublish intents reconcile

Read the host again for one uncertain intent

```
olivares gitpublish intents reconcile <intent-id>
```

Declares no flags of its own; it takes those of [`olivares gitpublish intents`](#command-olivares-gitpublish-intents) and the root command.

#### Command: olivares gitpublish merge

Merge a pull request whose head is still the reviewed sha

```
olivares gitpublish merge <target-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--acknowledge-intent` | `string` | none | id of an abandoned intent that holds this scope (target administration at AAL3) |
| `--expected-head` | `string` | none | the reviewed head sha; a moved head refuses the merge |
| `--method` | `string` | none | merge method: merge, squash or rebase (rebase is refused on GitLab) |
| `--number` | `int` | `0` | the pull request number on the host |
| `--operation-id` | `string` | none | caller-chosen id of this publication request; the same id re-sent returns the recorded intent |

#### Command: olivares gitpublish pull-request

Open a pull request from a prefixed branch into a merge base

```
olivares gitpublish pull-request <target-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--acknowledge-intent` | `string` | none | id of an abandoned intent that holds this scope (target administration at AAL3) |
| `--base` | `string` | none | merge base to publish into (one of the target's merge bases) |
| `--body` | `string` | none | pull request description |
| `--commit` | `string` | none | the head commit sha the request is framed on |
| `--draft` | `bool` | `false` | open as a draft |
| `--head-ref` | `string` | none | branch under the target's push prefix to publish from |
| `--operation-id` | `string` | none | caller-chosen id of this publication request; the same id re-sent returns the recorded intent |
| `--title` | `string` | none | pull request title |

#### Command: olivares gitpublish push

Push one exact commit to a branch under the target's prefix

```
olivares gitpublish push <target-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--acknowledge-intent` | `string` | none | id of an abandoned intent that holds this scope (target administration at AAL3) |
| `--commit` | `string` | none | exact commit sha to publish |
| `--expected-old` | `string` | none | the branch's expected current sha; empty leases an absent branch |
| `--operation-id` | `string` | none | caller-chosen id of this publication request; the same id re-sent returns the recorded intent |
| `--ref` | `string` | none | full ref to push, refs/heads/&lt;branch&gt; under the target's push prefix |
| `--session-run` | `string` | none | id of the session run whose folder holds the commit |
| `--tree` | `string` | none | the commit's tree sha, checked in the server repository |

#### Command: olivares gitpublish targets

Read publication targets

```
olivares gitpublish targets
```

Declares no flags of its own; it takes those of [`olivares gitpublish`](#command-olivares-gitpublish) and the root command.

#### Command: olivares gitpublish targets get

Show one publication target

```
olivares gitpublish targets get <target-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares gitpublish targets`](#command-olivares-gitpublish-targets) and the root command.

#### Command: olivares gitpublish targets ls

List publication targets

```
olivares gitpublish targets ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares gitpublish targets`](#command-olivares-gitpublish-targets) and the root command.

#### Command: olivares governance

Inspect the governance plane: what is stopped, and why

```
olivares governance
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares governance approvals

The approval queue: what is waiting on a human, and who decided what

```
olivares governance approvals
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance approvals approve

Approve a request that waits for a person

```
olivares governance approvals approve <approval-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--expires-in` | `duration` | `0s` | how long the approval lasts, e.g. 4h (Olivares AI Business); never longer than the request asked for |
| `--note` | `string` | none | why you decided (kept with your vote) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares governance approvals decisions

Who voted which way on one approval, and why

```
olivares governance approvals decisions <approval-id>
```

Declares no flags of its own; it takes those of [`olivares governance approvals`](#command-olivares-governance-approvals) and the root command.

#### Command: olivares governance approvals get

Show one approval

```
olivares governance approvals get <approval-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance approvals`](#command-olivares-governance-approvals) and the root command.

#### Command: olivares governance approvals ls

List approvals, pending and decided

```
olivares governance approvals ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--action` | `string` | none | only approvals gating this action |
| `--cursor` | `string` | none | continue from the cursor printed by the previous page |
| `--limit` | `int` | `0` | maximum rows to return in one page (left out: the engine's default) |
| `--status` | `string` | none | only approvals in this status (e.g. pending) |

#### Command: olivares governance approvals reject

Reject a request that waits for a person

```
olivares governance approvals reject <approval-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--note` | `string` | none | why you decided (kept with your vote) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares governance breakglass

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Break-glass grants (requires Olivares AI Business)

```
olivares governance breakglass
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance breakglass get

Show a break-glass grant (requires Olivares AI Business)

```
olivares governance breakglass get <grant-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance breakglass`](#command-olivares-governance-breakglass) and the root command.

#### Command: olivares governance breakglass ls

List break-glass grants (requires Olivares AI Business)

```
olivares governance breakglass ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cursor` | `string` | none | continue from the cursor printed by the previous page |
| `--limit` | `int` | `0` | maximum rows to return in one page (left out: the engine's default) |
| `--status` | `string` | none | filter by status |

#### Command: olivares governance breakglass uses

Show actions under a break-glass grant (requires Olivares AI Business)

```
olivares governance breakglass uses <grant-id>
```

Declares no flags of its own; it takes those of [`olivares governance breakglass`](#command-olivares-governance-breakglass) and the root command.

#### Command: olivares governance killswitch

The estate-wide and per-scope stops that deny work while they are active

```
olivares governance killswitch
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance killswitch ls

List kill switches, active and historical

```
olivares governance killswitch ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cursor` | `string` | none | continue from the cursor printed by the previous page |
| `--limit` | `int` | `0` | maximum rows to return in one page (left out: the engine's default) |
| `--status` | `string` | none | only switches in this status (e.g. active) |

#### Command: olivares governance killswitch state

Whether the estate is stopped, and every kill switch active right now

```
olivares governance killswitch state
```

Aliases: `status`

Declares no flags of its own; it takes those of [`olivares governance killswitch`](#command-olivares-governance-killswitch) and the root command.

#### Command: olivares governance nhi

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Agent identity lifecycle requires Olivares AI Business

```
olivares governance nhi
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance pdp

The policy decision point: which revision is actually deciding, and is it in force

```
olivares governance pdp
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance pdp active

Which policy this process is deciding with, and whether it is fully in force

```
olivares governance pdp active
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | none | **required**. policy surface to read (required; the engine states which are legal) |

#### Command: olivares governance pdp get-version

One stored revision, with the policy document itself

```
olivares governance pdp get-version <revision>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | none | **required**. policy surface to read (required; the engine states which are legal) |

#### Command: olivares governance pdp tests

The stored test results for a policy revision

```
olivares governance pdp tests
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | none | **required**. policy surface to read (required; the engine states which are legal) |
| `--revision` | `int64` | `0` | a specific revision (default: the newest with a stored artifact) |

#### Command: olivares governance pdp versions

Every stored policy revision, both surfaces, metadata only

```
olivares governance pdp versions
```

Declares no flags of its own; it takes those of [`olivares governance pdp`](#command-olivares-governance-pdp) and the root command.

#### Command: olivares governance rbac

Who can do what: the grant vocabulary, the custom roles and the scoped grants

```
olivares governance rbac
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance rbac catalog

The vocabulary a grant can be built from

```
olivares governance rbac catalog
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac delegation-authority

What the calling principal may delegate, and where

```
olivares governance rbac delegation-authority
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac filters

Inheritance filters: where rights from above a node stop applying

```
olivares governance rbac filters
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac filters get

One inheritance filter

```
olivares governance rbac filters get <filter-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance rbac filters`](#command-olivares-governance-rbac-filters) and the root command.

#### Command: olivares governance rbac filters ls

List every inheritance filter

```
olivares governance rbac filters ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares governance rbac filters`](#command-olivares-governance-rbac-filters) and the root command.

#### Command: olivares governance rbac filters rm

Remove an inheritance filter

```
olivares governance rbac filters rm <filter-id>
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares governance rbac filters set

Stop rights from above a node for one resource class

```
olivares governance rbac filters set <workspace|agent_group|folder> <ref> --class <kind>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--class` | `string` | none | **required**. the resource class the filter stops (a scope-tree kind) |

#### Command: olivares governance rbac grants

The scoped grants in force: who holds what, where

```
olivares governance rbac grants
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac grants add

Grant a folder to a person, a group or a department

```
olivares governance rbac grants add
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--department` | `string` | none | the id of the department (Olivares AI Business) |
| `--expires` | `string` | none | when the grant ends, RFC 3339 (Olivares AI Business) |
| `--folder` | `string` | none | the folder's name, as Files shows it, or its resource id |
| `--group` | `string` | none | the id of the directory group (Olivares AI Business) |
| `--note` | `string` | none | why it was granted, for the people who review it |
| `--role` | `string` | none | viewer to read, editor to work |
| `--user` | `string` | none | the person's id |

#### Command: olivares governance rbac grants get

One scoped grant

```
olivares governance rbac grants get <id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance rbac grants`](#command-olivares-governance-rbac-grants) and the root command.

#### Command: olivares governance rbac grants ls

List every scoped grant

```
olivares governance rbac grants ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares governance rbac grants`](#command-olivares-governance-rbac-grants) and the root command.

#### Command: olivares governance rbac grants rm

Remove a scoped grant

```
olivares governance rbac grants rm <id>
```

Aliases: `remove`, `revoke`

Declares no flags of its own; it takes those of [`olivares governance rbac grants`](#command-olivares-governance-rbac-grants) and the root command.

#### Command: olivares governance rbac permission-groups

Named bundles of permissions that roles reuse

```
olivares governance rbac permission-groups
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac permission-groups get

One permission group, with its members

```
olivares governance rbac permission-groups get <name>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance rbac permission-groups`](#command-olivares-governance-rbac-permission-groups) and the root command.

#### Command: olivares governance rbac permission-groups ls

List the permission groups

```
olivares governance rbac permission-groups ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares governance rbac permission-groups`](#command-olivares-governance-rbac-permission-groups) and the root command.

#### Command: olivares governance rbac rights

Which trustee rights a subject holds at a node, and the node's path

```
olivares governance rbac rights <agent|session|resource> <id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--subject` | `string` | none | **required**. the id of the user or token whose rights to read |
| `--subject-type` | `string` | `user` | user or token |

#### Command: olivares governance rbac roles

Custom roles: what each one grants, and what it takes away

```
olivares governance rbac roles
```

Declares no flags of its own; it takes those of [`olivares governance rbac`](#command-olivares-governance-rbac) and the root command.

#### Command: olivares governance rbac roles get

One custom role, with its full permission set

```
olivares governance rbac roles get <name>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares governance rbac roles`](#command-olivares-governance-rbac-roles) and the root command.

#### Command: olivares governance rbac roles ls

List the custom roles

```
olivares governance rbac roles ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares governance rbac roles`](#command-olivares-governance-rbac-roles) and the root command.

#### Command: olivares governance restrictions

Stored restrictions below their edition, and how an administrator lifts them

```
olivares governance restrictions
```

Declares no flags of its own; it takes those of [`olivares governance`](#command-olivares-governance) and the root command.

#### Command: olivares governance restrictions lift

Lift a stored restriction for the organization, below its edition

```
olivares governance restrictions lift folders|providers|login-posture|managed-scim|tool-pins|department-policies|recording|decoys
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--yes` | `bool` | `false` | confirm the lift after reading what it opens |

#### Command: olivares governance restrictions show

What is in force, and exactly what a lift would open and to whom

```
olivares governance restrictions show [folders|providers|login-posture|managed-scim|tool-pins|department-policies|recording|decoys]
```

Declares no flags of its own; it takes those of [`olivares governance restrictions`](#command-olivares-governance-restrictions) and the root command.

#### Command: olivares grok-hook

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Governed PEP hook client for Grok Build: forward a Grok hook to the engine and relay the decision (deny-closed)

```
olivares grok-hook
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | account identity hint (default $OLIVARES_GROK_HOOK_ACCOUNT) |
| `--agent` | `string` | none | agent identity hint (default $OLIVARES_GROK_HOOK_AGENT) |
| `--endpoint` | `string` | none | governed PEP URL (default $OLIVARES_GROK_HOOK_URL); --server is the canonical alias |
| `--org` | `string` | none | org identity hint (default $OLIVARES_GROK_HOOK_ORG) |
| `--server` | `string` | none | engine address (default $OLIVARES_SERVER_URL; the canonical spelling of --endpoint) |
| `--tenant` | `string` | none | the tenant the agent acts in (default $OLIVARES_GROK_HOOK_TENANT) |
| `--timeout` | `duration` | `5s` | PEP request timeout |
| `--token` | `string` | none | the agent's PEP bearer credential (default $OLIVARES_GROK_HOOK_TOKEN) |

#### Command: olivares help

Help about any command

```
olivares help [command]
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares hookpep

Author and inspect PDP policy through the engine

```
olivares hookpep
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | **inherited**. PEM CA bundle used to verify the engine |
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |
| `--insecure` | `bool` | `false` | **inherited**. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate |
| `--server` | `string` | none | **inherited**. engine address (default $OLIVARES_SERVER_URL; the canonical spelling of --url) |
| `--timeout` | `duration` | `30s` | **inherited**. request timeout |
| `--token` | `string` | none | **inherited**. API bearer token (default $OLIVARES_HOOK_PEP_TOKEN) |
| `--url` | `string` | none | **inherited**. engine address (default $OLIVARES_HOOK_PEP_URL); --server is the canonical spelling |

#### Command: olivares hookpep dry-run

Evaluate a request against a candidate policy without publishing it

```
olivares hookpep dry-run
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | `cedar` | policy engine: cedar or opa |
| `--file` | `string` | none | policy source file ('-' reads stdin) |
| `--request` | `string` | none | inline example-request JSON: principal{kind,id}, permission, resource{kind,id,extra}, optional tenant |
| `--request-file` | `string` | none | file with the example-request JSON: principal{kind,id}, permission, resource{kind,id,extra}, optional tenant ('-' reads stdin) |
| `--source` | `string` | none | inline policy source |

#### Command: olivares hookpep explain

Explain a request decision against a candidate policy without publishing it

```
olivares hookpep explain
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | `cedar` | policy engine: cedar or opa |
| `--file` | `string` | none | policy source file ('-' reads stdin) |
| `--request` | `string` | none | inline example-request JSON: principal{kind,id}, permission, resource{kind,id,extra}, optional tenant |
| `--request-file` | `string` | none | file with the example-request JSON: principal{kind,id}, permission, resource{kind,id,extra}, optional tenant ('-' reads stdin) |
| `--source` | `string` | none | inline policy source |

#### Command: olivares hookpep publish

Compile, publish, and activate an authored policy revision

```
olivares hookpep publish
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | `opa` | policy engine: opa |
| `--file` | `string` | none | policy source file ('-' reads stdin) |
| `--note` | `string` | none | optional publication note |
| `--source` | `string` | none | inline policy source |

#### Command: olivares hookpep rollback

Re-activate a prior immutable policy revision

```
olivares hookpep rollback
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | `opa` | policy engine: opa |
| `--revision` | `int64` | `0` | immutable policy revision to re-activate |

#### Command: olivares hookpep tests

Show the stored compile-validation artifact for a policy revision

```
olivares hookpep tests
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | none | **required**. policy engine: cedar or opa |
| `--revision` | `int64` | `0` | immutable policy revision (default newest) |

#### Command: olivares hookpep validate

Compile and validate a candidate policy without publishing it

```
olivares hookpep validate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--engine` | `string` | `cedar` | policy engine: cedar or opa |
| `--file` | `string` | none | policy source file ('-' reads stdin) |
| `--source` | `string` | none | inline policy source |

#### Command: olivares hookpep versions

List immutable authored policy revisions

```
olivares hookpep versions
```

Declares no flags of its own; it takes those of [`olivares hookpep`](#command-olivares-hookpep) and the root command.

#### Command: olivares hooks

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Hooks-hardening add-on: fleet deployed-verified attestation + conformance cert (Olivares AI Business: AI Runtime Security)

```
olivares hooks
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares hooks attest

Attest a fleet's deployed managed-settings against the canonical PEP-hook bundle (deployed-verified)

```
olivares hooks attest
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--matcher` | `string` | none | tool-name matcher for the PEP hook ("" = all tools) |
| `--nodes` | `string` | none | JSON file: an array of node reports to attest |
| `--pep-command` | `string` | `olivares claude-hook` | the managed PreToolUse PEP-client command |
| `--policy-file` | `string` | none | load a full managed-settings Policy JSON instead of building one from the flags above |
| `--redact` | `bool` | `true` | also install the paired PostToolUse output-redaction hook |
| `--signature-out` | `string` | none | write the signed blob to this file (default: print to stderr when signed) |
| `--signing-key-file` | `string` | none | file holding the base64 ed25519 private key to sign the attestation (optional) |
| `--timeout` | `int` | `5` | PEP hook timeout in seconds |
| `--version` | `string` | none | a label for the canonical bundle version |

#### Command: olivares hooks conform

Certify conformance of the managed-settings + PEP hook against the real claude binary

```
olivares hooks conform
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--behavioral` | `bool` | `false` | also run the behavioral hook-deny e2e against a mock model (drives the real binary twice; no creds needed) |
| `--matcher` | `string` | none | tool-name matcher for the PEP hook ("" = all tools) |
| `--pep-command` | `string` | `olivares claude-hook` | the managed PreToolUse PEP-client command |
| `--policy-file` | `string` | none | load a full managed-settings Policy JSON instead of building one from the flags above |
| `--redact` | `bool` | `true` | also install the paired PostToolUse output-redaction hook |
| `--signature-out` | `string` | none | write the signed cert blob to this file (default: print to stderr when signed) |
| `--signing-key-file` | `string` | none | file holding the base64 ed25519 private key to sign the certificate (optional) |
| `--timeout` | `int` | `5` | PEP hook timeout in seconds |

#### Command: olivares host

Read the host the engine runs on

```
olivares host
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares host status

Show host load, CPU, memory, filesystems and session-folder disk use

```
olivares host status
```

Declares no flags of its own; it takes those of [`olivares host`](#command-olivares-host) and the root command.

#### Command: olivares identity

Read identity connection state

```
olivares identity
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares identity external-keys

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

External key inventory requires Olivares AI Business

```
olivares identity external-keys
```

Aliases: `cmek`

Declares no flags of its own; it takes those of [`olivares identity`](#command-olivares-identity) and the root command.

#### Command: olivares identity residency

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Residency posture requires Olivares AI Business

```
olivares identity residency
```

Declares no flags of its own; it takes those of [`olivares identity`](#command-olivares-identity) and the root command.

#### Command: olivares identity sso

Report the SSO connection state

```
olivares identity sso
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--strict` | `bool` | `true` | exit 8 (indeterminate) when the engine reports it could not establish this posture; --strict=false exits 0 instead |

#### Command: olivares identity wif

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Workload identity federation requires Olivares AI Business

```
olivares identity wif
```

Aliases: `federation`

Declares no flags of its own; it takes those of [`olivares identity`](#command-olivares-identity) and the root command.

#### Command: olivares keys

Inspect signing-key custody

```
olivares keys
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares keys reset-sealer

Start over with a new sealer key when the old one is lost (engine stopped)

```
olivares keys reset-sealer
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--confirm-lost-key` | `bool` | `false` | REQUIRED: the key is lost and no backup holds it; start over with a new one, which cannot be undone |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--key` | `string` | none | REQUIRED: the sealer whose key is lost: totp, sso or eventing |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares keys reset-store

Remove the stored secrets a lost store key sealed (engine stopped)

```
olivares keys reset-store
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--confirm-lost-key` | `bool` | `false` | REQUIRED: the store's key is lost; remove every stored secret it sealed, which cannot be undone |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares keys rotate-erasure

Change the key of the log of erasures (engine stopped)

```
olivares keys rotate-erasure
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares keys rotate-store

Change the key every stored secret is sealed under (engine stopped)

```
olivares keys rotate-store
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--abandon` | `bool` | `false` | give up an interrupted rotation: remove the new key and keep the old one, only when no stored secret was sealed with the new key |
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--backup` | `string` | none | the bundle 'olivares dr backup' wrote for this server right before this rotation; checked, stated in the output and named in the record |
| `--confirm-every-node-gets-the-next-key` | `bool` | `false` | key from OLIVARES_SECRET_STORE_KEY only: seal the stored secrets again now; every node must get the key in --next-key-file before it starts, or it opens no stored secret |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--kek-key-file` | `string` | none | file holding a raw/base64 32-byte key-encryption key (the KMS-unwrapped path); or $OLIVARES_DR_KEK_FILE |
| `--next-key-file` | `string` | none | key from OLIVARES_SECRET_STORE_KEY only: the file the new key is written to (created with mode 0600) and then read from |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--passphrase-file` | `string` | none | file holding the backup passphrase (Argon2id-derived KEK); or $OLIVARES_DR_PASSPHRASE_FILE |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares keys rotate-totp

Change the key of the authenticator app enrollments (engine stopped)

```
olivares keys rotate-totp
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--confirm-every-node-gets-the-next-key` | `bool` | `false` | key from OLIVARES_TOTP_SEED_KEY only: seal the enrollments again now; every node must get the key in --next-key-file before it starts, or it verifies no authenticator app code |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--next-key-file` | `string` | none | key from OLIVARES_TOTP_SEED_KEY only: the file the new key is written to (created with mode 0600) and then read from |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares keys status

Show the key-custody posture (declared vs configured, envelopes, FIPS mode)

```
olivares keys status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--audit-envelope` | `string` | none | audit key envelope path (default $OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE) |
| `--catalog-envelope` | `string` | none | catalog key envelope path (default $OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE) |
| `--policy-envelope` | `string` | none | policy key envelope path (default $OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE) |
| `--verify-envelopes` | `bool` | `false` | open each envelope under the configured KEK to PROVE its purpose, public key and rotation history are unedited (one KMS call per envelope; without it the report is parsed, not proven) |

#### Command: olivares license

See, install and remove the license that turns on Olivares AI Engineer or Olivares AI Business

```
olivares license
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares license connect

Bind this deployment to its purchase with an owner-approved key, and refresh, rotate, recover or deactivate it

```
olivares license connect
```

Declares no flags of its own; it takes those of [`olivares license`](#command-olivares-license) and the root command.

#### Command: olivares license connect abandon

Discard the pending connect operation of this data directory

```
olivares license connect abandon
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--timeout` | `duration` | `1m0s` | overall network timeout |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares license connect apt-refresh

Obtain the APT download credential by proof of possession and write the entitled repository, or hand it to the appliance helper

```
olivares license connect apt-refresh
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cycle` | `string` | none | the appliance helper's cycle: exactly 32 lowercase hexadecimal characters; without it, the purchaser's run as root |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity; without --cycle, as root: $OLIVARES_DATA_DIR, else the data directory of the service a package or the Server image runs on this host (/etc/olivares/olivares.env, else /var/lib/olivares); on any other host it must be given. With --cycle: default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares |

#### Command: olivares license connect deactivate

Deactivate a deployment by proof of possession, or with the owner's approval

```
olivares license connect deactivate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--deployment` | `string` | none | deployment id (default the one bound to this data directory) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--evidence` | `string` | none | with --owner-approval: current purchase credential for a NEW request (file, or - for stdin); required, the installed license is not used |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--owner-approval` | `bool` | `false` | request the owner's approval instead of proving possession of the bound key |
| `--timeout` | `duration` | `1m0s` | overall network timeout |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares license connect dnf-refresh

Obtain the DNF download credential by proof of possession and write the entitled repository, or hand it to the appliance helper

```
olivares license connect dnf-refresh
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cycle` | `string` | none | the appliance helper's cycle: exactly 32 lowercase hexadecimal characters; without it, the purchaser's run as root |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity; without --cycle, as root: $OLIVARES_DATA_DIR, else the data directory of the service a package or the Server image runs on this host (/etc/olivares/olivares.env, else /var/lib/olivares); on any other host it must be given. With --cycle: default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares |

#### Command: olivares license connect reactivate

Reactivate an explicitly deactivated deployment with a new key and the owner's approval

```
olivares license connect reactivate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--binding-epoch` | `int64` | `0` | binding epoch of that deployment when the data directory no longer records it |
| `--business-id` | `string` | none | provider business id shown in the customer portal |
| `--channel` | `string` | `stable` | release channel the credential and download token are resolved for: stable \| security |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--deployment` | `string` | none | deployment id (default the one recorded in the data directory) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--evidence` | `string` | none | current purchase credential for a NEW request (file, or - for stdin); required, the installed license is not used |
| `--holder-id` | `string` | none | holder (subscription) id shown in the customer portal |
| `--label` | `string` | none | optional display label (not an identity) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--license-id` | `string` | none | license id shown in the customer portal |
| `--parent` | `string` | none | staging only: the production deployment id it belongs to |
| `--provider` | `string` | `dodo` | commerce provider the purchase is recorded under; keep the default, even for a purchase paid through Stripe |
| `--purpose` | `string` | `production` | production \| staging |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license connect recover

Bind a new key to an existing deployment whose key is lost, with the owner's approval

```
olivares license connect recover
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--binding-epoch` | `int64` | `0` | binding epoch of that deployment when the data directory no longer records it |
| `--business-id` | `string` | none | provider business id shown in the customer portal |
| `--channel` | `string` | `stable` | release channel the credential and download token are resolved for: stable \| security |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--deployment` | `string` | none | deployment id (default the one recorded in the data directory) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--evidence` | `string` | none | current purchase credential for a NEW request (file, or - for stdin); required, the installed license is not used |
| `--holder-id` | `string` | none | holder (subscription) id shown in the customer portal |
| `--label` | `string` | none | optional display label (not an identity) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--license-id` | `string` | none | license id shown in the customer portal |
| `--parent` | `string` | none | staging only: the production deployment id it belongs to |
| `--provider` | `string` | `dodo` | commerce provider the purchase is recorded under; keep the default, even for a purchase paid through Stripe |
| `--purpose` | `string` | `production` | production \| staging |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license connect refresh

Refresh the installed credential and download token by proof of possession

```
olivares license connect refresh
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--channel` | `string` | `stable` | release channel: stable \| security (default the recorded channel) |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license connect rotate-key

Replace this deployment's key, proving possession of both the bound and the new key

```
olivares license connect rotate-key
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license connect start

Request owner approval for this deployment's key and complete the binding once approved

```
olivares license connect start
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--business-id` | `string` | none | provider business id shown in the customer portal |
| `--channel` | `string` | `stable` | release channel the credential and download token are resolved for: stable \| security |
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--evidence` | `string` | none | purchase credential to present (file, or - for stdin; default the installed license, which may be expired) |
| `--holder-id` | `string` | none | holder (subscription) id shown in the customer portal |
| `--label` | `string` | none | optional display label (not an identity) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--license-id` | `string` | none | license id shown in the customer portal |
| `--parent` | `string` | none | staging only: the production deployment id it belongs to |
| `--provider` | `string` | `dodo` | commerce provider the purchase is recorded under; keep the default, even for a purchase paid through Stripe |
| `--purpose` | `string` | `production` | production \| staging |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license connect status

Show this data directory's connected identity, binding, pending operation and last credential

```
olivares license connect status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory that holds this deployment's connected identity (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--endpoint` | `string` | none | licensing service origin (default on first use: the origin in /etc/olivares-appliance/licensing-endpoint when the image has one, else https://licenses.olivares.ai; afterwards the one recorded in the data directory) |
| `--license` | `string` | none | explicit license path the engine is started with; a connected credential is refused while it outranks the data directory |
| `--timeout` | `duration` | `1m0s` | overall network timeout |

#### Command: olivares license install

Install a license into the data dir (verify + persist; JSON by default, -o text for a concise summary)

```
olivares license install <file|->
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory to install into (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--force` | `bool` | `false` | install even though a --license/OLIVARES_LICENSE* override OUTRANKS the data-dir file. Without it the install is REFUSED, because it would change nothing the engine reads; with it the file is staged and the warning says so |
| `--pubkey` | `string` | none | base64 Ed25519 public key to verify against instead of the data directory's license trust |

#### Command: olivares license keygen

Generate one Ed25519 keypair for a license or OTA trust domain

```
olivares license keygen
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--force` | `bool` | `false` | replace existing key files. Without it an existing path is REFUSED, because re-running a ceremony with the wrong path used to destroy the signing anchor in silence. With it the replacement is written to a temporary file beside the target, chmod'ed and verified, and renamed into place |
| `--out-private` | `string` | none | write the private key to this file (created 0600; refuses to overwrite without --force) instead of stdout |
| `--out-public` | `string` | none | write the public key to this file (created 0644; refuses to overwrite without --force) instead of stdout |

#### Command: olivares license sign

Sign a license (requires an explicit key in a release build; uses the dev key only in dev/test builds)

```
olivares license sign
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--expires` | `string` | none | expiry (RFC3339). Empty signs a blob with NO expiry, which the wire format still accepts but commercial entitlements are term-only, so every real license gets a date |
| `--features` | `string` | none | comma-separated add-on ids from the fused pricing canon (informational; never a gate) |
| `--holder` | `string` | none | opaque holder id |
| `--key` | `string` | none | base64 Ed25519 private key (default: dev key) |
| `--key-file` | `string` | none | read the base64 Ed25519 private key from a file, or - for stdin |
| `--licensee` | `string` | none | the organization the exception is granted to |
| `--max-users` | `int` | `0` | attested seat figure, DISPLAY-ONLY since B10; no build caps users on it; leave 0 (unlimited), which is what every self-hosted tier gets |
| `--plan` | `string` | `commercial` | plan label |
| `--support-tier` | `string` | none | attested support relationship label for display only, e.g. business\|enterprise (empty = none; never gates; see .github/SUPPORT.md) |

#### Command: olivares license status

Show the license and its status (the signed-in engine's, else offline from --license &gt; env &gt; data-dir)

```
olivares license status
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--data-dir` | `string` | none | data directory holding the license (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--license` | `string` | none | explicit license file path (highest precedence, like serve --license) |
| `--manifest` | `string` | none | OTA channel manifest to read the license CRL from (its signature must verify) |
| `--manifest-sig` | `string` | none | detached manifest signature (default &lt;manifest&gt;.sig) |
| `--ota-pubkey` | `string` | none | base64 or @file Ed25519 OTA key for the manifest (default: the key embedded in this build) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--pubkey` | `string` | none | base64 Ed25519 public key to verify against instead of the data directory's license trust |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares license trust

Show or change which license signing keys this deployment trusts (current, verify-only, revoked, epoch fence)

```
olivares license trust
```

Declares no flags of its own; it takes those of [`olivares license`](#command-olivares-license) and the root command.

#### Command: olivares license trust fence

Set the minimum key_epoch this deployment accepts in license credentials

```
olivares license trust fence
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory whose license trust to change (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--min-key-epoch` | `int` | `0` | **required**. minimum accepted key_epoch (0 = no fence) |

#### Command: olivares license trust set

Add a license public key or change a trusted key's state, epoch or retirement window

```
olivares license trust set
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory whose license trust to change (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--epoch` | `int` | `0` | key_epoch the key's credentials must carry (0 = not pinned) |
| `--kid` | `string` | none | key id (sha256:&lt;hex&gt;) of a key that is already trusted |
| `--public-key` | `string` | none | base64 Ed25519 license public key, or @file (public material only) |
| `--retired-at` | `string` | none | verify_only: RFC3339 UTC instant from which this key's new licenses are refused |
| `--state` | `string` | none | **required**. current \| verify_only \| revoked |
| `--verify-until` | `string` | none | verify_only: RFC3339 UTC instant that ends this key's verification window |

#### Command: olivares license trust status

Show the effective license trust keyring of a data directory

```
olivares license trust status
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory whose license trust to show (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |

#### Command: olivares license uninstall

Remove the installed license from the data dir (the offline half of DELETE /v1/console/license)

```
olivares license uninstall
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory holding the license (default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares license verify

Verify a license against a public key (default: embedded key), with profile/grace and optional CRL status

```
olivares license verify [license-blob|-]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | also trust this data directory's administrative license trust (see 'license trust') |
| `--file` | `string` | none | read the license credential from a file, or - for standard input |
| `--manifest` | `string` | none | OTA channel manifest to read the license CRL from (its signature must verify) |
| `--manifest-sig` | `string` | none | detached manifest signature (default &lt;manifest&gt;.sig) |
| `--ota-pubkey` | `string` | none | base64 or @file Ed25519 OTA key for the manifest (default: the key embedded in this build) |
| `--pubkey` | `string` | none | base64 Ed25519 public key (default: embedded key) |

#### Command: olivares login

Sign in to an engine and keep the sign-in for the next commands

```
olivares login
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | PEM file containing an additional trusted root CA (default: current context) |
| `--context` | `string` | none | context name to create or update (default: server hostname) |
| `--email` | `string` | none | sign in with this account's password instead of a bearer token |
| `--insecure` | `bool` | `false` | skip TLS certificate verification (DANGEROUS; development only) |
| `--password` | `string` | none | password for --email (prefer --password-file: this form is visible in the process table) |
| `--password-file` | `string` | none | read the password for --email from a file, or - for stdin |
| `--pin-sha256` | `stringArray` | `[]` | trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | read the API bearer token from a file, or - for stdin |
| `--totp-code` | `string` | none | the code of the account's authenticator app, or one of its recovery codes, when it signs in with a second factor |
| `--totp-code-file` | `string` | none | read the second-factor code from a file, or - for stdin |

#### Command: olivares logout

Sign out: end the sign-in on the engine and remove it from this computer

```
olivares logout
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--context` | `string` | none | context to log out (default: current context) |
| `--insecure` | `bool` | `false` | skip TLS certificate verification (DANGEROUS; development only) |
| `--purge` | `bool` | `false` | delete the entire context instead of only its token |

#### Command: olivares members

People in an organization and their roles

```
olivares members
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares members grant

Grant an existing account a role in a tenant

```
olivares members grant
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--role` | `string` | `viewer` | role to grant: viewer, member, editor, admin or owner |
| `--user` | `string` | none | id of the account to grant (required) |
| `--workspace` | `string` | none | confine the membership to one workspace of the tenant (default: tenant-wide) |

#### Command: olivares members invites

List and revoke the tenant's pending invitations

```
olivares members invites
```

Declares no flags of its own; it takes those of [`olivares members`](#command-olivares-members) and the root command.

#### Command: olivares members invites ls

List the tenant's pending, unexpired invitations

```
olivares members invites ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares members invites`](#command-olivares-members-invites) and the root command.

#### Command: olivares members invites revoke

Revoke a pending invitation

```
olivares members invites revoke <invite-id>
```

Aliases: `delete`, `rm`

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares members ls

List the resolved tenant's member roster

```
olivares members ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares members`](#command-olivares-members) and the root command.

#### Command: olivares migrate

Inspect migration state or explicitly apply the PostgreSQL schema

```
olivares migrate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |

#### Command: olivares migrate apply

Apply the PostgreSQL schema and stop WITHOUT serving (migrate → grant → serve)

```
olivares migrate apply
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dsn` | `string` | none | PostgreSQL application-role DSN (accepts a file:/env: reference) |
| `--owner-dsn` | `string` | none | PostgreSQL owner-role DSN that runs the DDL (accepts a file:/env: reference); leave empty for the single-role setup |

#### Command: olivares migrate manifest

Print this binary's registered schema manifest (deterministic; the Community≡Olivares AI Business parity oracle)

```
olivares migrate manifest
```

Declares no flags of its own; it takes those of [`olivares migrate`](#command-olivares-migrate) and the root command.

#### Command: olivares migrate status

List applied schema migrations and their expand/contract phase (read-only)

```
olivares migrate status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory holding olivares.db (sqlite; defaults to $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | connection string to read (postgres; or an explicit sqlite file path). Accepts a file:/env: reference |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |

#### Command: olivares modules

List, turn on and turn off optional modules

```
olivares modules
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares modules ls

List selected and running modules

```
olivares modules ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares modules`](#command-olivares-modules) and the root command.

#### Command: olivares modules off

Turn off a module in the saved selection

```
olivares modules off <name>
```

Declares no flags of its own; it takes those of [`olivares modules`](#command-olivares-modules) and the root command.

#### Command: olivares modules on

Turn on a module in the saved selection

```
olivares modules on <name>
```

Declares no flags of its own; it takes those of [`olivares modules`](#command-olivares-modules) and the root command.

#### Command: olivares observability

Inspect ingestion health, ledger traces and binary attestation

```
olivares observability
```

Aliases: `obs`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares observability attestation

Show the measured attestation of the running binary

```
olivares observability attestation
```

Declares no flags of its own; it takes those of [`olivares observability`](#command-olivares-observability) and the root command.

#### Command: olivares observability supply-chain

Show binary provenance, SBOM digest, advisories and AI supply-chain evidence

```
olivares observability supply-chain
```

Declares no flags of its own; it takes those of [`olivares observability`](#command-olivares-observability) and the root command.

#### Command: olivares openapi

Print an OpenAPI 3.1 document (stable core, or --beta module routes) for client codegen

```
olivares openapi
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--beta` | `bool` | `false` | print the BETA module-route document (/v1/m/&lt;ns&gt;/…) instead of the stable core contract |
| `--permission-inventory` | `bool` | `false` | _hidden_. emit the native module permission census for console qualification |
| `--whole` | `bool` | `false` | _hidden_. print every operation this binary registers, the ones above Community included (the licensed clients' source) |

#### Command: olivares orchestration

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Orchestration requires Olivares AI Business

```
olivares orchestration
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares policy

Manage governance policies and reconstruct historical decisions

```
olivares policy
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares policy create

Create a governance policy

```
olivares policy create
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data` | `string` | none | request document: inline JSON, @FILE, or - for stdin |

#### Command: olivares policy get

Read a governance policy

```
olivares policy get <policy-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares policy`](#command-olivares-policy) and the root command.

#### Command: olivares policy ls

List governance policies

```
olivares policy ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--all` | `bool` | `false` | follow the cursor to the end and emit one merged page (json output carries has_more:false and no cursor) |
| `--cursor` | `string` | none | opaque cursor from a previous page's cursor field |
| `--limit` | `int` | `0` | page size to request (left out: the engine's default) |

#### Command: olivares policy replay

Replay a past authorization from the ledger, never from the live policy

```
olivares policy replay
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--action` | `string` | none | exact action / permission recorded on the question |
| `--action-vocabulary` | `string` | none | vocabulary of --action (required to match a stored question that named one) |
| `--at` | `string` | none | instant to reconstruct (RFC3339); required unless --decision-id is set |
| `--decision-id` | `string` | none | reconstruct this stored decision row |
| `--principal` | `string` | none | principal / actor reference recorded on the question |
| `--resource` | `string` | none | resource reference recorded on the question |
| `--resource-kind` | `string` | none | resource kind recorded on the question |
| `--source-instance` | `string` | none | origin instance that makes the resource reference canonical |

#### Command: olivares policy rm

Remove a governance policy

```
olivares policy rm <policy-id>
```

Aliases: `delete`

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares policy update

Replace a governance policy

```
olivares policy update <policy-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data` | `string` | none | request document: inline JSON, @FILE, or - for stdin |

#### Command: olivares port

Show or change the port the console listens on

```
olivares port
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares port set

Save the port the console should listen on at its next start

```
olivares port set <port>
```

Declares no flags of its own; it takes those of [`olivares port`](#command-olivares-port) and the root command.

#### Command: olivares port show

Show the port the console listens on

```
olivares port show
```

Declares no flags of its own; it takes those of [`olivares port`](#command-olivares-port) and the root command.

#### Command: olivares provider

API-key accounts sessions can use instead of a tool's own sign-in

```
olivares provider
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares provider account

Create, list, read, edit and adopt the named provider accounts sessions launch under

```
olivares provider account
```

Declares no flags of its own; it takes those of [`olivares provider`](#command-olivares-provider) and the root command.

#### Command: olivares provider account add

Create a provider account and the home it launches under: exit 5 when the name is taken, 6 when this node builds no homes

```
olivares provider account add
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--driver` | `string` | none | **required**. the provider driver this account's sessions launch |
| `--idempotency-key` | `string` | none | stable create intention; reuse this key after an uncertain result |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--mine` | `bool` | `false` | add another profile of your own of this tool, instead of a shared provider |
| `--name` | `string` | none | the account's name; omit it and the server generates one |
| `--owner` | `string` | none | prepare a person's own account for this user id (Olivares AI Business) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--provider` | `string` | none | bind an organization key, cloud route or local model (prv_...) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--shared` | `bool` | `false` | share a provider-backed account with everyone on the server |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider account adopt

Make an existing provider profile a named account: exit 4 for an unknown profile, 5 when it is already an account or the name is taken

```
olivares provider account adopt <profile-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--name` | `string` | none | the account's name; omit it and the server generates one |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider account edit

Rename an account or edit its label and color without changing its home

```
olivares provider account edit <account-ref|name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--accent` | `string` | none | accent: orange, green, amber, red, blue, purple, pink, teal or slate; empty clears it |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--display-name` | `string` | none | display label; an explicit empty string clears it |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--name` | `string` | none | the account's new name: lowercase letters, digits and '-', starting with a letter, at most 32 characters |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider account get

Show one provider account: exit 4 when no account has that reference

```
olivares provider account get <account-ref>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider account ls

List the named provider accounts: exit 3 when the caller may not read them

```
olivares provider account ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--driver` | `string` | none | only accounts of this driver |
| `--environment` | `string` | none | only accounts of this execution environment |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | only accounts in this state (active, disabled or retired) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider add

Register a provider credential with the engine

```
olivares provider add
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--base-url` | `string` | none | https endpoint override, or plain http at a loopback or private-network address for anthropic, xai and openai_compatible (required for openai_compatible) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--default-model` | `string` | none | model for new sessions (empty clears; omission lets the first successful test choose) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--key-env` | `string` | none | read the credential from this environment variable instead of stdin (never pass the key as a flag value) |
| `--kind` | `string` | none | anthropic \| openai \| xai \| gemini \| openai_compatible \| ollama (default: the preset's, else openai_compatible with --base-url, else from the key) |
| `--name` | `string` | none | your own name for this credential; it is what a picker shows (default: the kind's name) |
| `--no-test` | `bool` | `false` | add the key without testing it |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--preset` | `string` | none | vendor preset, a ref from the engine's catalog (tab completion lists them; sets kind, endpoint and name) |
| `--profile` | `string` | none | provider profile reference to bind this credential to in the same run |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--service` | `string` | none | older name of --preset (an empty value means no service) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider bind

Make a provider profile launch with this credential

```
olivares provider bind <provider-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--profile` | `string` | none | **required**. provider profile reference |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--unbind` | `bool` | `false` | clear the profile's binding instead of setting one |

#### Command: olivares provider get

Show one registered provider

```
olivares provider get <provider-ref>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider ls

List the registered provider credentials

```
olivares provider ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--kind` | `string` | none | only providers of this kind |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | only providers in this state (active or revoked) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider mine

Manage your own personal API keys for known cloud vendors

```
olivares provider mine
```

Declares no flags of its own; it takes those of [`olivares provider`](#command-olivares-provider) and the root command.

#### Command: olivares provider mine add

Add a personal API key for a known vendor (reads key from stdin or --key-env)

```
olivares provider mine add
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--base-url` | `string` | none | custom endpoint URL (requires sessions:provider:write) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--default-model` | `string` | none | optional preferred default model |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--key-env` | `string` | none | environment variable holding the API key (otherwise read from stdin) |
| `--kind` | `string` | none | known vendor kind (anthropic, openai, xai, gemini) |
| `--name` | `string` | none | display label for your personal key |
| `--no-test` | `bool` | `false` | skip probing the vendor after saving the key |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--preset` | `string` | none | known vendor preset ref (see 'olivares provider mine vendors') |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider mine ls

List your own personal vendor API keys

```
olivares provider mine ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--kind` | `string` | none | filter by provider kind |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | filter by state (active, disabled, revoked) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider mine rm

Permanently remove one of your personal vendor API keys

```
olivares provider mine rm <provider-ref>
```

Aliases: `remove`, `revoke`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--yes` | `bool` | `false` | confirm that the sealed copy of this key is destroyed for good |

#### Command: olivares provider mine rotate

Replace the secret of one of your personal vendor API keys

```
olivares provider mine rotate <provider-ref>
```

Aliases: `replace`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--key-env` | `string` | none | environment variable holding the replacement API key (otherwise read from stdin) |
| `--name` | `string` | none | optional updated display name |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider mine test

Test one of your personal vendor API keys

```
olivares provider mine test <provider-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--deep` | `bool` | `false` | also qualify the default model of a self-hosted OpenAI-compatible endpoint; it can incur usage |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider mine vendors

List server-known cloud vendors eligible for personal API keys

```
olivares provider mine vendors
```

Aliases: `presets`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider rm

Withdraw a provider credential for good

```
olivares provider rm <provider-ref>
```

Aliases: `revoke`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--yes` | `bool` | `false` | confirm the irreversible withdrawal |

#### Command: olivares provider rotate

Replace a provider's credential in place

```
olivares provider rotate <provider-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--key-env` | `string` | none | read the credential from this environment variable instead of stdin (never pass the key as a flag value) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider set

Choose the default model for new sessions on this provider

```
olivares provider set <provider-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--default-model` | `string` | none | model for new sessions; empty clears the saved default |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares provider test

Ask the provider which models it serves, with the registered credential: exit 7 when the provider REFUSES it or --deep finds a missing capability, 8 when the endpoint is unreachable

```
olivares provider test <provider-ref>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--deep` | `bool` | `false` | generate up to 192 output tokens to check a self-hosted model (may incur usage) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares quickstart

Start the engine for the first time and open the console

```
olivares quickstart
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--grpc-listen` | `string` | `:8444` | gRPC listen address. The default :8444 is EVERY interface, like --listen; bind 127.0.0.1:8444 to restrict it |
| `--listen` | `string` | `:8443` | HTTP (REST + web console) listen address. The default :8443 is EVERY interface (0.0.0.0 and, where the kernel has IPv6, ::); bind 127.0.0.1:8443 to restrict it to this host |
| `--login-trusted-proxies` | `string` | none | comma-separated proxy CIDRs trusted to supply X-Forwarded-For for the password-login throttle's address and X-Forwarded-Host/X-Forwarded-Proto for the address a request came to (default $OLIVARES_LOGIN_TRUSTED_PROXIES; empty trusts none and ignores those headers). An explicit empty flag clears the environment setting; policy, session and audit keep the transport peer |
| `--postgres` | `string` | none | initialize PostgreSQL from a maintenance URL (file:&lt;path&gt; or env:&lt;VAR&gt; keeps its password out of the command line); role credentials, TLS and keys are generated automatically |
| `--public-url` | `string` | none | the address a browser reaches this console at, as scheme://host[:port] (e.g. https://olivares.example.com). It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of --listen: declare it when the engine sits behind a reverse proxy, binds a wildcard, or is reached by a name that is not the bind. Defaults to $OLIVARES_PUBLIC_URL; passing the flag wins over the environment, and passing it EMPTY clears it. Start-time only: a change takes a restart |
| `--quiet` | `bool` | `false` | print the guided panel only (the default); engine logs remain in the log file |
| `--verbose` | `bool` | `false` | also print engine logs in the terminal; retain them in the log file |

#### Command: olivares readyz

Probe this host's local engine readiness without curl

```
olivares readyz
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | PEM trust anchor for HTTPS (default: the certificate this host's engine serves) |
| `--data-dir` | `string` | none | probe the engine this data directory recorded, over TLS or plain HTTP as it serves and whatever the active context names (the image's health check) |
| `--server` | `string` | `https://127.0.0.1:8443` | local numeric-loopback HTTP(S) origin (default: the active context's engine when it runs on this host, else the engine this host recorded) |
| `--timeout` | `duration` | `3s` | whole-probe deadline |

#### Command: olivares release

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Release/OTA tooling (manifest generation), ops use

```
olivares release
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares release export-mirror

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Export an offline mirror (requires Olivares AI Enterprise)

```
olivares release export-mirror
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--channel` | `string` | `stable` | release channel |
| `--endpoint` | `string` | none | endpoint |
| `--force` | `bool` | `false` | replace output |
| `--out` | `string` | none | out |
| `--platform` | `stringSlice` | `[]` | os/arch to mirror; repeatable |
| `--pubkey` | `string` | none | pubkey |
| `--set` | `string` | none | set |
| `--timeout` | `duration` | `10m0s` | request timeout |
| `--token` | `string` | none | token |

#### Command: olivares release install-trust

Install the installation's signed release receipt and its pin under /etc/olivares/trust

```
olivares release install-trust
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--pin` | `string` | none | the pin selected for this installation, installed-release.pin.json (required) |
| `--receipt` | `string` | none | the signed release receipt, installed-release.json (required) |
| `--signature` | `string` | none | its detached signature, installed-release.sig (required) |

#### Command: olivares release manifest

Build (and optionally sign) a per-channel OTA update manifest from a release directory

```
olivares release manifest
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--advisory` | `stringArray` | `[]` | advisory/CVE id fixed by this release (repeatable) |
| `--channel` | `string` | `stable` | channel: nightly \| stable \| security (lts is accepted by the validator, but no lts line is produced) |
| `--dir` | `string` | `.` | directory holding the release archives |
| `--edition` | `string` | none | edition stated by the signer; Olivares AI Enterprise may install a signed community bundle without a license; Community supports only --bundle --check. Leave unset on the public channel manifest for older binaries |
| `--eol-at` | `string` | none | channel/line end-of-life date (RFC3339): recorded and printed, never enforced: a past date only warns, it never refuses (core/release/manifest.go:638-640) |
| `--expires-in` | `string` | `2160h` | freshness window as a duration (e.g. 168h): clients REFUSE the manifest after released_at+this (anti-freeze; re-sign periodically) |
| `--license-key-epoch` | `string` | none | key-compromise fence (RFC3339, the PAST compromise time): licenses issued before it are invalid; set only during an O03 rotation |
| `--min-version` | `string` | none | minimum current version allowed to jump directly to this release |
| `--no-expiry` | `bool` | `false` | UNSAFE: emit a manifest with NO freshness bound, so a mirror can then serve it forever. Only for a throwaway/test manifest |
| `--notes` | `string` | none | short human note or URL |
| `--out` | `string` | `manifest.json` | output manifest path (a .sig is written beside it when --sign-key is set) |
| `--revoke-holder` | `stringArray` | `[]` | holder_id whose EVERY license is revoked via this channel's CRL (repeatable) |
| `--revoke-serial` | `stringArray` | `[]` | license serial to revoke via this channel's CRL (repeatable) |
| `--rollout` | `int` | `-1` | staged rollout percentage 0..100 (-1 = full rollout / omit) |
| `--security` | `bool` | `false` | mark this as a security release |
| `--sign-key` | `string` | none | base64 (or @file) Ed25519 PRIVATE key to sign the manifest |
| `--start-at` | `string` | none | rollout start time (RFC3339); before it no node upgrades |
| `--version` | `string` | none | release version (MAJOR.MINOR.PATCH, required) |

#### Command: olivares release sign-manifest

Sign an existing OTA manifest during the off-box release ceremony

```
olivares release sign-manifest
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--checksums` | `string` | none | the cosign-verified checksums.txt the manifest must agree with (REQUIRED: signing binds these digests) |
| `--manifest` | `string` | none | existing manifest JSON to sign (required) |
| `--out` | `string` | none | detached signature output (default &lt;manifest&gt;.sig) |
| `--sign-key` | `string` | none | base64 (or @file) dedicated OTA Ed25519 PRIVATE key |
| `--unsafe-no-crosscheck` | `bool` | `false` | UNSAFE: sign without binding the manifest to checksums.txt or reviewing its policy |

#### Command: olivares release verify-channel-advance

Refuse a channel publication that would not move the LIVE channel forward

```
olivares release verify-channel-advance
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--candidate` | `string` | none | the manifest JSON about to be published (required) |
| `--channel` | `string` | `stable` | channel to compare (nightly \| stable \| security \| lts) |
| `--endpoint` | `string` | `https://github.com/olivaresai/olivares` | the channel to read: a GitHub repository, one of its releases, or a static mirror base |
| `--pubkey` | `string` | none | base64 or @file Ed25519 OTA key; when set the LIVE manifest's signature is verified before its version is believed |
| `--timeout` | `duration` | `1m0s` | network timeout for reading the live channel |

#### Command: olivares release verify-manifest

Cross-check an OTA manifest against the cosign-verified checksums.txt (and, with --dir, the published bytes)

```
olivares release verify-manifest
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-no-expiry` | `bool` | `false` | UNSAFE: accept a manifest with no freshness bound (anti-freeze disabled) |
| `--allow-paused-rollout` | `bool` | `false` | accept a SECURITY manifest whose rollout is paused (percentage 0 or a future start_at), only when the pause is deliberate |
| `--checksums` | `string` | none | the release's checksums.txt, ALREADY verified with cosign (required) |
| `--dir` | `string` | none | directory holding the published archives; every manifest artifact must be present and re-hash to its digest |
| `--expect-channel` | `string` | none | fail unless the manifest declares this channel |
| `--expect-version` | `string` | none | fail unless the manifest declares this exact release version (bare MAJOR.MINOR.PATCH) |
| `--manifest` | `string` | none | manifest JSON to cross-check (required) |
| `--max-expires-in` | `string` | `4320h0m0s` | upper bound on the freshness window (expires-released_at and expires-now): beyond it the anti-freeze defense is effectively off |
| `--pubkey` | `string` | none | base64 or @file Ed25519 OTA key for --sig (default: the key embedded in this build) |
| `--require-expiry` | `bool` | `true` | _hidden_, _deprecated: a freshness bound is required by default; use --allow-no-expiry to opt OUT_. DEPRECATED (now the default): a freshness bound is required unless --allow-no-expiry |
| `--sig` | `string` | none | detached manifest signature; when set the signature is verified BEFORE the cross-check |

#### Command: olivares secrets

Manage the runtime secret store (sealed; referenced from configs as store:&lt;name&gt;)

```
olivares secrets
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |

#### Command: olivares secrets grants

Grant the secrets that agents use to people, groups and departments

```
olivares secrets grants
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares secrets grants add

Grant a secret to a person, or to a group or a department

```
olivares secrets grants add <env/name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--department` | `string` | none | the id of the department (Olivares AI Business) |
| `--group` | `string` | none | the id of the directory group (Olivares AI Business) |
| `--user` | `string` | none | the person's id |

#### Command: olivares secrets grants ls

List the secrets that agents use and who they are granted to (never a value)

```
olivares secrets grants ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares secrets grants`](#command-olivares-secrets-grants) and the root command.

#### Command: olivares secrets grants register

Make a stored secret something that can be granted, with its variable and the address where it is used

```
olivares secrets grants register <env/name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--env` | `string` | none | the environment variable the secret declares |
| `--host` | `string` | none | the one HTTPS address where the secret is used: https://&lt;host&gt; or https://&lt;host&gt;:&lt;port&gt; |
| `--label` | `string` | none | what the secret is for, in words a person reads wherever it is listed (never the value); omit to keep the stored one |
| `--value-file` | `string` | none | enter the secret's value first, read from a file, or - for stdin; omit to keep the stored one |

#### Command: olivares secrets grants rm

Remove a grant; the sessions started under it are stopped

```
olivares secrets grants rm <env/name>
```

Aliases: `remove`, `revoke`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--department` | `string` | none | the id of the department (Olivares AI Business) |
| `--group` | `string` | none | the id of the directory group (Olivares AI Business) |
| `--user` | `string` | none | the person's id |

#### Command: olivares secrets grants unregister

Remove a secret's registration and every grant on it

```
olivares secrets grants unregister <env/name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | do not ask for confirmation |

#### Command: olivares secrets ls

List stored secrets (names, kinds and non-secret hints; never the value)

```
olivares secrets ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |

#### Command: olivares secrets put

Create or update a secret (seals the value at rest)

```
olivares secrets put
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--description` | `string` | none | optional non-secret note |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--name` | `string` | none | **required**. secret name (referenced as store:&lt;name&gt;) |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--value` | `string` | none | secret value (prefer --value-file to keep it out of shell history) |
| `--value-file` | `string` | none | read the value from a file, or - for stdin |

#### Command: olivares secrets rm

Delete a secret (a reference to it then fails closed)

```
olivares secrets rm
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--name` | `string` | none | **required**. secret name |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares secrets rotate

Replace a secret's value (a new value is required)

```
olivares secrets rotate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--name` | `string` | none | **required**. secret name |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--value` | `string` | none | new secret value (prefer --value-file) |
| `--value-file` | `string` | none | read the new value from a file, or - for stdin |

#### Command: olivares security

Security self-checks (advisory feed verification and affected-version reporting)

```
olivares security
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares security check

Check a product version against a signed advisories feed

```
olivares security check
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--feed` | `string` | none | path to the signed advisories feed (OSV JSON) |
| `--product-version` | `string` | none | product version to check (default: the running binary version) |
| `--pubkey` | `string` | none | release public key (base64 or @file); default: the embedded key |
| `--quiet` | `bool` | `false` | print nothing when unaffected |
| `--sig` | `string` | none | path to the detached signature (default: &lt;feed&gt;.sig) |

#### Command: olivares serve

Run the engine (REST + gRPC + embedded console), TLS-on-by-default

```
olivares serve
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres: optional DSN of a dedicated NOSUPERUSER BYPASSRLS read role for cross-tenant operations (org listing, checkpoints, DR backup). Provision with olivares db init --admin-role; see deploy/postgres/README.md. Keep the app role NOSUPERUSER NOBYPASSRLS; never use a superuser here |
| `--allow-privileged-db-role` | `bool` | `false` | allow connecting Postgres as a superuser/BYPASSRLS role (DANGEROUS: disables the row-level-security tenant backstop; single-tenant/dev only) |
| `--checkpoint-interval` | `duration` | `1h0m0s` | how often to write a signed audit checkpoint over every tenant chain (0 disables; tamper-evidence anchor, docs/SECURITY-HARDENING.md §5) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--direct-dsn` | `string` | none | Postgres only: direct primary DSN bypassing transaction poolers (e.g. PgBouncer) for session-locked leader election, migrations (when --owner-dsn is unset), DR coordination, and disposition barriers. Required when OLIVARES_PG_POOL_MODE=transaction (or --pg-pool-mode=transaction); accepts a file:/env: reference like --dsn. Maintenance and DR commands (dr restore, db directory, pg_dump over --admin-dsn) always require direct primary DSNs (env: OLIVARES_PG_DIRECT_DSN) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir). May be a file:&lt;path&gt; or env:&lt;VAR&gt; reference resolved at boot, so the password stays out of the env file |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--grpc-client-ca` | `string` | none | PEM bundle of CAs authorized to issue collector client certs; when set, the gRPC server requires mutual TLS (verified client cert) for collector→core (docs/SECURITY-HARDENING.md §1/§3) |
| `--grpc-listen` | `string` | `:8444` | gRPC listen address. The default :8444 is EVERY interface, like --listen; bind 127.0.0.1:8444 to restrict it |
| `--insecure` | `bool` | `false` | serve plaintext HTTP/gRPC (DANGEROUS; localhost dev only). A non-loopback bind is REFUSED unless --insecure-allow-public-bind is also given |
| `--insecure-allow-public-bind` | `bool` | `false` | with --insecure, allow binding a non-loopback address (DANGEROUS: the console, bearer tokens and the first-boot setup token cross the network in CLEAR TEXT). Only for a deployment where something in front of the engine terminates TLS. Inert without --insecure. In a container, set OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true instead of both flags |
| `--known-regions` | `stringSlice` | `[]` | comma-separated region codes valid across the whole deployment (e.g. eu,us); a tenant pin must be one of these. The home --region is always included. Only meaningful with --region set |
| `--license` | `string` | none | path to a commercial license file (informational only) |
| `--listen` | `string` | `:8443` | HTTP (REST + web) listen address. The default :8443 is EVERY interface (0.0.0.0 and, where the kernel has IPv6, ::); this is a server. Bind 127.0.0.1:8443 to restrict it to this host |
| `--login-trusted-proxies` | `string` | none | comma-separated proxy CIDRs trusted to supply X-Forwarded-For for the password-login throttle's address and X-Forwarded-Host/X-Forwarded-Proto for the address a request came to (default $OLIVARES_LOGIN_TRUSTED_PROXIES; empty trusts none and ignores those headers). An explicit empty flag clears the environment setting; policy, session and audit keep the transport peer |
| `--owner-dsn` | `string` | none | Postgres only: DSN of the owner role that owns the schema and runs DDL/migrations. Set it to a SEPARATE NOSUPERUSER NOBYPASSRLS role to make --dsn a least-privilege non-owner app role with only DML grants (provision both with 'olivares db init'). Empty = the --dsn role owns the schema (single-role). Accepts a file:/env: reference like --dsn |
| `--pg-pool-mode` | `string` | none | Postgres only: connection pooling mode: session (default) or transaction (PgBouncer transaction pooling with tx-local search_path re-pinning; requires --direct-dsn / OLIVARES_PG_DIRECT_DSN) (env: OLIVARES_PG_POOL_MODE) |
| `--public-url` | `string` | none | the address a browser reaches this console at, as scheme://host[:port] (e.g. https://olivares.example.com). It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of --listen: declare it when the engine sits behind a reverse proxy, binds a wildcard, or is reached by a name that is not the bind. Defaults to $OLIVARES_PUBLIC_URL; passing the flag wins over the environment, and passing it EMPTY clears it. Start-time only: a change takes a restart |
| `--region` | `string` | none | data-residency HOME region of THIS instance (e.g. eu, us). When set, the instance is region-scoped: it serves only tenants pinned to this region and denies cross-region access fail-closed. Empty = single-region mode, no residency enforcement |
| `--reuse-port` | `bool` | `false` | bind listeners with SO_REUSEPORT so a NEW instance can hold the same ports while this one drains; it enables a zero-downtime restart/upgrade handover on a single node (Linux/BSD; docs/UPGRADE-AND-ROLLBACK.md) |
| `--seed-demo` | `bool` | `false` | load a SYNTHETIC sample estate for demos/E2E (fabricated data; use a throwaway data-dir) |
| `--tls-cert` | `string` | none | TLS certificate PEM (default a self-signed cert in the data dir) |
| `--tls-key` | `string` | none | TLS private key PEM |

#### Command: olivares session

Start, follow, send to, stop and resume agent sessions

```
olivares session
```

Aliases: `sessions`

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares session approve

Allow the tool request a session is waiting on

```
olivares session approve <session> <request>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--note` | `string` | none | why you decided (kept with your answer) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session archive

Archive a session, or unarchive it with --undo

```
olivares session archive <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--undo` | `bool` | `false` | unarchive the session |

#### Command: olivares session deny

Refuse the tool request a session is waiting on

```
olivares session deny <session> <request>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--note` | `string` | none | why you decided (kept with your answer) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session diff

Show what a worktree session's branch changed

```
olivares session diff <session> [path...]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session done

Mark a session done in your list

```
olivares session done <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--undo` | `bool` | `false` | Remove the done mark |

#### Command: olivares session events

Show a session's lifecycle record (start, stop, failures)

```
olivares session events <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session follow

Show a session's output as it happens

```
olivares session follow <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--from` | `int64` | `0` | start from this output sequence number |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session give-up-mask

Give up the mask of a session's tool files that cannot complete

```
olivares session give-up-mask <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--dry-run` | `bool` | `false` | say what it would mask and what is listed now, and change nothing |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session handoff

Continue a session in another tool or account as a new, linked session

```
olivares session handoff <session> [--account <account>]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | the account to continue in (its name or profile reference); without it the summary is only shown |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--name` | `string` | none | the new session's name |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--summary-file` | `string` | none | start from this reviewed summary instead of the generated one (- reads standard input) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session interrupt

Cancel the current turn and keep the session running

```
olivares session interrupt <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session ls

List sessions, pinned first, then newest first

```
olivares session ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | only sessions of this account (its name or profile reference; see olivares provider account ls) |
| `--all` | `bool` | `false` | list every session: released (cleaned) and archived ones too, and no limit |
| `--archived` | `bool` | `false` | list only archived sessions |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--limit` | `int` | `20` | how many finished sessions the table lists (open sessions are always listed) |
| `--observed` | `bool` | `false` | also list sessions Olivares only observes (not started here), not just the ones you pinned |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--state` | `string` | none | only sessions in this state (pending\|waiting_approval\|running\|idle\|stopped\|failed\|cleaned) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session mask-forwarded

Mask the values of variables forwarded to sessions by hand in shared homes

```
olivares session mask-forwarded <variable>...
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--dry-run` | `bool` | `false` | list the files the mask would touch and change nothing |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session messages

List, search and find messages of a session

```
olivares session messages <session>
```

Aliases: `msgs`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--all` | `bool` | `false` | include the tool's answers, not only your messages |
| `--at` | `string` | none | start at this date or time: 2026-10-14, "2026-10-14 10:30" or 2026-10-14T10:30:00Z |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--cursor` | `int` | `0` | continue from this message id (the page before it with --newest) |
| `--id` | `int` | `0` | print this message whole |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--limit` | `int` | `0` | messages per page (default 50, at most 200) |
| `--newest` | `bool` | `false` | start from the latest message (a page is always printed oldest first) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--search` | `string` | none | only messages with this phrase anywhere in them (case-insensitive) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session move

Move a stopped session to another account of the same tool

```
olivares session move <session> --account <account>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | the account to move to (its name or profile reference; see olivares provider account ls) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--resume` | `bool` | `false` | resume the session on the account right after the move |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session peers

Choose which sessions a session may message

```
olivares session peers <session> [peer...]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--none` | `bool` | `false` | allow no session |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--same-template` | `bool` | `false` | allow every running session started from the same template |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session pin

Pin a session to the top of your list

```
olivares session pin <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session race

Compare one prompt across tools in separate worktrees

```
olivares session race [folder] --tools claude,codex --prompt <file>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--permission` | `string` | `edits-and-commands` | normal session permission preset for every candidate |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--prompt` | `string` | none | prompt file; - reads standard input |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--tools` | `string` | none | comma-separated tools to compare |

#### Command: olivares session rename

Rename a session

```
olivares session rename <session> <name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session resume

Resume a stopped session

```
olivares session resume <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--at-reset` | `bool` | `false` | resume after the account usage reset |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session rm

Remove a stopped session

```
olivares session rm <session>
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--discard-worktree` | `bool` | `false` | also remove the session's git worktree and branch when its work is not merged or has uncommitted files |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session send

Send a message to a session and show the reply

```
olivares session send <session> [text]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--attach` | `stringArray` | `[]` | attach an image file (PNG, JPEG, WebP or GIF) to the message; repeat for several |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--detach` | `bool` | `false` | return once the message is accepted, without showing the reply |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session ship

Commit a session's work, push it and open a pull request

```
olivares session ship <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--base` | `string` | none | the branch to merge into (default: the target's first merge base) |
| `--body` | `string` | none | the pull request description |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--draft` | `bool` | `false` | open the pull request as a draft |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--message` | `string` | none | the commit message (default: the title) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--target` | `string` | none | the publication target id (needed when the session's workspace has several) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--title` | `string` | none | the pull request title (default: the first line of the message, else "Work from &lt;session&gt;") |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session show

Show one session

```
olivares session show <session>
```

Aliases: `get`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--activity` | `bool` | `false` | print what the session's tool is doing: agents, background tasks, files, task list, context |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session snooze

Hide a session from your list until a moment

```
olivares session snooze <session> <for|until>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--undo` | `bool` | `false` | End the snooze now |

#### Command: olivares session start

Start an agent session in a folder, optionally with a first prompt

```
olivares session start [folder] [prompt]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | launch under this provider account (its name or profile reference; see olivares provider account ls) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--cost-cap-micro-usd` | `int64` | `0` | per-run cost ceiling in millionths of a US dollar; enforced by the engine on reported usage |
| `--credential` | `stringArray` | `[]` | managed credential the session may use, by name, sealed for the tenant (Olivares AI Business; repeatable, at most 8) |
| `--detach` | `bool` | `false` | with a prompt, send it and return without showing the reply |
| `--dlp` | `string` | `off` | DLP posture for a folder this command registers: off, label or deny |
| `--effort` | `string` | none | low\|medium\|high\|xhigh\|max |
| `--from` | `string` | none | start from this GitHub issue or pull request page: a worktree on a branch named after it, its title and body as the first message |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--isolation` | `string` | `native` | native (a process beside the engine) or container (podman or Docker on this server; see olivares doctor) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--model` | `string` | none | model alias or id (default: the tool's own; Claude Code launches an alias, or none, on its exact id) |
| `--name` | `string` | none | session name (default: the folder's name; -2, -3 … when taken) |
| `--no-setup` | `bool` | `false` | skip the folder's setup command for this start |
| `--permission` | `string` | `edits-and-commands` | what the agent may do: read-only, supervised, auto-accept-edits, edits-and-commands, auto (the tool decides each call; administrators only), or full (every tool, no prompts; administrators only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--profile` | `string` | none | provider profile to launch under (default: the one the engine picks, as in the console) |
| `--repository` | `string` | none | HTTPS repository URL to check out on the engine instead of a folder; the optional argument is the prompt |
| `--repository-ref` | `string` | none | repository branch, tag or commit (default HEAD) |
| `--run-on` | `string` | none | run on this enrolled node, by ID, instead of this server (Olivares AI Business); the optional argument is the prompt |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--template` | `string` | none | saved session template ID; its terms apply at launch and resume |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | request timeout; with --wait, an explicit value sets the run deadline instead (positive, up to 720h) |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--tool` | `string` | none | agent tool: claude, codex, grok, opencode, gemini-cli, cursor, antigravity, muse-code, qwen-code, mistral-vibe, kimi-code, glm-agent or github-copilot (default: the first one that is ready) |
| `--wait` | `bool` | `false` | wait for the turn or session to finish; return a pipeline outcome and stop a completed run |
| `--worktree` | `bool` | `false` | work in a git worktree of its own, on a new branch (the folder must be a git repository's top folder) |
| `--worktree-from` | `string` | none | start the worktree at this commit id or local branch instead of the current commit (implies --worktree) |

#### Command: olivares session status

Report a one-line status and optional phase from inside this session

```
olivares session status <line>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--endpoint` | `string` | none | explicit /session/mcp URL (default derived from $OLIVARES_HOOK_PEP_URL) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--phase` | `string` | none | optional single-word phase (&lt;= 24 letters, digits, '-' or '_') |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session stop

Stop a session

```
olivares session stop <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session title

Make a session's title from its first message

```
olivares session title <session> [--style short|sentence|long]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--style` | `string` | none | how much of the first message the title keeps: short, sentence (default) or long |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session unpin

Unpin a session

```
olivares session unpin <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares session unread

Mark a session unread in your list

```
olivares session unread <session>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--undo` | `bool` | `false` | Mark the session read |

#### Command: olivares setup

Guided, validated first-run configuration (profiles, Postgres onboarding, no SQL by hand)

```
olivares setup
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--force` | `bool` | `false` | overwrite the env file / secret files if they exist |
| `--out` | `string` | `/etc/olivares/olivares.env` | env file to write |
| `--secrets-dir` | `string` | `/etc/olivares/secrets` | directory for 0600 secret files (DSNs) |

#### Command: olivares sources

Manage the durable source roster (connectors the engine ingests from)

```
olivares sources
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares sources get

Show one source's definition, including the config `ls` cannot render

```
olivares sources get <name>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |

#### Command: olivares sources ls

List the source roster (name, kind, tenant, mode, poll, enabled)

```
olivares sources ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |

#### Command: olivares sources plan

Show what a `sources set` with these flags WOULD change; no source is written or opened

```
olivares sources plan
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--config` | `stringArray` | `[]` | connector setting key=value (repeatable); use store:&lt;name&gt; for secrets |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--enabled` | `bool` | `true` | whether the source is wired into the engine |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--kind` | `string` | none | first-party connector kind (e.g. vault, claude); omit for a plugin source |
| `--name` | `string` | none | **required**. source name (the roster key) |
| `--plugin-bundle` | `string` | none | external plugin Sigstore attestation bundle path |
| `--plugin-path` | `string` | none | external connector plugin binary path |
| `--plugin-predicate` | `stringArray` | `[]` | narrow the trust policy's predicate allow-list for this source (repeatable) |
| `--plugin-sha256` | `string` | none | external plugin pinned sha256 digest |
| `--poll-seconds` | `int` | `0` | re-run a batch source every N seconds (0 = run once / streaming) |
| `--tenant` | `string` | none | business tenant the observations belong to |

#### Command: olivares sources rm

Delete a source from the roster

```
olivares sources rm
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--name` | `string` | none | **required**. source name |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares sources set

Create or update a source (only the flags you pass are changed on an existing source)

```
olivares sources set
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--config` | `stringArray` | `[]` | connector setting key=value (repeatable); use store:&lt;name&gt; for secrets |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--enabled` | `bool` | `true` | whether the source is wired into the engine |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--kind` | `string` | none | first-party connector kind (e.g. vault, claude); omit for a plugin source |
| `--name` | `string` | none | **required**. source name (the roster key) |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--plugin-bundle` | `string` | none | external plugin Sigstore attestation bundle path |
| `--plugin-path` | `string` | none | external connector plugin binary path |
| `--plugin-predicate` | `stringArray` | `[]` | narrow the trust policy's predicate allow-list for this source (repeatable) |
| `--plugin-sha256` | `string` | none | external plugin pinned sha256 digest |
| `--poll-seconds` | `int` | `0` | re-run a batch source every N seconds (0 = run once / streaming) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |
| `--tenant` | `string` | none | business tenant the observations belong to |

#### Command: olivares sources test

Open the source with its settings, then close it, and say whether it was contacted; nothing is wired or written

```
olivares sources test
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--config` | `stringArray` | `[]` | connector setting key=value (repeatable); use store:&lt;name&gt; for secrets |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--enabled` | `bool` | `true` | whether the source is wired into the engine |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--kind` | `string` | none | first-party connector kind (e.g. vault, claude); omit for a plugin source |
| `--name` | `string` | none | **required**. source name (the roster key) |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--plugin-bundle` | `string` | none | external plugin Sigstore attestation bundle path |
| `--plugin-path` | `string` | none | external connector plugin binary path |
| `--plugin-predicate` | `stringArray` | `[]` | narrow the trust policy's predicate allow-list for this source (repeatable) |
| `--plugin-sha256` | `string` | none | external plugin pinned sha256 digest |
| `--poll-seconds` | `int` | `0` | re-run a batch source every N seconds (0 = run once / streaming) |
| `--show-connector-error` | `bool` | `false` | print the connector's own failure message. It was produced against the RESOLVED configuration and can embed credential material, so it is off by default |
| `--tenant` | `string` | none | business tenant the observations belong to |
| `--timeout` | `duration` | `30s` | give up on the connector after this long (a source that never answers must not hang the command forever) |

#### Command: olivares sources validate

Check a source definition is coherent by itself: offline, no network, no writes

```
olivares sources validate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--config` | `stringArray` | `[]` | connector setting key=value (repeatable); use store:&lt;name&gt; for secrets |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--enabled` | `bool` | `true` | whether the source is wired into the engine |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--kind` | `string` | none | first-party connector kind (e.g. vault, claude); omit for a plugin source |
| `--name` | `string` | none | source name (the roster key) |
| `--plugin-bundle` | `string` | none | external plugin Sigstore attestation bundle path |
| `--plugin-path` | `string` | none | external connector plugin binary path |
| `--plugin-predicate` | `stringArray` | `[]` | narrow the trust policy's predicate allow-list for this source (repeatable) |
| `--plugin-sha256` | `string` | none | external plugin pinned sha256 digest |
| `--poll-seconds` | `int` | `0` | re-run a batch source every N seconds (0 = run once / streaming) |
| `--tenant` | `string` | none | business tenant the observations belong to |

#### Command: olivares status

Show whether the engine is up and which parts are configured

```
olivares status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--json` | `bool` | `false` | _hidden_. deprecated alias for -o json |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--timeout` | `duration` | `10s` | _hidden_. request timeout |
| `--verbose` | `bool` | `false` | also print the knowledge search posture (embedder, semantic retrieval, guard) |

#### Command: olivares superadmin

Enable/disable internal superadmin accounts (never deletes)

```
olivares superadmin
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | `string` | `text` | **inherited**. deprecated alias for -o/--output on this command (text or json): NOT the export-format flag of 'audit export' / 'findings export' |

#### Command: olivares superadmin disable

Disable an internal superadmin (marks it inactive and revokes its sessions and tokens; never deletes)

```
olivares superadmin disable
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--email` | `string` | none | superadmin email (alternative to --id) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--id` | `string` | none | superadmin user id (see 'superadmin status') |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares superadmin enable

Re-enable a previously disabled internal superadmin

```
olivares superadmin enable
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--actor` | `string` | none | REQUIRED: who is performing this privileged operation (an operator or service identity; recorded in the audit ledger) |
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--email` | `string` | none | superadmin email (alternative to --id) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--id` | `string` | none | superadmin user id (see 'superadmin status') |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--reason` | `string` | none | REQUIRED: why this privileged operation is being performed (recorded in the audit ledger) |

#### Command: olivares superadmin status

List internal superadmin accounts and their active/inactive status

```
olivares superadmin status
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |

#### Command: olivares support

Collect redacted diagnostics for support and incident response

```
olivares support
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares support bundle

Build a redacted diagnostic tarball with an integrity manifest

```
olivares support bundle
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--admin-dsn` | `string` | none | Postgres only: separate BYPASSRLS read-only admin DSN; without it, the attested closed directory inventory routine must be installed (accepts a file:/env: reference) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine |
| `--config` | `string` | `/etc/olivares/olivares.env` | effective systemd env file to redact |
| `--data-dir` | `string` | none | data directory (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--dr-bundle` | `stringArray` | `[]` | DR bundle whose non-secret manifest to include (repeatable) |
| `--dsn` | `string` | none | store DSN (default a SQLite file in the data dir) |
| `--engine` | `string` | `sqlite` | store engine: sqlite or postgres |
| `--exclude` | `stringSlice` | `[]` | sections to exclude after --include selection |
| `--include` | `stringSlice` | `[]` | sections to include: config,status,logs,manifests,verify,secrets (default all) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification for the status request |
| `--journal` | `bool` | `false` | collect journalctl output for the olivares unit |
| `--logs` | `string` | none | engine log file to redact line by line |
| `--offline` | `bool` | `false` | skip the live GET /status request |
| `--out` | `string` | none | output tar.gz path (default olivares-support-&lt;UTC timestamp&gt;.tar.gz) |
| `--owner-dsn` | `string` | none | Postgres: the owner role, required in a split-role deployment (the app role has no schema CREATE) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL) |
| `--since` | `string` | `24 hours ago` | journalctl --since value (used with --journal) |
| `--timeout` | `duration` | `10s` | _hidden_. status request timeout |
| `--verify-report` | `stringArray` | `[]` | JSON output from audit verify or dr.RestoreVerify to redact and include (repeatable) |

#### Command: olivares tenants

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

Organization management requires Olivares AI Enterprise

```
olivares tenants
```

Aliases: `orgs`

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares tokens

API tokens for scripts: issue, list, rotate, revoke

```
olivares tokens
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tokens issue

Issue an API token and print its secret ONCE

```
olivares tokens issue
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--name` | `string` | none | human label for the token (required; shown in 'tokens ls') |
| `--role` | `string` | `viewer` | role the bound token carries: viewer, member, editor, admin or owner |
| `--superadmin` | `bool` | `false` | mint a CROSS-TENANT superadmin token instead of a tenant-bound one (superadmin callers only) |

#### Command: olivares tokens ls

List the API tokens the caller may see

```
olivares tokens ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cursor` | `string` | none | continue from the cursor a previous page reported |
| `--include-revoked` | `bool` | `false` | also list tokens that have been revoked |
| `--limit` | `int` | `0` | server-side page size (left out: the engine's default) |

#### Command: olivares tokens revoke

Revoke an API token

```
olivares tokens revoke <token-id>
```

Aliases: `delete`, `rm`

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares tokens rotate

Rotate an API token: issue a replacement with the same spec and revoke the old one

```
olivares tokens rotate <token-id>
```

Declares no flags of its own; it takes those of [`olivares tokens`](#command-olivares-tokens) and the root command.

#### Command: olivares tool

Install the AI tools that sessions run, and sign in to them (Claude Code, Antigravity, OpenCode, Codex and others)

```
olivares tool
```

Aliases: `tools`

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares tool install

Install an official or catalog-admitted tool on the engine's host

```
olivares tool install [tool] [--from URL --version VERSION]
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--from` | `string` | none | Git or release URL of a catalog-admitted tool |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `2m0s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--version` | `string` | `latest` | release version, or the vendor's channel (latest; stable for Grok Build) |

#### Command: olivares tool login

Sign an agent tool in with its own login (Claude, ChatGPT, xAI, Google or OpenCode account)

```
olivares tool login <claude|codex|grok|opencode|gemini|cursor|antigravity|muse-code|kimi-code|github-copilot>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | sign in an existing provider account (name or profile reference) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--gcp-location` | `string` | none | Google Cloud region such as us-central1 or global (for Antigravity Gemini Enterprise or Vertex AI) |
| `--gcp-project` | `string` | none | Google Cloud project ID (for Antigravity Gemini Enterprise or Vertex AI) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--method` | `string` | none | the tool's official login method, when it offers several (the first one the engine lists otherwise) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool ls

List the agent tools on the engine's host and whether each is signed in

```
olivares tool ls
```

Aliases: `list`, `status`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--account` | `string` | none | read an existing provider account's own login (name or profile reference) |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool pin

Select a session tool version for a workspace, an agent or the organization

```
olivares tool pin <tool> --workspace <ref> --version <version>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--agent` | `string` | none | agent ID in this organization |
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--clear` | `bool` | `false` | clear this version selection |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--organization` | `bool` | `false` | every session of this organization that no workspace or agent selection covers |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--version` | `string` | none | exact installed version for new and resumed sessions |
| `--workspace` | `string` | none | registered session workspace reference |

#### Command: olivares tool providers

Show each tool's own login: email, plan, usage windows and models

```
olivares tool providers
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool pull

Download an Ollama or public Hugging Face GGUF model on the engine's host

```
olivares tool pull <model>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool rm

Remove an installed tool version when no session uses it

```
olivares tool rm <tool> --version <version>
```

Aliases: `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--version` | `string` | none | **required**. exact installed version to remove |

#### Command: olivares tool start

Start Ollama, llama.cpp or vLLM on the engine's host as the engine's own service

```
olivares tool start <ollama|llama-cpp|vllm>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--container` | `bool` | `false` | ollama: run Ollama's image through Podman or Docker with the models directory mounted, instead of the installed program |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--model` | `string` | none | llama-cpp: an absolute .gguf path or a Hugging Face user/repo[:quantization]; vllm: an absolute model directory or a Hugging Face user/repo |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool stop

Stop Ollama, llama.cpp or vLLM, the engine's own service

```
olivares tool stop <ollama|llama-cpp|vllm>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares tool update

Update an agent tool with the installer that owns it

```
olivares tool update <claude|codex|grok|opencode|gemini|cursor|antigravity|muse-code|qwen-code|mistral-vibe|kimi-code|glm-agent|github-copilot|ollama>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--from` | `string` | none | Git or release URL of a catalog-admitted tool |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `2m0s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |
| `--version` | `string` | `latest` | release version, or the vendor's channel (latest; stable for Grok Build) |

#### Command: olivares ui

Open the interactive main menu on a terminal

```
olivares ui
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares ui session

Follow, message, interrupt and stop one session on a terminal

```
olivares ui session <name|new>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-cert` | `string` | none | _hidden_. PEM CA bundle used to verify the engine (default: the active client context) |
| `--insecure` | `bool` | `false` | _hidden_. skip TLS certificate verification (self-signed development engines only) |
| `--pin-sha256` | `stringArray` | `[]` | _hidden_. pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context |
| `--server` | `string` | none | _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | _hidden_. tenant id (default $OLIVARES_TENANT or the active client context) |
| `--timeout` | `duration` | `30s` | _hidden_. request timeout |
| `--token` | `string` | none | _hidden_. API bearer token (default $OLIVARES_TOKEN or the active client context) |
| `--token-file` | `string` | none | _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares uninstall

Plan or remove a local installation without crossing its signed-release layout

```
olivares uninstall (--plan|--preserve|--purge)
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | logical data directory containing install-manifest.json |
| `--manifest` | `string` | none | read the ownership manifest from this path (must name the requested data dir) |
| `--plan` | `bool` | `false` | print every remove/keep action without mutation |
| `--preserve` | `bool` | `false` | remove managed software and service files; retain data, config, logs and keys |
| `--purge` | `bool` | `false` | also remove allowlisted data, config, logs and keys (requires confirmation) |
| `--root` | `string` | none | _hidden_. prefix logical paths with an offline staging root (no host init/account mutation) |
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares upgrade

Upgrade this binary in place to a newer signed release (verified, atomic, reversible)

```
olivares upgrade
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--arch` | `string` | `amd64` | target architecture to download for |
| `--bundle` | `string` | none | verify a local bundle with --check; offline installation requires Olivares AI Enterprise |
| `--channel` | `string` | `stable` | release channel: nightly \| stable \| security (default stable; lts is accepted by the validator, but no lts line is published) |
| `--check` | `bool` | `false` | show the upgrade plan (current -&gt; available, channel, CVEs) without swapping |
| `--connect` | `bool` | `false` | with --enterprise: refresh this data directory's connected credential and download token by proof of possession ('license connect') instead of a pasted token; works when the installed credential has expired. It refreshes only when upgrade runs: a timer runs it on --timer-schedule, not at the credential's refresh planning boundary |
| `--current-version` | `string` | none | declare the version installed at --target when it cannot be probed (cross-arch staging, a noexec mount, or a build from source); keeps anti-rollback and min_version armed instead of guessing |
| `--data-dir` | `string` | none | data directory (license + install-id) (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares) |
| `--download-protocol` | `string` | `release-v1` | gated download protocol for --enterprise: release-v1 (default; resolves one consistent {version,set,manifest,signature} tuple) or legacy (the existing per-request /download route, for a custom or older gateway). A 404 from the new route is a compatibility diagnostic, not an automatic downgrade |
| `--edition` | `string` | none | install or update the licensed build of this edition: engineer or business (or its alias enterprise), one build; the same route as --enterprise, and the one a Community build with an Olivares AI Engineer or Olivares AI Business license takes |
| `--endpoint` | `string` | none | update channel source: a GitHub repository (https://github.com/&lt;owner&gt;/&lt;repo&gt;), one of its releases (…/releases/tag/&lt;tag&gt;), or a static mirror base (&lt;base&gt;/&lt;channel&gt;/manifest.json). Default: the public repository's releases; the license worker with --enterprise (the origin in /etc/olivares-appliance/licensing-endpoint when the image has one) |
| `--enterprise` | `bool` | `false` | upgrade the licensed Olivares AI Business edition (gated download; needs a live license) |
| `--force-rollback` | `bool` | `false` | allow installing an OLDER version than the running one (records an audit entry) |
| `--if-eligible` | `bool` | `false` | only proceed if this node is in the manifest's staged-rollout cohort (used by the timer) |
| `--install-timer` | `bool` | `false` | emit an opt-in systemd timer+service that runs 'upgrade --if-eligible' in a maintenance window; refused for the package-owned /usr/bin/olivares, which the package manager upgrades |
| `--license` | `string` | none | explicit license file path (Olivares AI Business; highest precedence) |
| `--os` | `string` | `linux` | target OS to download for |
| `--pubkey` | `string` | none | base64 or @file Ed25519 OTA key to verify against (default: the key embedded in this build) |
| `--target` | `string` | none | binary path to replace (default: the running executable) |
| `--timeout` | `duration` | `30s` | give up on a transfer that delivers no data for this long; a download that keeps arriving is never cut |
| `--timer-dir` | `string` | none | write the systemd units to this directory instead of printing them |
| `--timer-schedule` | `string` | `Sun *-*-* 03:00:00` | systemd OnCalendar expression for the auto-check timer; when omitted, an --enterprise --connect timer runs daily (*-*-* 03:00:00) |
| `--token` | `string` | none | Olivares AI Business download token from your license/fulfillment email |
| `-y`, `--yes` | `bool` | `false` | do not prompt for confirmation before swapping |

#### Command: olivares upgrade rollback

On Olivares AI Server: return the product to its data and packages before the last update

```
olivares upgrade rollback
```

Declares no flags of its own; it takes those of [`olivares upgrade`](#command-olivares-upgrade) and the root command.

#### Command: olivares users

User accounts: list, create, disable, enable, reset a member's password

```
olivares users
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares users create

Create a global user account (superadmin)

```
olivares users create
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--display-name` | `string` | none | human name shown in the console and audit ledger |
| `--email` | `string` | none | email address that identifies the account (required) |
| `--member-of` | `string` | none | grant the account its first membership in this tenant, in the same transaction |
| `--password` | `string` | none | initial password (prefer --password-file: this form is visible in the process table) |
| `--password-file` | `string` | none | read the initial password from a file, or - for stdin |
| `--role` | `string` | `viewer` | role of the first membership: viewer, member, editor, admin or owner (with --member-of) |
| `--superadmin` | `bool` | `false` | create the account as a cross-tenant superadmin (the engine accepts this only from a superadmin) |

#### Command: olivares users disable

Disable a superadmin account (reversible)

```
olivares users disable <user-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares users enable

Re-enable a disabled superadmin account

```
olivares users enable <user-id>
```

Declares no flags of its own; it takes those of [`olivares users`](#command-olivares-users) and the root command.

#### Command: olivares users ls

List the global user accounts

```
olivares users ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cursor` | `string` | none | continue from the cursor a previous page reported |
| `--limit` | `int` | `0` | server-side page size (left out: the engine's default) |

#### Command: olivares users reset-password

Reset a member's forgotten password to a temporary one

```
olivares users reset-password <email-or-user-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--password-file` | `string` | none | read the temporary password from a file, or - for stdin |

#### Command: olivares users superadmins

List the superadmin accounts and whether each is active

```
olivares users superadmins
```

Declares no flags of its own; it takes those of [`olivares users`](#command-olivares-users) and the root command.

#### Command: olivares users totp

Show an account's TOTP second factor (non-secret)

```
olivares users totp <user-id>
```

Declares no flags of its own; it takes those of [`olivares users`](#command-olivares-users) and the root command.

#### Command: olivares users totp-reset

Reset an account's TOTP factor (destructive)

```
olivares users totp-reset <user-id>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `-y`, `--yes` | `bool` | `false` | proceed without the confirmation prompt (required in a non-interactive session) |

#### Command: olivares vault

Your personal vault: logins, notes and authenticator codes only you can read back

```
olivares vault
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares vault export

Write every item of your vault to a file, to move it or keep a copy

```
olivares vault export
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--file` | `string` | none | where to write the export, or - for stdout (required; never overwrites a file) |

#### Command: olivares vault generate

Print a random password

```
olivares vault generate
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--length` | `int` | `20` | password length, 8 to 128 |
| `--no-digits` | `bool` | `false` | leave out digits |
| `--no-lower` | `bool` | `false` | leave out lowercase letters |
| `--no-symbols` | `bool` | `false` | leave out symbols |
| `--no-upper` | `bool` | `false` | leave out uppercase letters |

#### Command: olivares vault get

Print one part of an item of your vault

```
olivares vault get <item>
```

Aliases: `show`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--field` | `string` | none | the part to print: username, password, url, note or totp (default: the password, note or key) |
| `--vault` | `string` | none | a shared vault, by name or id, instead of your own (Olivares AI Business) |

#### Command: olivares vault import

Add the items of another password manager's export to your vault

```
olivares vault import <file>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dry-run` | `bool` | `false` | read and check the file and print counts only; store nothing |
| `--from` | `string` | none | the program that wrote the file: bitwarden, keepass, 1password, chrome, proton or olivares |
| `--replace` | `bool` | `false` | overwrite items that are already in the vault |

#### Command: olivares vault ls

List your vault items (names and kinds; never a value)

```
olivares vault ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--vault` | `string` | none | a shared vault, by name or id, instead of your own (Olivares AI Business) |

#### Command: olivares vault put

Add or replace an item of your vault

```
olivares vault put <item>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--description` | `string` | none | a non-secret description shown in the list |
| `--generate` | `bool` | `false` | generate the password instead of reading it |
| `--length` | `int` | `20` | password length, 8 to 128 |
| `--no-digits` | `bool` | `false` | leave out digits |
| `--no-lower` | `bool` | `false` | leave out lowercase letters |
| `--no-symbols` | `bool` | `false` | leave out symbols |
| `--no-upper` | `bool` | `false` | leave out uppercase letters |
| `--note-file` | `string` | none | read the note from a file, or - for stdin |
| `--password-file` | `string` | none | read the password from a file, or - for stdin |
| `--totp-file` | `string` | none | read the authenticator key (base32 or otpauth:// link) from a file, or - for stdin |
| `--type` | `string` | none | login, note or totp (default: inferred from what you give) |
| `--url` | `string` | none | the login's website |
| `--username` | `string` | none | the login's username |
| `--vault` | `string` | none | a shared vault, by name or id, instead of your own (Olivares AI Business) |

#### Command: olivares vault rm

Delete an item of your vault

```
olivares vault rm <item>
```

Aliases: `delete`, `remove`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--vault` | `string` | none | a shared vault, by name or id, instead of your own (Olivares AI Business) |
| `-y`, `--yes` | `bool` | `false` | do not ask for confirmation |

#### Command: olivares vault shared

Shared vaults: secrets people read, shared with people, groups and departments

```
olivares vault shared
```

Declares no flags of its own; it takes those of [`olivares vault`](#command-olivares-vault) and the root command.

#### Command: olivares vault shared create

Make a shared vault; you are its owner

```
olivares vault shared create <name>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--share-by` | `string` | none | who may share it: owner (the default) or editor |

#### Command: olivares vault shared ls

List the shared vaults you hold a role at

```
olivares vault shared ls
```

Aliases: `list`

Declares no flags of its own; it takes those of [`olivares vault shared`](#command-olivares-vault-shared) and the root command.

#### Command: olivares vault shared share

Share a vault with a person, a group or a department

```
olivares vault shared share <vault>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--department` | `string` | none | the id of the department (Olivares AI Business) |
| `--group` | `string` | none | the id of the directory group (Olivares AI Business) |
| `--role` | `string` | `viewer` | viewer, editor or owner |
| `--user` | `string` | none | the person's id |

#### Command: olivares vault shared shares

Whom a shared vault is shared with

```
olivares vault shared shares <vault>
```

Declares no flags of its own; it takes those of [`olivares vault shared`](#command-olivares-vault-shared) and the root command.

#### Command: olivares vault shared unshare

End a vault's share with a person, a group or a department

```
olivares vault shared unshare <vault>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--department` | `string` | none | the id of the department (Olivares AI Business) |
| `--group` | `string` | none | the id of the directory group (Olivares AI Business) |
| `--user` | `string` | none | the person's id |

#### Command: olivares vault totp

Print the current authenticator code of an item

```
olivares vault totp <item>
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--vault` | `string` | none | a shared vault, by name or id, instead of your own (Olivares AI Business) |

#### Command: olivares version

Print the olivares version, build metadata and FIPS 140-3 mode

```
olivares version
```

| Flag | Type | Default | Description |
|---|---|---|---|
| `--data-dir` | `string` | none | data directory of the server whose edition and license to name (default $OLIVARES_DATA_DIR, else this account's, else /var/lib/olivares) |

#### Command: olivares webui-files

Hidden diagnostic: it does not appear in `--help` output and is not part of the supported surface.

List the web UI assets embedded in this binary (diagnostic)

```
olivares webui-files
```

Declares no flags of its own; it takes those of [`olivares`](#command-olivares) and the root command.

#### Command: olivares workspaces

Workspaces: list, show

```
olivares workspaces
```

Aliases: `workspace`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow-cleartext` | `bool` | `false` | **inherited**, _hidden_. allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable) |
| `--ca-cert` | `string` | none | **inherited**, _hidden_. PEM file containing an additional trusted root CA (default: current context) |
| `--insecure` | `bool` | `false` | **inherited**, _hidden_. skip TLS certificate verification (DANGEROUS; development only) |
| `--pin-sha256` | `stringArray` | `[]` | **inherited**, _hidden_. trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context) |
| `--server` | `string` | none | **inherited**, _hidden_. the engine's address, https://&lt;host&gt;:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in) |
| `--tenant` | `string` | none | **inherited**, _hidden_. tenant id (default $OLIVARES_TENANT, then current context) |
| `--timeout` | `duration` | `10s` | **inherited**, _hidden_. request timeout |
| `--token` | `string` | none | **inherited**, _hidden_. API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context) |
| `--token-file` | `string` | none | **inherited**, _hidden_. read the API bearer token from a file, or - for stdin |

#### Command: olivares workspaces get

Show one workspace and what it holds

```
olivares workspaces get <workspace-id>
```

Aliases: `show`

Declares no flags of its own; it takes those of [`olivares workspaces`](#command-olivares-workspaces) and the root command.

#### Command: olivares workspaces ls

List the workspaces of the tenant

```
olivares workspaces ls
```

Aliases: `list`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--cursor` | `string` | none | continue from the cursor a previous page reported |
| `--limit` | `int` | `0` | server-side page size (left out: the engine's default) |

<!-- END GENERATED olivares-cli-reference -->

## Stability

Les sous-commandes et drapeaux ci-dessus sont générés à partir des définitions de commandes du binaire lui-même. En cas de doute, exécutez `olivares <subcommand> --help` contre le build exact que vous avez déployé, et traitez cela comme faisant autorité sur tout document. Pour ce qui est implémenté aujourd'hui par rapport à ce qui est planifié, voir [Limites](/fr/start/honesty-and-limits/). La surface de l'API REST/gRPC elle-même est régie par la [politique de stabilité de l'API](/fr/reference/api-stability/).
