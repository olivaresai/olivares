<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Jedes KI-Tool. Ein Server. Jeder Browser.**

[Installation](#installation) · [Dokumentation](https://docs.olivares.ai) · [Releases](https://github.com/olivaresai/olivares/releases) · [Architektur](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · **Deutsch** · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Die Übersicht der Konsole von Olivares AI Community für die Organisation Larkspur Freight: die heutigen Sitzungen und Freigaben, die Anfragen, die auf Sie warten, und die Sitzungen bei der Arbeit mit den offiziellen KI-Tools">
</picture>

</div>

Olivares AI führt die offiziellen KI-Coding-Agenten und Ihre lokalen Modelle auf einem Linux-Server aus, der Ihnen gehört, und alle arbeiten im Browser damit. Es startet Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI und die Werkzeuge der ACP Registry so, wie ihre Anbieter sie ausliefern, neben Modellen auf Ollama, vLLM oder llama.cpp, grenzt jede Sitzung mit dem Linux-Kernel ein und hält in einem signierten Protokoll fest, was gelaufen ist. Dieses Repository ist Olivares AI Community: der quelloffene Server, die Engine und die Webkonsole.

## Was Sie bekommen

- **Sitzungen im Browser.** Starten, verfolgen, lenken und stoppen Sie Sitzungen der offiziellen Werkzeuge, setzen Sie sie fort und verfolgen Sie jeden Tool-Aufruf und jeden Subagenten, während er läuft. Eine Sitzung läuft weiter, wenn ein Laptop zugeklappt wird.
- **Ihre eigenen Provider und lokalen Modelle.** Eine Anmeldung bei einem Anbieter, ein API-Schlüssel, ein OpenAI-kompatibler Endpunkt oder Ollama, vLLM und llama.cpp. Ein gespeicherter Schlüssel bleibt auf dem Server: Jede Sitzung erhält ein eigenes Token, nie den Schlüssel.
- **Terminal, Dateien und Git.** Terminals auf dem Linux-Host neben dem Agenten, ein Dateibrowser, der Diff jeder Änderung und Git bis zum Pull Request.
- **Sitzungen, vom Kernel eingegrenzt.** Unter Linux läuft jede Sitzung eingegrenzt, und die Sitzungen, Transkripte und Konten jeder Person gehören ihr, auch die des Administrators. Wie weit die Eingrenzung reicht, hängt vom Werkzeug ab: [unterstützte Werkzeuge](https://docs.olivares.ai/de/reference/supported-tools/).
- **Freigaben, Notstopp und signiertes Protokoll.** Sie beantworten die Fragen Ihres Agenten, ein Schalter stoppt alle Sitzungen, und [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) prüft das hashverkettete, mit Ed25519 signierte Protokoll dessen, was gelaufen ist.
- **Deny-closed-Prüfungen.** Olivares AI hat vier deny-closed Enforcement Points, die eine Aktion prüfen, bevor sie läuft. Olivares AI Community enthält zwei: den Claude-Code-Hook und das MCP-Tool-Call-Gate.
- **Keine Begrenzung der Personenzahl.** Lokale Benutzer ohne gezählte Plätze. Jede Installation sichert sich täglich selbst und testet wöchentlich eine Wiederherstellung.
- **Ein einziges Go-Binary.** 33 Module und 136 Integrationen hinter einer REST-API, einer gRPC-Teilmenge und einer CLI, auf SQLite oder auf PostgreSQL mit Row-Level-Security.

## Installation

Der Server läuft auf Linux (oder in Docker Desktop unter macOS und Windows); die Menschen nutzen die Konsole im Browser auf jedem System. Jedes Release ist mit Sigstore signiert.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 und Fedora 45.** Das `.rpm`-Paket legt einen gehärteten `olivares`-Dienst mit seiner SELinux-Richtlinie an, bringt `git` mit und startet den Dienst auf einem laufenden systemd-Host selbst.

**openSUSE Leap 16.0.** Dasselbe `.rpm`, mit `zypper` zusammen mit seiner SELinux-Richtlinie installiert, legt denselben gehärteten `olivares`-Dienst an und startet ihn auf einem laufenden systemd-Host selbst.

**Debian 12, Debian 13, Ubuntu 24.04 LTS und Ubuntu 26.04 LTS.** Das `.deb`-Paket legt einen gehärteten `olivares`-Dienst an und startet ihn auf einem laufenden systemd-Host selbst. Unter Ubuntu 24.04 und neuer lädt es außerdem das AppArmor-Profil, das Sitzungen brauchen.

Die Paketschritte in `INSTALL.md` prüfen die signierten Prüfsummen mit `cosign` und das Paket mit `sha256sum`, bevor sie es installieren, und zeigen, wie Sie die Firewall öffnen. Alle Dateien des Releases: die [Release-Seite](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Ein Multi-Arch-Image auf Basis von AlmaLinux 10, das als Benutzer ohne Root-Rechte läuft. Die [Docker-Schritte](../../INSTALL.md#docker) prüfen die Signatur des Images mit `cosign`, laden die Sitzungsprofile und starten den geprüften Digest. Unter Windows: der Installer `OlivaresAI-Setup-<version>-x64.exe`, `install.ps1` (WSL 2) oder Docker Desktop, in [Installation unter Windows](https://docs.olivares.ai/how-to/install-on-windows/).

Der erste Start, das einmalige Setup-Token und das Zertifikat des Servers: [`INSTALL.md`](../../INSTALL.md) und [Installation in Ihrem Netzwerk](https://docs.olivares.ai/de/how-to/install-on-your-network/).

## Dokumentation

Alles steht unter [docs.olivares.ai](https://docs.olivares.ai): [Quickstart](https://docs.olivares.ai/de/start/quickstart/) · [Ihre erste Stunde](https://docs.olivares.ai/de/how-to/first-hour/) · [Sichern und wiederherstellen](https://docs.olivares.ai/de/how-to/backup-and-restore/) · [Upgrade und Rollback](https://docs.olivares.ai/de/how-to/upgrade-and-rollback/) · [Netzwerkziele](https://docs.olivares.ai/reference/network-destinations/) (englisch) · [Alle Module](https://docs.olivares.ai/de/reference/modules/overview/).

Wie alles zusammenpasst: [`ARCHITECTURE.md`](../ARCHITECTURE.md). Alle Konnektoren: [`connectors/README.md`](../../connectors/README.md). Was sich geändert hat: [`CHANGELOG.md`](../../CHANGELOG.md).

## Sicherheit

Eine Schwachstelle gefunden? Melden Sie sie vertraulich über [`SECURITY.md`](../../SECURITY.md). Olivares AI hat keine verpflichtende Telemetrie. Olivares AI Community ruft Olivares AI nie auf. Eine Self-Serve-Lizenz für Olivares AI Engineer oder Olivares AI Business erfordert eine einmalige Online-Aktivierung beim Lizenzdienst (`licenses.olivares.ai`) und erneuert alle 12 Stunden eine 72-Stunden-Lease, solange der Dienst erreichbar ist; Update- und Paketkanal-Befehle kontaktieren den Dienst ebenfalls bei Ausführung. Für den Betrieb ohne ausgehende Verbindungen zu Olivares AI nutzen Sie Olivares AI Community oder eine Offline-Vertragslizenz von Olivares AI Enterprise. Kann eine Prüfung an einem der vier deny-closed Enforcement Points nicht entscheiden, läuft die Aktion nicht. [Sicherheitsmodell](https://docs.olivares.ai/de/explanation/security/security-model/) · [Eine Installation härten](https://docs.olivares.ai/de/how-to/security-hardening/).

## Mitwirken

Beiträge sind willkommen. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) erklärt die Einrichtung, das Sign-off und wie sich Konnektoren einfügen. [Verhaltenskodex](../../.github/CODE_OF_CONDUCT.md) · [Governance](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) sagt, wohin Fragen und Fehler gehören.

## Lizenz

Engine, Module und Konsole stehen unter **AGPL-3.0-only**; SDK, Konnektoren und Clients unter **Apache-2.0**: [`LICENSING.md`](../../LICENSING.md). Beiträge brauchen ein DCO-Sign-off (`git commit -s`) und die [CLA](../../.github/CLA.md). Bereitgestellt **ohne Mängelgewähr**, ohne jede Gewährleistung und ohne Haftung für Datenverlust, Betriebsunterbrechung oder entgangenen Gewinn: [`DISCLAIMER.md`](../../DISCLAIMER.md).
