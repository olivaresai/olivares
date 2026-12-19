---
title: "Déployer Olivares AI sur KVM/libvirt avec SR-IOV et passthrough GPU VFIO"
description: >-
  Durcissez des hôtes bare-metal Linux KVM/QEMU (libvirt) hébergeant des VM
  Olivares AI auto-hébergées avec passthrough GPU IOMMU/VFIO pour l'inférence locale,
  isolation réseau SR-IOV/MACVTAP, confinement SELinux sVirt et stockage qcow2/LUKS chiffré.
---

Déployer Olivares AI auto-hébergé dans des machines virtuelles KVM/QEMU durcies
sur Linux bare-metal associe une isolation stricte au niveau hyperviseur et un
passthrough GPU et réseau direct. En séparant le plan de gestion de
l'hyperviseur, le plan de contrôle Olivares AI et les moteurs d'inférence
locale dédiés, vous contenez le rayon d'impact sur le calcul, le bus PCIe, le
réseau et le stockage persistant.

Ce guide détaille le passthrough GPU IOMMU/VFIO, l'isolation réseau SR-IOV et
MACVTAP, le confinement SELinux sVirt, les volumes chiffrés LUKS et le
durcissement d'Olivares AI dans la VM invitée.

:::note[Limite opérationnelle]
Olivares AI s'exécute dans la VM invitée comme un déploiement Linux
auto-hébergé standard (paquet signé, binaire statique ou conteneur) et ne
fournit pas de pilote `libvirt` dédié ni de plugin hyperviseur. Les contrôles
ci-dessous reposent sur les mécanismes Linux standard KVM, QEMU, `libvirt`,
VFIO, SR-IOV, SELinux sVirt et LUKS.
:::

## 1. Architecture de référence et séparation du rayon d'impact

Gardez l'hyperviseur bare-metal minimal : exécutez uniquement KVM, `libvirtd`,
la supervision hôte et le chiffrement du stockage. N'exécutez jamais de services
utilisateur ni de modèles d'inférence directement sur l'hyperviseur.

| Couche | Responsabilité | Contrôle d'isolation | Bénéfice sur le rayon d'impact |
|---|---|---|---|
| **Hôte bare-metal KVM** | Ordonnancement hyperviseur, IOMMU, gestion PF SR-IOV, déverrouillage LUKS | VLAN de gestion hors bande dédié, paquets minimaux, SELinux *enforcing* | Une compromission d'une VM n'atteint ni les sockets de gestion hôte ni les autres VM |
| **VM plan de contrôle Olivares AI** | Exécute `olivares.service` (`:8443` HTTPS, `:8444` gRPC) et `/var/lib/olivares` | VF SR-IOV ou VLAN MACVTAP dédié, étiquette MCS sVirt, disque chiffré | Isole les clés de signature d'audit, le matériel TLS et le registre de gouvernance des charges d'inférence |
| **VM d'inférence locale dédiée (optionnel)** | Héberge des moteurs LLM/embeddings locaux sur GPU dédié | Groupe IOMMU exclusif `vfio-pci`, VLAN séparé, aucun accès aux clés Olivares AI | Les failles pilote GPU ou runtime restent confinées à l'invité d'inférence |
| **Stockage persistant** | Disques VM et `/var/lib/olivares` | LUKS2/dm-crypt côté hôte ou volumes `libvirt` chiffrés + LUKS invité | Protège les données au repos contre le vol physique ou la réutilisation de disques |

Pour les frontières de confiance globales, consultez le
[modèle de sécurité](/fr/explanation/security/security-model/) et le
[modèle de menaces](/fr/explanation/security/threat-model/).

## 2. Activer IOMMU et lier les GPU à `vfio-pci`

### Étape 1 : Activer IOMMU dans le noyau hôte

Modifiez `/etc/default/grub` et ajoutez à `GRUB_CMDLINE_LINUX` :

- **CPU Intel :** `intel_iommu=on iommu=pt`
- **CPU AMD :** `amd_iommu=on iommu=pt`

Régénérez GRUB puis redémarrez :

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### Étape 2 : Vérifier l'isolation des groupes IOMMU

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### Étape 3 : Lier le GPU à `vfio-pci`

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

sudo dracut --force
# Sous Ubuntu/Debian : sudo update-initramfs -u
```

Après redémarrage, vérifiez avec `lspci -nnk -d 10de:26b1` que `vfio-pci` est
utilisé, puis attachez le périphérique dans le XML `libvirt` :

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. Isoler le réseau invité avec SR-IOV et MACVTAP

Ne connectez jamais les invités Olivares AI au pont Linux dédié à l'accès SSH
ou IPMI de l'hyperviseur.

### Option A : Fonctions virtuelles SR-IOV (recommandé sur bare-metal)

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

```xml
<interface type='hostdev' managed='yes'>
  <source>
    <address type='pci' domain='0x0000' bus='0x18' slot='0x10' function='0x0'/>
  </source>
  <vlan>
    <tag id='210'/>
  </vlan>
</interface>
```

### Option B : MACVTAP en mode `private`

Si la carte réseau ne prend pas en charge SR-IOV, utilisez MACVTAP en mode
`private` sur une sous-interface VLAN dédiée (`ens1f0.210`) :

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

Configurez les règles pare-feu pour `:8443` (HTTPS) et `:8444` (gRPC) selon
[Installer sur votre réseau](/fr/how-to/install-on-your-network/).

## 4. Appliquer le confinement SELinux sVirt

Vérifiez `/etc/libvirt/qemu.conf` :

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

Assurez l'étiquetage dynamique dans le XML du domaine :

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

Contrôlez les étiquettes MCS actives via `ps -eZ | grep qemu-kvm` : chaque VM
doit s'exécuter sous `svirt_t` avec une paire `cX,cY` distincte.

## 5. Chiffrer le stockage invité avec LUKS et `qcow2`

Le répertoire `/var/lib/olivares` contient la base de données, la clé de
signature d'audit Ed25519 et le matériel TLS.

1. **Volume LUKS2 côté hôte ou image `qcow2` chiffrée :**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

2. **LUKS côté invité pour `/var/lib/olivares` :** Chiffrez le périphérique
   bloc dans la VM pour séparer administrateurs hyperviseur et opérateurs
   Olivares AI.
3. **Sauvegardes hors hôte :** Planifiez des exports réguliers `olivares dr
   backup` hors de l'hôte ; voir
   [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).

## 6. Déployer et durcir Olivares AI dans la VM invitée

1. Installez Olivares AI depuis le dépôt signé via
   [Installer depuis un paquet](/fr/how-to/install-from-packages/) ou
   [Auto-héberger Olivares AI](/fr/how-to/self-hosting/).
2. Conservez TLS activé par défaut, consommez le jeton de configuration unique
   et placez votre ingress TLS de confiance devant `:8443`.
3. Exigez TLS mutuel pour les collecteurs distants via `--grpc-client-ca` (Olivares AI Business) sur
   `:8444`.
4. Appliquez l'ensemble des contrôles décrits dans
   [Durcir un déploiement](/fr/how-to/security-hardening/).

## 7. Liste de vérification

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` confirme l'activation d'IOMMU sur l'hôte bare-metal.
- [ ] `lspci -nnk` confirme la liaison du GPU à `vfio-pci` dans un groupe IOMMU isolé.
- [ ] `ip link show ens1f0` confirme le VLAN, `spoofchk on` et `trust off` sur la VF d'Olivares AI.
- [ ] `ps -eZ | grep qemu` montre `svirt_t` avec catégories MCS uniques et `getenforce` retourne `Enforcing`.
- [ ] `cryptsetup status` / `qemu-img info` confirme le chiffrement actif du volume.
- [ ] `systemctl is-active olivares` retourne `active` dans la VM et le VLAN de gestion hyperviseur est inaccessible.

## 8. Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| Échec de démarrage VM `group N is not viable` | Un autre périphérique PCI partage le groupe IOMMU du GPU et reste lié à un pilote hôte | Déplacez le GPU vers un slot PCIe relié directement au CPU avec ACS ; évitez `pcie_acs_override` en production |
| Blocage du passthrough GPU au second démarrage | Le GPU ne prend pas en charge un PCIe FLR propre | Utilisez l'outil de réinitialisation éditeur ou redémarrez l'hôte avant réaffectation |
| Aucune connectivité réseau sur la VF SR-IOV | Le port trunk du commutateur omet le VLAN ou `spoofchk` rejette l'adresse MAC | Vérifiez le VLAN sur le commutateur amont et alignez la MAC invitée sur le XML `libvirt` |
| Refus d'accès disque `libvirt` avec AVC SELinux | L'image se trouve hors `/var/lib/libvirt/images` sans contexte `virt_image_t` | Déplacez l'image dans le pool standard ou appliquez `semanage fcontext` et `restorecon -Rv` |
| Échec du démarrage automatique d'une VM chiffrée | Phrase secrète LUKS ou `virsh secret` indisponible au boot | Vérifiez `virsh secret-list` et les droits `0600` (`root:root`), ou configurez Tang/Clevis |

## Guides associés

- [Durcir un déploiement](/fr/how-to/security-hardening/)
- [Auto-héberger Olivares AI](/fr/how-to/self-hosting/)
- [Installer depuis un paquet](/fr/how-to/install-from-packages/)
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)
- [Modèle de menaces](/fr/explanation/security/threat-model/)
