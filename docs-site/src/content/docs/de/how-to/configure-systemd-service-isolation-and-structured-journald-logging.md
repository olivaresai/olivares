---
title: "Systemd-Dienstisolation und strukturiertes journald-Logging konfigurieren"
description: >-
  Enterprise-Leitfaden zum Härten der Olivares-AI-Systemd-Unit mit Drop-in-Overrides,
  Least-Privilege-Dateiberechtigungen, Seccomp- und Namespace-Isolation sowie
  strukturierten UTC-Logfmt- und journald-JSON-Pipelines.
---

## Zusammenfassung

Auf paketierten Linux-Systemen läuft Olivares AI als systemd-Unit `olivares.service` unter dem dedizierten Dienstkonto `olivares` mit `NoNewPrivileges=true`, einer minimalen `CAP_NET_BIND_SERVICE`-Capability, `ProtectSystem=full`, Namespace-Beschränkungen (`user net mnt pid ipc uts`), einem Seccomp-Filter mit `SystemCallErrorNumber=EPERM` und `UMask=0027`. Die Engine gibt ein einheitliches, strukturiertes UTC-Logfmt-Format (`time=…Z level=… msg=…`) auf stdout/stderr aus, das über `OLIVARES_LOG_LEVEL` gesteuert und von `systemd-journald` für strukturierte JSON-Abfragen (`journalctl -o json`) sowie SIEM-Weiterleitung erfasst wird. Verwenden Sie Drop-in-Overrides unter `/etc/systemd/system/olivares.service.d/` und `/etc/olivares/olivares.env`, damit Paket-Upgrades Ihre Standort-Härtung niemals überschreiben.

## Architektur und Voraussetzungen

Die paketierte Unit trennt unveränderliche Betriebssystemdateien, Betreiberkonfiguration, Laufzeit-Sockets und persistenten Zustand in klare Grenzen:

| Pfad | Eigentümer / Modus | Aufgabe |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | Paketierte Basis-Unit aus RPM/DEB-Paketen; niemals direkt bearbeiten |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | Standortspezifische Drop-in-Overrides über der Basis-Unit |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | `config\|noreplace`-Umgebungsdatei, geladen über `EnvironmentFile=-/etc/olivares/olivares.env` |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares` für Store, Audit-Signierschlüssel und TLS-Material |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares` für nicht-geheime `console.json` und `tls.crt`; Sitzungs-Proxy-Sockets bleiben in `0700`-Unterverzeichnissen |

**Voraussetzungen:**

- Eine paketierte Linux-Installation von Olivares AI unter systemd (`systemctl status olivares`).
- Root- oder `sudo`-Rechte auf dem Host.
- `jq`, falls Sie `journalctl -o json` lokal filtern möchten.

## Schritt 1: Paketierte systemd-Isolationsrichtlinie prüfen

Die Basis-Unit `olivares.service` enthält abgestimmte Defense-in-Depth-Direktiven für die Engine und ihre isolierten Sitzungs-Kindprozesse:

| Direktive | Paketierter Wert | Betrieblicher Grund |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | Trennt Engine-Dateien von anderen lokalen Konten |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | Erlaubt das Binden privilegierter Ports unter 1024 (z. B. 443); wird vor dem Starten von Sitzungskindern entfernt |
| `NoNewPrivileges=` | `true` | Verhindert Rechteausweitung über setuid/setgid-Binaries oder Datei-Capabilities |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | Hält OS-Verzeichnisse schreibgeschützt, während die Engine pro Ordner Landlock-Regeln auf Sitzungs- und MCP-Kinder anwendet |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | Verbirgt Host-Geräte, erlaubt aber `pasta` oder `slirp4netns` das Einhängen von User-Mode-Sitzungsnetzwerken über `BindPaths=-/dev/net/tun` |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | Blockiert Uhr-, Modul- und Cgroup-Manipulation; `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` schützt Kernel-Dateisysteme ohne `/proc` zu überlagern |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | Erlaubt ausschließlich die für Sitzungsisolation und `pasta` benötigten Namespace-Typen |
| `MemoryDenyWriteExecute=` | `false` | Erforderlich für Node/V8-JIT-Ausführung in Agent- und MCP-Laufzeiten |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + Landlock-/Sitzungs-Syscalls / `EPERM` | Lehnt privilegierte Syscalls mit `EPERM` ab, statt interaktive Shells und Tools zu beenden |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | Gibt der Engine bis zu 89 Sekunden für Listener-Drain, letzten Audit-Checkpoint, Sitzungsstopp, Trace-Flush und Store-Schließung |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | Startet bei transienten Abstürzen neu (5 Versuche in 120 Sekunden), stoppt jedoch bei Exit-Code 15 (betreiberpflichtige Konfigurations- oder Store-Ablehnung) |

:::note[Warum `ProtectKernelTunables` und `ProtectKernelLogs` bewusst fehlen]
Beide Direktiven legen schreibgeschützte Mount-Overlays über Einträge in `/proc`, wodurch der Linux-Kernel isolierten Sitzungs-Kindprozessen ein eigenes `/proc` verweigert. Stattdessen schützt die paketierte Unit Kernel-Dateisysteme über `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, blendet `/dev/kmsg` über `PrivateDevices=true` aus und filtert `syslog(2)` per Seccomp.
:::

Prüfen Sie vor Änderungen die wirksame Unit samt aller aktiven Drop-ins:

```bash
systemctl cat olivares
```

## Schritt 2: `/etc/olivares/olivares.env` und Schlüsselberechtigungen härten

Erzeugen oder aktualisieren Sie `/etc/olivares/olivares.env` mit `sudo olivares setup` oder `sudo olivares config generate`, statt Klartext-Zugangsdaten einzutragen. Bewahren Sie Geheimnisse in separaten `0600`-Dateien (`olivares:olivares` oder `root:olivares` mit `0640`) auf und referenzieren Sie sie über `file:<pfad>` oder `store:<name>`.

1. Eigentümer und Berechtigungen für `/etc/olivares/olivares.env` einschränken:

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. Explizite Netzwerk-, Proxy- und Logging-Einstellungen in `/etc/olivares/olivares.env` setzen:

   ```ini
   # Listener auf Loopback beschränken, wenn ein lokaler Reverse Proxy vorgeschaltet ist,
   # oder eigenes TLS-Zertifikat und Schlüssel angeben.
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # Reiner Browser-Origin (scheme://host[:port], ohne Pfad oder Query).
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # Kommagetrennte Proxy-CIDRs, die X-Forwarded-Host und X-Forwarded-Proto liefern dürfen.
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # Minimales Engine-Loglevel: debug, info (Standard), warn oder error.
   OLIVARES_LOG_LEVEL=info
   ```

3. Berechtigungen eigener TLS-Privatschlüssel prüfen:

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## Schritt 3: Standortspezifische systemd-Drop-in-Overrides anwenden

Verwenden Sie stets `systemctl edit olivares`, um `/etc/systemd/system/olivares.service.d/override.conf` anzulegen. Bearbeiten Sie niemals `/usr/lib/systemd/system/olivares.service` direkt.

```bash
sudo systemctl edit olivares
```

Fügen Sie nur die Direktiven hinzu, die Ihre Umgebung benötigt - etwa zusätzliche Workspace-Schreibpfade, Ressourcenlimits und journald-Rate-Limit-Anpassungen:

```ini
[Service]
# Schreibzugriff auf ein zusätzliches verwaltetes Workspace-Verzeichnis außerhalb von /var/lib/olivares.
ReadWritePaths=/srv/olivares-workspaces

# Dateideskriptoren und Prozesslimits für planbaren Multi-Tenant-Betrieb begrenzen.
LimitNOFILE=65536
TasksMax=4096

# Verhindern, dass journald strukturierte Fehler-Bursts bei Vorfällen verwirft.
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[Niemals `SystemCallErrorNumber=EPERM` löschen]
Wenn eine benutzerdefinierte Unit oder ein Drop-in `SystemCallErrorNumber=` leert oder auf `SIGSYS` setzt, beenden abgelehnte Syscalls wie `setfsuid` interaktive Sitzungs-Shells sofort. Behalten Sie `SystemCallErrorNumber=EPERM` immer bei.
:::

Systemd neu laden und den Dienst neu starten:

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

Falls die Unit zuvor während einer Konfigurationskorrektur `StartLimitBurst=5` erreicht hat, setzen Sie zuerst den Fehlerzähler zurück:

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## Schritt 4: Persistentes journald und strukturierte JSON-Abfragen einrichten

Olivares AI schreibt jeden Engine-Logeintrag in einem einheitlichen UTC-Logfmt-Format (`time=2026-11-18T14:10:36.000Z level=INFO msg=…`), gesteuert über `OLIVARES_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; `--quiet` erzwingt `error` für einen einzelnen CLI-Aufruf). Systemd erfasst stdout und stderr in `systemd-journald` samt Unit-Metadaten (`_SYSTEMD_UNIT`, `_PID`, `PRIORITY`, `__REALTIME_TIMESTAMP`), während die Engine zusätzlich einen 2.000-Zeilen-Ringpuffer im Speicher für die Konsole führt.

1. Persistente, begrenzte Journal-Speicherung unter `/etc/systemd/journald.conf.d/olivares.conf` aktivieren:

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

2. Menschenlesbare ISO-8601-UTC-Logs der Engine und ihrer transienten Sitzungs-Scopes abfragen:

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. Strukturiertes JSON aus journald für SIEM-Pipelines oder lokale `jq`-Analyse streamen:

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. Gezielt nach `WARN`- und `ERROR`-Ereignissen filtern:

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## Schritt 5: Isolation, Dienststatus und Logging verifizieren

Führen Sie nach Änderungen an Drop-ins oder journald folgende Prüfungen aus:

```bash
# 1. Unit-Syntax und Drop-in-Zusammenführung prüfen
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. Aktive Härtungs-Eigenschaften der laufenden Unit bestätigen
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. sd_notify-Startstatus und aktuelle Logfmt-Zeilen prüfen
systemctl status olivares --no-pager

# 4. Integrierte Host-Diagnose ausführen (prüft Unit, Drop-ins, Rechte und Syscall-Errno)
sudo olivares doctor
```

Erwartete Eckwerte:

- `SystemCallErrorNumber=1` (`EPERM`)
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` beendet sich mit Exit-Code `0`, wobei `service-unit`, `service-account`, `ownership` und `service-syscall-errno` jeweils `pass` melden.

## Fehlerbehebung

| Symptom | Diagnose | Behebung |
|---|---|---|
| `olivares.service` startet nach einer Konfigurationsänderung nicht mehr neu | `systemctl status olivares` zeigt `status=15` (`RestartPreventExitStatus=15`) oder `start-limit-hit` | `journalctl -u olivares -n 50 --no-pager` prüfen, Konfigurations- oder Store-Fehler beheben, `sudo systemctl reset-failed olivares` und anschließend `sudo systemctl start olivares` ausführen |
| Interaktive Sitzungsterminals schließen sofort beim Start | `sudo olivares doctor` meldet `service-syscall-errno` oder `systemctl show olivares -p SystemCallErrorNumber` ist leer | `SystemCallErrorNumber=EPERM` im Drop-in wiederherstellen oder widersprüchliche Overrides entfernen, dann `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| Dienst startet nach einem abgebrochenen Rollback nicht | `ExecCondition` hat `/var/lib/olivares-snapshots/rollback-in-progress` erkannt und den Start übersprungen | Rollback-Prozedur erneut vollständig ausführen, damit das Daten-Volume fertig wiederhergestellt und die Marker-Datei entfernt wird |
| `olivares doctor` warnt bei `service-overrides` | `/etc/systemd/system/olivares.service.d/agentops.conf` stammt aus einem nativen AgentOps-Layout | Drop-in mit `systemctl cat olivares` prüfen, ob `HOME` und `ReadWritePaths` zum Layout passen; manuell bearbeitete Drop-ins bleiben bei Upgrades erhalten |
| `OLIVARES_LOG_LEVEL=debug` liefert keine zusätzlichen Zeilen | Tippfehler im Wert oder Dienst nach Änderung an `/etc/olivares/olivares.env` nicht neu gestartet | `OLIVARES_LOG_LEVEL=debug` setzen (gültig: `debug`, `info`, `warn`, `error`) und `sudo systemctl restart olivares` ausführen |

## Sicherheits- und Governance-Hinweise

- **Journal-Sichtbarkeit und First-Boot-Token:** Auf den meisten Linux-Distributionen können Mitglieder der Gruppen `adm`, `wheel` oder `systemd-journal` das Systemjournal lesen. Daher schreibt Olivares AI niemals einen First-Boot-Setup-Token ins journald; erzeugen Sie ihn interaktiv auf dem Host mit `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
- **Keine Klartext-Geheimnisse in Umgebungsdateien:** Halten Sie `OLIVARES_EXTRA_ARGS` und `/etc/olivares/olivares.env` frei von Inline-Passwörtern oder Tokens. Nutzen Sie `file:<pfad>`- oder `store:<name>`-Referenzen, damit weder `systemctl show` noch Diagnose-Exporte Geheimwerte offenlegen.
- **Sauberes Audit-Checkpointing:** Behalten Sie `KillMode=mixed` und `TimeoutStopSec=90s` bei, damit die Engine vor einem `SIGKILL` stets den abschließenden Audit-Checkpoint schreiben und den Sitzungszustand sichern kann.

## Häufige Fragen (FAQ)

### Hat `olivares serve` ein Flag `--log-format=json`?

Nein. Die Engine verwendet einheitlich UTC-Logfmt (`time=…Z level=… msg=…`) über `serve` und `quickstart`, damit Zeitstempel und Feldnamen nie zwischen Modi abweichen. Nutzen Sie `journalctl -u olivares -o json` (oder einen journald-SIEM-Shipper wie Fluent Bit, Vector oder rsyslog), um strukturierte JSON-Umschläge samt systemd-Metadaten zu verarbeiten.

### Sollte ich `/usr/lib/systemd/system/olivares.service` direkt bearbeiten?

Nein. Paket-Upgrades überschreiben Dateien unter `/usr/lib/systemd/system/`. Legen Sie alle Anpassungen über `sudo systemctl edit olivares` in `/etc/systemd/system/olivares.service.d/override.conf` und in `/etc/olivares/olivares.env` ab.

### Wie lade ich TLS-Zertifikate neu, ohne aktive Sitzungen zu unterbrechen?

`olivares.service` definiert `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`. Führen Sie nach dem Aktualisieren der unter `--tls-cert` und `--tls-key` referenzierten Dateien `sudo systemctl reload olivares` aus. Änderungen an Umgebungsvariablen in `/etc/olivares/olivares.env` (z. B. `OLIVARES_PUBLIC_URL`, `OLIVARES_LOGIN_TRUSTED_PROXIES` oder `OLIVARES_LOG_LEVEL`) erfordern einen vollständigen Neustart via `sudo systemctl restart olivares`.
