---
title: "Confiner les agents de code avec les namespaces Linux"
description: >-
  Comment Olivares AI isole chaque session d'agent de code grâce aux namespaces
  Linux utilisateur, montage et réseau, à Landlock, seccomp-BPF,
  pasta/slirp4netns, SELinux et AppArmor.
---

L'exécution d'outils de code autonomes sur un hôte Linux partagé exige des
frontières système strictes entre les sessions, les utilisateurs et le moteur
hôte. **Olivares AI Community** inclut par défaut le confinement complet par le
système d'exploitation pour chaque session : chaque utilisateur conserve un
répertoire privé et les sessions sont isolées de l'hôte et des autres
utilisateurs.

## Couches de confinement par session

Chaque session Linux lancée par Olivares AI passe par un assistant de
confinement dédié qui empile plusieurs primitives d'isolation du noyau :

| Couche | Mécanisme | Ce qui est bloqué |
|---|---|---|
| **Namespaces utilisateur et montage** | Nouveaux namespaces utilisateur et montage par session | Isole la visibilité du système de fichiers et le mappage UID/GID de l'hôte et des autres sessions. |
| **Landlock LSM** | Jeu de règles Landlock du noyau (Linux 5.13+) | Restreint l'accès aux fichiers aux droits explicites `ReadOnly`, `ReadWrite`, `Protect`, `Sealed` et `NoDelete` (avec exceptions `KeepWritable` comme le renommage des fichiers de verrou `.git`). |
| **Capacités et `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` et suppression des capacités | Empêche l'élévation de privilèges via des binaires setuid ou des capacités Linux résiduelles. |
| **Seccomp-BPF** | Filtre d'appels système sur `amd64` et `arm64` | Bloque `setns`, `unshare`, `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd`, `io_uring_*`, `clone3`, les appels ABI x32 et les paires de sockets datagrammes `AF_UNIX` non connectées. |
| **Namespace réseau** | Netns isolé avec adressage link-local `169.254.1.0/24` | Isole les sockets de session du bouclage hôte (`127.0.0.1`), des métadonnées cloud (`169.254.169.254`) et de `10.0.2.0/24`. |

## Routage réseau avec `pasta` (`passt`) et `slirp4netns`

Pour les sessions disposant d'un accès réseau, le moteur attache une pile
réseau en espace utilisateur sur `/dev/net/tun` dans le namespace réseau de la
session :

- **`pasta` (fourni par `passt`)** est utilisé en priorité lorsqu'il est
  installé, lancé avec `--no-map-gw` et sans redirection de ports entrants
  (`-T`/`-U`).
- **`slirp4netns`** sert de solution de repli si `pasta` est absent, lancé avec
  `--disable-host-loopback`.

Le bouclage de l'hôte n'étant jamais mappé dans le namespace de session, un
agent ne peut pas joindre directement les bases locales ni les écouteurs
internes du moteur. Les requêtes DNS vers `169.254.1.3` sont relayées vers le
résolveur de l'hôte, tandis que le trafic HTTP(S) passe par le proxy de sortie
de session afin de garder les clés fournisseur sur le serveur. En mode hors
ligne, la session conserve un namespace réseau vide sans route externe.

## SELinux sur EL 10, Fedora et openSUSE

Sur les distributions RPM exécutant SELinux en mode `targeted` enforcing, le
paquet `olivares-selinux` installe le module `olivares` (priorité 200) aux
côtés de `container-selinux` et `passt-selinux` :

- Confine le moteur Olivares AI, les assistants de session, les terminaux, les
  outils d'IA et les répertoires de données dans des domaines dédiés sans
  réétiqueter les autres services de l'hôte.
- S'appuie sur `passt-selinux` (`pasta_t`) afin que `pasta` puisse attacher le
  réseau en espace utilisateur aux namespaces de session en mode enforcing.
- Expose les booléens `olivares_engine_bind_http` (port `8443`) et
  `olivares_engine_connect_local_models` (ports `1234`, `8000`, `8080`),
  activés par défaut.

Vérifiez l'état SELinux sur l'hôte :

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## AppArmor sur Ubuntu 24.04+ et Debian 13+

Ubuntu 24.04+ et les noyaux Debian récents restreignent par défaut les
namespaces utilisateur non privilégiés. Olivares AI fournit un profil AppArmor
(`olivares-engine` pour `/usr/bin/olivares`) accordant `userns` au bac à sable
de session du moteur tout en conservant intacte la restriction globale de
l'hôte.

Vérifiez que le profil est chargé :

```bash
sudo aa-status | grep olivares-engine
```

## Vérifier les prérequis de l'hôte

1. **Landlock du noyau :** Linux 5.13 ou supérieur avec `landlock` activé dans
   la liste LSM du noyau.
2. **Périphérique TUN :** présence de `/dev/net/tun` (et transmission via
   `--device /dev/net/tun` si le moteur tourne en conteneur).
3. **Pile réseau en espace utilisateur :** installer `passt` (fournissant
   `pasta`) ou `slirp4netns`.
4. **Contrôle d'accès obligatoire :** conserver SELinux en `Enforcing` sur EL
   10 / Fedora / openSUSE, ou garder actif le profil AppArmor
   `olivares-engine` sur Ubuntu 24.04+ / Debian 13+.

## Voir aussi

- [Durcir un déploiement](/fr/how-to/security-hardening/) : valeurs par défaut
  sûres et portes d'approbation.
- [Modèle de menace](/fr/explanation/security/threat-model/) : actifs,
  frontières de confiance et niveaux de couverture.
