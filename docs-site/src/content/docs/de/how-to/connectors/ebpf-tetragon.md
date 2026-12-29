---
title: "eBPF / Tetragon (der Kernel-Backstop)"
description: >-
  Verdrahte die nicht-kooperative Hälfte der Access map: Tetragon erfasst
  Kernel-Datei- und -Netzwerk-Events außerhalb der Kontrolle des Agenten, und
  der Connector verwandelt seinen JSON-Export in approximative
  Access-Edges — plus einen optionalen Anti-Evasion-Detektor.
sidebar:
  order: 3
---

Die Quelle `ebpf` ist die **Anti-Evasion-Hälfte** der R/RW-Map (Olivares AI Engineer). Wo der
kooperative Pfad sieht, was ein Agent *meldet*, sieht diese, was der Kernel
*getan hat* — Datei-Reads/-Writes und ausgehende Verbindungen — selbst wenn
ein Agent seine eigene Telemetrie deaktiviert, denn sie läuft **außerhalb der
Kontrolle des Agenten**.

Zwei Designentscheidungen definieren sie, und beide sind die
Sicherheits-Posture:

- **Sie lädt eBPF-Programme nicht selbst.** [Tetragon](https://tetragon.io)
  erledigt die Kernel-Erfassung, deployt als separater gehärteter Dienst, der
  `CAP_BPF` + `CAP_PERFMON` hält. Der Connector ist ein
  **capability-loser, schreibgeschützter Konsument** von Tetragons
  JSON-Event-Export (eine geteilte Datei, eine FIFO oder stdin).
- **Sie ist blind für TLS-Bodies und Payloads.** Sie beobachtet
  Zugriffsbeziehungen — niemals Inhalt.

Das Repository liefert das Referenz-Deployment unter `connectors/ebpf/deploy/`:
ein gehärtetes Tetragon-DaemonSet, die zwei TracingPolicies (Dateizugriff,
Netzwerk) und eine Compose-Variante für Einzelhosts.

## Was er emittiert

| Feld | Wert |
|---|---|
| Signalquelle | `ebpf` |
| Modus | Datei-`read` / `write`, Netzwerk-Connect-Edges |
| Ursprung | eine **Runtime-Identität** (Prozess/Container) — Art `identity`, niemals ein aufgelöster Agent |
| Konfidenz | **immer `approximate`** — siehe unten |
| Coverage-Tier | Kernel-Backstop |

Das `approximate` ist präzise, nicht bescheiden: Der *Zugriff* ist
Kernel-Ground-Truth (der Syscall ist passiert); was der Kernel nicht geben
kann, ist der *Agent* — er kennt den Prozess und die cgroup, nicht, welcher
governte Agent das war. Das Access-Map-Modul (Olivares AI Engineer) wertet die Attribution auf, wenn
eine Identitätsquelle die Runtime-Identität an einen Agenten bindet.

## 1. Tetragon deployen (der Sensor)

Auf Kubernetes wendest du das gelieferte DaemonSet und die TracingPolicies an:

```bash
kubectl apply -f connectors/ebpf/deploy/tetragon-daemonset.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-file-access.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-network.yaml
```

Tetragon schreibt seinen JSON-Export in das geteilte Volume
(`/var/run/olivares/tetragon.log`); der Connector liest ihn von der anderen
Seite. Auf einem Einzelhost ist `connectors/ebpf/deploy/docker-compose.yaml`
derselbe Split ohne Kubernetes. Die vollständige Architektur und die
Härtungshinweise stehen in `connectors/ebpf/deploy/README.md`.

Tetragon legt sein Log mit dem Modus `0600` an, und beide Beispiele starten den Connector
als anderen Benutzer. Ergänze `--export-file-perm=640` in den Optionen von Tetragon. Setze
unter Kubernetes `fsGroup: 65532` im `securityContext` des Pods. Gib unter Compose dem Ordner
des Volumes die Gruppe 65532 und den Modus `2750`, damit auch das Log diese Gruppe bekommt.

### Auf einem Host mit dem Olivares-AI-Paket

Dort liest der Server das Log selbst, als Benutzer `olivares`. Gib dem Log einen eigenen
Ordner. Nimm nicht `/run/olivares` (derselbe Ordner wie `/var/run/olivares`): systemd löscht
ihn bei jedem Stopp des Servers. Nimm auch nicht `/var/lib/olivares`: Dort soll nur der
Server Dateien öffnen.

```bash
sudo install -d -o root -g olivares -m 2750 /srv/tetragon-export
sudo install -d /etc/tetragon/tetragon.conf.d
echo /srv/tetragon-export/tetragon.log | sudo tee /etc/tetragon/tetragon.conf.d/export-filename
echo 640 | sudo tee /etc/tetragon/tetragon.conf.d/export-file-perm
```

Kopiere die zwei TracingPolicies aus `connectors/ebpf/deploy/` nach
`/etc/tetragon/tetragon.tp.d/`.

Wenn SELinux im Modus «enforcing» läuft, gib dem Ordner ein Label, das der Server lesen
darf. `semanage` ist im Paket `policycoreutils-python-utils`.

```bash
sudo stat -c %C /srv/tetragon-export | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_(tool_home|var_lib|workspace)_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -t olivares_var_lib_t '/srv/tetragon-export(/.*)?' && sudo restorecon -RF /srv/tetragon-export
```

Gibt der Befehl ein Label aus, gehört der Ordner einem anderen Dienst oder dem System, und
nichts ändert sich: Nimm dann einen anderen Ordner.

Starte Tetragon neu und warte auf sein Log: Tetragon legt es beim ersten Ereignis an, nicht
beim Start. Prüfe, dass der Benutzer `olivares` es lesen kann, und starte dann den Server neu.

```bash
sudo systemctl restart tetragon
until sudo test -s /srv/tetragon-export/tetragon.log; do sleep 1; done
sudo -u olivares head -n 1 /srv/tetragon-export/tetragon.log && sudo systemctl restart olivares
```

Das prüft die Rechte der Datei, nicht SELinux: `head` läuft nicht in der Domäne des Servers.

## 2. Die Quelle deklarieren

Dies ist der Pfad auf einem Host mit dem Paket. Für die Beispiele mit Kubernetes und Compose
schreibst du stattdessen `/var/run/olivares/tetragon.log`.

```json
{
  "sources": [{
    "name": "node-kernel-backstop",
    "kind": "ebpf",
    "tenant": "<tenant-id>",
    "config": {
      "events_path": "/srv/tetragon-export/tetragon.log",
      "detect_evasion": "true"
    }
  }]
}
```

| Schlüssel | Default | Bedeutung |
|---|---|---|
| `events_path` | `-` (stdin) | Tetragon-JSON-Event-Stream — Datei, FIFO oder stdin |
| `follow` | `true` | weiterlesen, während der Stream wächst |
| `detect_evasion` | `false` | Opt-in: einen bekannten Agentenprozess markieren, dessen kooperative Telemetrie verstummt, während der Kernel ihn noch agieren sieht |
| `evasion_window` | `5m` | Karenzzeit, bevor eine fehlende kooperative Verbindung markiert wird |
| `agent_signatures` | `claude,claude-code` | als kooperative Agenten klassifizierte Executable-Namen für den Detektor |
| `otlp_endpoints` | `127.0.0.1:4317,127.0.0.1:4318` | die kooperativen Telemetrie-Endpunkte, deren Verbindungen der Detektor korreliert |

Der Connector konsumiert Tetragon-`ProcessKprobe`-Events (Dateioperationen und
Netzwerk-Connects) und `ProcessExit` (Detektor-Zustand); `ProcessExec` wird für
den Attributionskontext genutzt und niemals als Edge emittiert.

## 3. Was du in der Konsole siehst

Kernel-Edges treten der Access map (Olivares AI Engineer) zugeschrieben zu Runtime-Identitäten bei,
stets als `approximate` markiert. Die Ausgabe des Detektors landet in
**Sicherheit** als Findings — eine Session, die aufhört zu emittieren, während
der Kernel noch Aktivität sieht, ist genau der Fall, für den diese Quelle
existiert:

<img class="light:sl-hidden" src="/console/security-dark.png" alt="Sicherheit: was jede Sitzung begrenzt, die aktiven Stopps und die Prüfungen, während Agenten arbeiten." />
<img class="dark:sl-hidden" src="/console/security-light.png" alt="Sicherheit: was jede Sitzung begrenzt, die aktiven Stopps und die Prüfungen, während Agenten arbeiten." />

## Grenzen

- **Ihre Ende-zu-Ende-Attributionstiefe wird noch erprobt.** Der kooperative
  Pfad und das store-native Audit sind die verifizierten, hochauflösenden
  Signale; behandle den Kernel-Backstop als Niveauanheber, nicht als fertige
  Primärquelle ([Grenzen](/de/start/honesty-and-limits/)).
- **Tetragons Scope sind seine TracingPolicies.** Die gelieferten Policies
  decken Dateizugriff und Netzwerk-Connects ab; was sie nicht tracen,
  existiert nicht im Export.
- **Prozess ≠ Agent.** Ohne eine Identitätsbindung bleibt jede Kernel-Edge
  `approximate` — by design, nicht aus Versehen.

## Verwandt

- [Claude Code anbinden](/de/how-to/connect-claude-code/) — die kooperative
  Hälfte, die dies absichert.
- SSO/SCIM & Identitätsquellen (Olivares AI Business) — wie
  die Attribution aufgewertet wird.
- [Security-Härtung](/de/how-to/security-hardening/) — wo der Backstop in die
  Verteidigungs-Posture passt.
