---
title: "Configurer l'isolation du service systemd et la journalisation structurée journald"
description: >-
  Guide d'entreprise pour durcir l'unité systemd d'Olivares AI à l'aide de
  drop-ins, de permissions à moindre privilège, d'isolation seccomp et d'espaces
  de noms, et de pipelines structurés UTC logfmt et JSON journald.
---

## Résumé exécutif

Sur les déploiements Linux packagés, Olivares AI s'exécute via l'unité systemd `olivares.service` sous le compte dédié `olivares` avec `NoNewPrivileges=true`, le jeu minimal de capacités `CAP_NET_BIND_SERVICE`, `ProtectSystem=full`, des restrictions d'espaces de noms (`user net mnt pid ipc uts`), un filtre seccomp avec `SystemCallErrorNumber=EPERM` et `UMask=0027`. Le moteur émet un format logfmt structuré unique en UTC (`time=…Z level=… msg=…`) piloté par `OLIVARES_LOG_LEVEL` sur stdout/stderr, capturé par `systemd-journald` pour l'interrogation JSON structurée (`journalctl -o json`) et le transfert SIEM. Utilisez des surcharges drop-in dans `/etc/systemd/system/olivares.service.d/` et `/etc/olivares/olivares.env` afin que les mises à jour de paquets n'écrasent jamais votre durcissement local.

## Architecture et prérequis

L'unité packagée sépare les fichiers immuables du système, la configuration opérateur, les sockets d'exécution et l'état persistant selon des frontières nettes :

| Chemin | Propriétaire / Mode | Rôle |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | Unité de base packagée par RPM/DEB ; ne jamais modifier directement |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | Surcharges drop-in locales appliquées au-dessus de l'unité de base |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | Fichier d'environnement `config\|noreplace` chargé via `EnvironmentFile=-/etc/olivares/olivares.env` |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares` contenant le store, la clé de signature d'audit et le matériel TLS |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares` publiant `console.json` et `tls.crt` non secrets ; les sockets proxy par session restent dans des sous-répertoires `0700` |

**Prérequis :**

- Une installation Linux packagée d'Olivares AI gérée par systemd (`systemctl status olivares`).
- Des privilèges `root` ou `sudo` sur l'hôte.
- `jq` installé si vous filtrez `journalctl -o json` localement.

## Étape 1 : Auditer la posture d'isolation systemd packagée

L'unité de base `olivares.service` embarque des directives de défense en profondeur calibrées pour le moteur et ses processus enfants de session confinés :

| Directive | Valeur packagée | Raison opérationnelle |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | Isole les fichiers du moteur des autres comptes locaux |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | Autorise l'écoute sur les ports inférieurs à 1024 (comme 443) ; retirée avant de lancer les enfants de session |
| `NoNewPrivileges=` | `true` | Empêche toute élévation de privilèges via binaires setuid/setgid ou capacités de fichiers |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | Maintient les répertoires OS en lecture seule tandis que le moteur applique des règles Landlock par dossier aux enfants de session et MCP |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | Masque les périphériques hôtes tout en autorisant `pasta` ou `slirp4netns` à attacher des piles réseau de session en espace utilisateur via `BindPaths=-/dev/net/tun` |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | Bloque toute altération d'horloge, de modules noyau et de cgroups ; `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` protège le noyau sans masquer `/proc` |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | Autorise uniquement les espaces de noms nécessaires à l'isolation des sessions et à `pasta` |
| `MemoryDenyWriteExecute=` | `false` | Nécessaire à l'exécution JIT Node/V8 dans les runtimes d'agents et MCP |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + appels Landlock/session / `EPERM` | Refuse les appels privilégiés avec `EPERM` au lieu de tuer les shells interactifs et outils |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | Laisse jusqu'à 89 secondes au moteur pour drainer les écouteurs, écrire le dernier point de contrôle d'audit, arrêter les sessions, vider les traces et fermer le store |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | Redémarre après un incident transitoire (5 tentatives en 120 secondes), mais s'arrête sur le code de sortie 15 (refus de configuration ou de store exigeant une action opérateur) |

:::note[Pourquoi `ProtectKernelTunables` et `ProtectKernelLogs` sont volontairement absents]
Ces deux directives montent des surcouches en lecture seule sur des entrées de `/proc`, ce qui empêche le noyau Linux d'accorder un `/proc` privé aux enfants de session confinés. L'unité packagée protège à la place les systèmes de fichiers noyau via `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, masque `/dev/kmsg` via `PrivateDevices=true` et filtre `syslog(2)` via seccomp.
:::

Inspectez l'unité effective et l'ensemble des drop-ins actifs avant toute modification :

```bash
systemctl cat olivares
```

## Étape 2 : Durcir `/etc/olivares/olivares.env` et les permissions de secrets

Générez ou mettez à jour `/etc/olivares/olivares.env` avec `sudo olivares setup` ou `sudo olivares config generate` au lieu d'y coller des identifiants en clair. Conservez les secrets dans des fichiers dédiés `0600` appartenant à `olivares:olivares` (ou `root:olivares` en `0640`) et référencez-les via `file:<chemin>` ou `store:<nom>`.

1. Verrouillez le propriétaire et les permissions de `/etc/olivares/olivares.env` :

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. Définissez explicitement le réseau, le proxy et le niveau de journalisation dans `/etc/olivares/olivares.env` :

   ```ini
   # Restreindre les écouteurs au loopback derrière un reverse proxy local,
   # ou fournir votre propre certificat et clé TLS.
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # Origine navigateur nue (scheme://host[:port], sans chemin ni requête).
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # CIDRs de proxy séparés par des virgules autorisés pour X-Forwarded-Host et X-Forwarded-Proto.
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # Niveau minimal de logs du moteur : debug, info (par défaut), warn ou error.
   OLIVARES_LOG_LEVEL=info
   ```

3. Vérifiez les permissions de votre clé privée TLS si vous fournissez vos propres certificats :

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## Étape 3 : Appliquer des surcharges drop-in spécifiques au site

Utilisez toujours `systemctl edit olivares` pour créer `/etc/systemd/system/olivares.service.d/override.conf`. Ne modifiez jamais `/usr/lib/systemd/system/olivares.service` directement.

```bash
sudo systemctl edit olivares
```

Ajoutez uniquement les directives requises par votre environnement, comme des chemins d'écriture d'espaces de travail supplémentaires, des limites de ressources et un réglage de limitation journald :

```ini
[Service]
# Autoriser l'écriture dans un répertoire d'espaces de travail supplémentaire hors de /var/lib/olivares.
ReadWritePaths=/srv/olivares-workspaces

# Borner les descripteurs de fichiers et processus pour un fonctionnement multi-tenant prévisible.
LimitNOFILE=65536
TasksMax=4096

# Éviter que journald ne supprime des rafales d'erreurs structurées lors d'incidents.
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[Ne jamais effacer `SystemCallErrorNumber=EPERM`]
Si une unité personnalisée ou un drop-in vide `SystemCallErrorNumber=` ou le bascule sur `SIGSYS`, les appels refusés comme `setfsuid` ferment immédiatement les shells de session interactifs. Conservez toujours `SystemCallErrorNumber=EPERM`.
:::

Rechargez systemd et redémarrez le service :

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

Si l'unité a atteint `StartLimitBurst=5` pendant la correction d'une erreur de configuration, réinitialisez d'abord le compteur d'échecs :

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## Étape 4 : Configurer journald persistant et les requêtes JSON structurées

Olivares AI écrit chaque entrée de log moteur dans un format logfmt unique en UTC (`time=2026-11-18T14:10:36.000Z level=INFO msg=…`) régi par `OLIVARES_LOG_LEVEL` (`debug`, `info`, `warn`, `error` ; `--quiet` impose `error` pour une exécution CLI donnée). Systemd capture stdout et stderr dans `systemd-journald` avec les métadonnées d'unité (`_SYSTEMD_UNIT`, `_PID`, `PRIORITY`, `__REALTIME_TIMESTAMP`), tandis que le moteur maintient également un tampon circulaire en mémoire de 2 000 lignes pour la console.

1. Activez le stockage persistant et borné dans `/etc/systemd/journald.conf.d/olivares.conf` :

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. Interrogez les logs lisibles en ISO-8601 UTC du moteur et de ses scopes de session transitoires :

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. Extrayez du JSON structuré depuis journald pour les pipelines SIEM ou un triage local avec `jq` :

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. Filtrez spécifiquement les événements `WARN` et `ERROR` :

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## Étape 5 : Vérifier l'isolation, l'état du service et la journalisation

Exécutez les vérifications suivantes après avoir appliqué des drop-ins ou ajusté journald :

```bash
# 1. Valider la syntaxe de l'unité et la fusion des drop-ins
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. Confirmer les propriétés actives de durcissement sur l'unité en cours d'exécution
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. Inspecter le statut sd_notify et les lignes logfmt récentes
systemctl status olivares --no-pager

# 4. Exécuter le diagnostic hôte intégré (vérifie unité, drop-ins, permissions et syscall errno)
sudo olivares doctor
```

Points attendus :

- `SystemCallErrorNumber=1` (`EPERM`)
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` renvoie le code `0` avec `service-unit`, `service-account`, `ownership` et `service-syscall-errno` à `pass`.

## Dépannage

| Symptôme | Diagnostic | Correctif |
|---|---|---|
| `olivares.service` cesse de redémarrer après un changement de configuration | `systemctl status olivares` indique `status=15` (`RestartPreventExitStatus=15`) ou `start-limit-hit` | Consultez `journalctl -u olivares -n 50 --no-pager`, corrigez la configuration ou le store, lancez `sudo systemctl reset-failed olivares`, puis `sudo systemctl start olivares` |
| Les terminaux de session interactifs se ferment aussitôt au démarrage | `sudo olivares doctor` signale `service-syscall-errno` ou `systemctl show olivares -p SystemCallErrorNumber` est vide | Restaurez `SystemCallErrorNumber=EPERM` dans votre drop-in ou supprimez les surcharges conflictuelles, puis exécutez `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| Le service refuse de démarrer après un rollback interrompu | `ExecCondition` a détecté `/var/lib/olivares-snapshots/rollback-in-progress` et ignoré le démarrage | Relancez la procédure de rollback jusqu'à la restauration complète du volume et la suppression du marqueur |
| `olivares doctor` émet un avertissement sur `service-overrides` | `/etc/systemd/system/olivares.service.d/agentops.conf` est présent suite à une disposition AgentOps native | Examinez le drop-in avec `systemctl cat olivares` pour vérifier `HOME` et `ReadWritePaths` ; les drop-ins édités manuellement sont préservés lors des mises à jour |
| `OLIVARES_LOG_LEVEL=debug` ne produit aucune ligne supplémentaire | Valeur mal orthographiée ou service non redémarré après modification de `/etc/olivares/olivares.env` | Définissez `OLIVARES_LOG_LEVEL=debug` (valeurs valides : `debug`, `info`, `warn`, `error`) et lancez `sudo systemctl restart olivares` |

## Notes de sécurité et de gouvernance

- **Visibilité du journal et jetons de premier démarrage :** Sur la plupart des distributions Linux, les membres des groupes `adm`, `wheel` ou `systemd-journal` peuvent lire le journal système. Olivares AI n'imprime donc jamais de jeton d'initialisation dans journald ; générez-le de manière interactive sur l'hôte via `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
- **Aucun secret en clair dans les fichiers d'environnement :** Gardez `OLIVARES_EXTRA_ARGS` et `/etc/olivares/olivares.env` exempts de mots de passe ou de jetons en ligne. Utilisez des références `file:<chemin>` ou `store:<nom>` afin que ni `systemctl show` ni les exports de diagnostic n'exposent de valeurs secrètes.
- **Points de contrôle d'audit propres :** Conservez `KillMode=mixed` et `TimeoutStopSec=90s` pour garantir que le moteur dispose du temps nécessaire à son point de contrôle final d'audit et à l'enregistrement d'arrêt des sessions avant `SIGKILL`.

## Foire aux questions (FAQ)

### `olivares serve` dispose-t-il d'une option `--log-format=json` ?

Non. Le moteur impose un format logfmt UTC unique (`time=…Z level=… msg=…`) pour `serve` et `quickstart` afin que les horodatages et noms de champs ne divergent jamais selon le mode. Utilisez `journalctl -u olivares -o json` (ou un collecteur SIEM journald tel que Fluent Bit, Vector ou rsyslog) pour consommer des enveloppes JSON structurées incluant les métadonnées systemd.

### Dois-je modifier directement `/usr/lib/systemd/system/olivares.service` ?

Non. Les mises à jour de paquets écrasent les fichiers sous `/usr/lib/systemd/system/`. Placez toutes vos personnalisations dans `/etc/systemd/system/olivares.service.d/override.conf` via `sudo systemctl edit olivares` et dans `/etc/olivares/olivares.env`.

### Comment recharger les certificats TLS sans couper les sessions actives ?

`olivares.service` définit `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`. Exécutez `sudo systemctl reload olivares` après avoir mis à jour les fichiers référencés par `--tls-cert` et `--tls-key`. Les changements de variables dans `/etc/olivares/olivares.env` (telles que `OLIVARES_PUBLIC_URL`, `OLIVARES_LOGIN_TRUSTED_PROXIES` ou `OLIVARES_LOG_LEVEL`) exigent un redémarrage complet via `sudo systemctl restart olivares`.
