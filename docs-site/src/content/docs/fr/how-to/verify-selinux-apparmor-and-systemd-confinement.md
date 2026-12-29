---
title: "Vérifier le confinement SELinux, AppArmor et systemd"
description: >-
  Vérifier le mode Enforcing de SELinux et les domaines de politique targeted,
  les profils AppArmor pour les espaces de noms utilisateur sous Ubuntu, les
  directives de durcissement systemd et les limites non-root du système de
  fichiers pour les installations Linux par paquet d'Olivares AI.
---

**Édition :** Le compte de service non-root `olivares` empaqueté, l'unité systemd durcie `olivares.service`, le paquet de politique SELinux targeted `olivares-selinux` (module `olivares`), le profil AppArmor `olivares-engine` pour les espaces de noms utilisateur sous Ubuntu, le confinement par session via Landlock et espaces de noms Linux ainsi que les vérifications de `olivares doctor` sont inclus dans **Olivares AI Community** et dans chaque édition supérieure. **Olivares AI Engineer** et **Olivares AI Business** conservent le même modèle de confinement hôte Linux tout en ajoutant des capacités gérées d'exécution, de gouvernance et de conformité (Business ajoute les artefacts de conteneur FIPS/STIG, l'export d'audit SIEM/WORM et l'export de posture). **Olivares AI Enterprise** (contrat) couvre les miroirs hors ligne air-gap, plusieurs entités juridiques et plusieurs instances actives. Sur l'appliance Olivares AI Server, `olivares-appliance-selinux` (module `olivares_appliance`) accompagne `olivares-selinux` pour confiner les services et ports propres à l'appliance.

## Comment Olivares AI sépare l'observation du confinement de l'application deny-closed

Vérifier le confinement d'un hôte Linux suppose de distinguer ce que l'opérateur *inspecte* hors bande de ce que le noyau et le moteur *imposent* lorsqu'une limite est franchie :

- **Observation hors bande :** Exécuter `sudo olivares doctor`, `systemctl show olivares`, `ps -eZ`, `semodule -lfull`, `getsebool`, `aa-status`, `stat` et `ausearch -m AVC` inspecte l'état du confinement, les contextes SELinux, les profils AppArmor, les propriétés systemd et les refus du noyau sans modifier le trafic des agents ni de la console.
- **Application deny-closed :** Avec SELinux en mode `Enforcing`, le moteur (`olivares_t`) et ses domaines enfants (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`, `olivares_container_hook_t`, `olivares_container_relay_t`) sont restreints par le contrôle d'accès obligatoire du noyau (avec séparation MCS pour `olivares_tool_t` et `olivares_cmd_t`). Avant de lancer un outil d'agent ou un serveur MCP stdio, le moteur retire `CAP_NET_BIND_SERVICE` et applique Landlock ainsi que des espaces de noms Linux par session ; sur un noyau dépourvu de Landlock (ou des espaces de noms requis), le démarrage de session **refuse par défaut (deny-closed)** plutôt que de s'exécuter sans confinement. De même, les hooks adossés au moteur (tels que les hooks Claude Code) refusent par défaut lorsque le moteur est injoignable.

## Limites par édition

| Capacité | Community | Engineer | Business | Enterprise (contrat) |
|---|---|---|---|---|
| Compte non-root `olivares`, unité `olivares.service` durcie, politique SELinux `olivares-selinux`, profil AppArmor `olivares-engine`, Landlock + espaces de noms par session, contrôles `sudo olivares doctor` | Oui | Oui | Oui | Oui |
| Vues locales de traces et métriques, liaison de secrets MCP gérés, attributions de secrets de session par personne | Non | Oui | Oui | Oui |
| Artefacts de conteneur FIPS/STIG, harnais OpenSCAP, export d'audit SIEM/WORM, export de posture | Non | Non | Oui | Oui |
| Miroirs hors ligne air-gap, plusieurs entités juridiques, plusieurs instances actives | Non | Non | Non | Oui |

## Couches de confinement Linux en un coup d'œil

| Couche | Artefact ou unité empaquetée | Limite imposée | Portée de distribution |
|---|---|---|---|
| **Politique SELinux targeted** | `olivares-selinux` (module CIL `olivares`, priorité 200) | Confine `/usr/bin/olivares` (`olivares_exec_t` → `olivares_t`), les outils d'agent (`olivares_tool_t`), les commandes (`olivares_cmd_t`), les terminaux (`olivares_terminal_t`) et les chemins de données (`/var/lib/olivares`, `/etc/olivares`, `/run/olivares`) | Famille RHEL, Fedora, AlmaLinux, openSUSE Leap |
| **Profil AppArmor** | `/etc/apparmor.d/usr.bin.olivares` (`packaging/apparmor/olivares-engine.conf`) | Autorise `userns` pour `/usr/bin/olivares` sur les hôtes restreignant les espaces de noms utilisateur non privilégiés, sans accorder de capacités hôte | Hôtes Ubuntu / Debian avec restriction AppArmor `userns` |
| **Profil du convertisseur de documents** | `/etc/apparmor.d/olivares-documents` (paquet `olivares-documents`) ; `olivares_documents_t` dans la politique SELinux | Limite le convertisseur de documents à la lecture de son propre Python, des bibliothèques système et des polices : ni écriture, ni réseau, ni autre programme, ni répertoire personnel, ni données du serveur | Hôtes Ubuntu / Debian avec AppArmor ; hôtes SELinux |
| **Durcissement de l'unité systemd** | `/usr/lib/systemd/system/olivares.service` | Non-root `olivares:olivares`, `NoNewPrivileges=true`, uniquement `CAP_NET_BIND_SERVICE` (retirée aux processus enfants), `ProtectSystem=full`, `PrivateDevices=true` + `/dev/net/tun`, `RestrictNamespaces`, filtre d'appels système `@system-service` avec `SystemCallErrorNumber=EPERM`, `UMask=0027` | Hôtes `.deb` et `.rpm` sous systemd |
| **Landlock et espaces de noms par session** | Appliqué dans le processus avant `exec` d'outil/MCP | Limite les écritures de chaque session à son workspace, son tool home et son répertoire temporaire ; isole les espaces de noms user, net, mnt, pid et ipc ; bloque les fichiers cœur de `/var/lib/olivares` et `/etc/olivares` | Tous les hôtes Linux avec noyau compatible Landlock |
| **Garde non-root du système de fichiers** | Scripts post-installation (`postinstall.sh`) | `/var/lib/olivares` appartient à `olivares:olivares` (`0750`), `/etc/olivares/olivares.env` à `root:olivares` (`0640`), `/var/lib/olivares-package` à `root` | Paquets `.deb`, `.rpm` et `.apk` (OpenRC) |

:::note[Alpine Linux et OpenRC]
Le paquet `.apk` s'exécute sous OpenRC avec le compte non privilégié `olivares` et préserve la garde du système de fichiers (`/var/lib/olivares`, `/etc/olivares/olivares.env`, `/var/log/olivares.log`), mais les directives de bac à sable systemd ne s'appliquent pas sous OpenRC.
:::

## Prérequis

- Un hôte Linux avec Olivares AI installé depuis les paquets officiels `.rpm`, `.deb` ou `.apk` (voir [Installer depuis les paquets Linux](/fr/how-to/install-from-packages/)).
- Des privilèges root ou `sudo` pour inspecter les unités système, le magasin de politiques SELinux, l'état AppArmor et la propriété de `/var/lib/olivares`.
- Sur les hôtes SELinux targeted : `policycoreutils`, `policycoreutils-python-utils`, `container-selinux`, `passt-selinux` et `olivares-selinux` installés.

## Étape 1 : Exécuter `olivares doctor` en tant que root

Sur une installation par paquet, lancez toujours `olivares doctor` avec `sudo` afin d'inspecter l'installation système (`/var/lib/olivares`, `/usr/lib/systemd/system/olivares.service`, l'état SELinux et le pare-feu hôte) plutôt que votre répertoire personnel :

```bash
sudo olivares doctor
```

Examinez les contrôles de confinement dans la sortie :

| Contrôle doctor | Ce qu'il vérifie |
|---|---|
| `selinux-confinement` | Si le processus moteur en cours d'exécution est confiné dans `olivares_t` sur un hôte SELinux |
| `selinux-policy` | Si le module de politique `olivares-selinux` installé est chargé et à jour |
| `selinux-tool-home-check` | Si les répertoires tool-home portent les étiquettes attendues `olivares_tool_home_t` / `olivares_tool_homes_t` |
| `selinux-named-homes` | Si les répertoires personnels par personne sous `/var/lib/olivares` sont étiquetés pour SELinux |
| `session-confinement` | Si Landlock et les espaces de noms Linux requis sont disponibles pour démarrer des sessions |
| `document-converter-confinement` | Si le convertisseur de documents s'exécute sous son profil AppArmor ou dans son domaine SELinux ; à défaut, le contrôle avertit et la conversion continue de fonctionner |
| `service-unit` / `service-overrides` | Si `olivares.service` est actif et si des drop-ins modifient le confinement |
| `service-syscall-errno` | Si `SystemCallErrorNumber=EPERM` est préservé afin que les appels filtrés renvoient `EPERM` au lieu de tuer les shells |
| `service-account` / `ownership` / `data-directory` | Si `olivares:olivares` existe et possède `/var/lib/olivares` avec des permissions sûres |

## Étape 2 : Vérifier le mode Enforcing SELinux, les domaines, booléens et étiquettes

Sur les hôtes RHEL, AlmaLinux, Fedora ou openSUSE Leap avec la politique SELinux targeted :

1. **Confirmer que SELinux est en `Enforcing` et que le module `olivares` est chargé :**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` doit retourner `Enforcing` et `semodule -lfull` doit lister le module `olivares` (priorité `200`, installé en CIL depuis `/usr/share/selinux/packages/targeted/olivares.cil.bz2`). Sur une appliance Olivares AI Server, `olivares_appliance` apparaît également.

2. **Vérifier le domaine du moteur et les contextes de fichiers :**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   Contextes attendus :
   - Processus moteur actif : `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares` : `olivares_exec_t`
   - `/etc/olivares` : `olivares_etc_t` (`/etc/olivares/trust` en `olivares_trust_t` et `/etc/olivares/netfolders` en `olivares_netfolder_cred_t`)
   - `/var/lib/olivares` : `olivares_var_lib_t` (`/var/lib/olivares/workspaces` et `session-workspaces` en `olivares_workspace_t`, `/var/lib/olivares/tools` en `olivares_tool_exec_t`, `/var/lib/olivares/backups` en `olivares_backups_t`)
   - `/run/olivares` : `olivares_engine_tmp_t`

3. **Vérifier les booléens SELinux d'Olivares :**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   Sur les installations RPM autonomes, `olivares_engine_bind_http` et `olivares_engine_connect_local_models` sont à `on` par défaut (pour écouter sur `8443` et joindre les moteurs de modèles locaux sur `1234`, `8000`, `8080` sans modifier les ports de la politique de base), tandis que `olivares_operate_runtime` est à `off`. Sur l'appliance Olivares AI Server, `olivares-appliance-selinux` attribue des types de ports dédiés et passe les deux premiers booléens à `off`.

4. **Auditer les refus AVC récents :**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## Étape 3 : Vérifier le profil AppArmor d'espaces de noms utilisateur sous Ubuntu et Debian

Ubuntu 24.04+ et les noyaux Debian durcis restreignent les espaces de noms utilisateur non privilégiés (`kernel.apparmor_restrict_unprivileged_userns=1`). Le paquet `.deb` fournit le profil AppArmor `olivares-engine` (`abi <abi/4.0>`) pour `/usr/bin/olivares`, qui autorise `userns` pour les bacs à sable de session sans accorder de capacités hôte ni affaiblir le sysctl global.

1. **Vérifier le sysctl et le profil AppArmor chargé :**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **Confirmer l'attachement de `/usr/bin/olivares` à `olivares-engine` :**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   La sortie doit indiquer `olivares-engine (unconfined)` (`flags=(unconfined)` autorise uniquement `userns` tandis que systemd, Landlock et les espaces de noms assurent le confinement). Les règles locales doivent être placées dans `/etc/apparmor.d/local/usr.bin.olivares` pour survivre aux mises à jour.

## Étape 4 : Vérifier les directives de durcissement systemd

Inspectez les propriétés effectives de `olivares.service` :

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

Vérifiez que les paramètres clés correspondent à l'unité empaquetée :

- `User=olivares`, `Group=olivares`, `NoNewPrivileges=yes`, `UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` et `AmbientCapabilities=cap_net_bind_service` (permet d'écouter sous 1024, par ex. `443` via `olivares port set 443` ; le moteur retire cette capacité avant de lancer tout processus enfant)
- `ProtectSystem=full`, `PrivateDevices=yes` avec `DeviceAllow=/dev/net/tun rw` (requis par `pasta`/`slirp4netns` pour les espaces de noms réseau des sessions)
- `ProtectClock=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`, `RestrictRealtime=yes`, `LockPersonality=yes`, `SystemCallArchitectures=native`, `SystemCallErrorNumber=EPERM`

:::caution[Ne pas ajouter `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` par drop-in]
Ces deux directives montent des surcouches sur `/proc`. Lorsqu'une entrée du `/proc` du moteur est masquée, le noyau Linux refuse de monter un `/proc` privé dans les espaces de noms de session sur un serveur multi-utilisateurs, bloquant le démarrage des sessions. L'unité empaquetée protège déjà `/sys/fs/bpf`, `/sys/kernel/debug` et `/sys/kernel/tracing` via `ReadOnlyPaths=`, masque `/dev/kmsg` via `PrivateDevices=true` et bloque `syslog` via `SystemCallFilter=`. De même, `ProtectHome=false`, `PrivateTmp=false` et `MemoryDenyWriteExecute=false` sont intentionnels pour permettre les dossiers choisis et les moteurs JIT Node/V8 tout en appliquant Landlock par session.
:::

Pour consulter le score global d'exposition systemd :

```bash
systemd-analyze security olivares
```

## Étape 5 : Vérifier les limites non-root et la garde du système de fichiers

Contrôlez la propriété et les permissions des répertoires et fichiers empaquetés :

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

Posture attendue :

| Chemin | Mode attendu | Propriétaire:groupe | Rôle |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | Répertoire de données du moteur (base, clés, workspaces) ; les scripts root du paquet n'y exécutent jamais de `chown`/`chmod` récursif |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | Variables d'environnement (`OLIVARES_EXTRA_ARGS`, chemins TLS) ; lisible par le moteur, modifiable uniquement par `root` |
| `/run/olivares` | `755` | `olivares:olivares` | Répertoire d'exécution créé par systemd ; contient `console.json` et `tls.crt` (non secrets) pour `olivares login`, chaque proxy de session utilisant un sous-répertoire `0700` |
| `/var/lib/olivares-package` | `755` ou `700` | `root:root` | État de paquet appartenant à root, séparé de la garde du compte de service |

Confirmez que le compte de service n'a aucun shell de connexion interactif :

```bash
getent passwd olivares
```

## Dépannage opérationnel

| Symptôme | Cause | Action |
|---|---|---|
| `olivares doctor` échoue sur `selinux-confinement` ou `ps -eZ` affiche `unconfined_service_t` | `olivares-selinux` n'est pas installé ou `/usr/bin/olivares` a perdu l'étiquette `olivares_exec_t` | Installer `olivares-selinux`, exécuter `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` et redémarrer `olivares`. |
| Les sessions échouent sous Ubuntu 24.04+ avec `EPERM` lors de la création d'espaces de noms utilisateur | `kernel.apparmor_restrict_unprivileged_userns=1` est actif et le profil `olivares-engine` n'est pas chargé | Recharger le profil avec `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` et redémarrer `olivares`. |
| Les sessions ne démarrent plus après l'ajout d'un drop-in systemd | Le drop-in active `ProtectKernelTunables=true`, `ProtectKernelLogs=true` ou `ProtectSystem=strict` sans `ReadWritePaths=` | Inspecter avec `systemctl cat olivares`, retirer la directive incompatible sur `/proc`, exécuter `sudo systemctl daemon-reload` et redémarrer `olivares`. |
| Les terminaux interactifs ou outils se ferment immédiatement avec `SIGSYS` | Un drop-in a retiré `SystemCallErrorNumber=EPERM` ou restreint `SystemCallFilter=` | Rétablir `SystemCallErrorNumber=EPERM` et vérifier que `sudo olivares doctor` valide `service-syscall-errno`. |
| `olivares doctor` signale un échec `session-confinement` lié à Landlock | Le noyau hôte ne supporte pas Landlock ou Landlock est désactivé au démarrage | Activer `landlock` dans la liste LSM du noyau (`lsm=...,landlock`) ou migrer vers un noyau compatible ; Olivares AI refuse le démarrage en mode deny-closed plutôt que sans confinement. |
| Le service ne démarre plus après modification manuelle de `/etc/olivares/olivares.env` | Les permissions ou le groupe empêchent `olivares` de lire le fichier | Exécuter `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` puis `sudo restorecon /etc/olivares/olivares.env`. |

## Pages connexes

- [Installer depuis les paquets Linux](/fr/how-to/install-from-packages/)
- [Changer le port et le certificat TLS](/fr/how-to/change-port-and-certificate/)
- [Guide d'auto-hébergement](/fr/how-to/self-hosting/)
- [Modèle de sécurité](/fr/explanation/security/security-model/)
- [Modèle de menaces](/fr/explanation/security/threat-model/)
- [Référence de configuration](/fr/reference/configuration/)
- [Référence CLI](/fr/reference/cli/)
