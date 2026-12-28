---
title: "Dépannage (symptôme → diagnostic → correctif)"
description: >-
  Le guide des modes de défaillance pour l'opérateur, distillé à partir des
  propres runbooks du produit : problèmes de démarrage et de premier
  lancement, échecs de readiness, contre-pression à l'ingestion, échecs de
  vérification du ledger, et les avertissements que le moteur affiche à
  dessein.
---

Chaque entrée suit la même forme : le symptôme que vous observez, comment confirmer ce que
c'est, et le correctif. Les lignes de log citées sont les chaînes réelles du moteur, vous
pouvez donc les rechercher avec grep. Lorsqu'un runbook plus approfondi existe, l'entrée pointe
vers la page concernée plutôt que de la re-dériver.

## Premier démarrage et amorçage

### J'ai raté le jeton d'amorçage

Un redémarrage ne le ré-affiche **pas** (seul le hachage du jeton est stocké, dans
`setup.token` dans le répertoire de données). Tant qu'aucun utilisateur n'existe encore, créez un jeton de remplacement sur l'hôte :
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (dans un conteneur, `docker exec olivares olivares first-boot --new-token`).
L'ancien jeton cesse aussitôt de fonctionner. Cela ne fonctionne *que* sur une installation sans
utilisateur, ce n'est donc pas un chemin de prise de contrôle. Le moteur n'affiche un jeton que là
où sa sortie n'est pas un log que d'autres comptes lisent : dans un terminal, ou dans le log du
conteneur sous Docker/Kubernetes. Sous systemd, sa sortie est le journal, que lisent les groupes
`adm` et `wheel` ; il n'y en affiche aucun et son panneau de premier démarrage nomme la commande
ci-dessus.
Pour choisir vous-même le jeton, voir
[Choisir le token de configuration](/fr/how-to/docker-deployment/#choisir-le-token-de-configuration).

### Le setup répond `setup_token_unreadable` (HTTP 503)

Le moteur a un fichier de jeton de setup mais n'y lit aucun jeton : un autre compte possède
le fichier, son mode est plus large que `0600` ou son contenu est endommagé. Un mauvais
jeton répond toujours `403 forbidden` ; cette réponse signifie qu'aucun jeton ne peut
fonctionner tant que le fichier n'est pas réparé. Le log du moteur nomme le fichier et la
raison sur la ligne `api: refused by design` avec `code=setup_token_unreadable`. Remplacez
le jeton en tant que root ou en tant que compte du moteur, puis terminez le setup avec le
jeton qu'il affiche (aucun redémarrage n'est nécessaire) :

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` n'est jamais apparu

Des utilisateurs existent déjà dans ce répertoire de données — vous n'êtes pas au premier
démarrage. Soit connectez-vous avec l'administrateur existant, soit, pour un démarrage
réellement neuf, utilisez un `--data-dir` frais.

### La connexion indique que le serveur ne fait pas confiance au proxy inverse

Le proxy se connecte depuis une adresse que le serveur ne connaît pas ; le serveur ne peut donc pas
confirmer que la requête vient de sa propre console. Le log du serveur nomme l'adresse sur la ligne
qui commence par `refused a request of this server's console`. Si cette adresse est celle de votre
proxy, ajoutez-la à `OLIVARES_LOGIN_TRUSTED_PROXIES` (par exemple `127.0.0.1/32`) et redémarrez le
serveur.

Si la page indique que le proxy n'a pas transmis l'adresse ouverte dans le navigateur, réglez le proxy
pour qu'il l'envoie dans `X-Forwarded-Proto` et `X-Forwarded-Host`, comme dans
[Derrière un proxy inverse](/fr/how-to/change-port-and-certificate/#derrière-un-proxy-inverse).

### Dans un conteneur, un terminal ou une session d'outil ne démarre pas

Le conteneur a été lancé sans une option dont une session a besoin. Le refus la nomme, et
[Si les terminaux et les sessions d'outils ne démarrent pas](/fr/how-to/docker-deployment/#si-les-terminaux-et-les-sessions-doutils-ne-démarrent-pas)
indique quoi changer.

### Le moteur avertit à propos des clés au premier démarrage

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Les deux sont délibérés, et le premier est celui qui se retourne contre vous plus tard : il n'y
a **aucun séquestre imposé** — copiez `audit-signing.key` hors de la machine dès maintenant, et
épinglez la clé publique (`GET /v1/audit/pubkey`) hors de la machine, sinon une compromission
future de l'hôte vous laisse incapable de prouver votre propre ledger
([sauvegarde & restauration](/fr/how-to/backup-and-restore/#les-deux-clés-qui-décident-de-tout)).

La ligne TLS imprime **deux** condensats, et ils ne sont pas interchangeables :
`cert_fingerprint_sha256` est le condensat du certificat, celui qu'affiche un
navigateur ; `pin_sha256` est le condensat du SPKI du certificat feuille, et
c'est le seul que `--pin-sha256` compare. Copiez cette valeur telle quelle :

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Épingler l'empreinte du certificat à la place n'échoue pas comme une valeur
d'option invalide — c'est un condensat de 32 octets bien formé, la connexion est
donc tentée puis refusée avec `TLS SPKI pin mismatch`, qui indique la valeur
qu'il fallait utiliser. Avec `curl --pinnedpubkey sha256//…`, ajoutez le
remplissage `=` final : le moteur imprime du base64 sans remplissage
délibérément, pour que la valeur s'affiche sans guillemets dans le journal et
survive à un copier-coller, mais curl exige la forme complétée.

## Diagnostic d’installation de l’hôte

La référence CLI générée décrit `olivares doctor` ainsi : diagnose this host
installation without printing secrets
([CLI](/reference/cli/#command-olivares-doctor)). Les flags comprennent `--data-dir`, `--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \| `openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`, `--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates`.
Ne traitez pas cette table comme un texte d’aide supplémentaire ; c’est cette
commande générée. Sur une installation par paquet, lancez `sudo olivares doctor`
afin qu’il contrôle l’installation système plutôt que votre répertoire
utilisateur personnel.

### `agentops-layout` check

`olivares doctor` rapporte une vérification nommée `agentops-layout`
(`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`).
Ce n’est pas une sous-commande. Elle mesure la disposition AgentOps native que
le manifeste de propriété enregistre : le drop-in géré doit exister avec son
mode et doit nommer le `HOME` claude, le répertoire de jetons et l’espace de
travail enregistrés ; l’env d’exécution doit exister avec un mode de
configuration (les valeurs ne sont jamais lues) ; l’espace de travail doit être
un répertoire (`docs/RELEASE-INSTALLER.md`).

Statuts renvoyés par la vérification :

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

Required est false jusqu’à ce que le manifeste enregistre au moins un fichier
AgentOps ; alors la vérification est required. Les chaînes de remédiation que
le moteur imprime comprennent
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
et `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`.

Le texte et `-o json` contiennent des noms de clés et des chemins, jamais des
valeurs de configuration (`docs/RELEASE-INSTALLER.md`).

### Contrôle `secret-store-key`

`olivares doctor` signale un contrôle nommé `secret-store-key`. Il compare la clé de store que le moteur de
cet hôte utiliserait (`OLIVARES_SECRET_STORE_KEY`, sinon `secret-store.key` dans le répertoire de données)
avec la valeur de contrôle que le store enregistre pour la clé sous laquelle il est scellé. Il lit le store
sans démarrer le moteur et ne modifie rien. La valeur de contrôle est un MAC à clé d'une étiquette fixe sous
la clé, jamais la clé elle-même.

| Statut | Quand |
|---|---|
| `not_applicable` | pas encore de clé de store, donc rien n'est scellé |
| `pass` | la clé est celle du store ; sur un store créé avant l'existence de la valeur de contrôle, la clé ouvre les secrets stockés et le moteur enregistre la valeur de contrôle à son prochain démarrage |
| `fail` | `secret store key does not match the key in effect for this store`, ou `secret-store-next.key` est resté d'un `olivares keys rotate-store` interrompu |
| `unknown` | la clé ou le store ne peut pas être lu par le compte qui a lancé doctor |

Une clé qui n'est pas celle du store est la raison pour laquelle le moteur ne démarre pas : `olivares serve`
s'arrête avec la même phrase et la même étape suivante. Donnez au nœud la clé qu'utilisent les autres
nœuds du store : définissez `OLIVARES_SECRET_STORE_KEY` à leur valeur (après `olivares keys rotate-store`,
la clé de son `--next-key-file`), ou remettez la `secret-store.key` sous laquelle le store a été scellé
(une sauvegarde faite avec elle la contient). Le contrôle est obligatoire dès qu'il y a une clé à comparer.

Pour un store que `olivares serve` reçoit seulement par `--dsn`, passez à doctor les
mêmes `--engine` et `--dsn` (aussi en référence `file:` ou `env:`) ; sans eux, doctor ne
peut pas nommer ce store et indique `unknown`.
Sur une installation par paquet, doctor prend la clé et le store que vous n'indiquez pas
dans la configuration du service, `/etc/olivares/olivares.env`.

Si la clé du store est perdue pour de bon (aucun nœud ne l'a et aucune sauvegarde ne la
contient), lancez, moteur arrêté,
`olivares keys reset-store --confirm-lost-key --actor <qui> --reason <pourquoi>`. En une
seule transaction, la commande supprime chaque secret stocké que la clé en vigueur n'ouvre
pas et l'enregistrement par le store de sa clé perdue, et écrit une entrée dans le journal
d'audit (`secret.store_key.reset`) avec l'acteur, la raison et ce qu'elle a supprimé, par
nom et par type, jamais une valeur. Démarrez le moteur, qui enregistre la clé en vigueur,
et saisissez à nouveau les secrets supprimés sous les mêmes noms. C'est irréversible.

## Sources et l'access map

### La carte est vide

Vérifiez d'abord si quelque chose est câblé. Le moteur le dit explicitement au démarrage :

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### Le moteur ne démarre pas avec une configuration de sources

Si `OLIVARES_SOURCES_CONFIG` désigne un fichier absent, illisible ou contenant du JSON invalide, `olivares serve` se termine avec le code `1`. Recherchez l’erreur de démarrage `load sources operator config: OLIVARES_SOURCES_CONFIG`, qui contient `refusing to start instead of silently omitting operator configuration`. Vérifiez le chemin tel que le service ou le conteneur le voit, assurez-vous que son utilisateur peut lire le fichier, validez le JSON, puis redémarrez. Cette erreur de fichier empêche le démarrage ; elle ne laisse pas le moteur fonctionner avec une carte vide.

Après un démarrage réussi, recherchez `ingest: wired source … kind=…` par source. Une source qui ne peut pas être construite journalise `ingest: failed to register in-process source; not wired` avec la raison.

### pgAudit est câblé mais aucune arête n'arrive

Trois causes couvrent presque tous les cas, toutes par conception
([le guide pgAudit](/fr/how-to/connectors/pgaudit/)) :

1. **Le serveur ne journalise pas en UTC.** Les enregistrements avec une abréviation de fuseau
   horaire non-UTC sont **ignorés** plutôt que mal horodatés — définissez
   `log_timezone = 'UTC'`.
2. **csvlog est en lot, pas en tail.** `follow` ne s'applique qu'à `jsonlog` ; une source csvlog
   ingère à chaque passe, pas en continu.
3. **Les classes auditées sont désactivées** — vérifiez que `pgaudit.log` inclut
   `read, write`.

### Tout apparaît comme du drift

Attendu sur une installation fraîche : sans grant déclaré, chaque accès observé est honnêtement
« inattendu ». C'est l'état de départ, pas un bug —
triez-le (Olivares AI Engineer) en déclarant les grants que vous comptez accorder.

## Disponibilité

### `/readyz` renvoie 503

Lisez le corps. Un 503 n'est pas ready et n'est pas un succès. Que `/livez`
reste 200 signifie seulement que le processus tourne ; que `/pod-readyz`
reste 200 signifie seulement la santé du pod (magasin joignable) sans
contrôle de leadership ni sonde de capacité de premier démarrage. Ni l'un
ni l'autre ne débloque le chart Helm par défaut ni le manifeste plat, qui
câblent `/readyz` comme `readinessProbe` du conteneur.

- `{"status":"unavailable","store":"down"}` — le magasin est injoignable. Sur SQLite : disque
  plein, problèmes de PVC, permissions de fichier. Sur Postgres : joignabilité et identifiants.
  **La liveness continue délibérément de passer** (le processus est vivant), de sorte que rien
  ne boucle en redémarrage lors d'une panne du magasin ; redémarrez le pod/service manuellement
  après avoir corrigé le magasin s'il reste bloqué.
- `{"status":"standby","store":"up","leader":false}` — un standby HA qui répond honnêtement. Pas une
  erreur : le Service route vers le leader ; les standbys se vident par conception. Si **tous**
  les réplicas se déclarent standby, l'élection du leader est bloquée — vérifiez la connectivité
  du verrou consultatif (advisory-lock) Postgres.
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`
  — le premier démarrage PostgreSQL ne peut pas énumérer les organisations de
  façon autoritative. Provisionnez le rôle administratif `NOSUPERUSER BYPASSRLS`
  et `--admin-dsn` ([Postgres sur Kubernetes](/fr/tutorials/getting-started/kubernetes/#2-postgres-multi-tenant)).
  Le corps porte un remède fixe. Tant que ce prérequis n'est pas corrigé, la
  sonde de readiness par défaut maintient le pod Not Ready. Ne reconfigurez
  pas la sonde pour masquer cela.
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`
  — ce nœud n'a pas pu observer si l'installation est configurée.
  `setup_required` est **omis** parce que sa valeur est inconnue. Ce n'est
  pas une installation vide connue.
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`
  — l'installation est connue comme non configurée, mais la sonde de capacité
  de premier démarrage a échoué pour une autre raison que le refus du pool
  administratif. Un timeout n'est pas la preuve d'un parc vide.

Un 200 `{"status":"ok",…,"setup_required":true}` est une autre observation :
le setup de premier démarrage peut être tenté. `POST /v1/setup` continue de
revérifier son autorité. Ce 200 ne consomme pas le budget de disponibilité ;
ces 503 en consomment.

### Le pod est mort et rien n'a pris le relais

Sur la topologie **par défaut à réplica unique**, il n'y a pas de basculement automatique — la
récupération est le replanning du StatefulSet plus le ré-attachement du volume RWO (surveillez
les erreurs Multi-Attach ; le volume épingle la récupération à sa zone de disponibilité). Le
basculement automatique est une propriété de la
[topologie HA](/fr/tutorials/getting-started/kubernetes/#3-ha-active-passive)
(Postgres + réplicas + clé de signature partagée). Ne faites jamais tourner la production avec la
persistance désactivée : un `emptyDir` perd la clé de signature à chaque replanning.

## Performance

### La latence d'ingestion p99 augmente (contre-pression)

Le bus **bloque plutôt que d'abandonner** — une hausse de
`olivares_ingest_duration_seconds` p99 est le signal voulu indiquant qu'un abonné est saturé, pas
une perte de données. Désignez le coupable directement :

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

Les labels par abonné pointent vers le module lent ;
`olivares_eventbus_publish_blocked_total` compte les événements de contre-pression. La cause
racine habituelle est le **débit d'écriture du magasin** (le plafond d'écrivain unique de
SQLite) — c'est un correctif de capacité (passer à Postgres, ou réduire l'amplification
d'écriture), pas un bouton de réglage. Les connecteurs de sortie lents (un webhook, un SIEM) ne
doivent jamais être des abonnés synchrones.

Avec le bus distribué activé (`OLIVARES_BUS_CONFIG`), rappelez-vous que le pont inter-nœuds est
**au-plus-une-fois** : un pont saturé remplit
`olivares_eventbus_bridge_pending_messages` puis **abandonne les événements distants**, comptés
dans `olivares_eventbus_bridge_dropped_total` — alertez sur toute augmentation, et déclenchez une
astreinte quand `olivares_eventbus_bridge_connected == 0`.

### Les connexions échouent avec « locked out »

`olivares_auth_login_attempts_total{outcome="locked_out"}` en hausse signifie que la limitation
a refusé une tentative : un compte verrouillé par ses propres échecs répétés, ou un compte
qu'une adresse client suivie d'une série d'échecs essayait déjà. Un compte au dossier vierge
n'est jamais verrouillé par les échecs d'autrui depuis la même adresse — il attend une
seconde à la place. Les deux se libèrent d'eux-mêmes ; enquêtez sur la source des échecs
plutôt que de relever les limites.

## Preuves

### Le ledger échoue à la vérification

D'abord, sachez ce que vous avez exécuté : `audit verify` **se termine avec le code 1 quand il
trouve le ledger corrompu (`corrupt`)**, avec ou sans `--strict`. Seul `--strict` échoue aussi sur les
deux réponses plus douces : code 8 tant qu'aucun checkpoint signé n'existe (`unattested`) et
code 1 pour un incident récupéré (`recovered`) ; le mode par défaut signale ces deux cas dans le
rapport JSON et se termine avec le code 0 — l'automatisation devrait utiliser `--strict` :

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

Épinglez la clé publique **hors machine** : sans épinglage, le vérificateur fait confiance aux
clés lues depuis l'hôte (potentiellement compromis) — acceptable comme contrôle indicatif, pas
comme preuve d'altération. Ensuite, classez selon le champ `reason` :

| Raison | Classe | Réponse |
|---|---|---|
| `hash-mismatch`, `prev-mismatch`, `head-mismatch`, `tail-truncated` | altération ou troncature | traitez comme un SEV1 : préservez la machine, réconciliez avec le checkpoint hors machine |
| `checkpoint-sig-invalid`, `checkpoint-link-mismatch`, `event-sig-invalid` | altération ou mauvaise clé | SEV1 sauf si vous pouvez prouver une confusion de garde de clé |
| `seq-gap` | suppression **ou** incohérence de restauration | comparez au checkpoint hors machine avant de crier à l'altération |
| `event-sig-missing` | possiblement d'anciens enregistrements antérieurs à l'activation de la signature | bornez-le avec `--from` à la limite d'activation ; l'absence pré-limite est attendue |

Une coupure à la fin du registre se lit `tail-truncated` jusqu'à l'écriture de
l'entrée suivante ; ensuite elle se lit `seq-gap` à la première entrée manquante, et un
redémarrage ne l'efface pas.

Une sauvegarde restaurée qui passe un parcours naïf mais diverge de votre checkpoint hors machine
épinglé est le cas d'anomalie de restauration — cette comparaison est la raison d'être de
l'épinglage.

### `olivares_audit_checkpoint_age_seconds` ne cesse de croître

Les checkpoints ont cessé d'être écrits (cadence par défaut 1h ;
`OlivaresAuditCheckpointStale` se déclenche à 2h). Vérifiez le log du moteur pour des erreurs de
checkpoint et la capacité d'écriture du magasin — pendant qu'il croît, votre ancre de preuve
d'altération vieillit.

## Notifications et sinks

### Une destination ne reçoit jamais rien

Une destination dont le kind est inconnu est **ignorée et journalisée**
(`notify: destination has unknown connector kind; skipped` — vérifiez l'orthographe du
`kind`). Une destination d'un kind Business (`siem`, `pagerduty`, `servicenow`, `teamsbot` et les autres connecteurs Business) dans un binaire inférieur à Business est ignorée avec `notify: destination connector kind is a Business capability; skipped`. Pour les sinks d'eventing, `POST …/subscriptions/{id}/test` envoie une livraison que
vous pouvez observer, et les endpoints doivent être en HTTPS
(pousser vers un SIEM (Olivares AI Business)).

---

Si un symptôme n'est pas ici et que le propre message du moteur ne l'explique pas, c'est un bug
de documentation — merci de le signaler avec la ligne de log.
