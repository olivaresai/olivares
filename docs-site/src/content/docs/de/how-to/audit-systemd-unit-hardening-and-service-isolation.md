---
title: "systemd-Unit-Härtung und Dienstisolation prüfen"
description: >-
  Prüfen und verifizieren Sie die Sicherheitsstellung der Olivares AI
  systemd-Unit, Capability-Bounding-Sets, Syscall-Filter und Linux-Confinement
  pro Sitzung.
---

:::note[Edition]
Dienstseitige `systemd`-Härtung und sitzungsbezogenes Linux-Kernel-Confinement (Landlock, seccomp, User-/Network-/Mount-/PID-/IPC-Namespaces sowie SELinux- oder AppArmor-Integration) gehören in **jeder Edition** (Olivares AI Community, Engineer und Business) zur Sicherheitsbasis.
:::

Bei der Installation von Olivares AI über `.deb`, `.rpm`, Arch-Pakete oder `install-service.sh --system` läuft der Server unter einer gehärteten `olivares.service`-Unit. Sicherheits- und Linux-Betriebsteams müssen diese Unit häufig gegen interne Baselines (`systemd-analyze security`) prüfen, begründen, warum einzelne Direktiven bewusst gesetzt sind, und das aktive Kernel-Confinement pro Sitzung auf dem Host nachweisen. Dieser Leitfaden liefert die exakten Prüfbefehle, eine Direktiven-Referenztabelle und sichere Drop-in-Muster.

## 1. Zwei Ebenen der Linux-Isolation

Olivares AI isoliert Workloads auf zwei getrennten Ebenen statt über eine einzige pauschale Unit-Sandbox:

1. **Die Dienstebene (`olivares.service`):** Begrenzt den langlebigen Engine-Prozess über ein eigenes Systemkonto `olivares`, eine restriktive Umask, minimale Capabilities, schreibgeschützte Betriebssystempfade, Namespace-Beschränkungen und einen nativen Syscall-Filter.
2. **Die Sitzungsebene (Kernel-Confinement):** Vor dem Start jedes Agenten-Tools, Ordner-Terminals, Git-Befehls oder stdio-MCP-Servers sperrt die Engine den Kindprozess in eigene Linux-User- und Network-Namespaces hinter einem sitzungsspezifischen Proxy ein, wendet eine Landlock-Dateisystem-Policy für den Sitzungsordner und das Tool-Home an und aktiviert einen seccomp-Filter gegen Host-Unix-Sockets und Namespace-Ausbrüche. Auf Servern mit zwei oder mehr Personen erhält jede Sitzung zusätzlich eigene PID- und IPC-Namespaces.

Schlägt die Einrichtung von Namespaces, seccomp oder Landlock fehl, verweigert die Engine den Start, bevor das Tool ausgeführt wird. Unter Alpine Linux laufen `.apk`-Pakete unter OpenRC statt `systemd`; dort greifen keine `systemd`-Direktiven, das Kernel-Confinement pro Sitzung bleibt jedoch aktiv.

## 2. Laufende Unit und Host-Status prüfen

Führen Sie diese rein lesenden Befehle auf dem Olivares AI-Host aus, um die wirksame Unit-Konfiguration, den `systemd`-Exposure-Score, die effektiven Eigenschaften und die Confinement-Diagnose zu erfassen:

```bash
# 1. Effektive Unit-Datei inklusive Drop-in-Overrides anzeigen
systemctl cat olivares.service

# 2. systemd-Exposure-Score und Einzelbewertungen ausgeben
systemd-analyze security olivares.service

# 3. Exakte wirksame Werte der Härtungsdirektiven abfragen
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Integrierte Host- und Confinement-Prüfung von Olivares AI ausführen
olivares doctor
```

Nutzen Sie `systemctl show` als maßgebliche Audit-Quelle: Der Befehl zeigt den effektiven Zustand aus Paket-Unit und lokalen Overrides unter `/etc/systemd/system/olivares.service.d/*.conf`.

## 3. Ausgelieferte `systemd`-Härtungsdirektiven verifizieren

Vergleichen Sie die Ausgabe von `systemctl show olivares.service` mit der ausgelieferten Baseline:

| Direktive | Ausgelieferter Wert | Sicherheitszweck |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | Führt die Engine unter einem dedizierten unprivilegierten Dienstkonto aus |
| `UMask` | `0027` | Verhindert weltlesbare Dateien aus dem Dienst |
| `NoNewPrivileges` | `true` | Blockiert Rechteausweitung über SUID/SGID-Binaries oder Datei-Capabilities |
| `RestrictSUIDSGID` | `true` | Verhindert das Anlegen von SUID- oder SGID-Dateien und -Verzeichnissen |
| `RestrictRealtime` | `true` | Sperrt Echtzeit-Scheduling-Klassen |
| `LockPersonality` | `true` | Verhindert Änderungen der Linux-Ausführungsdomäne |
| `ProtectSystem` | `full` | Bindet `/usr`, `/boot`, `/efi` und `/etc` schreibgeschützt ein, belässt aber gewählte Sitzungsordner erreichbar |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | Erstellt `/var/lib/olivares` mit restriktiven Rechten (`ReadWritePaths=/var/lib/olivares`) |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755` (Pakete) bzw. `0700` (Installer) | Flüchtiges `/run/olivares` für Sitzungs-Proxy-Sockets (`0700` je Proxy) sowie nicht-geheime `console.json` / `tls.crt` |
| `PrivateDevices` | `true` | Isoliert `/dev`, sodass physische Host-Geräte und `/dev/kmsg` unzugänglich bleiben |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | Gibt ausschließlich TUN lesen/schreiben (ohne `mknod`) für `pasta` oder `slirp4netns` frei |
| `ProtectClock` | `true` | Verhindert Änderungen an System- oder Hardwareuhr |
| `ProtectKernelModules` | `true` | Blockiert das Laden und Entladen von Kernelmodulen |
| `ProtectControlGroups` | `true` | Bindet `/sys/fs/cgroup` schreibgeschützt ein |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | Hält Kernel-BPF-, Debug- und Tracing-Dateisysteme schreibgeschützt |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | Erlaubt nur die für Sitzungen, Mount-Helfer und `pasta` nötigen Namespaces; sperrt alle übrigen |
| `SystemCallArchitectures` | `native` | Blockiert Syscalls fremder Architekturen |
| `SystemCallFilter` | `@system-service` + Landlock + benannte Helfer; `~@privileged @resources` | Erlaubt Landlock-Einrichtung und Namespace-lokale Aufrufe, sperrt privilegierte und Ressourcen-Syscalls |
| `SystemCallErrorNumber` | `EPERM` | Liefert `EPERM` statt Prozesse normaler Shells/Tools mit `SIGSYS` zu beenden |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | Erlaubt Ports unter 1024 (z. B. `443`); wird vor dem Start jedes Sitzungs-Tools abgelegt |

Vergewissern Sie sich, dass `CapabilityBoundingSet` ausschließlich `CAP_NET_BIND_SERVICE` enthält (bei einem Benutzerdienst ist es leer). Die Engine nutzt `CAP_NET_BIND_SERVICE` nur für ihre eigenen Listener und legt die Capability vor dem Start jedes Kindprozesses ab; zusammen mit `NoNewPrivileges=true` erhält kein Agenten-Tool, Terminal oder Git-Befehl Host-Capabilities.

## 4. Warum einzelne Kontrollen bewusst gelockert sind

Automatisierte Scanner wie `systemd-analyze security` melden mehrere Direktiven, die Olivares AI bewusst offen lässt. Dokumentieren Sie diese Ausnahmen zusammen mit den kompensierenden Kontrollen:

- **`ProtectHome=false` und `PrivateTmp=false`:** Betreiber registrieren Workspaces häufig unter `/home` oder nutzen gemeinsame temporäre Pfade. Eine pauschale Unit-Maskierung würde gewählte Ordner verbergen. Stattdessen erzwingt Olivares AI pro Sitzung eine **Landlock**-Policy, die Schreibzugriffe auf den Sitzungsordner, das Tool-Home und das temporäre Sitzungsverzeichnis beschränkt und `/var/lib/olivares`, `/etc/olivares` sowie die Zugangsdaten des Dienstkontos sperrt.
- **`MemoryDenyWriteExecute=false`:** Node.js- und V8-basierte Agenten-Tools sowie MCP-Server benötigen ausführbaren JIT-Speicher. `MemoryDenyWriteExecute=true` unterbricht JIT-Laufzeiten.
- **Kein `ProtectKernelTunables=` und kein `ProtectKernelLogs=`:** Beide Direktiven überlagern Einträge unter `/proc`. Der Linux-Kernel verweigert einer Sitzung das Mounten eines eigenen `/proc`, sobald Einträge im `/proc` des Elternprozesses überdeckt sind; auf Mehrbenutzer-Servern starten dann keine Sitzungen. Die Schutzfunktionen außerhalb von `/proc` bleiben explizit erhalten: `/sys/fs/bpf`, `/sys/kernel/debug` und `/sys/kernel/tracing` bleiben über `ReadOnlyPaths=` schreibgeschützt, `/dev/kmsg` fehlt unter `PrivateDevices=true`, und `syslog` ist im `SystemCallFilter` ausgeschlossen.
- **`BindPaths=-/dev/net/tun` mit `DeviceAllow=/dev/net/tun rw`:** Erforderlich, damit `pasta` oder `slirp4netns` einen User-Mode-Netzwerkstack im eigenen Network-Namespace der Sitzung bereitstellen können (z. B. für Git über SSH). Das Öffnen von `/dev/net/tun` verleiht keine Host-Netzwerkrechte, da die Engine auf dem Host kein `CAP_NET_ADMIN` besitzt.
- **Keine pauschale `RestrictAddressFamilies=`-Einschränkung für Sitzungen:** Statt legitime lokale/IPv4/IPv6-Listener der Engine zu stören, setzt der sitzungsbezogene seccomp-Filter die Socket-Beschränkungen durch und sperrt `AF_UNIX`-`socket`-Aufrufe (gegen `ssh-agent`, `gpg-agent`, Docker-Socket) sowie Nicht-IP-Socket-Familien, während anonyme `socketpair`-IPC zulässig bleibt.

## 5. Landlock, seccomp, SELinux und AppArmor pro Sitzung prüfen

Prüfen Sie nach der `systemd`-Unit die Kernel-Confinement-Ebenen für laufende Sitzungen:

### Landlock und seccomp

1. Prüfen Sie, ob der Kernel Landlock ABI 3 oder neuer (Linux 6.2+) bietet, sodass schreibgeschützte Workspace-Presets auch Dateikürzungen blockieren:

```bash
uname -r
olivares doctor
```

2. Bestätigen Sie die aktive Netzwerk- und seccomp-Grenze:
   - Jede native Sitzung und jedes Ordner-Terminal läuft hinter einem Sitzungs-Proxy, der Host-Loopback (`127.0.0.0/8`, `::1`), Link-Local (`169.254.0.0/16`, `fe80::/10`), Cloud-Metadaten (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `168.63.129.16`, `192.0.0.192`), Server-Schnittstellenadressen und Container-Bridges blockiert.
   - Der seccomp-Filter der Sitzung verweigert `AF_UNIX`-`socket`, `setns`, `unshare`, Namespace-`clone`/`clone3`, `ptrace`, `process_vm_readv`/`process_vm_writev`, `pidfd_getfd` und `io_uring`.

### SELinux (RHEL, Fedora, Rocky, AlmaLinux, openSUSE Leap)

Auf Systemen mit aktivem SELinux und dem Paket `olivares-selinux` prüfen Sie Modus, Modul und Prozessdomäne:

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

Bestätigen Sie, dass `getenforce` `Enforcing` ausgibt, `olivares` in den geladenen Modulen erscheint und der Hauptprozess in seiner eingeschränkten Domäne statt `unconfined_service_t` läuft.

### AppArmor (Debian 13, Ubuntu 24.04+)

Prüfen Sie auf AppArmor-Hosts den Profilstatus, insbesondere wenn unprivilegierte User-Namespaces eingeschränkt sind (z. B. bei Container-Deployments):

```bash
sudo aa-status | head -n 30
```

Für Docker- oder Compose-Deployments auf AppArmor-Hosts folgen Sie den seccomp- und AppArmor-Profilanweisungen unter [Docker-Deployment](/de/how-to/docker-deployment/).

## 6. Unit bei Bedarf per Drop-in weiter verschärfen

Wenn Ihr Server alle Workspaces in einem eigenen Verzeichnis außerhalb von `/home` und `/tmp` hält und keine JIT-basierten Node/V8-Tools nutzt, können Sie die Unit über ein Drop-in (`sudo systemctl edit olivares.service`) weiter verschärfen:

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

Validieren und aktivieren Sie das Override vor dem Neustart:

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

Setzen Sie auf Mehrbenutzer-Hosts niemals `ProtectKernelTunables=true` oder `ProtectKernelLogs=true`, und aktivieren Sie `MemoryDenyWriteExecute=true` nicht, wenn Operatoren Claude Code, Codex oder andere Node/V8-basierte Tools und MCP-Server nutzen.

## Weiterführend

- [Ein Deployment härten](/de/how-to/security-hardening/): sichere Defaults, administratives Step-up, mTLS für Remote-Collectors und Off-Box-Audit-Export.
- [Aus Paketen installieren](/de/how-to/install-from-packages/): `.deb`-, `.rpm`-, Arch- und Alpine-Paketdetails sowie SELinux-Policy-Verhalten.
- [Docker-Deployment](/de/how-to/docker-deployment/): Container-seccomp- und AppArmor-Profile für Sitzungs-Confinement.
- [Provider-Sitzungen betreiben](/de/how-to/operate-provider-sessions/): Landlock-ABI-Anforderungen und schreibgeschützte Workspace-Presets.
- [Sicherheitsmodell](/de/explanation/security/security-model/): Vertrauensgrenzen, Rechte-Trennung und kryptografische Audit-Ledger-Garantien.
