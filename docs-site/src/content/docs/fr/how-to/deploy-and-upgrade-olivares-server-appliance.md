---
title: "Déployer et mettre à niveau l'appliance Olivares AI Server"
description: >-
  Provisionner l'appliance durcie AlmaLinux et SELinux Olivares AI Server,
  configurer les supports de fichiers de réponses sans surveillance, vérifier le
  mode enforcing SELinux et les certificats TLS/ACME, et effectuer des mises à
  niveau sur place avec instantanés DR.
---

**Olivares AI Server** est l'image système installable basée sur AlmaLinux qui provisionne un hôte avec **Olivares AI Community** (gratuit, AGPL-3.0). L'activation d'une licence commerciale sur l'appliance la met à niveau sur place vers **Olivares AI Engineer** (cockpit de sessions, carte d'accès, règles, compétences, connaissances, serveurs MCP, fournisseurs partagés, secrets de session, observabilité locale) ou **Olivares AI Business** (SSO d'organisation, octrois par département, gouvernance des postes de travail de la flotte, packs de conformité, export et rétention d'audit). Les installations isolées (air-gapped) et les paquets de mise à jour hors ligne nécessitent **Olivares AI Enterprise** (contrat).

## 1. Vérifier l'image de l'appliance

Téléchargez l'image (`olivares-appliance-server-amd64.iso`, `olivares-appliance-server-gnome-amd64.iso`, QCOW2 ou OVA) et `SHA256SUMS-server` de la même version, puis vérifiez la somme de contrôle avant de démarrer ou d'importer :

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Ne poursuivez que si `sha256sum` indique `OK`. Consultez [Vérifier une version](/fr/how-to/verify-a-release/#vérifier-une-image-server) pour l'ISO bureau, QCOW2 et OVA.

## 2. Provisionner de manière interactive ou par supports de fichiers de réponses

Vous pouvez provisionner l'appliance de manière interactive ou fournir un support de configuration sans surveillance :

- **Démarrage ISO / hyperviseur interactif :** Démarrez `olivares-appliance-server-amd64.iso` sur matériel nu, Hyper-V (Génération 2, UEFI, au moins 2 vCPU, 2 Gio de RAM, disque de 12 Gio) ou VMware Workstation (UEFI, adaptateur ponté). Définissez un mot de passe root ou laissez root verrouillé et utilisez le compte administrateur ; un nom d'hôte vide prend la valeur `olivares`.
- **ISO sans surveillance (support Kickstart) :** Attachez un volume `OEMDRV` contenant votre fichier Kickstart (`ks.cfg`) ou passez `inst.ks=<url-ou-peripherique>` sur la ligne de démarrage du noyau pour configurer le nom d'hôte, le réseau, le partitionnement et les paramètres initiaux de `/etc/olivares/olivares.env`.
- **Images de machine virtuelle (support cloud-init) :** Attachez une ISO source NoCloud `cidata` (`user-data` et `meta-data`) lors du démarrage d'images QCOW2 ou OVA pour définir le nom d'hôte, les clés SSH et les variables `/etc/olivares/olivares.env` avant le premier démarrage.

Avant le premier démarrage, déclarez l'URL publique du serveur dans `/etc/olivares/olivares.env` si les utilisateurs accèdent à la console par un nom DNS :

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

Ouvrez les ports pare-feu requis (`8443/tcp` pour la console et l'API, `8444/tcp` pour l'écouteur gRPC des collecteurs ; sur l'image Olivares AI Server, le pare-feu redirige également `443/tcp` vers `8443/tcp`) :

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Générez le jeton de configuration initiale à usage unique depuis un shell root sur l'appliance et utilisez-le depuis le navigateur d'une autre machine sur `https://<address>:8443` :

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. Vérifier le mode enforcing SELinux et le confinement de l'hôte

Olivares AI Server exécute AlmaLinux avec SELinux en mode `Enforcing` sous la politique `targeted` et le paquet `olivares-selinux`. Vérifiez que SELinux est actif et que le paquet est installé :

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` doit renvoyer `Enforcing`. Sur les hôtes SELinux en mode enforcing :

- Les dossiers de session enregistrés et les montages NFS (`olivares netfolder add`, Olivares AI Engineer) portent l'étiquette `olivares_workspace_t` (`system_u:object_r:olivares_workspace_t:s0`).
- Les moteurs de modèles locaux sur loopback sont autorisés sur les ports `11434` (Ollama), `1234` (LM Studio), `8000` (vLLM) et `8080` (`llama-server`). Pour un autre port, étiquetez-le une fois en root :

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  Si la commande affiche une ligne, le port a déjà une étiquette et rien n'est modifié. Si cette étiquette appartient à un autre service, utilisez un autre port : la changer pourrait priver ce service du sien.

Exécutez `olivares doctor` en root pour confirmer SELinux, le confinement Landlock, la clé du magasin de secrets et le pare-feu :

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. Configurer TLS et ACME DNS-01

Au premier démarrage, le serveur génère sa propre autorité de certification (`Olivares AI local CA`) dans `/var/lib/olivares` et expose `/v1/server/ca.crt` ainsi que `/trust` pour que les navigateurs de votre réseau lui fassent confiance.

Pour remplacer l'autorité locale par un certificat d'entreprise ou un renouvellement automatique ACME DNS-01 :

1. Activez **Paramètres › Connexion › Vérification supplémentaire pour les actions d’administration** avec un code d'authentification (`totp`) ou une `passkey` (requis avant toute modification TLS ou ACME).
2. Enregistrez l'adresse `https://` du serveur dans **Paramètres › Adresse du serveur**, puis connectez-vous en CLI (`olivares login`).
3. Importez une chaîne PEM et une clé existantes, ou configurez ACME DNS-01 (renouvellement 30 jours avant expiration sans port public entrant) :

   ```sh
   # Option A : importer un certificat d'entreprise ou renouvelé en externe
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # Option B : ACME DNS-01 automatisé (exemple Cloudflare ; jeton lu depuis un fichier)
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

Pour revenir à l'autorité propre du serveur à tout moment, exécutez `olivares certificate acme remove --yes` (si ACME était activé) et `olivares certificate revert --yes`. Consultez [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/).

## 5. Activer une édition (optionnel)

Sur Olivares AI Server, l'activation d'une licence fait passer l'appliance de **Olivares AI Community** à **Olivares AI Engineer** ou **Olivares AI Business** tout en conservant `/var/lib/olivares` et `/etc/olivares/olivares.env` :

```sh
sudo olivares activate
```

Le code de sortie `0` signifie que la licence est en place sur ce serveur. Tant que le canal de paquets ne fournit pas le paquet sous licence, le serveur continue avec **Olivares AI Community** : la sortie le dit et indique la raison et la commande suivante, et `olivares-edition.service` réessaie toutes les six heures. Un basculement qui échoue se termine avec un autre code de sortie et en donne la raison ; la licence reste en place.

Pour revenir plus tard à **Olivares AI Community**, libérez la licence (`sudo olivares deactivate`) et exécutez le service d'édition de l'appliance :

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

Consultez [Installer une licence](/fr/how-to/install-a-license/) pour les fichiers de licence (`olivares license install`) et les prérequis PostgreSQL.

## 6. Mises à niveau sûres sur place avec instantanés DR

:::caution[Sauvegardez avant chaque mise à niveau]
`olivares dr backup` crée une archive de reprise après sinistre chiffrée préservant la continuité du journal d'audit. Prenez et vérifiez toujours une sauvegarde DR **avant** la mise à niveau, car un binaire antérieur refuse un schéma de base de données plus récent que celui qu'il prend en charge.
:::

1. Connectez-vous en superadmin (`sudo olivares login`) et créez une sauvegarde DR dans `/var/backups/olivares` :

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. Lancez le programme de mise à jour de l'appliance. La commande `olivares upgrade` seule se termine avec le code `2` sur les installations par paquet ou appliance afin que le gestionnaire de paquets reste décisionnaire :

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   Sur les hôtes RPM systemd, la mise à niveau capture aussi un instantané local pré-migration dans `/var/lib/olivares/backups/pre-upgrade/` (en conservant les 3 derniers).

3. Vérifiez la version active, l'état de l'hôte et la disponibilité après le redémarrage du service :

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. En cas d'échec nécessitant un retour arrière sur Olivares AI Server, exécutez `olivares upgrade rollback` (licensed route; uses the snapshot taken by `olivares-appliance-update.service`) pour restaurer les paquets et les données à l'état antérieur, ou restaurez le bundle DR préalable avec le binaire précédent selon [Mettre à niveau et restaurer](/fr/how-to/upgrade-and-rollback/#revenir-en-arrière) et [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).
