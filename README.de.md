<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: Jedes KI-Tool. Ein Server. Jeder Browser." width="720">
</picture></a>

### Jedes KI-Tool. Ein Server. Jeder Browser.

Betreiben Sie die offiziellen KI-Coding-Agenten und lokale Modelle auf einem Linux-Server, der Ihnen gehört, für einen einzelnen Entwickler, ein Engineering-Team oder jede Abteilung, ohne dass auf irgendeinem Arbeitsplatz etwas installiert wird.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: jedes KI-Tool, ein Server, jeder Browser. Eine Sitzung von Claude Code in der Konsole von Olivares AI, mit Tabs für Antigravity, OpenCode, Kimi Code, Codex und Ollama, auf einem Server in Ihrem eigenen Netzwerk" width="840">
</picture></a>

**Sprachen:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · **Deutsch** · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Warum Olivares AI](#warum-olivares-ai) · [Funktionsumfang](#was-olivares-ai-community-bietet) · [Werkzeuge](#die-werkzeuge-die-olivares-ai-ausführt) · [Architektur](#architektur) · [Editionen](#editionen) · [Installation](#installation-unter-linux) · [Erste Stunde](#die-erste-stunde) · [Dokumentation](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Warum Olivares AI

Die meisten Teams führen KI-Tools Laptop für Laptop ein: auf jedem Rechner eine andere CLI, API-Schlüssel, die in Dotfiles kopiert werden, Sitzungen, die enden, sobald ein Laptop zugeklappt wird, und kein Weg, auf dem die IT oder die nicht technischen Abteilungen sicher dazukommen.

Olivares AI ist der KI-Server einer Organisation. Die IT installiert ihn einmal auf einem Rechner im Netzwerk und verwaltet ihn dort. Alle anderen öffnen `https://<host>:8443` in einem beliebigen Browser, und auf ihren Arbeitsplätzen wird nichts installiert. Er dient einer einzelnen Person, einem Team von zehn oder einem Unternehmen mit Hunderten.

Er führt die offiziellen KI-Tools so aus, wie ihre Hersteller sie liefern, zuerst Claude Code, und baut sie nicht nach. Olivares AI startet jedes Tool, verbindet es mit Personen, Ordnern, Konten und lokalen Modellen, verwahrt die Geheimnisse, die es braucht, grenzt es mit dem Linux-Kernel ein und hält in einem signierten Protokoll fest, was lief.

| Prinzip | Was es in der Praxis bedeutet |
|---|---|
| **Offizielle Tools, unverändert** | Das eigene Programm jedes Herstellers, so wie es ausgeliefert wird, neben den lokalen Modell-Runtimes, die Sie betreiben. |
| **Sitzungen auf dem Server** | Die Arbeit läuft dort, wo Ihre Repositorys, GPUs, Hosts und Datenbanken sind. Eine Sitzung läuft weiter, wenn ein Laptop zugeklappt wird, und lässt sich in jedem Browser wieder öffnen. |
| **Privat durch den Kernel** | Die Sitzungen, Transkripte und Konten jeder Person gehören ihr, auch die des Administrators, und jede Sitzung läuft unter Linux eingegrenzt. |
| **Schlüssel, die Agenten nutzen und niemand liest** | Ein gespeicherter Provider-Schlüssel bleibt auf dem Server: Jede Sitzung erhält ein eigenes Token, nie den Schlüssel. |
| **Unbegrenzt viele Personen in jeder Edition** | Beginnen Sie kostenlos mit Olivares AI Community (AGPL-3.0), für eine Person oder ein ganzes Unternehmen. Keine Edition zählt Plätze. |

Dieses Repository ist **Olivares AI Community**: der Open-Source-Server, die Engine und die eingebettete Webkonsole. Betreiben Sie die offiziellen KI-Tools auf Ihrem eigenen Server und arbeiten Sie im Browser damit: Sitzungen, Chat, Ihre eigenen Provider, ein Terminal, Dateien, Änderungen und Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Die Übersicht der Konsole von Olivares AI Community für die Organisation Larkspur Freight: die heutigen Sitzungen und Freigaben, die Anfragen, die auf Sie warten, und die Sitzungen bei der Arbeit mit den offiziellen KI-Tools">
</picture>
<br><sub><b>Übersicht</b>: was auf Sie wartet, abgeglichen mit Ihren Regeln, und jede Sitzung bei der Arbeit mit ihrem Werkzeug, ihrem Modell und ihren Kosten.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Eine Sitzung von Claude Code in der Konsole von Olivares AI Community: das Gespräch, der Diff der Bearbeitung an der Checkout-Komponente und der Bereich Änderungen mit den Dateien, die die Sitzung geändert hat">
</picture>
<br><sub><b>Sitzung</b>: das Gespräch, der Diff jeder Bearbeitung und die Dateien, die die Sitzung geändert hat, bereit für Git und einen Pull Request.</sub>
</div>

## Was Olivares AI Community bietet

- **Sitzungen, Chat und Subagenten.** Starten, verfolgen, lenken und stoppen Sie Sitzungen der offiziellen Werkzeuge im Browser, setzen Sie sie fort und verfolgen Sie jeden Tool-Aufruf und jeden Subagenten, während er läuft. [Die Werkzeuge](#die-werkzeuge-die-olivares-ai-ausführt) nennt die, die dieser Build ausführt.
- **Ihre eigenen Provider und lokalen Modelle.** Eine Anmeldung bei einem Anbieter, ein API-Schlüssel, ein Endpunkt oder ein lokales Modell (Ollama, vLLM, llama.cpp). Ein gespeicherter Schlüssel bleibt auf dem Server: Das Werkzeug erhält für seine Sitzung ein Token, nie den Schlüssel.
- **Ein echtes Terminal** in jeder Sitzung, auf dem Linux-Host neben dem Agenten, mit mehreren Terminals, Tabs und geteilter Ansicht.
- **Dateien, Änderungen und Git.** Dateien durchsuchen, hochladen und herunterladen, die Änderungen der Sitzung als Diff lesen und sie mit Git bis zum Pull Request bringen.
- **Lokale Benutzer, Backup und Update.** Keine Begrenzung der Personenzahl. Jede Installation sichert sich täglich selbst und testet wöchentlich eine Wiederherstellung.
- **Sitzungen, vom Betriebssystem eingegrenzt.** Unter Linux läuft jede Sitzung eingegrenzt, und die Sitzungen, Transkripte und Konten jeder Person gehören ihr, auch die des Administrators. Die Eingrenzung hängt vom Werkzeug und von der Verbindung ab: siehe [unterstützte Werkzeuge](https://docs.olivares.ai/de/reference/supported-tools/#die-begrenzung-hängt-von-der-verbindung-ab). Das Netzwerk gehört Ihrer Organisation: Router, Firewall, DNS und Linux Ihrer Organisation entscheiden, welche Adressen eine Sitzung erreicht, nicht Olivares AI ([Netzwerkziele je Werkzeug](https://docs.olivares.ai/reference/network-destinations/), englisch).
- **Ihre eigenen Freigaben, der Notstopp und das signierte Protokoll.** Sie beantworten die Bestätigungen und Fragen Ihres Agenten, ein Schalter stoppt alle Sitzungen, und ein hashverkettetes, mit Ed25519 signiertes Protokoll dessen, was gelaufen ist, lässt sich mit `olivares audit verify` prüfen.
- **Deny-closed-Prüfungen.** Olivares AI hat vier deny-closed Enforcement Points, die eine Aktion prüfen, bevor sie läuft. Olivares AI Community enthält zwei: den Claude-Code-Hook und das MCP-Tool-Call-Gate. Der Modell-Proxy gehört zu Olivares AI Engineer, die Delegation zwischen Agenten zu Olivares AI Business.

## Die Werkzeuge, die Olivares AI ausführt

Olivares AI führt jedes Werkzeug unverändert aus, das eigene Programm des Herstellers, dazu die Modelle, die Sie wählen, in einem Arbeitsbereich und unter einem gemeinsamen Regelwerk:

| Art | In diesem Build | Wie es sich verbindet |
|---|---|---|
| **Offizielle KI-Tools** | **Claude Code** zuerst; **Codex**, **Antigravity** (Googles Werkzeug), **Grok Build**, **OpenCode** und **Cursor CLI** | Die eigene Anmeldung des Herstellers, ein API-Schlüssel oder ein Provider, den Sie in Olivares AI hinzufügen. |
| **Aus der ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** und **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code und GLM Agent laufen auch mit einem Provider, den Sie in Olivares AI hinzufügen, und GitHub Copilot meldet sich über Olivares AI mit einem Gerätecode an. Muse Code läuft mit der Anmeldung, die das Home-Verzeichnis seines Profils bereits enthält: Es über Olivares AI anzumelden, ist in diesem Build noch nicht enthalten. |
| **Provider und lokale Modelle** | Schlüssel von Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi und Z.ai; OpenAI-kompatible Endpunkte; **Ollama**, **vLLM** und **llama.cpp** | Einmal auf dem Server hinzugefügt, sodass Cloud-Konten und die Modelle auf Ihren eigenen GPUs nebeneinander in einer Auswahl stehen. |

Jede Sitzung läuft vom Betriebssystem eingegrenzt; wie weit die Eingrenzung reicht, hängt vom Werkzeug ab und davon, wie es sich anmeldet oder verbindet. Was jedes Werkzeug in einer Sitzung kann und wie weit die Eingrenzung je Anmeldeart reicht: [unterstützte Werkzeuge](https://docs.olivares.ai/de/reference/supported-tools/).

## Architektur

Olivares AI ist ein einziges selbst gehostetes Go-Binary für Linux mit eingebetteter Webkonsole: **33 Module** und **136 Integrationen** hinter einer REST-API, einer fokussierten gRPC-Teilmenge, einer CLI und einem Terraform-Provider. Seine Daten speichert es ab Werk in SQLite oder in PostgreSQL mit erzwungener Row-Level-Security.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Architektur von Olivares AI: offizielle KI-Tools, lokale Modelle, MCP-Server, Skills und Gedächtnis sowie 136 Integrationen verbinden sich mit einem selbst gehosteten Linux-Server; darin ein Go-Binary mit eingebetteter Webkonsole, 33 Module, jedes eingegrenzt, Richtlinien an vier deny-closed Enforcement Points und ein signiertes Audit-Protokoll über SQLite oder PostgreSQL; der Server stellt die Webkonsole, die REST- und gRPC-APIs, Host-Terminals und Git sowie die CLI bereit">
</picture>
</div>

Wie alles zusammenpasst, seine Vertrauensgrenzen und seine Paketübersicht: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Editionen

Keine Edition begrenzt die Zahl der Personen. Eine Lizenz ist jeweils auf einem Server aktiv.

| Edition | Preis | Was sie ist |
|---|---|---|
| **Olivares AI Community** | Kostenlos, AGPL-3.0 | Betreiben Sie die offiziellen KI-Tools auf Ihrem eigenen Server und arbeiten Sie im Browser damit: alles, was oben aufgeführt ist. |
| **Olivares AI Engineer** | US$19 pro Monat oder US$190 pro Jahr | Alles aus Olivares AI Community, dazu, was eine fortgeschrittene Person oder ein kleines Team verwaltet: das **Cockpit** für viele Sitzungen, die **Zugriffskarte**, **Regeln**, **Skills**, **Wissen**, das **Gedächtnis** der Agenten, **MCP-Server**, den Enforcement Point am Modell-Proxy, Nutzung und Limits (Ihre eigene, für Administratoren auch die jeder Person und die Gesamtnutzung), Ordner, die Personen gewährt werden, gemeinsame Provider und die Geheimnisse, die Ihre Agenten verwenden. |
| **Olivares AI Business** | US$99 pro Monat oder US$990 pro Jahr | Alles aus Olivares AI Engineer, dazu, was ein Unternehmen braucht: Jede Person meldet sich mit der Identität der Organisation an (interne Benutzer, LDAP/AD, Keycloak oder ein beliebiges SSO), **Gruppen und Abteilungen**, Ordner, Provider, Verbindungen und Geheimnisse, die Personen, Gruppen und Abteilungen gewährt werden, das **Mitgliederportal** für Personen, die nie ein Terminal öffnen, die Nutzung je Abteilung, die Kosten je Person und je Abteilung, Aufsicht, Export und Aufbewahrung des Protokolls sowie die Flotte. Seine Compliance Packs ordnen Nachweise **26 Framework-Katalogen** zu und erstellen Berichte für Ihr Sicherheitsteam und Ihre Auditoren. |
| **Olivares AI Enterprise** | Per Vertrag | Mehrere Organisationen in einer Bereitstellung und Standorte ohne Netzanbindung (Air-Gap). |
| **Olivares AI Server** | Olivares AI Community; eine Lizenz fügt Olivares AI Engineer oder Olivares AI Business hinzu | Das installierbare System auf AlmaLinux 10 mit SELinux im Modus enforcing (eine ISO, eine qcow2-Disk und ein OVA), das in die obigen Editionen startet. |

Eine Lizenz auf dem Server schaltet Olivares AI Engineer oder Olivares AI Business im lizenzierten Build frei ([Lizenz installieren](https://docs.olivares.ai/de/how-to/install-a-license/)). [Editionen vergleichen und kaufen](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [Was offen ist und was kommerziell](LICENSING.md)

## Installation unter Linux

Linux ist die Serverplattform: Sitzungen brauchen einen Linux-Host, und alle anderen verbinden sich über einen Browser auf einem beliebigen System. Wählen Sie eine Methode und kopieren Sie ihren Block. Jede Version ist signiert. Die Paket-Blöcke prüfen, was sie herunterladen, bevor sie es installieren, und das Docker-Image hat einen eigenen Prüfschritt ([einen Download selbst prüfen](INSTALL.md#verifying-a-release)). Die Installationsprüfung der Version deckt das `.rpm`-Paket unter AlmaLinux 10, das `.deb`-Paket unter Debian 12 und 13 sowie Ubuntu 24.04 und 26.04 LTS und das Container-Image ab: siehe [was qualifiziert ist](INSTALL.md#installation-qualification).

**Bevor Sie einen Paket-Block kopieren:** Er prüft die Signatur der Version mit `cosign` (Sigstore), das auf einem frisch installierten AlmaLinux, Debian oder Ubuntu fehlt; installieren Sie cosign zuerst ([eine Version prüfen](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** Das Paket legt einen `olivares`-Benutzer ohne Anmeldung und einen gehärteten Dienst an, bringt `git` mit und startet den Dienst auf einem laufenden systemd-Host selbst.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12, Debian 13, Ubuntu 24.04 LTS und Ubuntu 26.04 LTS.** Das Paket legt einen `olivares`-Benutzer ohne Anmeldung und einen gehärteten Dienst an und startet ihn auf einem laufenden systemd-Host selbst. Der Block führt zuerst `apt-get update` aus: Das Paket hängt von `git` ab, das die Paketlisten eines frischen Rechners möglicherweise noch nicht anbieten. Unter Ubuntu 24.04 und neuer lädt das Paket außerdem das AppArmor-Profil, mit dem Sitzungen ihre Benutzer-Namensräume anlegen können; mehr ist nicht nötig.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

Auf einem Host mit firewalld, dem Standard einer Server-Installation von AlmaLinux, erreichen andere Rechner die Konsole erst, wenn Sie ihre Ports öffnen: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. Unter Ubuntu mit ufw: `sudo ufw allow 'Olivares AI'`. Die Installationsmeldung des Pakets gibt den passenden Befehl aus.

Alle Dateien der Version: die <!-- release -->[Release-Seite](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Multi-Arch. Das Image basiert auf AlmaLinux 10, dem System von Olivares AI Server (mit Node.js 24 für die Agent-Werkzeuge), und läuft als Benutzer ohne Root-Rechte. Auf amd64 braucht es eine CPU mit x86-64-v2, die jeder 64-Bit-Prozessor von Intel und AMD etwa ab 2009 hat; ältere Prozessoren und die CPU-Modelle qemu64 und kvm64 virtueller Maschinen werden nicht unterstützt, geben Sie einer virtuellen Maschine also das CPU-Modell des Hosts oder x86-64-v2. Es lauscht auf allen Schnittstellen des Hosts; setzen Sie `127.0.0.1:` vor jedes `-p`, um es lokal zu halten. Laden Sie das Image:

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` ist die Adresse, die von anderen Rechnern aus geöffnet wird. Im Container sieht der Server nur den eigenen Namen und die eigenen Adressen des Containers; sein Zertifikat, die Adresse, die er ausgibt, und seine Passkeys richten sich daher nach dieser Einstellung: `hostname -f` liefert den vollständigen Namen dieses Hosts, denselben, den die Pakete ausgeben. Wird der Server unter einem anderen Namen erreicht, tragen Sie diesen Namen ein, mit dem Port, den das erste `-p` veröffentlicht.

Jedes Image ist schlüssellos mit Sigstore signiert. Der Block prüft mit cosign (muss installiert sein) die Signatur des Digests, den Sie gerade geladen haben, und bricht ab, wenn die Prüfung fehlschlägt. Bevor der Container läuft, holt er die Profile aus dem Image, denn Sitzungen brauchen das seccomp-Profil, das das Image mitliefert, und auf Hosts, deren AppArmor Benutzer-Namespaces beschränkt (Debian 13, Ubuntu 24.04 und neuer), das AppArmor-Profil, das der Block mit `sudo` lädt. `--security-opt systempaths=unconfined` erlaubt es eingegrenzten Mehrbenutzer-Sitzungen, ihr eigenes `/proc` zu mounten, während das Sitzungs-AppArmor-Profil jene Pfade sperrt, die Docker nicht mehr verdeckt. Er führt das Image über den Digest aus, den er geprüft hat, nicht über den Tag: siehe [Docker](INSTALL.md#docker) für Docker Compose (`deploy/compose/docker-compose.yml`) und [Windows](https://docs.olivares.ai/how-to/install-on-windows/) für `OlivaresAI-Setup-<version>-x64.exe` (geprüft über `checksums.txt` und `cosign`), `install.ps1` (WSL 2), Docker Desktop und das Server-ISO.
<!-- /install-blocks -->

## Die erste Stunde

1. **Lesen Sie das einmalige Einrichtungs-Token.** Es wird nur einmal ausgegeben und nur als Hash gespeichert. Nutzen Sie die Zeile für Ihre Installationsmethode:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   Die erste Zeile gilt für ein Paket: Das Journal, das auch andere Konten als root lesen können, zeigt das Token nie, daher erzeugt dieser Befehl eines und gibt es einmal in Ihrem Terminal aus. Die zweite Zeile gilt für Docker.
2. **Öffnen Sie die Konsole von einem anderen Rechner:** `https://<name>:8443`, wobei `<name>` der Hostname oder die Adresse des Servers ist. Ein Browser akzeptiert das Zertifikat nur für einen Namen, den es enthält. Wenn Personen einen anderen Namen eingeben werden, deklarieren Sie ihn vor dem ersten Start mit `OLIVARES_PUBLIC_URL` oder später unter **Einstellungen**, **Serveradresse**: [Installation in Ihrem Netzwerk](https://docs.olivares.ai/de/how-to/install-on-your-network/).
3. **Vertrauen Sie der Zertifizierungsstelle des Servers.** Der Server hat seine eigene Zertifizierungsstelle erzeugt und sein Zertifikat damit signiert, deshalb warnt der Browser. Laden Sie die Zertifizierungsstelle von `https://<name>:8443/v1/server/ca.crt` herunter oder öffnen Sie `https://<name>:8443/trust`, vergleichen Sie ihre Fingerabdrücke mit denen des Einrichtungspanels und fügen Sie sie auf jedem Rechner einmal dem Browser oder dem System hinzu. Hat Ihr Unternehmen bereits eine Zertifizierungsstelle, laden Sie stattdessen das Zertifikat des Unternehmens unter **Einstellungen**, **Zertifikat** hoch.
4. **Legen Sie den ersten Administrator an** mit dem Einrichtungs-Token, Ihrer E-Mail-Adresse und einem Passwort.
5. **Melden Sie ein Werkzeug an oder fügen Sie ein Modell hinzu.** Öffnen Sie **KI-Werkzeuge**, installieren Sie das gewünschte Werkzeug und schließen Sie seine eigene Anmeldung ab, oder fügen Sie unter **KI-Werkzeuge** einen API-Schlüssel oder ein lokales Modell hinzu.
6. **Starten Sie eine Sitzung.** Öffnen Sie **Sitzungen**, wählen Sie **Neue Sitzung**, ein bereites Werkzeug und einen Ordner und klicken Sie auf **Starten**.
7. **Fügen Sie die Personen hinzu, die ihn nutzen werden.** Öffnen Sie **Personen**, laden Sie jede Person ein und legen Sie ein Startpasswort fest. Jede Person wählt bei der ersten Anmeldung ihr eigenes Passwort, und ihre Sitzungen, Konten und ihr Tresor bleiben ihre eigenen.

Dieselben Schritte mit jedem Bildschirm: [Quickstart](https://docs.olivares.ai/de/start/quickstart/) · [Ihre erste Stunde](https://docs.olivares.ai/de/how-to/first-hour/).

## Dokumentation

Alles steht unter [docs.olivares.ai](https://docs.olivares.ai):

- **Einstieg:** [Was ist Olivares AI](https://docs.olivares.ai/de/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/de/start/quickstart/) · [Ihre erste Stunde](https://docs.olivares.ai/de/how-to/first-hour/)
- **Betrieb:** [Installation in Ihrem Netzwerk](https://docs.olivares.ai/de/how-to/install-on-your-network/) · [Sichern und wiederherstellen](https://docs.olivares.ai/de/how-to/backup-and-restore/) · [Upgrade und Rollback](https://docs.olivares.ai/de/how-to/upgrade-and-rollback/) · [Eine Installation härten](https://docs.olivares.ai/de/how-to/security-hardening/)
- **Referenz:** [Unterstützte Werkzeuge](https://docs.olivares.ai/de/reference/supported-tools/) · [Netzwerkziele](https://docs.olivares.ai/reference/network-destinations/) (englisch) · Olivares AI hat 33 Module und 136 Integrationen: [alle Module](https://docs.olivares.ai/de/reference/modules/overview/) · [alle Konnektoren](connectors/README.md) · Wie alles zusammenpasst: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Releases:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Sicherheit

Eine Schwachstelle gefunden? Melden Sie sie vertraulich über [`SECURITY.md`](SECURITY.md). Olivares AI hat keine verpflichtende Telemetrie. Olivares AI Community ruft Olivares AI nie auf. Ein mit einer Lizenz für Olivares AI Engineer oder Olivares AI Business aktivierter Server erneuert seine Lease beim Lizenzdienst; ein per Datei lizenzierter Server stellt keine Verbindung her. Kann eine Prüfung an einem der vier deny-closed Enforcement Points nicht entscheiden, läuft die Aktion nicht. [Sicherheitsmodell](https://docs.olivares.ai/de/explanation/security/security-model/) · [Eine Installation härten](https://docs.olivares.ai/de/how-to/security-hardening/).

## Mitwirken

Beiträge sind willkommen. [`CONTRIBUTING.md`](CONTRIBUTING.md) erklärt die Einrichtung, das Sign-off und wie sich Konnektoren einfügen. [Verhaltenskodex](CODE_OF_CONDUCT.md) · [Governance](GOVERNANCE.md).

## Support

Fehler und Fragen gehören in die GitHub-Issues und -Diskussionen: [`SUPPORT.md`](SUPPORT.md) sagt, wohin was. Olivares AI wird offen entwickelt. Wenn es Ihnen hilft, unterstützen Sie die Entwicklung über GitHub Sponsors oder spendieren Sie uns einen Kaffee auf Ko-fi. Sponsoren, die genannt werden möchten, stehen in [`SUPPORTERS.md`](SUPPORTERS.md). Ein Sponsoring ist kein Supportvertrag.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Lizenz

Engine, Module und Konsole stehen unter **AGPL-3.0-only**; SDK, Konnektoren und Clients unter **Apache-2.0**. Kommerzieller Code wird separat gebaut und ist nicht in diesem Repository enthalten; kommerzielle Lizenzen: `enterprise@olivares.ai`. Beiträge brauchen ein DCO-Sign-off (`git commit -s`) und die [CLA](CLA.md).

> Bereitgestellt **ohne Mängelgewähr**, ohne jede Gewährleistung und ohne Haftung für Datenverlust, Betriebsunterbrechung oder entgangenen Gewinn. Siehe [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Jedes KI-Tool. Ein Server. Jeder Browser.</strong> · Ground Truth für KI im Unternehmen · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + kommerziell</a></sub>

</div>
