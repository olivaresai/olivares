<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Jedes KI-Werkzeug. Ein Server. Jeder Browser. Die Übersicht der Konsole zeigt eine Anfrage, die eine Freigabe braucht, sechs laufende Sitzungen mit Claude Code, Antigravity, OpenCode, Kimi Code, Codex und einem lokalen Modell, die bereiten Werkzeuge und das geprüfte signierte Protokoll.">
</picture></a><br><sub>Gezeichnet mit Beispieldaten.</sub>

**Ihr eigener KI-Server.** Einmal unter Linux installieren, und alle arbeiten im Browser mit den offiziellen KI-Werkzeugen und Ihren lokalen Modellen: eine Person, ein Team oder ein ganzes Unternehmen.

[**Installieren**](#installieren) · [Erste Sitzung](#erste-sitzung) · [Was Sie bekommen](#was-sie-bekommen) · [Editionen](#editionen) · [Live-Demo](https://demo.olivares.ai) · [Dokumentation](https://docs.olivares.ai/de/)

[![Neueste Version](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · **Deutsch** · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## Installieren

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**Auf einem Linux-Server genügt ein Befehl.** Er erkennt Ihr System, installiert das signierte Paket und startet den Dienst:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Die Pakete sind auf AlmaLinux, Rocky Linux und RHEL 10, Fedora 44 und 45, Debian 12 und 13, Ubuntu 24.04 und 26.04 sowie openSUSE Leap 16 getestet. Die Befehle sind für `bash`, `sh` und `zsh`. In `fish` starten Sie zuerst `bash`.

Öffnen Sie danach `https://<server>:8443` auf einem beliebigen Computer und folgen Sie [Erste Sitzung](#erste-sitzung). Für den Paketmanager Ihres Systems oder eine andere Plattform öffnen Sie den passenden Block:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL und Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 und Fedora 45. Die SELinux-Richtlinie ist enthalten.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian und Ubuntu</b></summary>

Debian 12 und 13, Ubuntu 24.04 und 26.04. Das AppArmor-Profil ist enthalten.

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

Als root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

Auf jedem Host mit Docker Engine. Der Block nimmt die neueste Version, liest die Sicherheitsprofile der Sitzungen aus dem Image und startet den Server:

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

Das Einrichtungstoken steht im Protokoll des Containers:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

Dasselbe Image liegt unter `ghcr.io/olivaresai/olivares:$tag`, für amd64 und arm64. Mit einer Datei für Git, mit PostgreSQL und Backups: [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

In PowerShell, als Administrator. Der Befehl installiert die Linux-Version in einer eigenen WSL-2-Umgebung, startet sie mit Windows und öffnet die Konsole:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Es gibt auch ein Setup-Programm, `OlivaresAI-Setup-<version>-x64.exe`, in der [neuesten Version](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 oder neuer: [alle Schritte](https://docs.olivares.ai/de/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

Die Befehlszeile und die Konsole, mit Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Für Sitzungen auf dem Mac verwenden Sie [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 und OVA</b></summary>

Das Betriebssystem und Olivares AI in einem Image, für eine leere Maschine. Nach dem ersten Start ist alles bereit. Zum Herunterladen: die [neueste Server-Version](https://github.com/olivaresai/olivares-server/releases/latest).

| Wo | Image |
|---|---|
| Ein physischer Server oder eine beliebige virtuelle Maschine | `olivares-appliance-server-amd64.iso` |
| Dasselbe, mit GNOME-Desktop | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM und libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware und VirtualBox | `olivares-appliance-server-amd64.ova` |

Ab 2 vCPUs (x86-64-v3), 4 GB Arbeitsspeicher und 12 GB Festplatte: [Proxmox und vSphere, Schritt für Schritt](https://docs.olivares.ai/de/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

Mit einem Paket kommen neue Versionen mit den Updates des Systems. Der Fingerabdruck des Repository-Schlüssels ist `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

Weitere Wege, jeder mit seinen Befehlen: [Arch Linux, ein heruntergeladenes `.rpm`, `.deb` oder `.apk`, nur die Binärdatei, aus dem Quellcode](../INSTALL-OTHER-WAYS.md). So prüfen Sie den Download: [eine Version verifizieren](../../INSTALL.md#verifying-a-release).

## Erste Sitzung

1. **Zeigen Sie das Einrichtungstoken** auf dem Server an:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Öffnen Sie `https://<server>:8443`** in einem beliebigen Browser, am Computer oder am Telefon. Der Server signiert sein eigenes Zertifikat: Vertrauen Sie ihm einmal unter `https://<server>:8443/trust`.

   <details>
   <summary>Wenn eine Firewall läuft, öffnen Sie ihre Ports</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Legen Sie den Administrator** mit dem Token an.
4. Installieren Sie unter **KI-Werkzeuge** ein Tool und melden Sie sich an. Ein API-Schlüssel oder ein lokales Modell kommt unter **Anbieter**.
5. Wählen Sie unter **Sitzungen** einen Ordner und starten Sie.

Jeder Bildschirm im Einzelnen: [Ihre erste Stunde](https://docs.olivares.ai/de/how-to/first-hour/).

## Was Sie bekommen

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Eine Claude-Code-Sitzung in der Konsole: die Unterhaltung mit einem Push, der auf Freigabe wartet, ein Hauptagent mit drei Subagenten, der Diff einer Go-Datei mit den Schaltflächen Commit und Create PR und zwei Terminals mit go test und git diff.">
</picture><br><sub>Eine Sitzung: die Unterhaltung, ihre Subagenten, der Diff, der Pull Request und die Terminals. Gezeichnet mit Beispieldaten.</sub>
</p>

- **Alle offiziellen Werkzeuge, nebeneinander.** Jedes wird unverändert installiert, und jede Person nutzt ihr eigenes Konto. GLM Agent ist ein Community-Projekt, kein Produkt von Z.ai.
- **Ihre Schlüssel und Ihre Modelle.** Ein API-Schlüssel bleibt auf dem Server, und jede Sitzung bekommt ein eigenes Token. Lokale Modelle laufen mit Ollama, vLLM, llama.cpp oder LM Studio.
- **Arbeit, die weiterläuft.** Klappen Sie den Laptop zu, und die Sitzung läuft auf dem Server weiter. Am Telefon machen Sie weiter.
- **Terminal, Dateien und Git.** Mehrere Terminals, der Diff jeder Änderung und Git bis zum Pull Request.
- **Von Linux abgeschirmte Sitzungen.** Namespaces, seccomp und Landlock um jede einzelne. Sitzungen und Konten gehören der jeweiligen Person.
- **Sie entscheiden.** Geben Sie Wichtiges im Browser frei, stoppen Sie alle Sitzungen mit einem Schalter und prüfen Sie das signierte Protokoll mit `olivares audit verify`.
- **Keine Begrenzung der Personenzahl,** in keiner Edition.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Was jedes Werkzeug in einer Sitzung kann: [unterstützte Werkzeuge](https://docs.olivares.ai/de/reference/supported-tools/).

## Editionen

Der Preis gilt pro Server, ohne Begrenzung der Personenzahl. Jede Edition enthält die vorherige, und eine Lizenz schaltet sie auf Ihrem vorhandenen Server frei.

| | Für | Zusätzlich |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Kostenlos,&nbsp;AGPL-3.0 | Eine Person, eine Familie, ein erstes Team | Sitzungen, Chat, Ihre eigenen Anbieter, Terminal, Dateien, Git, Freigaben und das signierte Protokoll |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;US$&nbsp;im&nbsp;Monat | Eine erfahrene Person oder ein kleines Team | Viele Sitzungen auf einem Bildschirm, die Zugriffskarte, Regeln, Skills, Wissen, Gedächtnis, MCP-Server, Nutzung und Limits, geteilte Anbieter, Ordner für einzelne Personen und Geheimnisse, die Agenten nutzen und niemand liest |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;US$&nbsp;im&nbsp;Monat | Ein Unternehmen | Anmeldung über Ihr Verzeichnis (LDAP, SAML, OIDC, SCIM), Gruppen und Abteilungen, Verbindungen zu Ihren Servern, Datenbanken und APIs, ein Portal für alle, die nicht programmieren, Kosten pro Person und Abteilung und Nachweise für Audits |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>Nach&nbsp;Vertrag | Mehrere Organisationen oder ein Standort ohne Internet | Viele Organisationen in einer Installation und Installationen ohne Netzverbindung |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: sechs laufende Sitzungen auf einem Bildschirm in Claude Code, Antigravity, Kimi Code, Codex, OpenCode und Grok Build, mit Tests, einem Diff, einem Push, der auf Freigabe wartet, und einem lokalen Modell. Darunter die Aufgaben, die Übergaben zwischen Agenten und eine Karte dessen, was jede Sitzung gelesen, geschrieben und aufgerufen hat.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: ein Server für Entwicklung, Finanzen, Betrieb und Recht, mit den Personen aus dem Firmenverzeichnis. Ein Deployment wartet auf eine zweite Freigabe, die Finanzabteilung gleicht Rechnungen ohne Terminal mit Bestellungen ab, ein signiertes Ereignis startet einen Agenten, und ein Workflow vergleicht Verträge. Der Server hält die Schlüssel für GitHub, SSH-Server, PostgreSQL, HTTP-APIs und MCP-Server und führt das signierte Protokoll.">
</picture>
</p>

### Olivares AI Server

Das System, die Engine und die Werkzeuge in einem Image, für eine leere Maschine. [Installieren](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Was Olivares AI Server enthält: Personen, Programme, SSH und der Administrator kommen über die Ports herein, die firewalld öffnet. Die Engine enthält Anmeldung, Rollen, Freigaben, Notstopp, gespeicherte Schlüssel, den Proxy jeder Sitzung, das signierte Protokoll und Zertifikate. Jedes Werkzeug läuft hinter Namespaces, seccomp und Landlock, auf AlmaLinux 10 mit SELinux, firewalld und Cockpit.">
</picture>
</p>

[Editionen vergleichen](https://olivares.ai/pricing) · [Eine Lizenz aktivieren](https://docs.olivares.ai/de/how-to/install-a-license/) · [Demo ausprobieren](https://demo.olivares.ai)

## Dokumentation

[Schnellstart](https://docs.olivares.ai/de/start/quickstart/) · [Ihre erste Stunde](https://docs.olivares.ai/de/how-to/first-hour/) · [In Ihrem Netz](https://docs.olivares.ai/de/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/de/how-to/docker-deployment/) · [Sichern und wiederherstellen](https://docs.olivares.ai/de/how-to/backup-and-restore/) · [Aktualisieren](https://docs.olivares.ai/de/how-to/upgrade-and-rollback/) · [Härten](https://docs.olivares.ai/de/how-to/security-hardening/) · [Sicherheitsmodell](https://docs.olivares.ai/de/explanation/security/security-model/) · [Architektur](../ARCHITECTURE.md) · [Roadmap](../ROADMAP.md) · [Änderungen](../../CHANGELOG.md)

Olivares AI Community braucht keinen Lizenzschlüssel, sendet keine Telemetrie und nimmt nie Kontakt zu uns auf.

## Community

- Eine Frage oder eine Installation, die hängt: [Discussions](https://github.com/olivaresai/olivares/discussions).
- Ein Fehler: [ein Issue öffnen](https://github.com/olivaresai/olivares/issues/new/choose). Eine Sicherheitslücke: vertraulich, wie in [`SECURITY.md`](../../SECURITY.md) beschrieben.
- Eine Änderung: [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) erklärt die Einrichtung und das Sign-off.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Jedes KI-Werkzeug. Ein Server. Jeder Browser.</strong><br>
Server und Konsole: AGPL-3.0. SDK, Konnektoren und Clients: Apache-2.0. <a href="../../LICENSING.md">Lizenzen</a> · <a href="../../DISCLAIMER.md">Haftungsausschluss</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
