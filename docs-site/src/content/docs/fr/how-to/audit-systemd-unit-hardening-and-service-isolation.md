---
title: "Auditer le durcissement de l'unité systemd et l'isolation"
description: >-
  Inspectez et vérifiez la posture de sécurité de l'unité systemd Olivares AI,
  ses capacités, ses filtres d'appels système et le confinement Linux par
  session.
---

:::note[Édition]
Le durcissement de service `systemd` et le confinement noyau Linux par session (Landlock, seccomp, espaces de noms user/net/mnt/pid/ipc et intégration SELinux ou AppArmor) font partie du socle de sécurité dans **toutes les éditions** (Olivares AI Community, Engineer et Business).
:::

Lorsque vous installez Olivares AI via `.deb`, `.rpm`, Arch ou `install-service.sh --system`, le serveur s'exécute sous une unité durcie `olivares.service`. Les équipes sécurité et opérations Linux doivent souvent auditer cette unité par rapport à leurs référentiels internes (`systemd-analyze security`), justifier les directives retenues et vérifier que le confinement noyau par session est bien actif sur l'hôte. Ce guide fournit les commandes exactes d'inspection, la table directive par directive et des modèles sûrs de surcharge drop-in.

## 1. Deux couches d'isolation Linux

Olivares AI isole les charges de travail sur deux couches distinctes plutôt que de s'appuyer sur un unique bac à sable global :

1. **La couche service (`olivares.service`) :** Confine le processus moteur sous un compte système dédié `olivares`, un umask strict, des capacités minimales, des chemins système en lecture seule, une restriction d'espaces de noms et un filtre d'appels système natif.
2. **La couche par session (confinement noyau) :** Avant de lancer un outil d'agent, un terminal de dossier, une commande Git ou un serveur MCP stdio, le moteur place le processus enfant dans ses propres espaces de noms user et réseau derrière un proxy par session, applique une politique Landlock limitée au dossier de session et au home de l'outil, et attache un filtre seccomp bloquant les sockets Unix de l'hôte et les évasions d'espace de noms. Sur un serveur accueillant deux personnes ou plus, chaque session reçoit également ses propres espaces de noms PID et IPC.

En cas d'échec de mise en place des espaces de noms, de seccomp ou de Landlock, le démarrage de la session est refusé avant l'exécution de l'outil. Sous Alpine Linux, les paquets `.apk` utilisent OpenRC au lieu de `systemd` : les directives d'unité `systemd` ne s'y appliquent pas, tandis que le confinement noyau par session reste actif.

## 2. Inspecter l'unité active et la posture de l'hôte

Exécutez ces commandes en lecture seule sur l'hôte Olivares AI pour relever l'unité effective, le score d'exposition `systemd`, les propriétés appliquées et le diagnostic de confinement :

```bash
# 1. Afficher l'unité effective et ses éventuels overrides drop-in
systemctl cat olivares.service

# 2. Évaluer le score d'exposition systemd et le détail par contrôle
systemd-analyze security olivares.service

# 3. Inspecter les valeurs effectives exactes des directives de durcissement
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Exécuter le diagnostic intégré d'hôte et de confinement
olivares doctor
```

Utilisez `systemctl show` comme source de vérité d'audit : la commande reflète l'unité empaquetée ainsi que toute surcharge locale dans `/etc/systemd/system/olivares.service.d/*.conf`.

## 3. Vérifier chaque directive `systemd` livrée

Comparez la sortie de `systemctl show olivares.service` avec la base livrée dans `olivares.service` :

| Directive | Valeur livrée | Objectif de sécurité |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | Exécute le moteur sous un compte de service dédié non privilégié |
| `UMask` | `0027` | Empêche la création de fichiers lisibles par tous |
| `NoNewPrivileges` | `true` | Bloque toute élévation via binaires SUID/SGID ou capacités de fichiers |
| `RestrictSUIDSGID` | `true` | Empêche la création de fichiers ou répertoires SUID/SGID |
| `RestrictRealtime` | `true` | Bloque les classes d'ordonnancement temps réel |
| `LockPersonality` | `true` | Empêche la modification du domaine d'exécution Linux |
| `ProtectSystem` | `full` | Monte `/usr`, `/boot`, `/efi` et `/etc` en lecture seule tout en laissant accessibles les dossiers choisis |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | Crée `/var/lib/olivares` avec des droits restreints (`ReadWritePaths=/var/lib/olivares`) |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755` (paquets) ou `0700` (installeur) | `/run/olivares` éphémère pour les sockets proxy par session (`0700` par proxy) et `console.json` / `tls.crt` non secrets |
| `PrivateDevices` | `true` | Isole `/dev` afin que les périphériques physiques et `/dev/kmsg` restent inaccessibles |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | Expose uniquement TUN en lecture/écriture (sans `mknod`) pour le routage `pasta` ou `slirp4netns` |
| `ProtectClock` | `true` | Empêche toute modification de l'horloge système ou matérielle |
| `ProtectKernelModules` | `true` | Bloque le chargement ou déchargement de modules noyau |
| `ProtectControlGroups` | `true` | Monte `/sys/fs/cgroup` en lecture seule |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | Maintient les systèmes de fichiers BPF, debug et tracing en lecture seule |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | N'autorise que les espaces de noms requis par les sessions, les helpers de montage et `pasta` ; refuse tous les autres |
| `SystemCallArchitectures` | `native` | Bloque les appels système d'architectures étrangères |
| `SystemCallFilter` | `@system-service` + Landlock + helpers nommés ; `~@privileged @resources` | Autorise Landlock et les appels locaux aux espaces de noms tout en bloquant les appels privilégiés et de ressources |
| `SystemCallErrorNumber` | `EPERM` | Renvoie `EPERM` sur les appels refusés au lieu de tuer les sous-processus ordinaires par `SIGSYS` |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | Autorise l'écoute sous le port 1024 (comme `443`) ; retirée avant de lancer tout outil ou shell de session |

Vérifiez que `CapabilityBoundingSet` ne contient que `CAP_NET_BIND_SERVICE` (et reste vide pour un service utilisateur). Le moteur ne conserve `CAP_NET_BIND_SERVICE` que pour ses propres listeners et l'efface avant de démarrer un processus enfant ; avec `NoNewPrivileges=true`, aucun outil d'agent, terminal ou commande Git ne reçoit de capacité hôte.

## 4. Pourquoi certains contrôles sont volontairement assouplis

Des analyseurs comme `systemd-analyze security` signalent plusieurs directives laissées ouvertes à dessein. Consignez ces exceptions avec leurs contrôles compensatoires :

- **`ProtectHome=false` et `PrivateTmp=false` :** Les opérateurs enregistrent souvent des espaces de travail sous `/home` ou utilisent des chemins temporaires partagés. Un masquage global cacherait ces dossiers. À la place, Olivares AI applique une politique **Landlock** par session avant d'exécuter chaque outil ou serveur MCP stdio, limitant les écritures au dossier de session, au home de l'outil et à son répertoire temporaire tout en bloquant `/var/lib/olivares`, `/etc/olivares` et les secrets du compte moteur.
- **`MemoryDenyWriteExecute=false` :** Les outils d'agent et serveurs MCP basés sur Node.js et V8 exigent des pages mémoire JIT exécutables. Activer `MemoryDenyWriteExecute=true` casse ces moteurs JIT.
- **Ni `ProtectKernelTunables=` ni `ProtectKernelLogs=` :** Ces deux directives montent des masques sur `/proc`. Sous Linux, le noyau refuse à une session de monter son propre `/proc` dès qu'une entrée du `/proc` parent est couverte, ce qui empêche le démarrage des sessions sur un serveur multi-utilisateurs. Leurs protections hors `/proc` sont conservées explicitement : `/sys/fs/bpf`, `/sys/kernel/debug` et `/sys/kernel/tracing` restent en lecture seule via `ReadOnlyPaths=`, `/dev/kmsg` est absent sous `PrivateDevices=true` et `syslog` est exclu de `SystemCallFilter`.
- **`BindPaths=-/dev/net/tun` avec `DeviceAllow=/dev/net/tun rw` :** Indispensable pour que `pasta` ou `slirp4netns` attachent une pile réseau en espace utilisateur dans l'espace de noms réseau de chaque session (par exemple Git sur SSH). Ouvrir `/dev/net/tun` ne confère aucun privilège réseau sur l'hôte car le moteur ne détient pas `CAP_NET_ADMIN` sur l'hôte.
- **Pas de restriction globale `RestrictAddressFamilies=` pour les sessions :** Plutôt que de perturber les listeners locaux/IPv4/IPv6 légitimes du moteur, les restrictions de sockets des sessions sont appliquées par session via le filtre seccomp, qui refuse la création de `socket` `AF_UNIX` (`ssh-agent`, `gpg-agent`, socket Docker) et les familles non-IP tout en autorisant `socketpair` anonyme pour l'IPC.

## 5. Vérifier Landlock, seccomp, SELinux et AppArmor par session

Après l'audit de l'unité `systemd`, vérifiez les couches de confinement noyau protégeant chaque session :

### Landlock et seccomp

1. Vérifiez que le noyau prend en charge Landlock ABI 3 ou supérieur (Linux 6.2+) afin que les profils d'espace de travail en lecture seule bloquent aussi la troncature de fichiers :

```bash
uname -r
olivares doctor
```

2. Confirmez que la frontière seccomp et réseau de session est active :
   - Chaque session native et terminal de dossier passe par un proxy par session qui bloque le loopback hôte (`127.0.0.0/8`, `::1`), les plages link-local (`169.254.0.0/16`, `fe80::/10`), les métadonnées cloud (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `168.63.129.16`, `192.0.0.192`), les adresses d'interface du serveur et les ponts de conteneurs.
   - Le filtre seccomp de session bloque la création de `socket` `AF_UNIX`, `setns`, `unshare`, `clone`/`clone3` d'espaces de noms, `ptrace`, `process_vm_readv`/`process_vm_writev`, `pidfd_getfd` et `io_uring`.

### SELinux (RHEL, Fedora, Rocky, AlmaLinux, openSUSE Leap)

Sur les distributions avec SELinux en mode enforcing et le paquet `olivares-selinux`, vérifiez le module de politique et le domaine actif :

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

Confirmez que `getenforce` renvoie `Enforcing`, que `olivares` figure parmi les modules chargés et que le processus principal s'exécute dans son domaine confiné plutôt que `unconfined_service_t`.

### AppArmor (Debian 13, Ubuntu 24.04+)

Sur les hôtes AppArmor en mode enforcing, vérifiez le statut AppArmor et la présence des profils d'espaces de noms utilisateur pour les déploiements conteneurisés (Debian 13 et Ubuntu 24.04+ restreignent par défaut les espaces de noms utilisateur non privilégiés) :

```bash
sudo aa-status | head -n 30
```

Pour les déploiements Docker ou Compose sur hôte AppArmor, suivez les instructions de profils seccomp et AppArmor dans [déploiement Docker](/fr/how-to/docker-deployment/).

## 6. Durcir l'unité avec une surcharge drop-in

Si votre serveur regroupe tous les espaces de travail sous un répertoire dédié hors de `/home` et `/tmp`, et que vous n'exécutez pas d'outils Node/V8 à JIT, vous pouvez renforcer l'unité via un drop-in (`sudo systemctl edit olivares.service`) :

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

Validez et appliquez la surcharge avant de redémarrer :

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

N'ajoutez ni `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` sur un hôte multi-utilisateurs, et n'activez pas `MemoryDenyWriteExecute=true` si vos opérateurs utilisent Claude Code, Codex ou d'autres outils et serveurs MCP basés sur Node/V8.

## Voir aussi

- [Durcir un déploiement](/fr/how-to/security-hardening/) : valeurs sûres par défaut, step-up administratif, mTLS pour collecteurs distants et export d'audit hors serveur.
- [Installer depuis les paquets](/fr/how-to/install-from-packages/) : détails des paquets `.deb`, `.rpm`, Arch et Alpine et comportement SELinux.
- [Déploiement Docker](/fr/how-to/docker-deployment/) : profils seccomp et AppArmor en conteneur pour le confinement des sessions.
- [Exploiter les sessions de fournisseurs](/fr/how-to/operate-provider-sessions/) : prérequis Landlock ABI et profils d'espace de travail en lecture seule.
- [Modèle de sécurité](/fr/explanation/security/security-model/) : frontières de confiance, séparation des privilèges et garanties cryptographiques du journal d'audit.
