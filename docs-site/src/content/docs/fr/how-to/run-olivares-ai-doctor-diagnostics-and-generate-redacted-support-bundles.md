---
title: "Exécuter les diagnostics olivares doctor et générer des bundles de support expurgés"
description: >-
  Guide d'entreprise pour exécuter olivares doctor sur des hôtes service, locaux
  et clients, vérifier les sondes de santé et de disponibilité, et assembler des
  bundles de support expurgés fail-closed par CLI ou API de console.
---

## Résumé exécutif

Utilisez `olivares doctor` pour vérifier l'état d'installation de l'hôte, le confinement du service, les sondes TLS, la cohérence du store et l'intégrité optionnelle de la chaîne d'audit sans jamais afficher de valeurs secrètes. Lors d'une escalade d'incident, exécutez `olivares support bundle` (ou le point de terminaison de console `POST /v1/console/support-bundle`) pour générer une archive atomique `.tar.gz` en mode `0600` issue d'une liste blanche fermée, avec expurgation de configuration *fail-closed*, nettoyage intégral des logs, `manifest.json` d'intégrité et garde finale qui refuse d'émettre toute archive contenant encore un secret ou une donnée personnelle cataloguée non expurgée.

## Architecture et prérequis

Olivares AI sépare les diagnostics hôtes en direct des archives de diagnostic partageables :

| Flux | Commande ou point de terminaison | Traitement des secrets | Sortie |
|---|---|---|---|
| Diagnostic hôte | `olivares doctor` (ajoutez `-o json` pour l'automatisation) | Ne lit jamais les valeurs du fichier env ni les URL de hook PEP dans la sortie | Rapport structuré (`olivares.ai/doctor/v1`) avec code de sortie `0`, `1` ou `2` |
| Sondes en direct | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | Uniquement vivacité, disponibilité et statut public non authentifié | HTTP `200` / `503` et charge JSON de statut |
| Bundle de support CLI | `olivares support bundle` | Liste blanche fermée, `config/effective.txt` fail-closed, expurgateur canonique, inventaire de secrets avec scelleur nul, garde finale (pas de `--no-redact`) | `.tar.gz` `0600` (`olivares.support.bundle.v1`) avec empreintes SHA-256 dans `manifest.json` |
| Bundle de support API | `POST /v1/console/support-bundle` | Données in-process uniquement (ni `journalctl`, ni HTTP loopback) ; exige une authentification renforcée (*step-up*) et écrit un événement d'audit | `.tar.gz` `0600` diffusé avec l'en-tête `X-Olivares-Manifest-SHA256` |

**Prérequis :**

- CLI `olivares` installée sur l'hôte cible (utilisez `sudo` sur les installations système packagées afin que `doctor` et `support bundle` puissent lire `/var/lib/olivares` et `/etc/olivares/olivares.env`).
- Pour les contrôles TLS en direct face à un certificat auto-signé de premier démarrage, le fichier CA (`/var/lib/olivares/tls.crt`) ou l'empreinte SPKI feuille (`pin_sha256` imprimée au premier démarrage).
- `tar` et `jq` pour inspecter l'archive générée avant partage.

## Étape 1 : Exécuter `olivares doctor` selon la forme d'installation

`olivares doctor` classe automatiquement l'hôte d'après le système de fichiers (`install_shape` dans le rapport) :

- `service` : installation packagée ou gérée par service avec manifeste de propriété et/ou unité systemd, OpenRC ou launchd.
- `local` : répertoire de données `quickstart` ou `serve` sans unité de service (les contrôles de service renvoient `not_applicable`).
- `client` : poste CLI uniquement sans répertoire de données local, doté d'un contexte `olivares login` enregistré (vérifie `build-and-anchors`, `/livez` distant, `/v1/auth/whoami` et la concordance de version sur `/v1/server-info`).

Exécutez un contrôle complet sur un hôte Linux packagé :

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Pour l'automatisation ou une pièce jointe de ticket, produisez du JSON structuré (`olivares.ai/doctor/v1`) :

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

Ajoutez la vérification locale stricte de la chaîne d'audit d'un tenant et le contrôle du canal signé de mises à jour :

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

Si `olivares serve` se connecte à PostgreSQL via `--dsn` plutôt qu'un store enregistré dans le répertoire de données, transmettez les mêmes options `--engine` et `--dsn` (y compris les références `file:` ou `env:`) afin que `secret-store-key` puisse vérifier le store :

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### Interpréter les codes de sortie de `olivares doctor`

| Code de sortie | Signification | Action suivante |
|---|---|---|
| `0` | Sain : tous les contrôles requis ont réussi | Aucune remédiation hôte nécessaire |
| `1` | Défaut mesuré : au moins un contrôle requis a échoué | Suivez la chaîne `remediation` affichée pour chaque contrôle en échec |
| `2` | Indéterminé : un contrôle requis n'a pas pu être mesuré (par exemple `/var/lib/olivares` illisible sans privilèges root) | Relancez avec `sudo olivares doctor` ou fournissez `--engine`/`--dsn` |

### Vérifier si ce serveur installe les versions de lui-même

Le contrôle `automatic-updates`, et `automatic_updates` dans la sortie JSON, disent si ce serveur installe de lui-même
les versions d'Olivares AI :

| `answer` | Signification |
|---|---|
| `yes` | Chaque condition a été lue et est remplie. `tool` dit ce qui installe les versions et `next_run` la prochaine exécution. Le service redémarre lorsqu'une version est installée |
| `no` | `reason` dit ce qui écarte les versions et `command` le change sur ce système |
| `unknown` | `reason` dit ce qui n'a pas pu être lu |

Pour cela, `doctor` lit des fichiers et des minuteurs locaux. Il ne demande rien sur le réseau et ne change rien. Un non
est un choix valable : aucune réponse ne change le code de sortie. `GET /v1/console/health-summary` contient le même
champ. Là où SELinux confine le moteur, celui-ci ne peut pas interroger rpm et répond `unknown` : lancez
`sudo olivares doctor` sur ce serveur. Pour les activer, voir [Mises à jour automatiques](/fr/how-to/install-from-packages/#mises-à-jour-automatiques).

## Étape 2 : Vérifier les sondes en direct de santé, disponibilité et statut

Avant d'assembler un bundle, vérifiez si le processus moteur est vivant, prêt à écrire et répond sur son statut :

```bash
# Sonde de vivacité (le processus tourne)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# Sonde de disponibilité (200 lorsque le store est joignable, le nœud est rédacteur actif et l'état de setup est valide ; 503 sinon)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# Contrôle de statut CLI avec le certificat CA du moteur (ou --pin-sha256 <pin_sha256>)
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

Si `/livez` répond `200` mais `/readyz` renvoie `503`, le processus est actif mais le store est injoignable, le nœud est en veille (*standby*) ou l'état de premier démarrage est bloqué ou illisible (`setup_token_unreadable`).

## Étape 3 : Générer un bundle de support expurgé

`olivares support bundle` collecte uniquement des entrées d'une liste blanche fermée : `config/effective.txt`, `status/status.json`, `logs/engine.log`, `manifests/schema.json`, `manifests/dr-*.json`, `verify/report-*.json`, `secrets/inventory.txt` et `manifest.json`. Les clés privées (`*-signing.key`, `secret-store.key`, clés privées TLS) et les blobs arbitraires du répertoire de données ne peuvent jamais entrer dans l'archive.

### Bundle en ligne avec logs systemd journald

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

Avec `--journal`, la commande exécute `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso` (plafonné à 32 Mio) et applique l'expurgateur canonique sur le texte entier pour intercepter également les blocs PEM multilignes.

### Bundle hors ligne lorsque le moteur est arrêté

Utilisez `--offline` pour ignorer `GET /status` et sélectionnez uniquement les sections voulues (`config`, `status`, `logs`, `manifests`, `verify`, `secrets`) :

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### Joindre des manifestes DR et des rapports de vérification d'audit

Ajoutez les manifestes non secrets de bundles de reprise après sinistre (`--dr-bundle`) et des rapports JSON de vérification expurgés (`--verify-report`) :

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### Générer un bundle depuis l'API HTTP de la console

Les administrateurs ayant validé une authentification renforcée (*step-up*) peuvent télécharger un bundle expurgé directement via `POST /v1/console/support-bundle`. Le gestionnaire assemble l'archive exclusivement depuis les données in-process (configuration effective, statut en direct, tampon circulaire mémoire des logs, note de manifeste de schéma et métadonnées des secrets - sans exécuter `journalctl` ni HTTP loopback), enregistre une entrée dans le ledger d'audit et retourne l'empreinte du manifeste dans l'en-tête `X-Olivares-Manifest-SHA256`.

## Étape 4 : Vérifier l'expurgation et l'intégrité du manifeste avant partage

Inspectez toujours la liste des fichiers de l'archive et `manifest.json` avant de joindre un bundle à un ticket externe :

```bash
# 1. Confirmer le mode 0600 et la liste blanche fermée (zéro fichier *.key)
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. Inspecter les compteurs d'expurgation, empreintes SHA-256 par section et notice de sécurité
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. Contrôler config/effective.txt pour vérifier que seules les clés publiques et références littérales apparaissent
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

Confirmez que `manifest.json` indique `"tool_version": "olivares.support.bundle.v1"` et inclut la notice précisant que les références `file:`, `env:` et `store:` ont été enregistrées littéralement sans résolution et que les clés de signature et de scellement ont été exclues.

## Dépannage

| Symptôme | Diagnostic | Correctif |
|---|---|---|
| `olivares doctor` se termine avec le code `2` et signale `root-checks: unknown` | Exécuté en tant qu'utilisateur non privilégié sur une installation système packagée | Relancez avec `sudo olivares doctor --mode system --data-dir /var/lib/olivares` |
| `olivares doctor` échoue sur `secret-store-key` | `OLIVARES_SECRET_STORE_KEY` ou `secret-store.key` ne correspond pas au store, ou `secret-store-next.key` subsiste après une rotation interrompue | Restaurez la clé correspondante ou terminez `olivares keys rotate-store` ; pour PostgreSQL avec `--dsn`, passez `--engine postgres --dsn ...` à `doctor` |
| `olivares support bundle` échoue avec `refusing to emit <path>: unredacted secret/PII detected` | La garde finale fail-closed a détecté un secret ou une donnée personnelle cataloguée restant dans un canal | Ne contournez jamais l'expurgation ; inspectez le canal nommé, supprimez ou nettoyez la ligne exposée, puis régénérez le bundle |
| Erreur de vérification TLS lors de `support bundle` ou `status` en ligne | Le certificat auto-signé de premier démarrage ne figure pas dans le magasin de confiance système | Passez `--ca-cert /var/lib/olivares/tls.crt` ou `--pin-sha256 <pin_sha256>` (évitez `--insecure` en production) |
| `logs/engine.log` est absent de l'archive | Ni `--logs` ni `--journal` n'a été passé à `olivares support bundle` | Relancez avec `--journal --since "24 hours ago"` (systemd) ou `--logs /chemin/vers/engine.log` |

## Notes de sécurité et de gouvernance

- **Expurgation de configuration fail-closed :** Dans `config/effective.txt`, les noms de clés sont conservés, mais les valeurs ne sont affichées littéralement que si la clé figure dans la liste blanche des paramètres publics (sans secret catalogué ni identifiant dans une URL) ou si la valeur est une référence exacte `file:`, `env:` ou `store:`. Les clés inconnues, DSN, identifiants et `OLIVARES_EXTRA_ARGS` sont remplacés structurellement par `[REDACTED]`.
- **Valeurs secrètes inaccessibles :** `secrets/inventory.txt` n'énumère que les métadonnées (nom, indice, description, date de mise à jour) en ouvrant le magasin de secrets avec un scelleur nul afin que `Resolve`/`Get` reste inaccessible.
- **Relecture humaine des canaux en texte libre :** L'expurgation des logs, du statut et des rapports de vérification repose sur des formes cataloguées (clés API, JWT, jetons bearer, blocs PEM, cartes bancaires, adresses e-mail, IP et secrets `clé=valeur`). Une chaîne opaque sans structure ou une donnée personnelle hors catalogue dans un log ou une description de secret peut ne pas correspondre à une règle ; ne collez jamais de secrets bruts dans des descriptions ou des logs et vérifiez visuellement l'archive avant tout partage externe.

## Foire aux questions (FAQ)

### Existe-t-il une option `--no-redact` pour les bundles d'ingénierie internes ?

Non. L'expurgation et la garde finale fail-closed sont inconditionnelles aussi bien dans `olivares support bundle` que dans `POST /v1/console/support-bundle`.

### Pourquoi `config/effective.txt` affiche-t-il encore `file:/etc/olivares/db.pass` ou `store:smtp-pass` ?

Les références canoniques de secrets (`file:`, `env:`, `store:`) sont enregistrées littéralement sans jamais être résolues afin que l'équipe de support voie quel localisateur est configuré sans que la valeur secrète sous-jacente soit lue.

### Quand utiliser `olivares doctor` plutôt que `olivares support bundle` ?

Exécutez d'abord `olivares doctor` pour un triage immédiat en lecture seule sur l'hôte et des contrôles de santé automatisés (codes `0`, `1`, `2`). Exécutez `olivares support bundle` lorsque vous avez besoin d'une archive `.tar.gz` portable, hachée et expurgée à transmettre à la réponse aux incidents ou au support.
