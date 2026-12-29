---
title: "SELinux-, AppArmor- und systemd-Abschottung prüfen"
description: >-
  SELinux im Enforcing-Modus und gezielte Richtliniendomänen, Ubuntu-AppArmor-Profile
  für Benutzer-Namespaces, systemd-Härtungsdirektiven und Non-Root-Dateisystemgrenzen
  für Linux-Paketinstallationen von Olivares AI verifizieren.
---

**Edition:** Das paketierte Non-Root-Dienstkonto `olivares`, die gehärtete systemd-Unit `olivares.service`, das SELinux-Targeted-Richtlinienpaket `olivares-selinux` (Modul `olivares`), das Ubuntu-AppArmor-Profil `olivares-engine` für Benutzer-Namespaces, die sitzungsbezogene Landlock- und Linux-Namespace-Abschottung sowie die Prüfungen von `olivares doctor` sind in **Olivares AI Community** und jeder höheren Edition enthalten. **Olivares AI Engineer** und **Olivares AI Business** behalten dasselbe Linux-Host-Abschottungsmodell bei und ergänzen verwaltete Laufzeit-, Governance- und Compliance-Funktionen (Business liefert zudem FIPS/STIG-Container-Artefakte, SIEM/WORM-Audit-Export und Posture-Export). **Olivares AI Enterprise** (Vertrag) deckt Air-Gap-Paketspiegel, mehrere juristische Einheiten und mehrere aktive Instanzen ab. Auf der Appliance Olivares AI Server begleitet `olivares-appliance-selinux` (Modul `olivares_appliance`) das Paket `olivares-selinux`, um Appliance-spezifische Dienste und Port-Einträge abzuschotten.

## Wie Olivares AI Abschottungsbeobachtung von Deny-Closed-Durchsetzung trennt

Die Prüfung der Linux-Host-Abschottung unterscheidet klar zwischen *Out-of-Band-Inspektion* und *Kernel- sowie Engine-Durchsetzung* bei Grenzverletzungen:

- **Out-of-Band-Beobachtung:** `sudo olivares doctor`, `systemctl show olivares`, `ps -eZ`, `semodule -lfull`, `getsebool`, `aa-status`, `stat` und `ausearch -m AVC` prüfen Host-Abschottung, SELinux-Kontexte, AppArmor-Profile, systemd-Eigenschaften und Kernel-Ablehnungen, ohne Agenten- oder Konsolenverkehr zu verändern.
- **Deny-Closed-Durchsetzung:** Im SELinux-Enforcing-Modus werden die Engine (`olivares_t`) und ihre Kinddomänen (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`, `olivares_container_hook_t`, `olivares_container_relay_t`) per Mandatory Access Control im Kernel begrenzt (inklusive MCS-Trennung für `olivares_tool_t` und `olivares_cmd_t`). Vor dem Start jedes Agenten-Tools oder stdio-MCP-Servers entfernt die Engine `CAP_NET_BIND_SERVICE` und wendet Landlock sowie Linux-Namespaces pro Sitzung an; auf einem Kernel ohne Landlock (oder ohne die benötigten Namespaces) wird der Sitzungsstart **deny-closed** verweigert, statt ungeschützt zu laufen. Ebenso blockieren Engine-gestützte Hooks wie Claude-Code-Hooks deny-closed, sobald die Engine nicht erreichbar ist.

## Editionsgrenzen

| Funktion | Community | Engineer | Business | Enterprise (Vertrag) |
|---|---|---|---|---|
| Paketiertes Non-Root-Konto `olivares`, gehärtete Unit `olivares.service`, SELinux-Targeted-Policy `olivares-selinux`, Ubuntu-AppArmor-Profil `olivares-engine`, Landlock + Namespaces pro Sitzung, `sudo olivares doctor`-Prüfungen | Ja | Ja | Ja | Ja |
| Lokale Trace-/Metrikansichten, verwaltete MCP-Secret-Bindung, personenbezogene Sitzungs-Secret-Freigaben | Nein | Ja | Ja | Ja |
| FIPS/STIG-Container-Artefakte, OpenSCAP-Harness, SIEM/WORM-Audit-Export, Posture-Export | Nein | Nein | Ja | Ja |
| Air-Gap-Offline-Spiegel, mehrere juristische Einheiten, mehrere aktive Instanzen | Nein | Nein | Nein | Ja |

## Linux-Abschottungsschichten im Überblick

| Schicht | Paketiertes Artefakt / Unit | Durchgesetzte Grenze | Distributionsbereich |
|---|---|---|---|
| **SELinux-Targeted-Policy** | `olivares-selinux` (`olivares`-CIL-Modul, Priorität 200) | Isoliert `/usr/bin/olivares` (`olivares_exec_t` → `olivares_t`), Agenten-Tools (`olivares_tool_t`), Befehle (`olivares_cmd_t`), Terminals (`olivares_terminal_t`) und Datenpfade (`/var/lib/olivares`, `/etc/olivares`, `/run/olivares`) | RHEL-Familie, Fedora, AlmaLinux, openSUSE Leap |
| **AppArmor-Profil** | `/etc/apparmor.d/usr.bin.olivares` (`packaging/apparmor/olivares-engine.conf`) | Erlaubt `userns` für `/usr/bin/olivares` auf Hosts mit eingeschränkten unprivilegierten Benutzer-Namespaces, ohne Host-Capabilities zu vergeben | Ubuntu-/Debian-Hosts mit AppArmor-userns-Sperre |
| **Profil des Dokumentkonverters** | `/etc/apparmor.d/olivares-documents` (Paket `olivares-documents`); `olivares_documents_t` in der SELinux-Policy | Beschränkt den Dokumentkonverter auf das Lesen seines eigenen Python, der Systembibliotheken und der Schriften: kein Schreiben, kein Netzwerk, kein anderes Programm, kein Home-Verzeichnis, keine Serverdaten | Ubuntu-/Debian-Hosts mit AppArmor; SELinux-Hosts |
| **systemd-Unit-Härtung** | `/usr/lib/systemd/system/olivares.service` | Non-Root `olivares:olivares`, `NoNewPrivileges=true`, ausschließlich `CAP_NET_BIND_SERVICE` (wird für Kindprozesse entfernt), `ProtectSystem=full`, `PrivateDevices=true` + `/dev/net/tun`, `RestrictNamespaces`, `@system-service`-Syscall-Filter mit `SystemCallErrorNumber=EPERM`, `UMask=0027` | `.deb`- und `.rpm`-Hosts mit systemd |
| **Landlock & Namespaces pro Sitzung** | Im Prozess vor Tool-/MCP-`exec` angewendet | Begrenzt Schreibzugriffe jeder Sitzung auf Sitzungs-Workspace, Tool-Home und Temp-Verzeichnis; isoliert User-, Network-, Mount-, PID- und IPC-Namespaces; blockiert Kerndateien unter `/var/lib/olivares` und `/etc/olivares` | Alle Linux-Hosts mit Landlock-fähigem Kernel |
| **Non-Root-Dateisystem-Custody** | Post-Install-Skripte (`postinstall.sh`) | `/var/lib/olivares` gehört `olivares:olivares` (`0750`), `/etc/olivares/olivares.env` gehört `root:olivares` (`0640`), `/var/lib/olivares-package` gehört `root` | `.deb`-, `.rpm`- und `.apk`-Pakete (OpenRC) |

:::note[Alpine Linux und OpenRC]
Das `.apk`-Paket läuft unter OpenRC im unprivilegierten Konto `olivares` und wahrt die Dateisystem-Custody (`/var/lib/olivares`, `/etc/olivares/olivares.env`, `/var/log/olivares.log`); systemd-Sandbox-Direktiven gelten unter OpenRC jedoch nicht.
:::

## Voraussetzungen

- Ein Linux-Host mit offiziellen `.rpm`-, `.deb`- oder `.apk`-Paketen von Olivares AI (siehe [Aus Linux-Paketen installieren](/de/how-to/install-from-packages/)).
- Root- oder `sudo`-Rechte zur Inspektion von System-Units, SELinux-Policy-Store, AppArmor-Status und Eigentümerschaft unter `/var/lib/olivares`.
- Auf SELinux-Targeted-Hosts: `policycoreutils`, `policycoreutils-python-utils`, `container-selinux`, `passt-selinux` und `olivares-selinux` installiert.

## Schritt 1: `olivares doctor` mit Root-Rechten ausführen

Führen Sie `olivares doctor` bei einer Paketinstallation stets mit `sudo` aus, damit die Systeminstallation (`/var/lib/olivares`, `/usr/lib/systemd/system/olivares.service`, SELinux-Zustand und Host-Firewall) statt Ihres persönlichen Benutzerverzeichnisses geprüft wird:

```bash
sudo olivares doctor
```

Prüfen Sie folgende Abschottungs-Checks in der Ausgabe:

| Doctor-Prüfung | Geprüfter Sachverhalt |
|---|---|
| `selinux-confinement` | Ob der laufende Engine-Prozess auf einem SELinux-Host in `olivares_t` läuft |
| `selinux-policy` | Ob das installierte Richtlinienmodul `olivares-selinux` geladen und aktuell ist |
| `selinux-tool-home-check` | Ob Tool-Home-Verzeichnisse die erwarteten Labels `olivares_tool_home_t` / `olivares_tool_homes_t` tragen |
| `selinux-named-homes` | Ob personenbezogene Home-Verzeichnisse unter `/var/lib/olivares` korrekt für SELinux gelabelt sind |
| `session-confinement` | Ob Landlock und die erforderlichen Linux-Namespaces für Sitzungsstarts verfügbar sind |
| `document-converter-confinement` | Ob der Dokumentkonverter unter seinem AppArmor-Profil oder in seiner SELinux-Domäne läuft; fehlt beides, warnt die Prüfung und die Konvertierung funktioniert weiter |
| `service-unit` / `service-overrides` | Ob `olivares.service` aktiv ist und ob Drop-in-Overrides die Abschottung verändern |
| `service-syscall-errno` | Ob `SystemCallErrorNumber=EPERM` erhalten bleibt, damit gefilterte Syscalls `EPERM` liefern statt Shells zu beenden |
| `service-account` / `ownership` / `data-directory` | Ob `olivares:olivares` existiert und `/var/lib/olivares` mit sicheren Rechten besitzt |

## Schritt 2: SELinux-Enforcing-Modus, Domänen, Booleans und Labels prüfen

Auf RHEL-, AlmaLinux-, Fedora- oder openSUSE-Leap-Hosts mit SELinux-Targeted-Policy:

1. **Enforcing-Modus und geladenes `olivares`-Modul bestätigen:**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` muss `Enforcing` ausgeben, und `semodule -lfull` muss das Modul `olivares` (Priorität `200`, installiert als CIL aus `/usr/share/selinux/packages/targeted/olivares.cil.bz2`) aufführen. Auf der Appliance Olivares AI Server erscheint zusätzlich `olivares_appliance`.

2. **Laufende Engine-Domäne und Dateikontexte prüfen:**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   Erwartete Kontexte:
   - Laufender Engine-Prozess: `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`: `olivares_exec_t`
   - `/etc/olivares`: `olivares_etc_t` (`/etc/olivares/trust` als `olivares_trust_t`, `/etc/olivares/netfolders` als `olivares_netfolder_cred_t`)
   - `/var/lib/olivares`: `olivares_var_lib_t` (`/var/lib/olivares/workspaces` und `session-workspaces` als `olivares_workspace_t`, `/var/lib/olivares/tools` als `olivares_tool_exec_t`, `/var/lib/olivares/backups` als `olivares_backups_t`)
   - `/run/olivares`: `olivares_engine_tmp_t`

3. **Olivares-SELinux-Booleans prüfen:**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   Bei regulären RPM-Installationen sind `olivares_engine_bind_http` und `olivares_engine_connect_local_models` standardmäßig `on` (für Port `8443` und lokale Modell-Runtimes auf `1234`, `8000`, `8080`, ohne Basis-Port-Einträge zu verändern), während `olivares_operate_runtime` auf `off` steht. Auf der Appliance Olivares AI Server vergibt `olivares-appliance-selinux` eigene Port-Typen und schaltet die ersten beiden Booleans auf `off`.

4. **Aktuelle AVC-Ablehnungen prüfen:**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## Schritt 3: AppArmor-Profil für Benutzer-Namespaces unter Ubuntu und Debian prüfen

Ubuntu 24.04+ und gehärtete Debian-Kernel beschränken unprivilegierte Benutzer-Namespaces (`kernel.apparmor_restrict_unprivileged_userns=1`). Das `.deb`-Paket liefert das AppArmor-Profil `olivares-engine` (`abi <abi/4.0>`) für `/usr/bin/olivares`, das `userns` für Sitzungs-Sandboxes erlaubt, ohne Host-Capabilities zu vergeben oder das globale Sysctl aufzuweichen.

1. **Sysctl und geladenes AppArmor-Profil prüfen:**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **Zuordnung von `/usr/bin/olivares` zu `olivares-engine` bestätigen:**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   Die Ausgabe sollte `olivares-engine (unconfined)` zeigen (`flags=(unconfined)` gestattet gezielt `userns`, während systemd, Landlock und Namespaces die eigentliche Abschottung durchsetzen). Lokale Anpassungen gehören in `/etc/apparmor.d/local/usr.bin.olivares`, damit Paket-Upgrades sie erhalten.

## Schritt 4: systemd-Härtungsdirektiven verifizieren

Prüfen Sie die wirksamen Laufzeiteigenschaften von `olivares.service`:

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

Prüfen Sie die zentralen Direktiven der paketierten Unit:

- `User=olivares`, `Group=olivares`, `NoNewPrivileges=yes`, `UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` und `AmbientCapabilities=cap_net_bind_service` (erlaubt privilegierte Ports wie `443` via `olivares port set 443`; die Engine entfernt diese Capability vor jedem Kindprozess)
- `ProtectSystem=full`, `PrivateDevices=yes` mit `DeviceAllow=/dev/net/tun rw` (benötigt für `pasta`/`slirp4netns` in Sitzungs-Netzwerk-Namespaces)
- `ProtectClock=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`, `RestrictRealtime=yes`, `LockPersonality=yes`, `SystemCallArchitectures=native`, `SystemCallErrorNumber=EPERM`

:::caution[Kein `ProtectKernelTunables=true` oder `ProtectKernelLogs=true` per Drop-in setzen]
Beide Direktiven legen Bind-Mounts über Einträge in `/proc`. Sobald ein Eintrag in `/proc` der Engine überdeckt ist, verweigert der Linux-Kernel den Sitzungs-Namespaces ein eigenes `/proc`, sodass Sitzungen auf Mehrbenutzer-Servern nicht mehr starten. Die paketierte Unit schützt `/sys/fs/bpf`, `/sys/kernel/debug` und `/sys/kernel/tracing` bereits per `ReadOnlyPaths=`, blendet `/dev/kmsg` über `PrivateDevices=true` aus und sperrt `syslog` im `SystemCallFilter=`. Auch `ProtectHome=false`, `PrivateTmp=false` und `MemoryDenyWriteExecute=false` sind absichtlich gesetzt, damit gewählte Sitzungsordner und Node/V8-JIT-Laufzeiten funktionieren, während Landlock jede Sitzung separat abschottet.
:::

Für eine Gesamtübersicht der Unit-Härtung:

```bash
systemd-analyze security olivares
```

## Schritt 5: Non-Root-Dateisystemgrenzen und Eigentümerschaft prüfen

Kontrollieren Sie Eigentümer und Rechte der paketierten Verzeichnisse und Konfigurationsdateien:

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

Erwarteter Zustand:

| Pfad | Erwarteter Modus | Eigentümer:Gruppe | Zweck |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | Datenverzeichnis der Engine (Datenbank, Schlüssel, Workspaces); Root-Paketskripte führen dort nie rekursives `chown`/`chmod` aus |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | Umgebungs-Overrides (`OLIVARES_EXTRA_ARGS`, TLS-Pfade); für die Engine lesbar, nur von `root` schreibbar |
| `/run/olivares` | `755` | `olivares:olivares` | Laufzeitverzeichnis von systemd; enthält nicht-geheime `console.json` und `tls.crt` für `olivares login`, während jeder Sitzungs-Proxy ein `0700`-Unterverzeichnis nutzt |
| `/var/lib/olivares-package` | `755` oder `700` | `root:root` | Root-eigener Paketzustand, getrennt von der Service-Account-Custody |

Prüfen Sie zudem, dass das Dienstkonto keine interaktive Login-Shell besitzt:

```bash
getent passwd olivares
```

## Fehlerbehebung im Betrieb

| Symptom | Ursache | Maßnahme |
|---|---|---|
| `olivares doctor` meldet Fehler bei `selinux-confinement` oder `ps -eZ` zeigt `unconfined_service_t` | `olivares-selinux` fehlt oder `/usr/bin/olivares` hat das Label `olivares_exec_t` verloren | `olivares-selinux` installieren, `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` ausführen und `olivares` neu starten. |
| Sitzungen scheitern unter Ubuntu 24.04+ mit `EPERM` beim Anlegen von Benutzer-Namespaces | `kernel.apparmor_restrict_unprivileged_userns=1` ist aktiv und das Profil `olivares-engine` nicht geladen | Profil mit `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` neu laden und `olivares` neu starten. |
| Sitzungen starten nach einem systemd-Drop-in nicht mehr | Drop-in setzt `ProtectKernelTunables=true`, `ProtectKernelLogs=true` oder `ProtectSystem=strict` ohne `ReadWritePaths=` | Mit `systemctl cat olivares` prüfen, inkompatible `/proc`-Direktiven entfernen, `sudo systemctl daemon-reload` ausführen und `olivares` neu starten. |
| Interaktive Terminals oder Tools brechen sofort mit `SIGSYS` ab | Ein Drop-in hat `SystemCallErrorNumber=EPERM` entfernt oder `SystemCallFilter=` zu stark eingeschränkt | `SystemCallErrorNumber=EPERM` wiederherstellen und `service-syscall-errno` mit `sudo olivares doctor` bestätigen. |
| `olivares doctor` meldet Fehler bei `session-confinement` wegen Landlock | Host-Kernel unterstützt kein Landlock oder Landlock ist per Boot-Parameter deaktiviert | `landlock` in der Kernel-LSM-Liste (`lsm=...,landlock`) aktivieren oder auf einen Landlock-fähigen Kernel wechseln; Olivares AI verweigert Sitzungsstarts deny-closed statt ungeschützt zu laufen. |
| Dienst startet nach Bearbeitung von `/etc/olivares/olivares.env` nicht | Rechte oder Gruppe verhindern Lesezugriff durch `olivares` | `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` sowie `sudo restorecon /etc/olivares/olivares.env` ausführen. |

## Verwandte Seiten

- [Aus Linux-Paketen installieren](/de/how-to/install-from-packages/)
- [Port und TLS-Zertifikat ändern](/de/how-to/change-port-and-certificate/)
- [Self-Hosting-Leitfaden](/de/how-to/self-hosting/)
- [Sicherheitsmodell](/de/explanation/security/security-model/)
- [Bedrohungsmodell](/de/explanation/security/threat-model/)
- [Konfigurationsreferenz](/de/reference/configuration/)
- [CLI-Referenz](/de/reference/cli/)
