---
title: Exploiter une session de fournisseur
description: >-
  Choisissez un outil d’IA et son compte ou son fournisseur, travaillez dans un
  dossier de projet, approuvez des actions, interrompez un tour, arrêtez et
  reprenez depuis la console ou la CLI.
---

Suivez d’abord [Votre première heure](/fr/how-to/first-hour/) avant de commencer ici.
Les outils s’exécutent sur l’hôte du moteur, y compris dans le conteneur pour une
installation Compose. La connexion et les dossiers de votre terminal client n’y sont
pas disponibles automatiquement.

## Choisir comment l’outil se connecte

**Outils** (`/agent-tools`) installe les outils et exécute leurs propres parcours de
connexion. Sur un moteur natif, l’instance d’outil par défaut utilise la connexion de
l’utilisateur du moteur ; les comptes connectés via Olivares AI restent des instances
distinctes. Sélectionnez le compte que vous voulez utiliser. Le relevé du compte
affiche l’adresse e-mail, le forfait, les fenêtres d’utilisation et les modèles que
l’outil expose. Les valeurs manquantes restent indisponibles, et les actualisations
échouées sont marquées comme périmées.

**Fournisseurs** (`/providers`, dans **Outils**) contient les clés d’API et les
points de terminaison de modèles locaux. Ajoutez et testez le fournisseur à cet
endroit, puis utilisez-le depuis Nouvelle session. Une clé de fournisseur et un
abonnement à un outil sont deux façons différentes de se connecter. Ollama nécessite
un point de terminaison accessible et un modèle, sans clé d’API. Voir
[Ajouter un fournisseur](/fr/how-to/add-a-provider/).

Pour les profils Claude avec `managed_injection` qui ne désignent aucun
fournisseur, `OLIVARES_SESSION_RUNTIME_WIF` ou `OLIVARES_SESSION_RUNTIME_TOKEN_FILE`
fournit l’identifiant d’inférence à l’échelle de l’hôte. Un profil lié à un
enregistrement de **Fournisseurs** utilise cet enregistrement à la place ; si son
identifiant ne peut pas être ouvert, le lancement est refusé sans repli sur
l’identifiant de l’hôte. Un profil `provider_account_home` utilise la connexion
autorisée de son outil et n’a besoin d’aucune de ces variables. Voir
[où s’appliquent les variables d’environnement](/fr/how-to/add-a-provider/#les-variables-denvironnement-et-où-elles-sappliquent-encore).

## Démarrer et dialoguer

Ouvrez **Sessions → Nouvelle session** et choisissez un outil prêt. Le moteur
renseigne le profil et le dossier. Pour l’installation Compose du [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose), choisissez
**Dossier → Un autre dossier…** et saisissez `/project` pour travailler sur votre projet hôte
monté. Conserver le dossier par défaut ne nécessite aucun chemin saisi. Laissez
**Premier message** vide pour démarrer, puis saisissez dans la conversation, ou
saisissez-le avant d’appuyer sur **Démarrer**.

Un outil qui utilise une clé de fournisseur emploie son modèle enregistré ou vous
laisse sélectionner un modèle renvoyé par le test de connexion. Si le modèle est
requis mais que le test n’en a renvoyé aucun, testez d’abord la connexion sous
**Fournisseurs**. Claude Code peut utiliser son modèle par défaut natif.

Pour l’installation Compose du [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose), exécutez la CLI à l’intérieur du conteneur du
moteur. Elle y trouve le moteur local et son certificat. Connectez-vous avec le compte
administrateur Olivares AI que vous avez créé pendant la configuration, et non avec votre
abonnement à l’outil.

Lorsque vous utilisez une clé de fournisseur avec un outil qui exige un modèle, comme
Codex, enregistrez un modèle par défaut sous **Fournisseurs** avant
d’exécuter `session start` ci-dessous. Si ni le fournisseur ni le profil de l’outil
n’a de modèle configuré, ajoutez `--model <tested-model-id>` à la commande
`session start`, en remplaçant l’espace réservé par un identifiant de modèle renvoyé
par le test de connexion. Un modèle sélectionné dans **Nouvelle session** ne s’applique
qu’à ce lancement depuis la console ; il ne définit pas le modèle d’un lancement par CLI.

Définissez le fichier Compose une fois dans le terminal de votre hôte :

```sh
export COMPOSE_FILE="$HOME/olivares/deploy/compose/docker-compose.yml"
docker compose exec olivares olivares login
docker compose exec olivares olivares tool ls
docker compose exec olivares olivares tool providers
docker compose exec olivares olivares session start /project --name first-hour
docker compose exec olivares olivares session send first-hour "Explain this project."
```

Pour une installation native, exécutez les mêmes commandes Olivares AI directement sur
l’hôte du moteur et remplacez `/project` par le chemin de votre projet. Le client
affiche l’outil et la connexion qu’il a choisis. Avec plusieurs outils, sélectionnez-en
un avec `--tool` ; `--profile` sélectionne un profil existant. Fermer le terminal client
laisse la session en cours d’exécution sur le moteur. Pour vous reconnecter à sa sortie :

```sh
docker compose exec olivares olivares session follow first-hour
```

## Approuver, interrompre, arrêter et reprendre

Sous **Ce que l’agent peut faire**, **Supervisé** fait demander à l’outil une
confirmation avant d’agir. Dans **Règles**, la demande qui attend votre décision est
ouverte à côté de la file d’attente, avec sa commande, ce qu’elle atteint et la règle
qui l’a déclenchée. Choisissez **Approuver une fois** (`A`), ou **Rejeter** (`D`) puis
ajoutez une note. Un lancement qui exige une approbation de l’organisation attend aussi
à cet endroit ; envoyez votre message une fois le lancement approuvé.

Depuis un terminal, `olivares session start`, `send` et `follow` affichent la même
demande pendant qu’un tour s’exécute, avec la commande ou le chemin que l’outil va
exécuter. Dans un terminal, ils demandent `Allow? [y/N]` (Entrée refuse). Sans
terminal, ils affichent la demande et les commandes qui y répondent, avec son
identifiant déjà renseigné : `olivares session approve <session> <request>` ou
`olivares session deny <session> <request> --note "why"`. Chacune répond exactement
à cette demande et refuse une demande que la session n’attend plus. Le moteur refuse
l’appel d’outil si personne ne répond avant son échéance.

Utilisez **Interrompre le tour** pour terminer le tour en cours tout en laissant la conversation
ouverte. Utilisez **Arrêter** pour terminer le processus, en confirmant si cela vous est
demandé. **Reprendre** relance cette même session avec le même profil, le même compte et
le même dossier ; il revérifie les identifiants et la politique. Envoyez un nouveau
message après la reprise.

```sh
docker compose exec olivares olivares session interrupt first-hour
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session resume first-hour
docker compose exec olivares olivares session send first-hour "Continue explaining this project."
```

Un compte modifié ou indisponible entraîne un refus de lancement, et non l’autorisation de
passer à une autre connexion. Un tour Grok interrompu utilise l’annulation ACP sans accusé
de réception ; attendez le résultat corrélé du tour avant de le considérer comme terminé.

## Changer le modèle, l’effort ou le compte

Vous pouvez les changer dans une session ouverte. Dans la zone de message, ouvrez le
bouton qui affiche le modèle. Choisissez un autre **Compte**, un autre modèle ou un autre
**Effort**. La console dit alors ce que fait le changement :

- **Dès le prochain message. Rien ne redémarre.**
- **L'outil redémarre et poursuit la même conversation.** Attendez la fin du tour en
  cours : pendant un tour, la console refuse ce changement.
- **Une nouvelle session continue à partir d'un résumé que vous lisez d'abord.** C’est le
  cas d’un autre outil, et d’un autre compte d’un outil autre que Claude Code.

Choisissez **Modifier cette session**, ou **Lire le résumé…** lorsque le changement exige
une nouvelle session. Dans les deux premiers cas, la session garde son nom, son dossier et
son historique. Dans le troisième, la nouvelle session est liée à celle-ci.

Lorsque quelqu’un doit d’abord approuver le changement, le bouton est **Demander
l'approbation**. Une fois l’approbation donnée, une session dont l’outil doit redémarrer
continue d’elle-même avec le changement. Pour un changement sans redémarrage,
choisissez-le de nouveau.

Seule la personne qui a démarré la session peut la modifier. La console refuse un
changement dans ces cas :

- La session a reçu des secrets. Elle reste sur son compte.
- Le modèle de session impose le modèle d’IA ou l’effort.
- La session appartient à une tâche et le changement ferait redémarrer son outil.
- L’autre compte a atteint sa limite.
- Le changement exige une nouvelle session et celle-ci n’est pas une session Claude Code,
  Codex ou OpenCode.

En ligne de commande, `move` poursuit une session Claude Code arrêtée sur un autre compte
avec la même conversation. `olivares provider account ls` affiche les noms des comptes.

```sh
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session move first-hour --account work-2 --resume
```

`handoff` démarre une nouvelle session à partir d’un résumé, y compris dans un autre outil :

```sh
docker compose exec olivares olivares session handoff first-hour --account codex-main
```

Aucune commande ne change le modèle ni l’effort d’une session existante. Utilisez la
console, ou l’[API d’exécution de session](/fr/reference/session-runtime-api/).

## Écrire à une session en veille

Le serveur peut arrêter une session terminée pour libérer de la mémoire. La console
l’affiche **En veille**. Écrivez votre message et envoyez-le : la session redémarre avec
la même conversation et le même dossier, puis reçoit le message. **Réveiller** la démarre
sans message. Si le démarrage exige une approbation, votre message attend dans la file et
part dès que la demande est approuvée.

Une session que vous avez arrêtée vous-même ne démarre pas depuis la zone de message :
choisissez d’abord **Reprendre**. En ligne de commande, exécutez
`olivares session resume` avant `olivares session send` dans les deux cas. Un
administrateur règle l’arrêt automatique dans **Paramètres → Mémoire des sessions**.

## Suivre un agent d’une session

Un outil peut lancer ses propres agents. Le panneau latéral de la session les affiche sous
**Agents**. Choisissez-en un pour ouvrir sa page : elle montre ce que fait l’agent au fur
et à mesure, avec son état et sa durée. **Retour à la session** ramène à la conversation.
La page d’un agent n’a pas de zone de message.

Claude Code et Antigravity conservent une conversation pour chaque agent. Pour Codex, la
page n’affiche que l’état et le résultat de l’agent. Seule la personne qui a démarré la
session peut lire la conversation d’un agent. En ligne de commande,
`olivares session show first-hour --activity` affiche les agents et leur état, sans leur
conversation.

## Être prévenu quand une session a besoin de vous, onglet fermé

Dans **Paramètres**, **Notifications de session**, choisissez **Me prévenir**. Tant
qu’un onglet de la console est ouvert en arrière-plan, le navigateur vous prévient,
comme avant. Sur un navigateur qui prend en charge Web Push, le même interrupteur
enregistre aussi ce navigateur auprès de votre moteur, de sorte qu’une session que
vous avez démarrée et qui demande une approbation, ou se termine, l’atteint même
onglet fermé. Touchez la notification pour ouvrir cette session ; son approbation y
attend. Désactiver l’interrupteur supprime l’enregistrement. Une personne peut
enregistrer jusqu’à 10 navigateurs ; le plus ancien laisse la place à un onzième.

Pour installer la console, utilisez l’action propre au navigateur **Installer** ou
**Sur l’écran d’accueil**. Sur Android, Chrome propose **Installer l’application**.
Sur un iPhone ou un iPad, les notifications ne fonctionnent que depuis l’application
installée : touchez **Partager**, puis **Sur l’écran d’accueil**, ouvrez Olivares AI
depuis l’écran d’accueil et activez l’interrupteur à cet endroit. Le moteur doit être
joint en HTTPS, que les navigateurs exigent pour les applications installées et pour
le push. Avec le certificat local intégré du moteur, la console garde les
notifications dans l’onglet ouvert et n’utilise pas Web Push. Utilisez un certificat
TLS de confiance ou un proxy inverse qui termine TLS pour les notifications onglet
fermé.

Le moteur envoie chaque notification chiffrée avec la clé propre à votre navigateur.
Google, Mozilla ou Apple exploitent le service de push qui la relaie, et ce service
voit un contenu chiffré et l’heure d’envoi, jamais le texte. Une notification porte
le nom que vous avez donné à la session, ou aucun, et une phrase fixe dans votre
langue ; elle ne porte jamais ce que la session a écrit. Votre moteur doit joindre le
service de push sur le port 443 ; là où il ne le peut pas, l’interrupteur fonctionne
toujours pour les onglets ouverts et **Paramètres** indique que cet appareil n’a pas
pu être enregistré.

## Réglages facultatifs de profil et de git

Pour un répertoire de configuration d’outil configuré et existant, l’onglet **Profils de
fournisseur** de **Sessions** (`/sessions?tab=profiles`) permet à un administrateur
d’enregistrer un profil et de vérifier la disponibilité au lancement. Le profil et les
liaisons de sources d’un compte nommé figurent aussi dans son détail sous **Outils**. Ces
répertoires doivent exister sur l’hôte d’exécution. Utilisez **Plus d’options → Options de
lancement avancées** dans Nouvelle session pour sélectionner ce profil. Les remplacements
de binaire choisissent un exécutable ; sinon, le moteur essaie la dernière installation
gérée vérifiée, puis l’outil présent dans son `PATH`. Voir
[Configuration](/fr/reference/configuration/).

Pour le dossier racine d’un dépôt Git ayant au moins un commit, **Travailler dans un
nouveau worktree git** crée une branche et un répertoire de travail pour la session. La
reprise les réutilise. Un handoff avec une branche et un commit propose **Ouvrir dans un
nouveau worktree de session** ; choisissez un dossier enregistré dont le dépôt contient ce
commit. Le moteur refuse les réglages de dépôt non pris en charge ou dangereux avant de
créer le worktree.

Un dossier peut stocker une commande de préparation pour les nouveaux worktrees. Une
personne doit approuver son texte exact, par SHA-256, avant qu’un démarrage de worktree
soit accepté ; modifier un seul caractère exige une nouvelle approbation. La commande
approuvée s’exécute une fois dans le nouveau worktree avant le premier tour de la session ;
un échec arrête le démarrage et affiche sa sortie. Si la préparation échoue, la reprise
exécute la commande à nouveau ; après une préparation réussie ou un démarrage avec
`--no-setup` enregistré, elle ne le fait pas. Voir
[Approuver la commande de préparation d’un dossier](/fr/reference/session-runtime-api/#approuver-la-commande-de-préparation-dun-dossier).

Le nettoyage refuse de supprimer un travail non commité ou non fusionné. **Supprimer
aussi le worktree et sa branche** autorise explicitement cette perte ; les fichiers
ignorés sont supprimés avec le worktree. Les worktrees partagent les métadonnées git du
dépôt. Voir la [référence CLI des sessions](/fr/reference/cli/#command-olivares-session-start)
pour les options de worktree et l’[API d’exécution de session](/fr/reference/session-runtime-api/)
pour les permissions de profil, les appels de cycle de vie et les limites d’isolation.

## Préréglages d’usage de l’IA pour les cours

La liste des modèles de session intégrés comprend cinq préréglages de cours **AIAS**. Ce sont
des adaptations opérationnelles de l’[AI Assessment Scale](https://researchonline.jcu.edu.au/87283/),
et non une certification ni l’affirmation qu’un modèle peut faire respecter
l’intégrité académique.

| Modèle | Comportement de la session |
| --- | --- |
| AIAS 1, No AI | Refuse le lancement et la reprise de la session. |
| AIAS 2: Plan only tutor | Met le dossier de la session en lecture seule ; demande au tuteur de donner des indices et des questions sans code ni réponse finale. |
| AIAS 3: Scratch practice | Autorise les modifications dans un espace de travail brouillon configuré séparément ; attachez le dossier du cours en lecture seule comme décrit ci-dessous. |
| AIAS 4: AI with review | Autorise les modifications, demande à l’apprenant de relire et d’attribuer les contributions de l’IA, et exige l’enregistrement de la conversation. |
| AIAS 5: Full AI | Autorise l’usage complet de l’outil dans le périmètre du système de fichiers de la session ; l’administration des exécutions, les approbations de gouvernance et l’enregistrement de la conversation s’appliquent toujours. |

Sélectionnez le modèle au démarrage d’une session. Le serveur applique les conditions
du modèle au lancement et à la reprise. Un choix de permission explicitement plus
restreint est conservé ; sélectionner **Accès complet** ne peut pas annuler le mode
plan du tuteur. Les valeurs par défaut par département et l’affectation restent des
fonctionnalités d’Olivares AI Business, qui utilisent le réglage existant de modèle de
département. Une valeur par défaut n’interdit ni de sélectionner un autre modèle ni de
démarrer une session ailleurs.

Pour **Plan only tutor**, sélectionnez le dossier du cours. Les sessions natives
utilisent Linux Landlock ; les sessions en conteneur utilisent un montage de l’espace
de travail en lecture seule. Le préréglage exige une protection contre la troncature.
Landlock ABI 3 ou ultérieur (Linux 6.2) la fournit ; avec un ABI antérieur, comme le
Linux 6.1 de Debian 12, le dossier du cours est monté en lecture seule dans l’espace
de noms de montage propre à la session. Un hôte qui ne peut fournir ni l’un ni l’autre
refuse le lancement plutôt que de permettre la troncature de fichiers existants, et
`olivares doctor` nomme l’étape.

Pour **Scratch practice**, enregistrez un dossier brouillon distinct et vide comme
racine de l’espace de travail (`root_path`, `mount_mode: "rw"`). Attachez le dossier
du cours via `read_only_folders` de cet espace de travail. Gardez les deux dossiers
séparés : le dossier du cours ne doit pas contenir le dossier brouillon accessible en
écriture, et aucun des deux ne doit chevaucher un répertoire de compte accessible en
écriture. Démarrez la session dans l’espace de travail brouillon avec ce préréglage.
Le confinement existant accorde l’écriture dans le brouillon et la lecture dans le
dossier du cours, tandis que l’état du compte de l’outil et son répertoire temporaire
privé restent accessibles en écriture. Sans confinement ou sans protection contre la
troncature, le lancement est refusé. Le modèle de session ne crée pas de dossiers et
ne modifie pas les enregistrements d’espaces de travail. Il refuse un lancement ou une
reprise sans espace de travail enregistré et sans dossiers de référence en lecture
seule. L’enseignant doit attacher le véritable dossier du cours et accorder à
l’apprenant l’accès à l’espace de travail brouillon ; attacher un dossier sans
rapport ne protège pas le cours.

Les consignes du tuteur sont une instruction donnée au modèle. La restriction du
système de fichiers empêche l’écriture dans le dossier du cours même si le modèle
désobéit, mais ne peut pas l’empêcher d’afficher le texte d’une solution.
L’enregistrement capture la conversation ; il ne certifie ni l’attribution ni la
conformité de l’évaluation. Le modèle de session No AI désactive les lancements qui
l’utilisent, pas les autres modèles de session, les services d’IA externes ni les sessions déjà en cours.
