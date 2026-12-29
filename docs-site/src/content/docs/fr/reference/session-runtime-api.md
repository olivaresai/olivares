---
title: API d’exécution de session (CLI officielles)
description: >-
  Surface HTTP Olivares AI Community qui liste, attache, alimente et arrête des processus
  Claude Code, Codex et Grok CLI possédés. Permissions, E/S stdio, reprise et reconnexion.
---

Le serveur **lance la CLI du fournisseur**. Il ne remplace pas Claude
Code, Codex ni Grok Build. Les sessions et les terminaux sont un module de ce
produit, pas le produit.

Cette page documente les routes Olivares AI Community d’operate sous `/v1/m/sessions/runs`.
Elles figurent dans le [document OpenAPI bêta](/reference/api-beta/). Le contrat
de driver et le transport dont chaque forme de lancement a besoin sont décrits à la fin de
cette page.

## Frontière d’édition

| Édition | Ce qu’elle fait | Ce qu’elle ne fait pas |
|---|---|---|
| **Olivares AI Community (cette page)** | Enfant local possédé : lancement, stdin/stdout/stderr, attach avec curseur, reprise de la conversation exacte, reconnexion d’un flux vivant, arrêt avec code de sortie observé. Les lignes de session et les preuves restent dans le module II. | Moteur Olivares AI Engineer multi-panneaux, entrée des panneaux du cockpit, chunk xterm et le listener mTLS pour les autres machines (Olivares AI Business) |
| **Overlay Olivares AI Engineer** | Moteur commercial session-cockpit (panneaux, ledger ; le listener pour les autres machines relève d’Olivares AI Business). Routes sous `/v1/m/session-cockpit/` lorsque le module est présent. | Ne remplace pas `/v1/m/sessions/runs` |

Une build Olivares AI Community répond à l’espace de noms de l’overlay par **absence**
(404). Elle ne monte pas un stub 501.

Le hook Claude Code reste `olivares claude-hook` (PEP PreToolUse). C’est
observation et application, pas une CLI de remplacement.

## Permissions

Les rôles personnalisés peuvent conférer `sessions:stop:write` ou `sessions:output:read` séparément. Arrêter ne confère aucune autorité d’entrée, de reprise ou d’écriture Git. Les rôles personnalisés, groupes de permissions et politiques Cedar stockés gardent leur couverture existante : `sessions:run:write` inclut l’arrêt, et `sessions:run:read` inclut la sortie. Les politiques Cedar reçoivent sur les routes scindées, par défaut, l’action d’origine et `context.permission`, y compris pour les conditions à caractères génériques et négatives. Une politique qui compare explicitement son action ou `context.permission` avec la permission plus étroite qui la remplace utilise la nouvelle permission. Des chaînes de ressource sans rapport ne l’y font pas adhérer. Utilisez les permissions étroites pour des attributions indépendantes. L’accès à la sortie est privilégié : les éditeurs, administrateurs et propriétaires l’ont par défaut.

Pour le travail de support, `authenticator:write` permet la réinitialisation du TOTP d’un membre du tenant en AAL3, sous réserve des contrôles existants de compte partagé et de garde du tenant. Elle n’accorde aucune écriture d’adhésion ni d’invitation. `audit:read`, `authz:read` et `accessgraph:read` peuvent aussi être attribuées individuellement. Ces capacités du cœur exigent la portée tenant ; ce ne sont pas des nœuds de l’arbre des workspaces. Une attribution de portée tenant peut autoriser un utilisateur nommé qui n’est pas membre du tenant.

`user:read`, l’annuaire des membres de l’organisation (`GET /v1/members`), s’attribue de la même façon, pour qu’un support trouve la personne qu’il aide ; aucun autre verbe sur les utilisateurs, les adhésions ou les invitations ne devient attribuable avec lui. Dans Olivares AI Business, `sessions:oversight:read` (détenue par les administrateurs et les propriétaires, attribuable à tout rôle) liste les sessions des autres personnes de l’organisation et lit ce qu’est chacune : qui a lancé quel outil, dans quel dossier, son état et ses horaires. Avec `sessions:stop:write`, elle les arrête aussi. Elle ne lit aucune de leurs transcriptions, sorties, modifications ni aucun de leurs fichiers, et n’y tape rien ; chaque arrêt fait avec elle est enregistré comme `sessions.run.oversight_act`. Sans elle, `sessions:stop:write` n’arrête que les sessions que la personne peut déjà lire, et toute autre session répond 404, comme une session inconnue.

Application existante sur les routes du module :

| Permission | Routes |
|---|---|
| `sessions:run:read` | `GET /runs`, `GET /runs/{ref}`, `POST /runs/{ref}/pin`, `DELETE /runs/{ref}/pin`, `GET /push/key`, `POST /push/subscriptions`, `DELETE /push/subscriptions/{id}`, `GET /email` |
| `sessions:output:read` | `GET /runs/{ref}/events`, `GET /runs/{ref}/attach`, `GET /runs/{ref}/changes`, `GET /runs/{ref}/changes/file`, `GET /runs/{ref}/git`, `GET /runs/{ref}/diff`, `GET /runs/{ref}/diff/file`, `GET /runs/{ref}/checkpoints`, `GET /runs/{ref}/handoff`, `GET /runs/{ref}/activity`, `GET /runs/{ref}/activity/agents/{agent}`, `GET /runs/{ref}/activity/agents/{agent}/stream`, `GET /runs/{ref}/messages`, `GET /runs/{ref}/attachments/{id}` |
| `sessions:run:write` | `POST /runs`, `POST /runs/{ref}/checkpoints/{seq}/rewind`, `POST /runs/{ref}/input`, `POST /runs/{ref}/interrupt`, `POST /runs/{ref}/resume`, `POST /runs/{ref}/move`, `POST /runs/{ref}/handoff`, `POST /runs/{ref}/switch`, `PUT /runs/{ref}/name`, `POST /runs/{ref}/title`, `POST /runs/{ref}/archive`, `DELETE /runs/{ref}/archive` |
| `sessions:stop:write` | `POST /runs/{ref}/stop` |
| `sessions:run:admin` | `POST /runs/{ref}/cleanup`, `DELETE /runs/{ref}` |

Un viewer peut lister et épingler des sessions pour lui-même. Créer et envoyer une entrée exigent `sessions:run:write` ; arrêter exige `sessions:stop:write`. La sortie d’une session exige désormais `sessions:output:read`, que détiennent les éditeurs, administrateurs et propriétaires. Les viewers gardent la liste, les métadonnées et les marques personnelles, mais perdent les événements, les corps de pièces jointes, les transcriptions, les résumés de passation et le contenu des fichiers ou de git, sauf accès à la sortie explicitement accordé. L’autorisateur de la route est le point d’application ; une permission manquante donne 403.

Les refus ABAC stockés continuent de restreindre à la fois l’ancienne permission de session et sa nouvelle permission de sortie ou d’arrêt. OPA évalue chaque requête scindée deux fois : une fois avec `input.permission` réglé sur la nouvelle permission et une fois avec l’ancienne valeur. Les deux résultats doivent autoriser ; les erreurs et les décisions indéfinies refusent toujours. L’identité de la ressource et les autres attributs de la requête restent inchangés.

Les listes stockées de rôles personnalisés et de groupes de permissions conservent à la mise à niveau leur couverture de session héritée explicite. Les listes nouvellement rédigées sont exactes : `sessions:run:read` liste les sessions sans lire la sortie. Les attributions intégrées du viewer suivent cette même frontière ; les éditeurs peuvent retirer `sessions:output:read` d’un rôle personnalisé. Un filtre de classe de ressource `sessions:run` inclut les permissions de sortie et d’arrêt déjà présentes dans le rôle ; il n’en ajoute aucune. Les politiques Cedar écrites à la main gardent les entrées héritées sauf si elles nomment la nouvelle permission, y compris via `!=` ou un motif `like` correspondant. Une action Cedar déclarée comme `run:stop` reste inchangée tant que la compatibilité s’applique à `context.permission`.

## Routes lues par la console

Base : `/v1/m/sessions`. Authentifier. Envoyer `X-Olivares-Tenant`.

| Méthode | Chemin | Résultat |
|---|---|---|
| `GET` | `/runs` | Page d’exécutions gérées. `state`, `live_ref`, `claude_session_id` (hérité) facultatifs |
| `GET` | `/runs/{ref}` | Une exécution. `state` est dérivé. `exit_code` est observé. Pas de champ de succès fabriqué. `archived_at` (RFC 3339, UTC) est présent tant que la session est archivée |
| `GET` | `/runs/{ref}/events` | Lignes de preuve de cycle de vie |
| `GET` | `/runs/{ref}/attach?from={seq}` | SSE : cadres `output`, `lag` si l’anneau a évincé sous le curseur, `end` ou un `notice` non vivant. Une session Grok, OpenCode ou Antigravity reprise après un lancement d’un run auquel ont été donnés des secrets du vault, un identifiant de dépôt, un identifiant géré ou un jeton de registre de paquets ne diffuse pas la conversation que son outil rejoue à la reprise, et l’indique dans une seule trame `olivares_notice` (`history_withheld`). Avec `history=1`, une conversation enregistrée que le moteur ne peut pas lire parce que le démarrage d’une session occupe le home de l’outil est relue, jusqu’à six fois ; chaque attente est annoncée par un événement `history_wait` (`retry_after` en secondes et `try`) avant l’historique |
| `POST` | `/runs/{ref}/input` | stdin. Stream-json utilise `line`/`message`. Codex/Grok utilisent `text`. 202 `{accepted:true}`. Une session `stopped` redémarre d’abord (`woke:true`), ou garde le message dans sa file jusqu’à ce qu’une approbation permette le démarrage. Voir Un message à une session arrêtée |
| `POST` | `/runs/{ref}/stop` | SIGTERM puis SIGKILL du groupe de processus. Code de sortie observé sur la ligne |
| `POST` | `/runs/{ref}/resume` | Nouvelle génération de processus. Conversation stockée exacte. Pas de repli silencieux vers une nouvelle conversation |
| `POST` | `/runs/{ref}/interrupt` | Annule le tour actif. Le processus reste |
| `POST`, `DELETE` | `/runs/{ref}/pin` | Épingle la session pour l’appelant, ou la désépingle. L’épingle est celle de l’appelant et le suit sur un autre navigateur ou une autre machine ; elle ne modifie jamais la liste d’une autre personne. Les deux appels sont idempotents et répondent 200 `{run_ref, pinned, pinned_at}`. Une personne garde au plus 20 épingles : la plus ancienne sort lorsqu’une 21e est épinglée. Libérer ou supprimer une session supprime toutes les épingles qui la concernent. `GET /runs` et `GET /runs/{ref}` portent les champs `pinned` et `pinned_at` de l’appelant, et `GET /runs` renvoie aussi les sessions épinglées de l’appelant qui tombent hors de sa page (au plus 20 lignes en plus de `limit` ; `pagination=cursor` n’en ajoute aucune, puisqu’il atteint chaque session une seule fois). Une épingle appartient à l’identifiant qui l’a créée : les sessions de la console d’une personne et celles de `olivares login` partagent leurs épingles, un jeton d’API garde les siennes. Une session libérée répond 409 |
| `POST`, `DELETE` | `/live/by-id/{live_ref}/pin` | La même épingle pour une session qu’Olivares ne fait qu’observer (une ligne live qui n’appartient à aucun run), sous `sessions:live:read`. Répond 200 `{live_ref, pinned, pinned_at}`, idempotent dans les deux sens. Les épingles observées et lancées partagent un même ordre et la limite de 20 ; une épingle sur une session qui a depuis disparu sort lorsque la limite est atteinte. `GET /live`, `GET /live/{ref}` et `GET /live/by-id/{live_ref}` portent les champs `pinned` et `pinned_at` de l’appelant, et `GET /live` renvoie aussi les sessions épinglées de l’appelant qui tombent hors de sa page. Une ligne live qui appartient à un run lit l’épingle de ce run, et l’épingler répond 409 : épinglez le run |
| `GET` | `/push/key` | La clé du serveur d’application avec laquelle un navigateur s’abonne (`PushManager.subscribe`) ; répond 200 `{public_key}`. 503 quand ce moteur n’a pas de Web Push |
| `POST` | `/push/subscriptions` | Enregistre le navigateur de l’appelant pour Web Push : `{endpoint, keys: {p256dh, auth}}`, la forme d’une `PushSubscription` de navigateur. Répond 200 `{id}`, le SHA-256 hexadécimal du endpoint ; le même navigateur qui s’enregistre de nouveau met à jour ses clés. Le endpoint doit être en `https` sur le port 443 et un nom, jamais une adresse (sinon 400). Il appartient à l’appelant, comme un pin : une session de lui qui demande une approbation ou se termine, autrement que par son propre arrêt, lui est poussée, chiffrée pour le navigateur (RFC 8291) et signée avec la clé VAPID du moteur (RFC 8292). Une personne garde au plus 10 navigateurs : le plus ancien part quand un 11e s’enregistre. Un service push qui ne connaît plus un navigateur (404 ou 410) le retire |
| `DELETE` | `/push/subscriptions/{id}` | Retire l’un des propres navigateurs de l’appelant, par l’`id` que l’enregistrement a répondu. Idempotent : répond 204 que le navigateur ait été enregistré, déjà parti ou appartienne à quelqu’un d’autre |
| `GET` | `/email` | Où va le courrier de session de l’appelant : 200 `{address}`, l’adresse de son propre compte (vide quand le compte n’en a pas). Une de ses sessions qui demande une approbation ou se termine y est signalée pour chaque événement qu’il a activé dans la colonne E-mail de Paramètres › Notifications (désactivé par défaut), jamais pendant ses heures calmes, par la destination de courrier que le déploiement utilise pour les invitations (`OLIVARES_INVITE_MAIL_DESTINATION`, sans tenant, avec `--public-url`). 503 quand ce serveur n’a pas de réglages de courrier. Rien n’est répondu sur la destination |
| `POST`, `DELETE` | `/runs/{ref}/snooze` | Reporte la session pour l’appelant jusqu’à un moment, ou met fin au report. `POST` prend `{until}`, un instant RFC 3339 dans le futur (400 sinon) ; un second `POST` le déplace. Le report appartient à l’appelant, comme l’épingle : la console retire la session de la liste de cette personne jusqu’à `until`, et la liste des autres personnes ne change pas. Les deux répondent 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` et `GET /runs/{ref}` portent `snoozed_until` de l’appelant seulement tant que le report dure. Libérer ou supprimer une session supprime tous les reports qui la concernent. Une session libérée répond 409 |
| `POST`, `DELETE` | `/runs/{ref}/done` | Marque la session comme terminée pour l’appelant, ou retire la marque. La console classe une session terminée sous Plus tôt dans la liste de cette personne. Les deux sont idempotents et répondent 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` et `GET /runs/{ref}` portent `done` de l’appelant. Libérer ou supprimer une session supprime toutes les marques qui la concernent. Une session libérée répond 409 |
| `POST`, `DELETE` | `/runs/{ref}/unread` | Marque la session comme non lue pour l’appelant (`POST`) ou comme lue (`DELETE`). L’état de lecture est propre à l’appelant, comme l’épingle : une session est non lue quand elle a fait quelque chose après le moment où l’appelant l’a vue pour la dernière fois. La console envoie `DELETE` à l’ouverture d’une session ; `POST` fait apparaître la session comme non lue quoi qu’elle ait fait. Les deux sont idempotents et répondent 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` et `GET /runs/{ref}` portent `unread` de l’appelant. Une session que personne n’a ouverte ni marquée n’a pas de repère et apparaît comme lue. Libérer ou supprimer une session supprime toutes les marques qui la concernent. Une session libérée répond 409 |
| `GET`, `POST`, `PUT` | `/runs/{ref}/queue` | Les messages mis en attente pour la session pendant que son outil travaille. `GET` répond `{run_ref, items, hold?, can_steer}` : les messages en file dans l'ordre d'envoi (`id`, `text`, `queued_by`, `queued_at`), pourquoi le premier n'est pas parti (`hold` : `turn`, `approval`, `limit` ou `stopped` ; absent quand il part tout de suite) et si l'outil accepte un message dans un tour en cours (`can_steer`). `POST` prend `{text}` et répond 201 avec le message ; si la session n'est pas occupée, il part aussitôt. `PUT` prend `{ids}`, chaque id en file une fois dans le nouvel ordre (400 sinon), et répond avec la file. La file est enregistrée sur le serveur : elle survit à un rechargement et se voit sur chaque appareil. Quand un tour se termine, le premier message est envoyé une seule fois par l'entrée de la session ; une session arrêtée, interrompue ou limitée, et une session qui attend une approbation, gardent la file. Même permission d'écriture et même règle d'édition que `/input` ; une session démarrée par un élément de travail et une session libérée répondent 409. Libérer une session supprime sa file, et la réponse de `POST /runs/{ref}/cleanup` liste les messages supprimés dans `discarded_queue` |
| `PATCH`, `DELETE` | `/runs/{ref}/queue/{id}` | Modifie le texte d'un message en file (`{text}`, 200 avec le message) ou le retire de la file sans l'envoyer (200 avec la file). Un id absent de la file répond 404 |
| `POST` | `/runs/{ref}/queue/{id}/steer` | Envoie maintenant un message en file par l'entrée de la session : dans le tour en cours quand l'outil l'accepte (`can_steer`), sinon comme message suivant. Le message quitte d'abord la file, donc il part une seule fois ; un refus avant toute écriture le remet à sa place. Répond 202 `{accepted}`. Un outil qui n'accepte pas de message dans un tour en cours répond 409 tant que le tour dure |
| `PUT` | `/runs/{ref}/name` | Corps `{name}`. Renomme la session. Le nom est rogné ; un nom vide l’efface et les clients reviennent à leur propre façon de la nommer. Plus de 200 caractères, un caractère de contrôle ou invisible (format, séparateur de ligne ou de paragraphe : espaces sans chasse, forçages de direction) ou un `name` absent répondent 400 ; un nom qu’une autre session non nettoyée porte déjà répond 409. 200 run. Le nom appartient à la session, donc chaque lecteur le voit. Consigné dans le ledger d’audit comme `sessions.run.renamed` avec la référence de l’exécution, pas le nom ; un nom qui est déjà celui de la session ne change rien et ne consigne rien |
| `POST` | `/runs/{ref}/title` | Corps facultatif `{style, if_untitled}`. Tire le titre de la session du premier message envoyé par la personne, sur l’hôte propre du moteur : aucun modèle n’est interrogé, donc rien ne quitte le fournisseur de la session, et une session connectée avec le compte propre de la personne est titrée de la même façon qu’une session sur clé. `style` vaut `short` (28 caractères), `sentence` (60, la valeur par défaut ; le « Normal » de la console) ou `long` (100) ; toute autre valeur répond 400. `if_untitled: true` ne fait un titre que pour une session sans nom ni titre, et répond sinon l’exécution inchangée, sans lire la transcription. 200 exécution, avec `title`. Une session dont la transcription ne contient pas encore de message de la personne répond 409 et ne garde aucun titre ; de même une session qui a reçu des secrets de vault, un identifiant de dépôt, un identifiant géré ou un jeton de registre de paquets, dont la transcription ne peut pas être prouvée exempte de ceux-ci, et une session d’un outil autre que Claude Code et Codex répond 422 : le titre est refusé partout où la conversation n’est pas lue. Le titre sert uniquement à l’affichage : ce n’est pas le nom et jamais une adresse, donc deux sessions peuvent en partager un et un renommage ne perd jamais face à lui. Il exige `sessions:run:write` et, parce qu’il est tiré de la conversation, `sessions:output:read` ; un appelant sans la seconde reçoit 403. Le titre est fait des propres mots de la personne, donc `GET /runs` et `GET /runs/{ref}` et les réponses qui renvoient une exécution portent `title` seulement pour un appelant qui détient `sessions:output:read` sur cette exécution, décidé pour chaque exécution ; tout autre appelant lit l’exécution sans lui. Consigné dans le ledger d’audit comme `sessions.run.title_generated` avec la référence de l’exécution et non le titre ; le tirer ne consigne pas de lecture de message distincte. |
| `POST`, `DELETE` | `/runs/{ref}/archive` | Archive la session, ou la désarchive. Sans corps. 200 run, avec `archived_at` tant qu’elle est archivée. Archiver n’arrête ni ne supprime la session. La marque appartient à la session, pas à l’appelant : elle est archivée pour tous. `GET /runs` n’en est pas restreint ; chaque client laisse les sessions archivées hors de sa liste. Les deux appels sont idempotents : archiver une session archivée conserve son `archived_at` et ne consigne rien. Consigné dans le ledger d’audit comme `sessions.run.archived` et `sessions.run.unarchived` |
| `POST` | `/runs/{ref}/move` | Corps `{provider_profile_ref}`. Rattache une session Claude Code arrêtée ou en échec à un autre profil du même outil et emporte sa conversation. Ne démarre rien. 200 run |
| `GET` | `/runs/{ref}/handoff` | Le résumé dont partirait un handoff : `summary`, `source_driver`, `turns`, `transcript_bytes`. Lecture seule, consignée dans le ledger d’audit. Une session en cours d’exécution est lue telle qu’elle est ; une session qui n’a pas démarré répond 409 |
| `POST` | `/runs/{ref}/handoff` | Corps `{provider_profile_ref, summary?, name?}`. Démarre une nouvelle session dans ce profil, liée à celle-ci. 201 run plus `summary_state` (et `first_turn` lorsqu’il n’est pas `delivered`) ; 202 tant que le lancement attend une approbation |
| `POST` | `/runs/{ref}/switch` | Corps `{model?, effort?, provider_profile_ref?, summary?, name?, work_lease_fence?, dry_run?}`, avec au moins un des trois premiers. Change le modèle, l’effort ou le compte d’une session. 200 `{mode_applied, allowed}` avec `run` ou `handoff` ; 202 tant que le changement attend une approbation. Voir Changer le modèle, l’effort ou le compte |
| `GET` | `/runs/{ref}/activity` | Ce que fait l’outil d’une session Claude Code ou Codex, lu à chaque requête dans son propre enregistrement natif : `agents`, `tasks` (commandes et travail en arrière-plan), `files` (path, `added`, `removed`, `created`), `todos`, `skills`, `mcp_servers`, `model`, `context_tokens`, `context_window` nullable lorsque l’outil le rapporte et `context_percent` (pourcentage pour Claude Code, null lorsqu’il est inconnu), `compactions`, et `transcript` (`read`, `pending` avant que l’outil l’ait écrit, `missing` lorsqu’il devrait y être). Les agents et les tâches sont `running`, `completed`, `failed`, `stopped` ou `scheduled`. Codex utilise son fichier rollout sans lancer d’autre app-server ; les tokens de contexte décrivent la dernière requête, non l’usage cumulé. Lecture seule ; consignée dans le ledger d’audit une fois par lecteur et par session toutes les 15 minutes. Un outil non pris en charge répond 422 ; une session à laquelle des secrets du vault, un identifiant de dépôt ou un identifiant géré ont été donnés répond 409, tout comme une session qui a utilisé un jeton de registre de paquets lorsqu’elle est arrêtée ou s’exécute après une reprise qui suit un lancement en ayant utilisé un |
| `GET` | `/runs/{ref}/activity/agents/{agent}` | Le transcript d’un sous-agent Claude Code en tours simples (`role`, `text`). Lecture seule, consignée dans le ledger d’audit. 404 pour un agent inconnu. Codex rapporte l’état des enfants dans la réponse Activity racine ; les lectures de transcript d’enfant ne sont pas offertes |
| `GET` | `/runs/{ref}/activity/agents/{agent}/stream?after={n}` | SSE : le transcript d’un sous-agent pendant que son outil l’écrit, pour Claude Code et Antigravity. `meta` arrive en premier (`run_ref`, `agent_id`, `driver`, `transcript_supported`). Viennent ensuite des événements `line` (`index`, `next`, `line`), et `context` lorsque le modèle, le contexte, les skills ou les serveurs MCP de l’agent changent. `end` (`next`, `state`, et `reason` lorsqu’il n’y a pas de transcript) arrive lorsque l’agent ou sa session se termine. `after` est le premier enregistrement à envoyer, 0 par défaut : après une connexion coupée, envoyez le dernier `next`. Pour un autre outil, `transcript_supported` vaut `false` et le flux se termine. Seule la personne qui a démarré la session peut le lire (404 pour toute autre). Consigné dans le ledger d’audit. Les réponses 409 sont celles de `GET /runs/{ref}/activity` |
| `GET` | `/runs/{ref}/messages` | Les messages d’une session Claude Code ou Codex, lus à chaque requête dans le transcript propre à l’outil, par pages : `items` (`id`, `role` `user` ou `assistant`, `at`, `first_line`), `total`, `next`, `transcript` (`read`, `pending`, `missing`). Par défaut, seulement ce que la personne a envoyé ; `role=all` ajoute les réponses de l’outil. `q` garde les messages contenant cette expression n’importe où (insensible à la casse, 256 octets au plus) ; `at` (RFC 3339) garde les messages à cette heure ou après, de sorte que le premier élément est l’ancre ; `order` vaut `asc` (défaut) ou `desc`, `limit` au plus 200 et `cursor` l’id à partir duquel une page continue (`next`) ; les éléments sont toujours du plus ancien au plus récent. `id` lit un message en entier (`text`, et `later_same`, le nombre de messages ultérieurs du même expéditeur qui répètent sa première ligne ; aucun filtre ne s’applique et `total` est le nombre de messages de la session). `text=1` ajoute `text` à chaque élément de la page, limité à 64 KiB par message comme une lecture par `id`, et pas de `later_same` ; un texte coupé à cette limite se termine par ` [...]` et son élément porte `clipped: true`, dans une lecture par `id` aussi ; une telle page contient au plus 50 messages ; suivez `next` pour copier une conversation entière. L’`id` d’un message est sa position parmi les messages de la session et ne change pas lorsque le transcript s’allonge. Lecture seule ; consignée dans le ledger d’audit une fois par lecteur, par session et par fenêtre de 15 minutes, sous `sessions.run.messages`, et une lecture avec `text=1` sous `sessions.run.messages.text`. Un outil non pris en charge répond 422 ; une session à laquelle des secrets du vault, un identifiant de dépôt ou un identifiant géré ont été donnés répond 409 ; un `id` inconnu 404 ; un paramètre invalide 400 |
| `DELETE` | `/runs/{ref}` | Requiert `sessions:run:admin`. Supprime l’enregistrement d’une session libérée. Une session non libérée répond 409 `session must be cleaned before delete (state=…)`. Consigné dans le ledger d’audit comme `sessions.run.deleted`, dans la transaction de la suppression. Lorsque le foyer propre où l’outil de la session gardait ses fichiers ne peut pas être supprimé, ou ne se trouve sous aucun dossier dont le serveur peut prouver qu’il le contient, la session est supprimée quand même : le foyer est laissé tel quel, la réponse porte `home_left` `{path, reason}` et l’enregistrement d’audit le nomme (`home_left`, `home_left_reason`) |
| `POST` | `/forwarded-variables/mask` | Corps `{names, dry_run}`. Requiert l’administration du locataire. Masque les valeurs actuelles des variables nommées de l’environnement du serveur dans les fichiers d’outils des foyers où la session d’une autre personne peut s’exécuter. 200 `{masked, files, touched, unproven}` ; un nom absent de l’environnement, une valeur de moins de 8 caractères ou un chemin absolu répond 400 |
| `POST` | `/tool-file-masks/give-up` | Corps `{run, dry_run}`. Requiert l’administration du locataire. Abandonne le masquage des fichiers d’outils d’une session qui ne peut pas aboutir (`run` est la référence de la session, ou `variables-forwarded-by-hand` ou `sessions-before-this-version`) : masque encore une fois ce qui peut l’être avec les valeurs que la session a gardées scellées, garde listé pour de bon ce qu’il ne peut pas prouver, et supprime le compte de la session avec ces valeurs. 200 `{run, paths, listed, complete, removed}` ; avec `dry_run`, rien ne change. 404 quand aucun masquage de cette session n’attend, 409 tant que la session s’exécute |
| `GET` | `/runs/{ref}/diff` | Branche du worktree d’une session comparée à son point de départ : `branch`, `base`, `head` et `files` modifiés (`path`, `status`). 404 sans worktree |
| `GET` | `/runs/{ref}/diff/file?path=` | Texte d’un chemin à `base` et à `head` (`original`, `modified`, chacun limité au plus petit de `max_read_bytes` du workspace et de 64 KiB) |
| `GET` | `/runs/{ref}/checkpoints` | Ce que chaque tour de la session a changé, du plus ancien au plus récent : `available`, `reason` (quand non disponible) et `turns`, chacun `{seq, prompt, clipped, at, open, files, truncated}` avec les fichiers (`path`, `status` : added, modified ou deleted) que le tour a changés. Un tour commence avec chaque message que l’outil prend tant qu’aucun tour n’est ouvert ; le plus récent (`open`) liste les changements du dossier jusqu’ici. Le moteur garde un instantané du dossier par tour dans son propre répertoire de données, jamais dans le dossier, et ne lit du dossier que ses fichiers et `.gitignore` : les fichiers que `.gitignore` nomme, les dossiers vides et les dépôts imbriqués ne sont pas dans un instantané. `available` est false, avec son `reason`, quand le nœud ne garde pas de checkpoints ou que la session n’a pas de dossier lisible. Chaque tour porte aussi `checkpoint` : `complete`, `delayed` (son instantané a dépassé les 400 ms qu’un message attend et est encore en cours ; le tour garde son numéro) ou `failed`, avec `checkpoint_reason` quand il est `failed`. Un instantané retardé ne garde un fichier, ou le listing d’un dossier, que s’il a été changé pour la dernière fois plus de 2 secondes avant le message, de sorte qu’un changement ultérieur n’est jamais pris pour la version du message ; un chemin changé dans ces 2 secondes, ou supprimé, remplacé ou transformé en dépôt après le message, fait passer le tour à `failed`. Un fork (`from_checkpoint`) et la lecture de fichier d’un tour (`side=start` ou `end`) d’un tour retardé ou échoué répondent 409 `checkpoint_delayed` ou `checkpoint_failed`, comme le fait un rewind. Limites : cela suppose que l’heure de changement d’un fichier vient de l’horloge de ce serveur, sur la même base que l’instant du message, de sorte qu’un changement ultérieur peut passer pour plus ancien sur un système de fichiers réseau dont l’horloge serveur retarde de plus de 2 secondes, ou quand l’horloge murale du serveur est reculée de plus de 2 secondes après le message |
| `POST` | `/runs/{ref}/checkpoints/{seq}/rewind` | Corps `{to}` : `start` remet le dossier de la session tel qu’il était avant le tour `seq`, `end` tel qu’il était à la fin de ce tour, ce qui annule un rewind. 200 `{seq, to, files}`, chaque fichier `restored` ou `removed` ; les fichiers hors des instantanés sont laissés tels quels, et la conversation propre de l’outil n’est pas modifiée. 409 tant que la session travaille sur un tour ou attend une approbation, 403 pour un dossier en lecture seule ou qui n’autorise pas la suppression de fichiers, 422 quand trop de fichiers diffèrent pour être restaurés d’un coup. Consigné dans le ledger d’audit comme `sessions.workspace.git-rewind` avant que le premier fichier ne change. 409 `checkpoint_delayed` tant que l’un des checkpoints de la session est encore en cours, et 409 `checkpoint_failed` pour un tour dont le checkpoint a échoué |
| `GET` | `/source-items?workspace_ref=&url=` | L’issue ou la pull request GitHub qu’un démarrage nomme : `url`, `kind`, `number`, `title`, `body`. Exige l’administration du tenant ; lu avec la liaison de dépôt approuvée de ce workspace. Voir Démarrer depuis une issue ou une pull request GitHub |

Pour les appels Code Mode de Codex dont les arguments de plan ne sont pas conservés dans le rollout, Activity lit aussi la dernière notification `turn/plan/updated` déjà reçue par le pont actif. Un rechargement du navigateur utilise la même session côté serveur ; aucun app-server n’est lancé pour un rafraîchissement. Une fois le handle actif disparu, seules les données conservées par Codex lui-même peuvent être lues.

Pour Claude Code, la fenêtre provient du `modelUsage[model].contextWindow` natif de son cadre de résultat, conservé à travers l’arrêt et la reconnexion. Un rapport concordant et non ambigu fournit `context_percent` sous la forme `100 × context_tokens / context_window` ; sinon les deux champs valent `null`, et la CLI et la console affichent les tokens avec un avis de fenêtre inconnue. Un nouveau lancement de l’outil efface le rapport de fenêtre précédent.

Les tâches de workflow peuvent inclure `workflow` : `run_id`, `name`, `duration_ms`, `agents_total`, `agents_done`, `agents_failed` et `phases`. Chaque phase a `index`, `title`, `detail` facultatif et `state`, ainsi que les mêmes compteurs d’agents. Les compteurs décrivent les agents observés jusqu’ici. En direct, l’état d’une phase décrit les agents observés en cours d’exécution ou en échec. L’achèvement d’un agent ne prouve pas que le script a quitté sa phase ; il ne marque donc pas la phase comme terminée et n’identifie pas d’étape de script courante. Le résumé final du workflow fournit les états de phase terminés.

Les instantanés de workflow en direct proviennent de la sortie `system/task_progress` de Claude Code, partagée avec le flux attach. Le `workflows/<runId>.json` terminé de l’outil alimente le résumé final selon les règles de home, de lien et de taille du transcript. Les lectures de résumé sont bornées à 8 MiB par fichier et 64 MiB par requête ; des journaux ou résultats natifs plus volumineux rendent le résumé illisible tout en préservant la progression en direct disponible. Les résumés illisibles et les trous du tampon en direct borné contribuent à `unreadable`.

### Un message à une session arrêtée

`POST /runs/{ref}/input` redémarre une session `stopped`, puis lui donne le message. C’est le démarrage
de `POST /runs/{ref}/resume` : la même session, la même conversation, le même profil et le même dossier,
avec les mêmes vérifications. La réponse est 202 `{accepted:true, woke:true}`.

Lorsque le démarrage exige une approbation, le message attend dans la file de la session. La réponse est
202 `{accepted:false, waking:true, stashed:true, resume_approval_ref, approval_url}`, et `Location`
désigne l’approbation. Une fois celle-ci accordée, la session démarre et reçoit le message. Si elle est
refusée, la session reste arrêtée et le message reste dans la file. Une file de 50 messages n’en accepte
pas d’autre : la réponse est 409.

Un message ne démarre pas une session `failed` (utilisez `POST /runs/{ref}/resume`), une session de
contrôle à distance ni une session arrêtée à son plafond de coût. La réponse est 409. Un message avec
`work_lease_fence` ne démarre pas non plus de session.

`hibernated` vaut `true` pour une session que le serveur a arrêtée pour libérer de la mémoire. Si l’outil
d’une telle session ne peut pas reprendre sa conversation, le serveur démarre l’outil sans elle.
L’historique précédent reste visible, et une trame `olivares_notice` (`resume_fallback_fresh`) l’indique.

### Changer le modèle, l’effort ou le compte

`POST /runs/{ref}/switch` modifie une session en cours d’exécution, `stopped` ou `failed`. Tout autre état
répond 409. N’envoyez que ce qui change : `model`, `effort`, `provider_profile_ref`, ou plusieurs d’entre
eux. Le reste ne change pas, sauf qu’un compte doté d’un modèle par défaut apporte ce modèle. Seule la
personne qui a démarré la session peut la modifier. Dans la réponse, `mode_applied` indique comment le
changement se fait :

| `mode_applied` | Quand | Ce qui se passe |
|---|---|---|
| `live_hot` | La session est en cours d’exécution et son outil accepte le changement : le modèle dans Claude Code, Cursor CLI et Qwen Code ; le modèle et l’effort dans Antigravity, Codex, OpenCode et GLM Agent | Le changement s’applique dès le prochain message. Rien ne redémarre |
| `in_place_relaunch` | Un autre compte Claude Code ; un changement que l’outil en cours d’exécution n’accepte pas, comme l’effort dans Claude Code ; un autre modèle ou un autre effort dans une session qui n’est pas en cours d’exécution | L’outil redémarre sur la même conversation, dans la même session et le même dossier. Tant que la session travaille sur un tour ou attend une approbation, la réponse est 409 et rien ne change |
| `handoff_created` | Un autre outil, ou un autre compte d’un outil autre que Claude Code dès que la session a une conversation | Une nouvelle session part de `summary`, comme avec `POST /runs/{ref}/handoff`, et `handoff` la décrit dans la réponse. Une session en cours d’exécution est d’abord arrêtée. Seulement depuis une session Claude Code, Codex ou OpenCode : pour un autre outil, la réponse est 422 |

Avec `dry_run: true`, rien ne change. La réponse est 200 avec `mode_applied` et `allowed` ; lorsque
`allowed` vaut `false`, `refusal_code` et `refusal_reason` disent pourquoi.

Lorsqu’un redémarrage exige une approbation, la réponse est 202 et `Location` désigne l’approbation. La
session est arrêtée pendant l’attente. Une fois l’approbation accordée, la session démarre avec le
changement ; si elle est refusée, la session garde ses réglages précédents et reste arrêtée. Un
changement `live_hot` qui exige une approbation répond 409 `approval_required` et ne change rien :
renvoyez-le une fois l’approbation accordée.

Lorsque l’outil en cours d’exécution ne confirme pas à temps un nouveau modèle ou un nouvel effort, la
réponse est 504. On ne sait alors pas ce que l’outil utilise, et le ledger d’audit consigne le résultat
comme inconnu.

Les vérifications d’une reprise s’appliquent, et le moteur les fait avant d’arrêter l’outil. Ces
changements sont aussi refusés :

- 409 pour un autre compte ou un autre outil, lorsque la session a reçu des secrets du vault, un
  identifiant de dépôt, un identifiant géré ou un jeton de registre de paquets.
- 409 `template_pins_model` ou `template_pins_effort`, lorsque le template de la session fixe cette
  valeur.
- 409 `work_bound_relaunch_unsupported`, lorsque la session appartient à un élément de travail et que son
  outil devrait redémarrer.
- 403 `data_class_exceeded`, lorsque le compte n’autorise pas la classe de données du dossier.

Chaque changement est consigné dans le ledger d’audit sous `sessions.run.switched`, avec l’ancien et le
nouveau compte, modèle et effort.

### Déplacer une session et la transmettre par handoff

Une session peut continuer dans un autre compte de trois façons. Le changement décrit ci-dessus
(`POST /runs/{ref}/switch`) le fait en un seul appel, et la console le propose dans la zone de
message. La console ainsi que `olivares session move` / `olivares session handoff` offrent les
deux autres. `move` transporte la conversation
stockée d’une session Claude Code vers un autre profil du même outil ; seules les sessions Claude Code
peuvent donc être déplacées. `handoff` démarre une nouvelle session à partir de la conversation d’une
session Claude Code, Codex ou OpenCode.

Un run porte `limit` lorsque son outil a terminé le dernier tour sur une limite :
`{kind, resets_at, account_ref}`. `kind` vaut `usage` (l’allocation du plan du compte est
épuisée) ou `rate` (le fournisseur limite le débit des requêtes). `resets_at` est en
RFC 3339, présent lorsque l’outil indique quand la limite se lève et absent sinon, et
`account_ref` est le profil sous lequel le tour s’est exécuté. Claude Code fournit le fait
dans son propre résultat (`api_error: usage_limit_reached` ou HTTP 429) et l’heure de
réinitialisation dans son `rate_limit_event` ; Codex le fournit dans un tour en échec typé
`usageLimitExceeded` ou `rateLimitExceeded` et l’heure de réinitialisation dans ses fenêtres
`account/rateLimits/updated` ; lorsque deux fenêtres sont épuisées, c’est la réinitialisation
la plus tardive qui est consignée, et une heure de réinitialisation à plus d’un an d’ici est
omise. Le ledger gagne un événement `limit_reached` lorsque le fait est consigné pour la
première fois ; le même fait rencontré à nouveau n’en ajoute aucun.
Le prochain tour réussi efface `limit`, tout comme un déplacement vers un autre compte. Un
résultat de tout autre type ne le définit jamais.

`POST /runs/{ref}/move` conserve la même session. Il exige une session `stopped` ou `failed`
dont la conversation se trouve dans son home de compte, et un profil cible du même outil
qu’un lancement sous ce profil accepterait (actif, environnement de ce nœud, source
autorisée). Le moteur copie cette seule conversation, le transcript et ses fichiers de
sous-agents et de résultats d’outils, vers le home cible, sans jamais copier une connexion,
un réglage ou une autre conversation, et rattache à nouveau la ligne du run, la ligne live et
le ledger dans une seule transaction. Le run conserve son `run_ref` et son identifiant de
conversation fournisseur ; le ledger gagne un événement `moved` dont le détail nomme les deux
profils par référence et compte les fichiers transportés, et une session en échec conserve sa
`reason`. Le home source n’est que lu. Un refus n’écrit rien et retire ce que le déplacement
a créé :

- 409 pour une session en cours d’exécution, une session à laquelle ont été donnés des secrets
  du vault, un identifiant de dépôt, un identifiant géré ou un jeton de registre de paquets (on ne peut pas prouver
  que ce qu’elle a affiché en est exempt), une ligne dont le home n’appartient pas à son
  profil, un identifiant de conversation déjà lié à une autre session sous la cible, une cible
  qui détient une version différente de la conversation, une cible d’un autre outil, ou un
  fichier modifié pendant son transport (réessayez) ;
- 422 pour un lien, un second nom d’un fichier ou un fichier spécial dans la conversation, et
  pour la session d’un autre outil.

Une copie de la même conversation laissée sur la cible par un déplacement antérieur est
remplacée par la plus récente. Rien ne démarre : le `POST /runs/{ref}/resume` suivant est
l’appel ordinaire, de sorte que la politique, les budgets et les approbations du profil cible
s’y appliquent. Une session qui n’a pas encore de conversation se déplace sans rien à
transporter et redémarre sur la cible.

`GET /runs/{ref}/handoff` et `POST /runs/{ref}/handoff` continuent dans un autre outil, là où
aucune reprise native n’existe. Ils lisent la conversation stockée d’une session Claude Code,
Codex ou OpenCode (une session Grok répond 422). La session peut être `stopped`,
`failed`, `running` ou `idle` ; une session qui n’a pas démarré répond 409. L’aperçu lit une
session en cours d’exécution telle qu’elle est. Le POST arrête d’abord une session en cours
d’exécution, comme le fait `POST /runs/{ref}/stop`, et lit sa conversation une fois son outil
terminé ; tout refus qui n’a pas besoin de l’arrêt (le profil cible, les secrets du vault, un
identifiant de dépôt) vient avant lui, et un refus après l’arrêt indique que la session a été
arrêtée et peut être reprise. Codex est lu depuis son rollout et OpenCode par son propre `opencode export`, lancé une fois et hors ligne sous le profil de
la session. L’aperçu est généré à partir de la conversation stockée sans modèle, afin que la
personne puisse le relire et le modifier, et chaque lecture en est consignée dans le ledger
d’audit sous `sessions.run.handoff_preview`. Le POST démarre une nouvelle session dans le profil
choisi, dans le même workspace et sous le même template, dont le premier tour est le `summary`
relu (généré s’il est absent) et le chemin du transcript, écrit sous le home de configuration du
profil cible sous un nom qui lui est propre. Le transcript porte les messages en entier jusqu’à
256 KiB chacun, les appels et résultats d’outils abrégés, et indique combien d’enregistrements il
n’a pas pu lire. Le nouveau run indique `handoff_of`, et le ledger de l’original gagne un
événement `handed_off`. La réponse porte `summary_state` :

| `summary_state` | Signification |
|---|---|
| `delivered` | Le premier tour a atteint la nouvelle session. |
| `not_delivered` | Il n’a pas traversé. `first_turn` contient le texte à envoyer. |
| `unknown` | Il a été tenté et le résultat n’a pas été confirmé ; vérifiez avant de renvoyer `first_turn`. |
| `waits_for_approval` | Le lancement est retenu pour une personne (202) ; aucun premier tour n’est envoyé automatiquement. |

`first_turn` n’est présent que lorsque l’état n’est pas `delivered`, car il nomme le chemin de
la pièce jointe. La conversation source est refusée avec 409 lorsque sa session a reçu des
secrets du vault, un identifiant de dépôt, un identifiant géré ou un jeton de registre de paquets,
parce qu’un handoff l’envoie à un autre fournisseur, et avec 422 au-delà de 256 MiB ou lorsqu’elle
contient un seul enregistrement de plus de 32 MiB.

### Option worktree

`POST /runs` accepte le booléen facultatif `worktree`. S’il vaut true et que
`workspace_ref` désigne un workspace enregistré à la racine d’un dépôt Git, la
session travaille dans un nouveau worktree et une nouvelle branche de ce dépôt
(`workspace_path` est le worktree ; le run indique `worktree_branch`). Absent, null
ou false conserve le comportement existant. Le moteur répond 422 pour un workspace
qui n’est pas un worktree Git, qui n’est pas la racine du dépôt, qui n’a pas de commit,
qui est en lecture seule ou qui a des dossiers en lecture seule, dont la configuration Git nomme
un filtre ou inclut un fichier, pour une isolation non native, et pour un lancement sans
workspace ; et 503 si le nœud n’a pas de répertoire de worktrees. `POST /runs/{ref}/resume`
retourne dans le même worktree.

`POST /runs/{ref}/cleanup` accepte un body facultatif `{"discard_worktree": true}` ;
sans body, l’appel reste celui qu’il a toujours été, et le serveur accepte quand même
n’importe quel body : seul un `true` explicite confirme. Une session avec worktree est libérée
si sa branche est fusionnée dans la branche courante du workspace, que le worktree est sur
cette branche et qu’il n’a aucun fichier non commité ; sinon l’appel est refusé avec 409
(travail non fusionné, HEAD détachée, worktree inaccessible) et le run reste arrêté. Il peut
alors être répété avec `discard_worktree` pour supprimer malgré tout le worktree et la branche
ou, pour un worktree inaccessible au nœud, pour libérer la session en laissant le worktree en
place. L’événement `cleaned` du ledger indique ce qui est arrivé au worktree, avec le sommet de
branche.

### Démarrer depuis une issue ou une pull request GitHub

`POST /runs` accepte une chaîne facultative `source_url` : la page d’une issue ou d’une pull request GitHub (`https://github.com/<owner>/<repo>/issues/<n>` ou `/pull/<n>` ; une query, un fragment et les `/files` ou `/commits` d’une pull request sont ignorés). Elle implique `worktree`, donc elle exige un workspace enregistré qui est le dossier racine d’un dépôt git, et la branche est nommée d’après l’élément, `olivares/issue-<n>-<suffix>` ou `olivares/pr-<n>-<suffix>`. L’exécution signale `source_url` sous une forme canonique, et la console ainsi que `olivares session show` y renvoient. Une valeur qui n’est pas une telle page, qui nomme un autre hôte ou qui vient avec `repository_url` répond 400. Le worktree part du commit courant du workspace, y compris pour une pull request.

`GET /source-items?workspace_ref=<ref>&url=<page>` lit l’élément pour un démarrage : il répond `url`, `kind` (`issue` ou `pull_request`), `number`, `title` et `body` (32 KiB au plus). Il exige `sessions:run:write` et l’administration du tenant, comme le fait un identifiant de dépôt pour une session. Le moteur lit l’élément avec la liaison de dépôt GitHub approuvée qui liste le dépôt pour ce workspace, au moyen d’un jeton d’installation qui peut lire les issues et les pull requests et rien d’autre, et le révoque ensuite. Il répond 422 quand aucune liaison de ce genre ne liste le dépôt, 404 quand l’élément n’existe pas ou que l’identifiant ne peut pas le voir, 503 quand l’hôte échoue ou que le nœud n’a pas de garde d’hôte Git, et ne porte jamais le texte d’erreur propre à l’hôte. `olivares session start --from <page>` et le champ issue ou pull request GitHub de la console lisent d’abord l’élément, de sorte qu’une page qui ne peut pas être lue ne laisse aucune session derrière elle, et envoient son titre et son corps comme premier message.

### Les dossiers du serveur

Une personne qui administre les dossiers (`sessions:workspace:admin`) enregistre un dossier
du serveur pour ses personnes, dans Olivares AI Community et au-delà. Dans la console,
c'est **Fichiers › Ajouter le dossier** ; le dossier affiché dans Fichiers propose
**Renommer** et **Retirer**. Chaque personne du serveur qui peut lire les dossiers le
trouve dans Fichiers et dans **Nouvelle session › Dossier** (dans Olivares AI Engineer et
Business, les personnes à qui il a été accordé).

- `POST /workspaces` reçoit `{"root_path": "/srv/comptabilite", "name": "comptabilite",
  "mount_mode": "rw"}` et répond 201 avec le dossier. `root_path` est le chemin absolu d'un
  dossier existant ; `mount_mode` vaut `rw` (par défaut), `ro` ou `write_no_delete`. Le
  moteur résout d'abord le chemin vers son emplacement réel, si bien qu'un lien est jugé
  d'après sa destination, et enregistre cet emplacement. Il répond 400 pour le répertoire
  de données du serveur, un dossier qui le contient, un dossier à l'intérieur d'un dossier
  que le moteur protège (la racine des comptes, les connexions des outils de chaque
  personne, un fichier dont le moteur lit un secret), un dossier qui contient le dossier
  d'une autre personne ou s'y trouve, et un lien qui mène à l'un d'eux.
- `GET /workspaces?pagination=cursor` liste page par page les dossiers que l'appelant
  peut voir ; `personal` vaut `true` pour le dossier propre d'une personne (Mes fichiers).
- `PATCH /workspaces/{ref}` avec `{"name": "Comptabilité 2026"}` renomme le dossier ; son
  chemin et ses fichiers restent tels quels. Le nom est rogné et compte de 1 à 200
  caractères, sans caractère de contrôle (sinon 400) ; le dossier propre d'une personne
  garde son nom (409). Le changement est consigné dans le registre d'audit comme un
  événement `configure` qui nomme le nouveau et l'ancien nom.
- `DELETE /workspaces/{ref}` retire l'enregistrement et répond 200 `{"deleted": true}` ;
  aucun fichier du serveur n'est touché.

En CLI, ce sont `olivares agent workspace add`, `ls`, `rename` et `rm-workspace`. En gRPC,
ce sont `ListFolders`, `RegisterFolder`, `RenameFolder` et `RemoveFolder` de
`olivares.api.v1.ControlPlane` ([référence gRPC](/fr/reference/grpc/)) : chacune est
servie dans le moteur par son équivalent REST, avec les mêmes refus, le même statut et le
même enregistrement.

### Reprendre les dossiers que vos outils utilisaient déjà

`GET /workspace-candidates` liste les dossiers dans lesquels les outils du compte sous lequel le moteur tourne ont déjà travaillé, afin qu’un premier lancement ne démarre pas vide. Il exige l’administration des espaces de travail et ne fait que lire : rien n’est enregistré tant que la personne n’enregistre pas un dossier via `POST /workspaces`, qui applique les mêmes contrôles que pour tout autre dossier.

Il lit le registre propre à chaque outil des chemins de projet et des dates, jamais un identifiant ni le texte des conversations : le répertoire `projects` situé dans le répertoire `~/.claude` de Claude Code (noms et dates de modification seulement) et la première ligne de chaque session sous `~/.codex/sessions` de Codex, pour son dossier de travail. Un outil sans registre n’apparaît pas.

- `tools` contient une ligne par outil ayant des registres : `tool`, `name` et `readable`. `readable: false` signifie que ses registres existent mais n’ont pas pu être lus ; cet outil n’ajoute aucun dossier, et la personne ajoute les dossiers à la main.
- `folders` contient une ligne par dossier et par outil : `path`, `tool`, `last_used` (RFC 3339, UTC), `conversations` et `preselected`. Un dossier est présélectionné lorsqu’il a été utilisé au cours des 30 derniers jours, dans au moins 3 conversations, et qu’il n’a pas de `skip`.
- `skip` est présent lorsque le dossier ne peut pas être enregistré maintenant : `missing`, `unreadable`, `outside_allowed_roots` (il chevauche un dossier protégé du moteur) ou `already_registered`.

Les registres Codex lus sont les 5000 sessions les plus récentes.

### Approuver la commande de préparation d’un dossier

Une commande de préparation appartient au dossier enregistré, dans le stockage du moteur. Les
fichiers du dépôt et les variables d’environnement ne peuvent pas la modifier. Enregistrer et
approuver la commande ne l’exécute pas ; un démarrage avec worktree l’exécute, comme décrit ci-dessous.

- `PUT /workspaces/{ref}/setup-command` prend `{"command":"npm ci"}`. Le texte UTF-8 exact
  est conservé, espaces compris ; au plus 8192 octets, sans NUL. Une chaîne vide efface la
  commande. Exige l’administration du workspace.
- `GET /workspaces/{ref}` renvoie `setup_command`, `setup_command_sha256` et, après
  approbation, `setup_approval` avec `sha256`, `actor` et `at`.
  `setup_approved` vaut true seulement tant que cette approbation couvre le texte actuel.
  Après une modification, `setup_approval` reste comme preuve ; testez donc `setup_approved`,
  jamais la présence de `setup_approval`.
- `POST /workspaces/{ref}/setup-command/approve` prend `{"sha256":"<reviewed hash>"}`.
  Elle exige l’administration du workspace et refuse une identité d’agent. Le hash
  doit correspondre au texte actuellement stocké ; une modification concurrente renvoie 409.
  L’approbation et son entrée d’audit `sessions.workspace.approve-setup` sont validées ensemble.

Un démarrage avec worktree renvoie 409 lorsque la commande n’a pas d’approbation
correspondante, avant de créer un worktree. Son message nomme la commande et l’étape
d’approbation. Modifier un seul caractère, espaces compris, exige une nouvelle approbation.
La dernière approbation reste comme preuve ; son hash doit être égal à `setup_command_sha256`
pour s’appliquer, de sorte que rétablir une commande dont le texte a été approuvé auparavant
applique de nouveau cette approbation. Quiconque peut lire le dossier peut lire la commande ;
n’y mettez donc aucun secret.
`POST /runs` avec `"no_setup":true` ignore la préparation pour ce seul démarrage. Un handoff
d’une session qui a un worktree démarre un nouveau worktree et exige la même approbation ; il
n’a pas d’option pour l’ignorer. Les démarrages sans worktree conservent leur
comportement existant.

Lorsque le nouveau worktree existe et avant le premier tour de la session, la commande
approuvée est exécutée une fois avec `/bin/sh -c`, dans le dossier du worktree. Elle
s’exécute sous le confinement du dossier (le worktree et ses métadonnées git) et sur le
réseau de la session. Elle atteint le réseau de votre organisation et Internet comme la
session ; votre pare-feu, votre routeur ou votre DNS doit donc autoriser le registre de
paquets dont un installateur a besoin. Elle ne reçoit ni l’environnement, ni les identifiants, ni les répertoires
personnels du compte fournisseur, ni les fichiers d’identification de la session ; son `PATH`
est celui de la session, donc les programmes de son profil sont trouvés. Un code de sortie
non nul ou un arrêt à la limite de temps arrête le démarrage, et le ledger de l’exécution
enregistre un événement `worktree_setup` avec la dernière sortie de la commande. La requête
attend la commande jusqu’à 20 secondes. Une commande qui se termine dans ce délai répond
comme toujours : si elle échoue, la réponse est 422 avec la dernière sortie. Une commande
encore en cours appartient alors à la session : la réponse est 201 avec `state` `pending`,
la commande continue sous le confinement de la session, et une demande d’arrêt la termine.
Sa limite de temps est de 10 minutes. La première entrée de la session attend jusqu’à 30
secondes la fin de la commande ; ensuite elle est refusée avec 409 (`session is not running`,
`state=pending`) et l’appelant la renvoie. La console retient le premier message jusqu’à ce
que la session soit prête et l’envoie alors ; un message envoyé pendant qu’un installeur
tourne arrive donc après lui, jamais dans un dossier à moitié préparé. Une commande qui échoue, atteint la limite ou est arrêtée laisse
l’exécution en `failed` (`stopped` pour une demande d’arrêt) avec le même événement et la
dernière sortie ; aucune entrée n’atteint l’outil. Une reprise attend la fin de sa commande
et garde la limite de 20 secondes. Sous Linux, tout processus que la commande laisse actif est arrêté lorsqu’elle se termine. Sur les autres plateformes, le démarrage est refusé pour éviter de laisser des processus détachés. Les fichiers qu’elle écrit sont vérifiés comme ceux déjà présents :
une configuration d’agent du projet capable d’exécuter des programmes ou de rediriger le
trafic arrête le démarrage.

La commande s’exécute au premier démarrage d’une session avec worktree. Un démarrage qui
attend une approbation l’exécute lorsque l’approbation le permet. Après une préparation
échouée, la reprise l’exécute à nouveau avant la session ; si elle ne peut pas être approuvée
ou terminée, la session ne démarre pas. Après une préparation réussie, la reprise ne l’exécute
jamais à nouveau, même si une étape ultérieure du lancement échoue. Si le nettoyage
des processus n’est pas confirmé, la reprise est refusée ; arrêtez les processus
restants et créez une nouvelle worktree. `no_setup` ignore la
préparation pour ce démarrage et les reprises suivantes. Une exécution worktree d’une
version antérieure, avant l’enregistrement de l’état de préparation, exécute à la place
une préparation approuvée une fois si elle n’a jamais démarré.

Avec la CLI, utilisez `olivares agent workspace setup <ref> --command 'npm ci'`,
lisez-la avec `olivares agent workspace setup <ref>`, et approuvez le hash affiché avec
`olivares agent workspace approve-setup <ref> --sha256 <hash>`.
`olivares session start --worktree --no-setup` ignore la préparation une seule fois.

### Démarrer un worktree à un commit ou une branche

Avec `worktree`, `POST /runs` accepte aussi `worktree_from`, facultatif : un
identifiant complet de commit (40 ou 64 chiffres hexadécimaux minuscules) ou une
branche locale du dépôt du workspace. Le nouveau worktree et sa propre nouvelle
branche démarrent là plutôt qu’au commit courant du workspace ; la branche nommée
et le checkout du workspace ne bougent pas. C’est ainsi qu’un destinataire ouvre le travail
qu’un handoff désigne, dont le contenu peut porter `branch` et `sha` facultatifs. Git résout la
valeur en identifiant complet de commit, et seul cet identifiant est utilisé. Avant toute
création, le moteur répond 422 pour un commit que le dépôt ne contient pas, une branche qu’il
n’a pas, une expression de révision, une plage, une option, et pour un `worktree_from` sans
`worktree`. Sans valeur, le lancement part du commit courant du workspace comme auparavant.

`GET /runs/{ref}/diff` liste les chemins modifiés par la branche du worktree depuis
son départ du commit courant du workspace (`base` est leur base de fusion,
`head` le sommet de branche, tous deux des identifiants complets ; 200 chemins au
maximum, `truncated` indique s’il y en a davantage). `GET /runs/{ref}/diff/file?path=`
retourne le texte d’un chemin à `base` et à `head`, vide si le fichier n’existe pas à cet endroit.
Il lit les objets Git commités avec des commandes plumbing : aucune modification
non commitée n’y figure, et la permission exigée est celle de lecture du run. Les règles
de fichiers du workspace restent applicables : un chemin hors des sous-chemins
autorisés n’est pas listé et répond 404 ; une posture DLP qui refuse répond 403
(avec audit comme une lecture de fichier workspace) ; un fichier dépassant 16 MiB
répond 413. Une session sans worktree, ou un run d’un autre tenant, répond 404 ; une branche
disparue ou sans historique commun avec le workspace répond 409.
`worktree_from` répond aussi 422 pour un identifiant de commit qu’aucune branche, étiquette ou
branche distante du dépôt ne retient.

Un commentaire sur une ligne de ce diff retourne à l’agent comme son prochain message, par `POST /runs/{ref}/input` comme toute autre entrée. Ajoutez `review_comment` (`path`, une `line` à partir de 1 et le `side` : `original` pour le fichier à `base`, `modified` pour le fichier à `head`) pour nommer l’endroit. Un endroit mal formé, ou envoyé avec `attachments`, répond 400 et n’envoie rien. Une fois l’entrée acceptée, le ledger enregistre `sessions.run.review_comment` avec l’exécution, le chemin, la ligne et le côté ; le commentaire lui-même est le message reçu par l’outil et n’est pas copié dans le ledger. `olivares session diff <session>` affiche le même diff sous forme de diff unifié.

Reconnecter après un attach coupé est `GET …/attach?from={last+1}` sur le
**même** processus vivant. Après perte de processus, attach indique que la session
n’est pas vivante. Resume démarre une nouvelle génération. Reconnect n’invente
pas un processus de remplacement (SDD R04).

### Configuration d’agent que porte un dépôt

Un dépôt cloné peut porter une configuration d’agent qui exécute un programme ou redirige le
trafic. Le moteur la traite comme une entrée non fiable lorsqu’une session démarre dans un
dossier. Il lit les fichiers ci-dessous, ne les exécute jamais, et ne collecte que les clés
listées. Une valeur vide (`{}`, `[]`, `""`, `false`, `null`) ne configure rien et n’est pas
signalée.

| Outil | Fichier | Signalé |
| --- | --- | --- |
| Claude Code | `settings.json` et `settings.local.json` dans le dossier `.claude` | `hooks`, `apiKeyHelper`, `statusLine`, `mcpServers`, `enableAllProjectMcpServers`, `enabledMcpjsonServers`, `awsAuthRefresh`, `awsCredentialExport`, `otelHeadersHelper`, `fileSuggestion`, `enabledPlugins`, `extraKnownMarketplaces`, et les entrées `env` dont le nom figure dans la dernière ligne |
| Claude Code | `.mcp.json` | `mcpServers` |
| Codex | `.codex/config.toml` | `hooks`, `notify`, `mcp_servers`, `model_providers`, `otel`, tout `*_base_url` de premier niveau, et les entrées `shell_environment_policy.set` dont le nom figure dans la dernière ligne ; les mêmes clés sous `profiles.<name>` |
| Antigravity | `.gemini/settings.json` | `hooks`, `mcpServers`, `toolDiscoveryCommand`, `toolCallCommand`, `proxy`, `tools.discoveryCommand`, `tools.callCommand`, `mcp.serverCommand`, `telemetry.otlpEndpoint` |
| Antigravity | `.gemini/.env`, `.env` | les entrées dont le nom figure dans la dernière ligne |
| Cursor CLI | `cli.json` dans le dossier `.cursor` | `permissions`, `approvalMode`, `autoAcceptWebSearch` |
| Cursor CLI | `mcp.json` dans le dossier `.cursor` | `mcpServers` |
| Cursor CLI | `hooks.json` dans le dossier `.cursor` | `hooks` |
| Cursor CLI | `settings.json` et `settings.local.json` dans le dossier `.claude`, parce que Cursor charge aussi les hooks des réglages de projet de Claude Code | `hooks` seulement ; les autres clés de ces fichiers appartiennent à Claude Code |
| OpenCode | `opencode.json`, `opencode.jsonc` | toute clé de premier niveau sauf `$schema`, `theme`, `keybinds`, `logLevel`, `model`, `small_model`, `username`, `share`, `autoupdate`, `snapshot`, `layout` ; tout jeton `{file:…}` et `{env:…}` n’importe où dans le texte, chaque `{file:}` étant lié au sha256 du fichier qu’il nomme |
| OpenCode | `.opencode/` | le dossier entier : chaque fichier par son sha256 (un lien à l’intérieur du dossier par sa cible), sauf son propre `.gitignore` ; ses `opencode.json` et `opencode.jsonc` comme à la ligne précédente, les `{file:}` étant lus depuis `.opencode/` |
| Noms d’environnement | | `NODE_OPTIONS`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `LD_PRELOAD`, `LD_LIBRARY_PATH`, `LD_AUDIT`, `DYLD_INSERT_LIBRARIES`, `BASH_ENV`, `PATH`, `PYTHONPATH`, `GIT_SSH_COMMAND`, `GIT_EXTERNAL_DIFF`, `SSL_CERT_FILE`, `CLAUDE_CODE_SHELL_PREFIX`, `ANTHROPIC_CUSTOM_HEADERS`, `AWS_ENDPOINT_URL*`, et tout nom se terminant par `_BASE_URL`, `_API_BASE`, `_ENDPOINT` ou `_PROXY` (`NO_PROXY` ne fait que restreindre un proxy et n’est pas signalé) |

Avant d’approuver `.opencode/`, examinez son `package.json` et exécutez dans ce dossier `OpenCode=1.19.4; npm install --ignore-scripts --save-exact @opencode-ai/plugin@"$OpenCode"`. La version du paquet correspond à OpenCode 1.19.4 ; les scripts d’installation restent désactivés. La vérification exige `node_modules/` et un `package-lock.json` dont la racine contient `@opencode-ai/plugin` et toutes les dépendances déclarées. Sinon, la session est refusée avec une instruction d’installation. L’arbre installé fait partie du hash approuvé ; toute modification exige une nouvelle approbation.

Un fichier qui existe mais ne peut pas être lu dans son format (JSON ou TOML invalide, plus de
1 MiB, imbriqué sur plus de 64 niveaux, pas un fichier ordinaire) compte comme signalé, car on
ne peut pas démontrer qu’il est sûr. En TOML, chaque segment d’une clé pointée ou d’un en-tête
de table compte pour un niveau, comme dans le document analysé, et s’ajoute aux crochets qui
l’entourent : un en-tête de 30 segments sur 35 tables en ligne imbriquées fait 65 niveaux.
Dès qu’un fichier a un en-tête `[[array]]`, les segments d’en-tête comptent double, car chacun
peut nommer un tableau et son élément. Un fichier trop volumineux est haché en entier à chaque
contrôle, sauf un fichier OpenCode, qui est refusé après la lecture bornée destinée à son analyse. Un dossier sans rien de signalé démarre comme avant.

- `GET /workspaces/{ref}/project-config` liste les clés signalées par fichier avec leurs
  valeurs (un mot de passe dans une URL est masqué) et le `sha256` de cette seule partie
  signalée, sur les fichiers de tous les outils ci-dessus, plus `approved` et la dernière `approval`.
  Il lit le dossier lui-même ; un worktree démarré depuis un autre commit peut porter
  d’autres fichiers suivis, et son refus nomme son propre hash.
- `POST /workspaces/{ref}/project-config/approve` prend `{"sha256":"<reviewed hash>"}`,
  exige l’administration du workspace et refuse une identité d’agent. L’approbation
  enregistre qui, quand et le hash, avec une entrée d’audit
  `sessions.workspace.approve-project-config` dans la même transaction.

Un démarrage ou une reprise d’un outil qui lit un fichier signalé renvoie 409 sauf si
l’approbation stockée est égale au hash actuel. Modifier un seul caractère d’une valeur
signalée, ou ajouter ou retirer une clé signalée, exige une nouvelle approbation ; modifier
des clés non signalées n’en exige pas. Il n’existe aucune option pour ignorer le contrôle.

Certaines configurations ne peuvent pas être liées par un hash, et aucune approbation ne
permet donc à une session de les utiliser. Leur entrée porte un motif `refused`, et tout
démarrage ou toute reprise de cet outil renvoie 409 tant que la configuration n’est pas
modifiée ou retirée, quelle que soit l’approbation : un fichier OpenCode avec un jeton
`{env:…}` ; un fichier OpenCode qui n’est pas du JSONC valide ; un `{file:…}` qui nomme un fichier hors du dossier, sous `~`, à un chemin absolu ou avec des espaces
autour de son chemin, ou qui n’est pas un fichier ordinaire d’au plus 1 MiB ; des jetons `{file:…}` qui nomment ensemble plus de 8192 fichiers ou 64 MiB ; un contenu de substitution expansé de plus de 64 MiB ; une clé `plugin` ou `instructions` non vide ; un fichier OpenCode de plus de 1 MiB ou qui n’est pas un fichier ordinaire ; un `opencode.json(c)` ou un `.opencode` qui est un lien hors du
dossier ; un `.opencode` qui n’est pas un dossier ; et un dossier `.opencode/` de plus de 8192 entrées, 64 MiB ou 1024 dossiers, ou
contenant un lien vers l’extérieur, une boucle de liens, une entrée non ordinaire, ou un dossier ou un fichier que le
contrôle ne peut pas lire.

Une session Claude Code qui porte les hooks du moteur est lancée avec `--setting-sources ""` ;
sur Claude Code 2.1.299, cette session ne charge aucun fichier de réglages de projet ou local
ni aucun `.mcp.json` de projet, de sorte qu’un tel démarrage n’est pas refusé. Un lancement
de Claude Code sans les hooks du moteur (remote control, ou un moteur sans point de terminaison
de hook) lit ces fichiers et est contrôlé. Codex n’honore `.codex/config.toml` que pour un
projet de confiance dans son home de compte et ignore le fichier d’un projet non fiable ; le
moteur ne peut pas interroger l’outil, il contrôle donc ce fichier et une personne
l’approuve une fois. Antigravity partage l’agencement de configuration `.gemini`, de sorte
que le moteur contrôle `.gemini/settings.json` et `.gemini/.env` pour les mêmes clés
(`tools.discoveryCommand`, `hooks`, `mcpServers` et l’URL de base). Il charge aussi des
fichiers de dossiers parents, que ce contrôle ne lit pas.

Avec la CLI, utilisez `olivares agent workspace project-config <ref>` pour la lire et
`olivares agent workspace approve-project-config <ref> --sha256 <hash>` pour l’approuver.

## Git dans le terminal d’une personne (Olivares AI Community)

Chaque git que lance le terminal d’une personne est le garde : le binaire du moteur, qui tient lieu de `git` sur le `PATH` du terminal et, dans l’espace de noms de montage du terminal, est monté par-dessus le vrai git et par-dessus le git du chemin d’exécution de Git (celui que Git lance pour un sous-module, un hook ou un push vers un dépôt du serveur). Le garde ne lance le vrai git que dans un dépôt dont la configuration ne contient aucune clé capable de lancer un programme ou d’envoyer des identifiants ailleurs, et qui n’a aucun hook, ou dont la personne a accepté la configuration et les hooks tels qu’ils sont maintenant. Il refuse tout autre dépôt en entier et nomme le dépôt, chaque clé avec son fichier, chaque hook et la commande qui l’accepte :

```text
fatal: the repository at '/srv/projects/app/.git' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (filter.lfs-x.clean in /srv/projects/app/.git/config)
Nobody has accepted them as they are now (an agent or another person may have written them):
	filter.lfs-x.clean in /srv/projects/app/.git/config
Read them, and if you trust them, accept the repository from your own computer or the console:
	olivares git trust '/srv/projects/app/.git'
```

Les clés qui nomment un programme à elles seules (`core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper` et les autres du même genre) reçoivent, à la portée de la commande, les valeurs propres de la personne. Les hooks d’un dépôt accepté s’exécutent depuis une copie vérifiée par le garde ; dans un dossier que d’autres personnes peuvent écrire, aucun hook ne s’exécute, comme avant. Sur un hôte sans espace de noms de montage pour le terminal, le garde n’est que le premier sur le `PATH`, et la raison de confinement du terminal le dit. Le git du moteur dans un dossier passe par le même garde, hooks désactivés ; le git d’une session s’exécute dans son confinement, réseau fermé. Cela couvre Git exécuté via Olivares AI ; Git exécuté à la main en dehors d’Olivares AI sur les mêmes fichiers n’est pas couvert.

Une acceptation n’appartient qu’à la personne, conservée à côté de son dossier personnel, où seul le moteur écrit ; toute modification ultérieure de la configuration ou des hooks y met fin. Seule une personne connectée accepte : un jeton d’API, l’identifiant d’une session, un identifiant délégué et un agent sont refusés avec `403 git_trust_person_only`, et l’étape d’authentification renforcée du terminal s’applique. Les routes répondent aussi sous `/runs/{ref}/git-trust` pour le dossier propre d’une session :

- `GET /workspaces/{ref}/git-trust?path=<directory>`
- `POST /workspaces/{ref}/git-trust` `{"path":"<directory>","digest":"<digest>"}`
- `DELETE /workspaces/{ref}/git-trust?path=<directory>`

`GET` ne modifie rien ; `POST` répond `409 git_repository_changed` si le dépôt a changé depuis sa lecture, et `409 git_repository_cannot_be_accepted` si sa configuration inclut un autre fichier. En CLI : `olivares git trust <path>` (et `--undo`) ; dans la console : **Accepter un dépôt Git…** dans le menu du terminal.

## Transport (Olivares AI Community)

Chaque CLI officielle est lancée sur le transport dont sa propre forme
d’operate a besoin ; `cliruntime.LaunchTransport` déclare lequel. Les trois
formes sont aujourd’hui des protocoles stdio, donc la racine de composition
câble `sessions.NewProcRunner()` : stdin, stdout et stderr sont des tubes et
restent des flux distincts.

**Claude Code refuse un terminal sur stdin.** Sa forme `--print` avec
stream-json répond `Error: Input must be provided either through stdin or as a
prompt argument when using --print` et sort avec le code 1 sans un seul cadre de protocole.
Les serveurs app de Codex et l’agent stdio de Grok parlent JSON-RPC sur les mêmes flux. Un
terminal est ce dont une forme interactive a besoin ; `sessions.NewPTYRunner()` reste disponible
sous Linux pour cela, avec stdin/stdout sur un PTY local brut et stderr sur un tube. Aucun des deux
n’exécute d’isolation container ou sandbox. Un hôte avec podman ou Docker ajoute un
runner container pour `isolation=container` sur la forme stdio ; sandbox reste refusée
(voir [Topologie 4](/fr/how-to/run-claude-code-with-olivares/#topologie-4--olivares-ai-natif-claude-dans-un-conteneur-par-session)).

Le contrat de driver vit dans `modules/sessions/cliruntime`. Types : `claude`,
`codex`, `grok`. La conformité s’exécute toujours contre un faux en processus
et contre un pair local sur les deux transports. Lorsque `claude` / `codex` / `grok` sont sur PATH,
une batterie distincte pilote l’ensemble du contrat contre le binaire réel — lancement, attach,
entrée, sortie, reconnexion, arrêt, reprise — et n’envoie aucun tour de modèle : chaque poignée
de main est une poignée de main de protocole, et chaque lancement reçoit un HOME et un home de
configuration neufs.

## Pages connexes

- [Exploiter une session fournisseur](/fr/how-to/operate-provider-sessions/)
- [Module II — opération en direct](/fr/reference/modules/ii-sessions/)
- [Connecter Claude Code](/fr/how-to/connect-claude-code/)
- [OpenAPI bêta](/reference/api-beta/)

## Assistance de l’IA dans les commits Git

`GET /v1/m/sessions/git-attribution-settings` renvoie par défaut `{"ai_attribution":"off"}`. Les administrateurs de sessions peuvent faire un `PUT` du même objet avec `off`, `assisted-by` ou `co-authored-by` ; les changements sont audités. Un réglage explicite de l’organisation l’emporte sur les valeurs par défaut des modèles. Les modèles University et Studio règlent `settings.ai_attribution` sur `assisted-by` lorsque l’organisation n’a choisi aucun réglage.

Les commits du panneau Git de la session et du chemin de publication gardent la personne connectée comme auteur et comme committer. Quand l’attribution est activée, ils ajoutent un seul trailer `Assisted-by: <tool> (<model>)` ou `Co-authored-by: <tool> (<model>)` à partir de l’outil et du modèle enregistrés de la session. Si un lancement n’a pas choisi de modèle, le modèle indiqué dans sa transcription lisible est utilisé ; un modèle inconnu fait refuser le commit. Avec l’attribution désactivée, aucun trailer d’assistance n’est ajouté. Les messages contenant des lignes de sign-off sont refusés : seule la personne humaine qui soumet peut certifier un DCO en dehors de cette opération de commit de session. Les autres trailers du message, y compris les coauteurs humains, sont conservés ; un trailer d’assistance existant pour le même outil et le même modèle n’est pas dupliqué. Ces réglages régissent les commits de la console et du chemin de publication, pas les commandes Git arbitraires qu’une personne exécute séparément.
