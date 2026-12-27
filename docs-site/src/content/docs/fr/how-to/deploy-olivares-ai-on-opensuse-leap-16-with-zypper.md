---
title: Déployer Olivares AI sur openSUSE Leap 16.0 avec Zypper
description: >-
  Installez Olivares AI sur openSUSE Leap 16.0 depuis le dépôt Zypper signé : vérifiez la
  clé, ouvrez le pare-feu, contrôlez le confinement, mettez à jour et désinstallez.
draft: false
---

Ce guide couvre le déploiement et l'exploitation d'Olivares AI en tant que service `systemd` durci sur **openSUSE Leap 16.0** depuis le dépôt signé `https://packages.olivares.ai`.

:::note[Système hôte qualifié et éditions]
Chaque version est installée avec `zypper` et démarrée sur **openSUSE Leap 16.0** avant sa publication. openSUSE Leap 16.1, openSUSE Tumbleweed et SUSE Linux Enterprise Server ne font pas partie de ce test. **Olivares AI Community** (gratuit, AGPL-3.0) s'installe sans licence et inclut les sessions confinées par l'OS, le journal d'audit signé Ed25519 et la sauvegarde/restauration. **Olivares AI Engineer** et **Olivares AI Business** s'activent avec une licence sur le même hôte : voir [Installer une licence](/fr/how-to/install-a-license/). Aucune édition ne limite le nombre d'utilisateurs.
:::

## 1. Vérifier et importer la clé OpenPGP du dépôt

Olivares AI publie un dépôt `rpm-md` signé sur `https://packages.olivares.ai` pour `x86_64` et `aarch64`. Avant de faire confiance au dépôt, téléchargez la clé OpenPGP, vérifiez son empreinte SHA-256 et son empreinte GPG, puis importez-la dans la base RPM. Exécutez les commandes dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`) :

```bash
# Vérifier la présence de curl et gpg2
sudo zypper --non-interactive install curl gpg2

# Télécharger la clé vers le chemin référencé par olivares.repo
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Vérifier la somme SHA-256 ; supprimer le fichier en cas d'écart
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# Confirmer l'empreinte OpenPGP : AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Importer la clé vérifiée dans la base RPM
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Comme le fichier de dépôt référence le fichier local `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` avec `gpgcheck=1` et `repo_gpgcheck=1`, les rafraîchissements ultérieurs ne téléchargent jamais silencieusement une clé de remplacement depuis le réseau.

## 2. Ajouter le dépôt Zypper et installer Olivares AI

Cette commande enregistre le fichier de dépôt dans `/etc/zypp/repos.d/`, rafraîchit les métadonnées, puis installe et démarre `olivares`. Elle reprend les étapes de la clé ci-dessus et fonctionne donc aussi seule :

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Sur les hôtes utilisant la politique SELinux targeted (par défaut sur openSUSE Leap 16.0), `olivares` installe automatiquement `olivares-selinux`. L'installation crée l'utilisateur et le groupe système non privilégiés `olivares` (`/usr/sbin/nologin`), `/var/lib/olivares` (`0750`), `/etc/olivares/olivares.env` (`config|noreplace`) et `/usr/lib/systemd/system/olivares.service`, puis active et démarre le service sur un hôte `systemd` actif.

### Solution de repli : installer des fichiers RPM vérifiés depuis GitHub Release

Si vous installez les fichiers téléchargés d'une release GitHub au lieu d'utiliser le dépôt Zypper, vérifiez-les d'abord : voir [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/). Comme la release signe `checksums.txt` plutôt que chaque `.rpm` individuellement, n'ajoutez `--allow-unsigned-rpm` qu'après réussite de la vérification cryptographique :

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

Remplacez `amd64` par `arm64` sur les hôtes ARM 64 bits.

## 3. Ouvrir les ports pare-feu et vérifier le confinement

Par défaut, Olivares AI écoute sur `:8443` (console HTTPS et API REST) et `:8444` (API gRPC, utilisée par les collecteurs). Le paquet fournit la définition de service `firewalld` `/usr/lib/firewalld/services/olivares.xml` sans ouvrir les ports automatiquement :

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Pour restreindre les écouteurs au loopback derrière votre propre proxy inverse, définissez `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` dans `/etc/olivares/olivares.env` et redémarrez le service.

### Vérifier le durcissement systemd, Landlock, SELinux et le montage scratch

Vérifiez l'état du service et exécutez `olivares doctor` en tant que root afin d'inspecter l'installation système :

```bash
sudo systemctl status olivares
sudo olivares doctor
```

Vérifiez que `/var/lib/olivares` n'est pas monté avec `noexec` (les connecteurs intégrés s'extraient par défaut dans `/var/lib/olivares/tmp`) :

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

Si `noexec` est présent, créez un répertoire exécutable appartenant à `olivares:olivares` (`0750`) et configurez `Environment=TMPDIR=...` et `ReadWritePaths=...` via `sudo systemctl edit olivares` plutôt que de modifier `/usr/lib/systemd/system/olivares.service`.

Principales couches de confinement OS actives sur openSUSE Leap 16.0 :

| Couche | Protection appliquée |
| --- | --- |
| Unité `systemd` | Exécutée en tant que `olivares` avec `NoNewPrivileges=true`, `ProtectSystem=full`, `PrivateDevices=true` (seul `/dev/net/tun` rétabli), `RestrictSUIDSGID=true`, `UMask=0027` et filtrage d'appels système `@system-service`. |
| SELinux (`olivares-selinux`) | Exécute le moteur dans son propre domaine (`olivares_t`), et les outils d'agent, les commandes et les terminaux dans des domaines confinés (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`). |
| Landlock | Ne laisse chaque session d'agent écrire que dans son dossier de session, son répertoire privé d'outil et son dossier temporaire ; bloque les fichiers propres au serveur dans `/var/lib/olivares` et `/etc/olivares`. |
| Espaces de noms réseau | Exécute chaque session dans son propre espace de noms réseau derrière le proxy de session, avec filtre de sockets ; bloque la boucle locale du serveur, ses propres adresses et le service de métadonnées cloud (`169.254.169.254`). |

## 4. Terminer la configuration initiale de l'administrateur

Sur les paquets `systemd`, le jeton de configuration à usage unique n'est jamais écrit dans le journal. Générez-le en tant que root dans votre terminal :

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

La commande affiche l'adresse de la page de configuration, qui contient déjà le jeton. Ouvrez cette adresse dans un navigateur et créez le compte administrateur initial. Vérifiez ensuite le journal d'audit signé :

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

Avec PostgreSQL ou plusieurs organisations, ajoutez `--tenant <tenant-id>`.

## 5. Mettre à jour et désinstaller

Sur un hôte géré par paquets, Zypper est propriétaire de `/usr/bin/olivares`. Exécuter `olivares upgrade` renvoie le code `2` plutôt que d'écraser des fichiers gérés par paquet, tandis que `olivares upgrade --check` affiche en toute sécurité les versions disponibles sans rien modifier.

Mettre à jour via Zypper :

```bash
# Vérifier les mises à jour disponibles sans modifier le disque
sudo olivares upgrade --check

# Rafraîchir les métadonnées du dépôt et mettre à jour avec Zypper
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` n'installe pas les paquets nouvellement recommandés. Si le convertisseur de documents hors ligne n'est pas encore installé, ajoutez-le une fois avec `sudo zypper install olivares-documents`.

Avant toute migration de schéma lors d'une mise à jour ou d'un changement d'édition, Olivares AI capture un instantané préalable dans `/var/lib/olivares/backups/pre-upgrade/` (conserve les 3 derniers instantanés réussis) et ne redémarre le service que s'il était actif. Si vous utilisez PostgreSQL au lieu de SQLite, vérifiez que `pg_dump` est installé et que `--admin-dsn=file:<path>` figure dans `OLIVARES_EXTRA_ARGS` dans `/etc/olivares/olivares.env` avant la mise à jour.

Avant de supprimer des paquets ou de migrer un hôte, effectuez une sauvegarde ([Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)) et examinez le plan de désinstallation :

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# La suppression par défaut préserve données et configuration :
sudo zypper remove olivares
```

Si vous avez modifié `/etc/olivares/olivares.env`, le fichier est conservé sous `/etc/olivares/olivares.env.rpmsave` ; une réinstallation du paquet le remet en place.

La suppression d'`olivares-selinux` retire proprement son module de politique et ses entrées SELinux locales tout en restaurant les étiquettes par défaut. Une mise à jour conserve le module, les entrées et les étiquettes.

## Voir aussi

- [Installer depuis un paquet](/fr/how-to/install-from-packages/)
- [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/)
- [Mettre à jour et revenir en arrière](/fr/how-to/upgrade-and-rollback/)
- [Durcir un déploiement](/fr/how-to/security-hardening/)
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)
- [Installer dans un environnement air-gapped](/fr/how-to/air-gap-install/)
