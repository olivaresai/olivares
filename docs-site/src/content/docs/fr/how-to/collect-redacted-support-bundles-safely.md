---
title: "Collecter des paquets de support expurgés en toute sécurité"
description: >-
  Générez un paquet de support expurgé depuis la CLI ou la console, vérifiez
  l'empreinte SHA-256 du manifeste et le résumé d'expurgation, et confirmez
  les garanties d'assainissement avant tout partage.
---

La génération et le téléchargement d'un paquet de support expurgé (`olivares support bundle`
et `POST /v1/console/support-bundle`) sont disponibles dans **chaque édition**: **Olivares AI Community**, **Olivares AI Engineer** et **Olivares AI Business**.
**Olivares AI Engineer** ajoute la licence commerciale, le canal de versions
signé ainsi que les traces, métriques et vues de santé locales ;
**Olivares AI Business** ajoute le support par e-mail aux heures ouvrées,
l'export d'audit externe et la conformité à l'échelle de l'organisation.

Un paquet de support est une archive `tar.gz` fermée, soumise à liste
d'autorisation, créée avec les permissions `0600`. Il ne parcourt jamais de
répertoires arbitraires, ne copie jamais de fichiers de clés ni de blobs de base
de données et ne résout jamais de références de secrets (`file:`, `env:` ou
`store:`).

## Contenu collecté par le paquet de support

Chaque section de l'archive provient d'une liste d'autorisation fixe :

| Chemin dans l'archive | Source | Posture d'expurgation |
|---|---|---|
| `manifest.json` | Généré à l'écriture | Contient `tool_version`, `olivares_version`, `created_at`, `sha256` par section, `redaction_summary` et `notice`. |
| `config/effective.txt` | Fichier d'environnement (`--config`) ou configuration effective active | Les clés publiques non secrètes sont conservées ; les clés inconnues et identifiants en ligne deviennent `[REDACTED]` ; les références exactes `file:`, `env:` et `store:` restent littérales. |
| `status/status.json` | `GET /status` | Les motifs de texte libre et d'identifiants sont expurgés. |
| `logs/engine.log` | Fichier `--logs` et/ou `journalctl` (`--journal`), ou tampon de journaux de la console | Expurgé ligne par ligne ; plafonné à 32 Mio (octets les plus anciens tronqués avec en-tête). |
| `manifests/schema.json` | Collecteur de schéma compilé (CLI) | Inventaire de schéma non secret (mention d'omission dans la couche API). |
| `manifests/dr-001.json` | Entrées `--dr-bundle` (CLI) | Uniquement le manifeste non secret du paquet DR, expurgé avant écriture. |
| `verify/doctor.json` | `olivares doctor` (CLI) | Rapport de diagnostic expurgé. |
| `verify/report-001.json` | Entrées `--verify-report` (CLI) | JSON `audit verify` ou de vérification de restauration fourni par l'opérateur, expurgé avant écriture. |
| `secrets/inventory.txt` | Métadonnées du coffre de secrets (`List` uniquement) | Liste `NAME`, `DESCRIPTION` et `UPDATED` ; n'inclut jamais de valeurs secrètes ni d'empreintes dérivées. |

## Garanties intégrées d'assainissement des secrets

Le générateur applique quatre règles à sécurité intégrée avant d'écrire
l'archive :

1. **Refus du matériel cryptographique** : les entrées nommées
   `secret-store.key`, `*-signing.key`, `*.key` ou `*.pem`, ainsi que les
   fichiers du répertoire de données, sont rejetés avant lecture.
2. **Aucune résolution des références de secrets** : les localisateurs
   `file:`, `env:` et `store:` restent des chaînes littérales dans
   `config/effective.txt`.
3. **Garde final sur le contenu** : avant de sceller l'archive, chaque section
   passe un contrôle de contenu sensible. Si un secret non expurgé ou une
   donnée personnelle est détecté, la commande échoue et supprime l'archive
   temporaire.
4. **Collecte d'état à sécurité intégrée** : si la requête `GET /status` échoue
   (par exemple à cause d'un certificat auto-signé non approuvé au premier
   démarrage), la CLI s'interrompt plutôt que de produire un paquet
   silencieusement incomplet.

## Collecter un paquet depuis la CLI

Sur l'hôte du serveur, exécutez `olivares support bundle`. Passez `--ca-cert`
ou `--pin-sha256` pour vérifier un certificat TLS local, `--insecure` uniquement
si vous faites déjà confiance à un certificat auto-signé sur cet hôte, ou
`--offline` pour ignorer l'appel `GET /status` :

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

Pour joindre des manifestes de paquets DR et un rapport de vérification d'audit
existant hors ligne :

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

Utilisez `--include` ou `--exclude` avec `config`, `status`, `logs`,
`manifests`, `verify` et `secrets` pour cibler les sections collectées. Lorsque
`--dsn` est une référence `file:`, `env:` ou `store:`, passez un DSN littéral
ou `--exclude secrets`, car le paquet de support ne résout jamais de références
de secrets.

La CLI écrit l'archive de façon atomique en mode `0600` et affiche le chemin de
sortie ainsi que l'empreinte du manifeste :

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## Télécharger un paquet depuis l'API de la console

Les administrateurs système peuvent générer et télécharger un paquet depuis le
moteur actif via `POST /v1/console/support-bundle`. Ce point de terminaison
exige une session à élévation AAL3, consigne un événement d'audit, définit
`Cache-Control: no-store` et renvoie l'empreinte du manifeste dans l'en-tête
`X-Olivares-Manifest-SHA256` :

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## Vérifier l'empreinte du manifeste et inspecter avant partage

Avant de joindre un paquet de support à un ticket ou à un rapport d'incident,
vérifiez que `manifest.json` dans l'archive correspond à l'empreinte affichée
lors de la génération et contrôlez le résumé d'expurgation :

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

Validez ces points avant l'envoi :

1. La sortie de `sha256sum` pour `manifest.json` correspond à la ligne
   `manifest.json sha256:...` de la CLI ou à l'en-tête
   `X-Olivares-Manifest-SHA256`.
2. `manifest.json` contient `notice` :
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`.
3. `redaction_summary.total_redactions` et `sections_scrubbed` reflètent
   l'assainissement attendu, et un contrôle de `config/effective.txt`,
   `logs/engine.log` et `secrets/inventory.txt` ne révèle ni nom d'hôte sensible,
   ni identifiant, ni note interne à retenir.
4. Supprimez le répertoire temporaire d'extraction (`rm -rf /tmp/inspect-bundle`)
   après inspection.

Pour un diagnostic par symptôme avant d'ouvrir un ticket, consultez
[Dépannage](/fr/how-to/troubleshooting/) et
[Sauvegarde et restauration](/fr/how-to/backup-and-restore/).
