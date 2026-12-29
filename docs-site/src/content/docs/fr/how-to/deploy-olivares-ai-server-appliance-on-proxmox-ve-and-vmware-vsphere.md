---
title: "Déployer l'appliance Olivares AI Server sur Proxmox VE et VMware vSphere"
description: >-
  Guide d'entreprise pour déployer l'appliance virtuelle Olivares AI Server
  (QCOW2 et OVA) sur Proxmox VE et VMware vSphere/ESXi avec UEFI, amorçage
  NoCloud cloud-init, isolation par zones firewalld, vérification SELinux et
  procédures sûres de mise à niveau et de retour arrière.
---

Olivares AI Server est une image système installable basée sur AlmaLinux 10 qui
réunit le moteur Olivares AI, la console web, la politique SELinux, les zones
`firewalld` et l'administration de l'hôte (Cockpit). L'image installe Olivares
AI Community ; l'application d'une licence fait évoluer l'appliance en cours
d'exécution vers Olivares AI Engineer ou Olivares AI Business sans reconstruire
la machine virtuelle.

Ce guide couvre le déploiement du profil `server` sur **Proxmox VE** (image
disque QCOW2) et **VMware vSphere / ESXi** (archive OVA), la vérification
d'intégrité avant import, l'injection de la configuration hôte et réseau via
NoCloud `cloud-init`, la validation post-démarrage de l'état de santé et de
SELinux, la distinction entre instantanés d'hyperviseur et sauvegardes DR
cohérentes au niveau applicatif, ainsi que les mises à niveau et retours arrière
sûrs.

## Prérequis et dimensionnement

Vérifiez les exigences matérielles, micrologicielles et réseau avant d'importer
une image.

| Exigence | Minimum / Défaut | Recommandation en production | Remarques |
|---|---|---|---|
| Architecture CPU | x86-64-v3 (socle AlmaLinux 10) | Modèle CPU de l'hôte (`host` sur Proxmox ; mode EVC compatible sur vSphere) | Requis pour AlmaLinux 10 ; un modèle générique `kvm64` ne démarre pas |
| vCPU | 2 vCPU | 4-8 vCPU | Correspond au minimum au descripteur OVA (`2 vCPU`) |
| Mémoire | 4096 Mio (4 Gio) | 8-16 Gio | Augmenter en cas de PostgreSQL local ou de fort volume d'audit |
| Disque système | Disque virtuel de 12 Gio (taille livrée) | 40-100 Gio en provisionnement fin | `cloud-init` (`growpart` et `resize_rootfs`) étend le système de fichiers racine au premier démarrage |
| Disque de sauvegarde (optionnel) | Aucun | Disque virtuel dédié (ext4) | Monté sur `/mnt/olivares-backups/<filesystem-uuid>` avec contexte SELinux |
| Micrologiciel | UEFI (avec repli BIOS sur le disque) | OVMF UEFI / vSphere EFI + Secure Boot | L'OVA demande `efi` avec `uefi.secureBoot.enabled=true` |
| Interface réseau | DHCP sur `eth0` | IP statique sur VLAN dédié service/administration | Les images désactivent les noms prévisibles (`net.ifnames=0` → `eth0`, `eth1`) |
| Synchronisation horaire | UTC | UTC avec serveurs NTP internes | Enregistrée dans `answers.json` (`host.time.timezone`, `host.time.servers`) |

### Ports réseau et zones firewalld

L'appliance impose `firewalld` dès le premier démarrage et refuse de lancer le
produit si `firewalld` est inactif ou si `nftables.service` est activé.

| Port / Protocole | Service | Zone firewalld par défaut | Portée d'accès |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | Administration de l'hôte (clé SSH requise avec amorce) |
| `443/tcp` | Console et API du produit (redirigé vers `8443`) | `olivares` | Trafic HTTPS des opérateurs et clients |
| `8443/tcp` | Console, API et `/setup` | `olivares` | Port HTTPS direct (modifiable via `olivares admin address --port`) |
| `8444/tcp` | API gRPC du produit | `olivares` | Trafic gRPC des clients et intégrations |
| `5353/udp` | mDNS (`avahi`) | `olivares` | Découverte LAN `<hostname>.local` |
| `9090/tcp` | Administration d'hôte Cockpit | `olivares-management` | Fermé par défaut tant qu'aucune interface n'est liée à `olivares-management` |

## 1. Télécharger et vérifier l'image d'appliance

Téléchargez l'image cible et le fichier `SHA256SUMS-server` de la même version
depuis [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
(ou via les liens des notes de version sur GitHub).

- **Proxmox VE / KVM** : `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi** : `olivares-appliance-server-amd64.ova`
- **Installateur interactif (serveur physique ou VM)** : `olivares-appliance-server-amd64.iso`

Vérifiez le fichier téléchargé par rapport à `SHA256SUMS-server` avant de le
transférer vers votre hyperviseur :

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # ou olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Ne poursuivez que si `sha256sum` affiche `OK`. Pour vérifier les binaires,
paquets et images de conteneur Olivares AI avec `cosign` et la provenance SLSA,
consultez [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/).

## 2. Préparer le document de réponses et l'amorce NoCloud

Au premier démarrage, `olivares-appliance-firstboot.service` lit un document JSON
`appliance-answers/v1` depuis un seul vecteur (amorce NoCloud, propriété OVF,
identifiant systemd ou `/etc/olivares-appliance/answers.json`). Si deux vecteurs
fournissent des documents contradictoires, le premier démarrage refuse de
poursuivre plutôt que de deviner.

Créez `answers.json` avec des paramètres publics hôte et produit uniquement
(n'intégrez jamais de mots de passe ni de clés privées) :

```json
{
  "schema_version": "appliance-answers/v1",
  "source": "nocloud",
  "host": {
    "owner": "cloud-init",
    "hostname": "olivares-prod.corp.example",
    "network": {
      "mode": "static",
      "interfaces": [
        {
          "name": "eth0",
          "addresses": ["10.20.30.40/24"],
          "gateway4": "10.20.30.1",
          "nameservers": ["10.20.30.10", "10.20.30.11"]
        }
      ]
    },
    "time": {
      "timezone": "UTC",
      "servers": ["ntp1.corp.example", "ntp2.corp.example"]
    },
    "ssh_authorized_keys": [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly"
    ],
    "management_interfaces": ["eth0"]
  },
  "product": {
    "storage_profile": "single-node-prod",
    "public_console_url": "https://olivares-prod.corp.example:8443",
    "update_channel": "stable",
    "node_role": "control"
  }
}
```

Règles de validation appliquées au premier démarrage :

- **`ssh_authorized_keys`** : fournissez uniquement `ssh-ed25519 <base64-key>`
  **sans commentaire final** ni options. Chaque clé listée doit aussi être
  autorisée pour `root` ou pour un utilisateur `wheel` créé dans `user-data`.
- **`public_console_url`** : utilisez un nom de domaine pleinement qualifié (ou
  `<nom>.local` sur un LAN), car les clés d'accès WebAuthn ne peuvent pas être
  liées à un nom d'hôte à étiquette unique.
- **`management_interfaces`** : indiquez l'interface (`eth0` ou une carte réseau
  d'administration dédiée `eth1`) devant exposer Cockpit sur le port `9090`.
  Omettez ce champ pour garder le port `9090` fermé et joindre Cockpit via un
  tunnel SSH.
- **Réseau statique** : `answers.json` déclare l'état statique attendu, mais
  `cloud-init` l'applique. Vous devez fournir un fichier `network-config`
  correspondant dans l'amorce, sinon le premier démarrage échoue avec
  `static_network_source_missing`.

Encodez `answers.json` sur une seule ligne Base64 :

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

Créez `user-data`, `meta-data` et `network-config` dans un répertoire de
préparation :

```yaml
# user-data
#cloud-config
hostname: olivares-prod
fqdn: olivares-prod.corp.example
prefer_fqdn_over_hostname: true
users:
  - name: opsadmin
    groups: [wheel]
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly
write_files:
  - path: /etc/olivares-appliance/carriers/nocloud.json
    owner: root:root
    permissions: '0600'
    encoding: b64
    content: REPLACE_WITH_ANSWERS_B64
```

```yaml
# meta-data
instance-id: olivares-prod-01
local-hostname: olivares-prod.corp.example
```

```yaml
# network-config
version: 2
ethernets:
  eth0:
    dhcp4: false
    addresses:
      - 10.20.30.40/24
    routes:
      - to: default
        via: 10.20.30.1
    nameservers:
      addresses:
        - 10.20.30.10
        - 10.20.30.11
```

Construisez une image ISO NoCloud nommée `cidata` (identique pour Proxmox VE et
VMware vSphere) :

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[Déploiement sans amorce]
Si vous démarrez le QCOW2 ou l'OVA sans amorce, l'appliance applique les valeurs
par défaut (`hostname: olivares`, `https://olivares.local:8443`, DHCP, aucune
interface d'administration, aucune clé SSH) et affiche un jeton de configuration
unique sur `tty1` (jamais sur le port série `ttyS0`). L'assistant de premier
démarrage à `https://<adresse>:8443/setup` crée ensuite l'administrateur du
produit et le compte hôte `wheel`.
:::

## 3. Déployer sur Proxmox VE (QCOW2)

Téléversez `olivares-appliance-server-amd64.qcow2` et `olivares-seed.iso` sur
votre nœud Proxmox (par exemple `/var/lib/vz/template/iso/` pour l'ISO d'amorce
et un répertoire temporaire pour le QCOW2).

Exécutez les commandes suivantes sur l'hôte Proxmox VE en adaptant `VMID`, le
stockage (`local-lvm`), le pont (`vmbr0`) et l'étiquette VLAN (`20`) :

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. Créer la VM avec modèle CPU host, OVMF UEFI, VirtIO SCSI et NIC VirtIO
qm create "$VMID" \
  --name olivares-prod \
  --ostype l26 \
  --machine q35 \
  --cpu host \
  --cores 4 \
  --memory 8192 \
  --bios ovmf \
  --efidisk0 "${STORAGE}:1,efitype=4m,pre-enrolled-keys=1" \
  --scsihw virtio-scsi-single \
  --net0 "virtio,bridge=${BRIDGE},tag=${VLAN_TAG},firewall=1" \
  --serial0 socket \
  --vga std \
  --agent enabled=0

# 2. Importer le disque QCOW2 vérifié et l'attacher en scsi0
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. Étendre le disque système de 12 Gio à 60 Gio avant le premier démarrage
qm disk resize "$VMID" scsi0 60G

# 4. Attacher l'ISO d'amorce NoCloud cidata
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. Démarrer l'appliance
qm start "$VMID"
```

Optionnel : attachez un second disque VirtIO SCSI (`scsi1`) dédié aux bundles DR
locaux. Formatez-le en `ext4` depuis l'invité (ou via Cockpit Storage),
montez-le sur `/mnt/olivares-backups/<filesystem-uuid>` avec les options
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0` et
le propriétaire `olivares:olivares` (`0700`), puis enregistrez-le avec
`olivares dr target /mnt/olivares-backups/<filesystem-uuid>`.

Si vous isolez Cockpit sur un VLAN d'administration, ajoutez une seconde carte
réseau (`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) et indiquez
`"eth1"` dans `host.management_interfaces`.

## 4. Déployer sur VMware vSphere et ESXi (OVA)

L'OVA publié (`olivares-appliance-server-amd64.ova`) utilise le matériel virtuel
`vmx-13`, le micrologiciel UEFI avec Secure Boot activé, 2 vCPU et 4096 Mio de
RAM par défaut, et déclare la propriété OVF `olivares-appliance-answers`.

### Option A : Déploiement avec `ovftool` (automatisation reproductible)

```bash
ovftool \
  --acceptAllEulas \
  --diskMode=thin \
  --datastore="vsanDatastore" \
  --network="VLAN20-Olivares-Prod" \
  --name="olivares-prod" \
  --numberOfCpus:olivares-prod=4 \
  --memorySize:olivares-prod=8192 \
  olivares-appliance-server-amd64.ova \
  "vi://administrator%40vsphere.local@vcenter.corp.example/Datacenter/host/Cluster01"
```

### Option B : Déploiement via vSphere Client

1. Faites un clic droit sur votre cluster ou hôte ESXi et sélectionnez
   **Déployer le modèle OVF**.
2. Sélectionnez le fichier vérifié `olivares-appliance-server-amd64.ova`.
3. Choisissez le provisionnement fin et associez la carte réseau au groupe de
   ports de votre VLAN de service isolé.
4. Avant d'allumer la VM, ouvrez **Modifier les paramètres** :
   - Confirmez dans **Options de VM › Options de démarrage › Microprogramme**
     que **EFI** est sélectionné avec **Démarrage sécurisé (Secure Boot)**
     activé.
   - Vérifiez que la carte réseau est de type **VMXNET 3** (et ajoutez si besoin
     une seconde carte VMXNET 3 sur votre VLAN d'administration pour `eth1` /
     Cockpit).
   - Étendez le Disque dur 1 de `12 Go` à `60 Go` (ou votre taille de
     production).
   - Téléversez `olivares-seed.iso` sur un datastore et attachez-le au lecteur
     CD/DVD de la VM (cochez **Connecter à la mise sous tension**).
5. Démarrez la VM.

:::caution[Propriété OVF vs ISO NoCloud sous vSphere]
Le premier démarrage lit la propriété OVF `olivares-appliance-answers` via
`vmtoolsd`. Comme la recette de base de l'appliance n'inclut pas VMware Tools,
attachez l'ISO NoCloud `cidata` (`olivares-seed.iso`) en CD-ROM afin que le
premier démarrage reçoive toujours votre document de réponses et la
configuration réseau statique sans dépendre de `vmtoolsd`.
:::

## 5. Vérification post-démarrage et amorçage TLS

Une fois le premier démarrage terminé (en général 1 à 2 minutes), connectez-vous
en SSH avec l'administrateur `wheel` configuré (`ssh opsadmin@10.20.30.40`) et
vérifiez chaque sous-système avant d'ouvrir la console aux utilisateurs.

| Contrôle | Commande | Résultat attendu |
|---|---|---|
| État du premier démarrage | `sudo appliance-firstboot status` | Code retour `0` (`ready`) ; `1` = refusé, `2` = en attente |
| Journal du premier démarrage | `journalctl -u olivares-appliance-firstboot --no-pager` | Aucune erreur ; réponses validées et produit démarré |
| Service Olivares | `sudo systemctl is-active olivares` | `active` |
| Diagnostic système | `sudo olivares doctor` | Contrôles réussis sur le moteur, le stockage et le pare-feu |
| Mode SELinux | `getenforce` | `Enforcing` |
| Zones firewalld | `sudo firewall-cmd --get-active-zones` | `eth0` (ou `eth1`) liée à la zone `olivares` / `olivares-management` attendue |
| Extension du disque racine | `df -h /` | Reflète la taille agrandie du disque virtuel (ex. `60G`) |
| CA TLS de la console | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | Correspond à l'empreinte SHA-256 affichée sur `tty1` |

Récupérez le jeton de configuration à usage unique (root uniquement) :

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

Ouvrez `https://olivares-prod.corp.example:8443/setup` (ou
`https://olivares-prod.corp.example/setup`), vérifiez que l'empreinte de la CA
correspond à la sortie ci-dessus, saisissez le jeton et créez l'administrateur
initial du produit. Pour remplacer la CA locale de l'appliance par votre PKI
d'entreprise, importez votre chaîne dans **Paramètres › Adresse du serveur ›
Certificat** (ou suivez
[Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)).

Détachez le CD-ROM `olivares-seed.iso` une fois le premier démarrage terminé et
vérifié.

## 6. Instantanés de VM vs sauvegardes cohérentes

Les instantanés d'hyperviseur (`qm snapshot` sur Proxmox ou instantanés VMware
vSphere) capturent des blocs disque à un instant donné, pas un état du ledger
cohérent au niveau applicatif.

- **Ne vous appuyez jamais sur les instantanés de VM comme sauvegarde principale.**
  Un instantané cohérent après plantage pris pendant des écritures du moteur ou
  de PostgreSQL peut laisser un état WAL incomplet ou échouer aux contrôles
  externes de continuité du ledger.
- **Prenez toujours un bundle DR chiffré** avec `olivares dr backup` (et
  répliquez-le hors site vers S3/MinIO/Ceph avec Object Lock) avant toute mise à
  niveau ou fenêtre de maintenance. Voir
  [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).
- **Ne clonez jamais une appliance en cours d'exécution sans régénérer `/etc/machine-id`.**
  Olivares AI identifie un hôte sous licence via `/etc/machine-id`. Avant de
  restaurer un bundle sur une VM clonée, réinitialisez l'identifiant machine :

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. Mise à niveau et retour arrière sûrs

Les correctifs de sécurité AlmaLinux s'appliquent automatiquement via
`dnf-automatic`, qui exclut explicitement les paquets `olivares*` afin que les
mises à niveau du produit restent sous contrôle opérationnel.

1. **Effectuez une sauvegarde DR préalable** et vérifiez-la avec
   `olivares dr verify` avant toute intervention.
2. **Appliance sous licence (Engineer / Business)** : déclenchez l'unité de mise
   à niveau, qui arrête le moteur, prend un instantané en lecture seule de
   `/var/lib/olivares`, conserve les paquets remplacés, met à niveau et
   redémarre le service (elle refuse de s'exécuter si le volume de données est
   rempli à 95 % ou plus) :

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   Pour revenir à l'instantané préalable et aux paquets conservés (les écritures
   effectuées depuis la mise à niveau sont perdues) :

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Appliance Community (sans licence)** : mettez à niveau via le dépôt RPM
   public signé (`sudo dnf upgrade`), puis vérifiez `sudo systemctl is-active
   olivares` et `sudo olivares doctor`. Comme la voie RPM publique ne crée pas
   l'instantané de volume sous licence, revenir à une version antérieure après
   une migration de schéma impose de restaurer votre bundle `olivares dr`
   préalable.

## Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| Kernel panic ou échec immédiat au démarrage de la VM | Le modèle CPU n'expose pas les instructions x86-64-v3 | Réglez le type CPU sur `host` dans Proxmox VE ou activez un socle EVC compatible x86-64-v3 dans vSphere |
| `appliance-firstboot status` retourne `1` avec `network_owner_unmeasured` | Aucun lien réseau actif au premier démarrage | Vérifiez le pont/groupe de ports VLAN et l'état du lien, puis redémarrez la VM |
| `static_network_source_missing` dans le journal du premier démarrage | `answers.json` déclare le mode `static` sans fichier `network-config` correspondant pour cloud-init | Ajoutez `network-config` dans `olivares-seed.iso`, exécutez `sudo appliance-firstboot reconcile` et redémarrez `olivares-appliance-firstboot.service` |
| Le premier démarrage refuse la clé SSH | Commentaire final ou algorithme non pris en charge dans `host.ssh_authorized_keys` | Utilisez `ssh-ed25519 <base64>` sans commentaire final et listez la même clé sous `users:` dans `user-data` |
| Cockpit (`:9090`) refuse la connexion | Aucune interface liée à `olivares-management` | Connectez-vous via `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` ou liez la carte d'administration avec `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` |
| Amorce modifiée rejetée lors d'un démarrage ultérieur | Le premier démarrage a déjà enregistré les réponses précédentes | Exécutez `sudo appliance-firstboot reconcile` puis `sudo systemctl start olivares-appliance-firstboot.service` tant que le produit n'a pas démarré |
