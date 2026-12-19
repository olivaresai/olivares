---
title: "Coding-Agenten mit Linux-Namespaces eingrenzen"
description: >-
  Wie Olivares AI jede Coding-Agent-Sitzung mit Linux-User-, Mount- und
  Network-Namespaces, Landlock, Seccomp-BPF, pasta/slirp4netns, SELinux und
  AppArmor isoliert.
---

Der Betrieb autonomer Coding-Tools auf einem gemeinsam genutzten Linux-Host
erfordert harte Betriebssystemgrenzen zwischen Sitzungen, Benutzern und der
Host-Engine. **Olivares AI Community** enthält standardmäßig eine vollständige
OS-Eingrenzung für jede Sitzung - jeder Benutzer behält ein privates Home, und
Sitzungen sind vom Host sowie von anderen Benutzern isoliert.

## Eingrenzungsschichten pro Sitzung

Jede von Olivares AI gestartete Linux-Sitzung durchläuft einen dedizierten
Confinement-Helper, der mehrere Kernel-Isolationsmechanismen stapelt:

| Schicht | Mechanismus | Was blockiert wird |
|---|---|---|
| **User- und Mount-Namespaces** | Eigene User- und Mount-Namespaces pro Sitzung | Isoliert Dateisystemsichtbarkeit und UID/GID-Zuordnungen vom Host und anderen Sitzungen. |
| **Landlock LSM** | Kernel-Landlock-Regelwerk (Linux 5.13+) | Beschränkt Dateisystemzugriffe auf explizite `ReadOnly`-, `ReadWrite`-, `Protect`-, `Sealed`- und `NoDelete`-Freigaben (mit `KeepWritable`-Ausnahmen etwa für `.git`-Lockfile-Umbenennungen). |
| **Capabilities und `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` und verworfene Capability-Sets | Verhindert Rechteausweitung über Setuid-Binaries oder verbliebene Linux-Capabilities. |
| **Seccomp-BPF** | Syscall-Filter auf `amd64` und `arm64` | Blockiert `setns`, `unshare`, `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd`, `io_uring_*`, `clone3`, x32-ABI-Aufrufe sowie unverbundene `AF_UNIX`-Datagram-Socket-Paare. |
| **Network-Namespace** | Isolierter Netns mit Link-Local-Subnetz `169.254.1.0/24` | Isoliert Sitzungs-Sockets von Host-Loopback (`127.0.0.1`), Cloud-Metadaten (`169.254.169.254`) und `10.0.2.0/24`. |

## Netzwerk-Routing mit `pasta` (`passt`) und `slirp4netns`

Für Sitzungen mit Netzwerkzugriff bindet die Engine über `/dev/net/tun` einen
User-Mode-Netzwerkstack in den Network-Namespace der Sitzung ein:

- **`pasta` (aus `passt`)** wird bevorzugt, wenn installiert. Die Engine
  startet es mit `--no-map-gw` und ohne eingehende Port-Weiterleitungen
  (`-T`/`-U`).
- **`slirp4netns`** dient als Fallback, falls `pasta` nicht verfügbar ist, und
  wird mit `--disable-host-loopback` gestartet.

Da Host-Loopback niemals in den Sitzungs-Namespace abgebildet wird, erreicht
ein Agent lokale Datenbanken oder interne Engine-Listener nicht direkt.
DNS-Anfragen an `169.254.1.3` werden an den Host-Resolver weitergeleitet,
während HTTP(S)-Verkehr über den Session-Egress-Proxy läuft, sodass
Provider-Schlüssel auf dem Server bleiben. Im Offline-Modus behält die Sitzung
einen leeren Network-Namespace ohne externe Route.

## SELinux unter EL 10, Fedora und openSUSE

Auf RPM-Distributionen im `targeted`-Enforcing-Modus installiert das Paket
`olivares-selinux` das SELinux-Modul `olivares` (Priorität 200) zusammen mit
`container-selinux` und `passt-selinux`:

- Grenzt die Olivares-AI-Engine, Sitzungs-Helper, Terminals, KI-Tools und
  Datenverzeichnisse in eigenen Domains ein, ohne andere Host-Dienste neu zu
  labeln.
- Nutzt `passt-selinux` (`pasta_t`), damit `pasta` unter Enforcing-Modus
  User-Mode-Networking an Sitzungs-Namespaces anbinden kann.
- Stellt Booleans wie `olivares_engine_bind_http` (Port `8443`) und
  `olivares_engine_connect_local_models` (Ports `1234`, `8000`, `8080`) bereit,
  beide standardmäßig aktiviert.

SELinux-Status auf dem Host prüfen:

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## AppArmor unter Ubuntu 24.04+ und Debian 13+

Ubuntu 24.04+ und neuere Debian-Kernel schränken unprivilegierte User-Namespaces
standardmäßig ein. Olivares AI liefert ein AppArmor-Profil (`olivares-engine`
für `/usr/bin/olivares`), das der Sitzungs-Sandbox der Engine `userns`
gewährt, ohne die globale Beschränkung des Hosts aufzuheben.

Geladenes Profil prüfen:

```bash
sudo aa-status | grep olivares-engine
```

## Host-Voraussetzungen prüfen

1. **Kernel-Landlock:** Linux-Kernel 5.13 oder neuer mit aktiviertem `landlock`
   in der LSM-Liste.
2. **TUN-Gerät:** Sicherstellen, dass `/dev/net/tun` vorhanden ist (und bei
   Container-Betrieb über `--device /dev/net/tun` durchgereicht wird).
3. **User-Mode-Netzwerkstack:** `passt` (enthält `pasta`) oder `slirp4netns`
   installieren.
4. **Mandatory Access Control:** SELinux auf EL 10 / Fedora / openSUSE auf
   `Enforcing` belassen bzw. unter Ubuntu 24.04+ / Debian 13+ das Profil
   `olivares-engine` aktiv halten.

## Weiterführende Seiten

- [Deployment härten](/de/how-to/security-hardening/): sichere Standardwerte
  und Freigabe-Gates.
- [Bedrohungsmodell](/de/explanation/security/threat-model/): Schutzgüter,
  Vertrauensgrenzen und Abdeckungsstufen.
