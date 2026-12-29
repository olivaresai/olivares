---
title: "Claude Code mit Olivares AI betreiben (Co-Deployment)"
description: "Co-Deployment von Olivares AI und einer Claude-Code-Laufzeit auf einem Linux-Rechner, secure by default, sodass die Engine Claude-Code-Sessions startet, governt und abbaut — über einen gemeinsamen Workspace, in vier Topologien."
---

Dies ist die **Operate**-Hälfte der Anthropic-first-Geschichte: nicht nur Claude Code
*beobachten* und *governen*, sondern es **dirigieren**. Olivares AI startet einen
echten `claude`-Prozess, brückt dessen I/O in einen governten Stream, verankert jeden
Lifecycle-Übergang im Audit-Ledger und baut ihn ab — über einen gemeinsamen Workspace, von
der API/dem CLI (und, später, dem Portal), **ohne SSH**. Diese Seite co-deployt beide
Hälften auf einem Linux-Host in vier Topologien, secure by default.

Für den Pfad des *kooperativen Beobachtens* (OTLP-Telemetrie → Access Map) siehe
[Claude Code verbinden](/de/how-to/connect-claude-code/); für den *Govern*-Pfad (PreToolUse-Hooks
als PEP) siehe das [govern-claude-code-Beispiel](https://github.com/olivaresai/olivares/tree/main/examples/govern-claude-code).
Diese Seite behandelt das **Co-Deployment**: die beiden Laufzeiten gemeinsam zum Laufen
bringen. Claude, Codex oder Grok nach vorhandener Laufzeit unter einem
Anbieterprofil zu starten: [Eine Anbieter-Session betreiben](/de/how-to/operate-provider-sessions/).

:::note[Wie Governance die Session tatsächlich erreicht]
Eine Session ist governt, weil **die Engine `claude`s stdin/stdout besitzt** — der
`stream-json`-Headless-Transport. Die Engine spawnt `claude` als Kindprozess (der native
procRunner) und brückt jeden NDJSON-Frame. Das funktioniert nur, wenn die Engine und
`claude` einen Ausführungskontext teilen (denselben Host oder denselben Container). Die
empfohlenen Topologien stellen sie genau aus diesem Grund zusammen; die gemischten
Topologien und ihre ehrlichen Einschränkungen stehen weiter unten.
:::

## Zwei Prinzipien, bevor Sie beginnen

1. **Opt-in.** Das Olivares-Image **enthält kein `claude`**. In Docker installiert Olivares AI
   die Agent-Tools in sein Daten-Volume und meldet sie über das Produkt an, wenn Sie sie
   anfordern; nativ erledigt das der Install-Zusatz unten. Wenn Sie kein governtes Claude
   Code betreiben, wird nichts installiert.
2. **Offizielle Quelle, niemals weiterverteilt.** Anthropics Bedingungen erlauben die
   Weiterverteilung des `claude`-Binaries nicht, daher **installieren wir es aus Anthropics
   offizieller, GPG-signierter Quelle** bei der Installation (nativ die signierten
   apt/dnf/apk-Repositories; im Image Anthropics signiertes Release, gegen denselben
   Schlüssel geprüft), gepinnt und mit deaktiviertem Auto-Updater. Wir liefern kein
   Drittanbieter-Binary aus. Sie können auch Ihr **eigenes** `claude` mitbringen und die
   Engine darauf zeigen lassen.

## Die vier Topologien auf einen Blick

| # | Olivares AI | Claude Code | Wie die Engine es dirigiert | Status |
|---|----------|-------------|----------------------------|--------|
| 1 | Docker | Docker | **Derselbe Container** (das Standard-Image), procRunner-Kind | **Empfohlen** (gleicher governter Pfad wie 2) |
| 2 | Nativ | Nativ | Derselbe Host (systemd), procRunner-Kind | **Empfohlen**, end-to-end smoke-getestet |
| 3 | Docker | Nativ (Host) | Cross-Namespace — so nicht governbar | Stattdessen co-lokalisieren (siehe unten) |
| 4 | Nativ | Container pro Session (podman oder Docker) | Container pro Session über die Container-CLI | Verfügbar, wo der Host podman oder Docker hat |

Die beiden **co-lokalisierten** Topologien (1, 2) sind der sichere Standard. Topologie 2
(nativ) ist end-to-end durch [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh)
getestet; Topologie 1 nutzt **denselben** governten procRunner-Pfad, und die CI führt die
Prüfung der Agent-Laufzeit des Images aus (`scripts/qualify-container-agent-runtime.sh`). Topologie 3 will den Governor und das Governte in *verschiedenen* Namespaces, was die
Engine nicht überbrücken kann. Topologie 4 startet den Session-Container mit der eigenen
Container-CLI des Hosts und braucht daher keinen Docker-API-Zugriff. Beide sind in
[Gemischte Topologien](#gemischte-topologien-3-und-4) ausbuchstabiert.

---

## Topologie 1 — beide in Docker (empfohlen)

Der Standard-Engine-Container betreibt auch `claude`: Olivares AI installiert die Agent-Tools in
sein Daten-Volume und meldet sie über das Produkt an. Non-root,
schreibgeschütztes Root-Dateisystem — die Haltung des Basis-Compose, ohne zweites Image und
ohne Override-Datei.

### Hochfahren

Pinnen Sie die Engine per Digest und verifizieren Sie sie zuerst:

```sh
# resolve the latest release, verify its image by digest, and start Compose with that digest
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
export OLIVARES_IMAGE="$img" &&
export OLIVARES_BIND=127.0.0.1 &&
docker compose -f deploy/compose/docker-compose.yml up -d
```

### Claude Code installieren und anmelden

Über **KI-Werkzeuge** in der Konsole oder mit der CLI:

```sh
olivares tool install claude
olivares tool login claude
```

Der Befehl meldet mit einem Claude-Abonnement an. Für ein Konto der Anthropic Console, das
nach Verbrauch abgerechnet wird, führen Sie `olivares tool login claude --method console` aus. In
**KI-Werkzeuge** fragt **Anmelden**, welches der beiden Sie möchten.

Das Tool liegt im Daten-Volume, und die Anmeldung gehört Ihrer Organisation; Sessions nutzen
nie eine Anmeldung aus dem Home des Server-Kontos.

---

## Topologie 2 — beide nativ (kein Docker)

Engine und `claude` auf dem Host; systemd betreibt die Engine, die `claude` dirigiert. Der
Workspace liegt unter `/var/lib/olivares/workspaces`.

### Herunterladen, prüfen, dann ausführen

Leiten Sie das Installationsskript nie in eine Shell. Prüfen Sie die signierte
Prüfsummenliste des Releases, checken Sie genau den Commit aus, den sie nennt, und führen
Sie das Skript aus diesem Checkout aus. Es liest `install.sh` und seine Paketdateien dann
aus dem Checkout, nie aus einem Branch. Der Block läuft in einer Subshell mit `set -eu`: Er
bricht beim ersten fehlgeschlagenen Schritt ab und startet das Skript nie nach einer
fehlgeschlagenen Prüfung.

```sh
(
set -eu
cd "$(mktemp -d)"
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}"
base="https://github.com/olivaresai/olivares/releases/download/$tag"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
curl -fsSLO "$base/release-commit.txt"
cosign verify-blob \
  --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep ' release-commit.txt$' checksums.txt | sha256sum --check
git clone https://github.com/olivaresai/olivares.git
cd olivares && git checkout --detach "$(cat ../release-commit.txt)"
OLIVARES_TOPOLOGY=native OLIVARES_VERSION="$tag" sh scripts/install-agentops.sh
)
```

Es erkennt die native Topologie automatisch, installiert das **verifizierte** Engine-Binary
(das cosign-gegatete `install.sh`), installiert `claude` aus dem signierten
apt/dnf/apk-Repository (mit Key-Fingerprint-Verifikation — oder
`OLIVARES_CLAUDE_INSTALL=byo` zum Überspringen), erstellt den No-Login-`olivares`-Service-User
und das Workspace-Verzeichnis und legt das gehärtete systemd-Override + Env-Beispiel ab. Es
startet **keine** Governance-Plane automatisch — eine zu betreiben ist Ihre ausdrückliche
Entscheidung.

### Was der Installer verdrahtet (und warum)

- `packaging/systemd/olivares.service.d/agentops.conf` — ein Drop-in, das dem dirigierten
  `claude` ein beschreibbares `HOME` für `~/.claude` gibt (unter `/var/lib/olivares`
  gehalten), sicherstellt, dass das Workspace-Verzeichnis existiert, und die
  Dateisystem-Richtlinie der Basiseinheit wiederholt: `ProtectSystem=full`,
  `ProtectHome=false`, `PrivateTmp=false` und `MemoryDenyWriteExecute=false` (die
  `claude`-Laufzeit JIT-kompiliert und braucht W→X-Speicher). Home-Verzeichnisse und
  `/tmp` bleiben für die Engine sichtbar, damit die gewählten Ordner erreichbar bleiben;
  das `claude` jeder Session und seine stdio-MCP-Server laufen stattdessen unter der
  ordnerbezogenen Landlock-Eingrenzung des Produkts. Jede andere Härtungsdirektive der
  Basiseinheit bleibt in Kraft.
- `/etc/olivares/agentops.env` — die Session-Runtime-Konfiguration (Token-Datei, TTL,
  optionale Gateway-Basis-URL, optionaler BYO-`claude`-Pfad).

Dann, bewusst:

```sh
sudo nano /etc/olivares/agentops.env     # wire the short-lived inference token (refresher)
sudo systemctl enable --now olivares     # listens on every interface by default
```

:::note[Warum es keinen separaten `claude`-Service gibt]
Ein langlaufender `claude`-Daemon würde sein stdin/stdout außer Reichweite der Engine
bringen — und der governte Transport *ist* stdio. Daher startet und besitzt die Engine den
`claude`-Prozess selbst; die „Runtime-Unit" ist der eigene Service der Engine,
konfiguriert für die Operate-Rolle durch das Drop-in.
:::

---

## Die erste governte Session starten

Gleiche Schritte in beiden co-lokalisierten Topologien. Authentifizieren Sie das CLI,
registrieren Sie den gemeinsamen Workspace, starten Sie:

```sh
export OLIVARES_SERVER_URL=https://127.0.0.1:8443
export OLIVARES_TOKEN=<your-api-token>
export OLIVARES_TENANT=<your-tenant-id>

# 1) register the shared workspace (the session's working dir; jailed file API on top)
olivares agent workspace add /var/lib/olivares/workspaces/project-x --name project-x --mode rw --dlp off

# 2) launch a governed session over the stream-json transport
olivares agent session create --transport stream-json \
  --permission-mode acceptEdits --model opus \
  --workspace <workspace-ref> --isolation native

# 3) attach to its live, bridged I/O (lossless replay from a cursor); send input; stop
olivares agent session attach <run-ref>
olivares agent session input  <run-ref> --line '{"type":"user","message":{"role":"user","content":"…"}}'
olivares agent session stop   <run-ref>
```

`--dlp off` registriert den Ordner ohne Inhaltsklassifizierung, die Olivares AI Community nicht enthält. Ab Olivares AI Engineer kann die Option entfallen; gelesene Inhalte werden dann gekennzeichnet.

Jeder Übergang (`created → launched → … → stopped`) wird **im signierten Audit-Ledger
verankert** (`olivares agent session events <run-ref>`); die Workspace-Datei-API
(`olivares agent workspace files|get|put|…`) ist eingesperrt und auditiert. Der
Reproduzierbarkeitsvertrag für all dies ist [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh),
das das native Co-Deployment gegen ein hermetisches Fake-`claude` hochfährt und festsetzt,
dass die Session end-to-end governbar ist.

:::note[`--isolation container` braucht podman oder Docker auf dem Host der Engine]
`native` ist der Standard. `container` führt die Session in einem eigenen Container aus, wo
der Host podman oder Docker hat (siehe
[Topologie 4](#topologie-4--olivares-ai-nativ-claude-in-einem-container-pro-session)); wo er keins von beidem hat, und für `sandbox`, das noch kein Runner
bereitstellt, **verweigert** die Engine den Start mit HTTP 422 (`isolation_unsupported`),
bevor ein Lauf, ein Workspace-Verzeichnis oder Zugangsdaten angelegt werden. Führen Sie
`olivares doctor` aus, um zu sehen, welche Laufzeit die Engine gefunden hat.
:::

:::caution[`bypassPermissions` gehört hinter Governance]
`claude` headless mit einem permissiven `--permission-mode` (`bypassPermissions`,
`dontAsk`) auszuführen, ist genau dann, wenn Sie die Governance-Plane wollen. Die
allowlist-basierte Umgebung der Engine leakt nie ein `OLIVARES_*`/`ANTHROPIC_*`-Secret an
den Agenten, und der PreToolUse-PEP / das Budget / der Kill-Switch entscheiden, was
die Session tatsächlich tun darf.
:::

---

## Gemischte Topologien (3 und 4)

Diese teilen den Governor und das Governte über eine Container-Grenze auf. Seien Sie
klarsichtig darüber, was das kostet.

### Topologie 3 — Olivares AI in Docker, Claude auf dem Host

Es gibt **keinen sauberen governten Pfad**: Eine containerisierte Engine kann das stdio
eines Prozesses in den Namespaces des Hosts nicht besitzen, und der governte Transport ist
stdio. Ein Host-`claude` zu erreichen würde erfordern, den Host-PID-Namespace und Mounts in
den Engine-Container zu teilen — eine große, bewusste De-Isolation, die den Sinn des
Einschließens der Engine zunichtemacht. **Stattdessen co-lokalisieren**: Betreiben Sie
beide im Standard-Image (das *ist* Topologie 1) oder beide nativ (Topologie 2). Dies ist
eine reale Grenze, benannt statt überdeckt.

### Topologie 4 — Olivares AI nativ, Claude in einem Container pro Session

Jede Session läuft in einem eigenen, brandneuen Container: Das Root-Dateisystem ist
schreibgeschützt, keine Capability bleibt erhalten, keine Berechtigung kann hinzugewonnen
werden, und die Session sieht nur ihren Workspace, das Konto-Home des Werkzeugs und das
Programm des Werkzeugs selbst, vom Host eingebunden. Die Engine startet ihn mit der
Container-CLI des Hosts (`podman run` oder `docker run`) und brückt dessen stdio genau wie
bei einem nativen Kindprozess. Die Engine braucht keinen Docker-Socket und kein
zusätzliches Privileg: Sie führt die CLI als ihr eigener Benutzer aus, und das ist mit
podman rootless.

```bash
olivares session start . --isolation container
```

**Die Laufzeit.** Die Engine verwendet podman, wenn es installiert ist, sonst Docker; podman
liefern AlmaLinux und RHEL 10 mit. `OLIVARES_SESSION_CONTAINER_RUNTIME` legt `podman` oder
`docker` fest oder schaltet die Container-Isolation auf `off`. Um Docker CE auf einem
Olivares AI Server zu verwenden, installieren Sie es aus dem offiziellen Docker-Repository
Ihrer Distribution, entfernen Sie `podman-docker` (es besitzt den Befehl `docker`) und
setzen Sie `OLIVARES_SESSION_CONTAINER_RUNTIME=docker`. Starten Sie die Engine neu;
`olivares doctor` zeigt die gefundene Laufzeit.

**Rootless podman bei einer Paketinstallation.** Der Dienst aus dem Paket hat `NoNewPrivileges=true`. Rootless
podman kann deshalb seinen Benutzer-Namespace nicht aus ihm heraus einrichten. Behalten Sie die Einstellung
bei, denn sie schützt den Server, und schalten Sie einmal den podman-Dienst des Kontos `olivares` ein. Die
Engine findet ihn und startet ihre Container darüber, unter demselben Konto:

```bash
sudo systemctl --user -M olivares@ enable --now podman.socket
```

Solange dieser Dienst aus ist, antwortet podman mit `cannot set user namespace`, und die Container-Session
startet nicht. Native Sessions sind nicht betroffen. Ein Olivares AI Server wird mit eingerichtetem podman
geliefert.

**Wo Container-Sessions starten.** Der erste Prozess des Containers ist das eigene Programm
der Engine: Es prüft, dass jeder im Container eingebundene Ordner der Ordner ist, den die
Engine geprüft hat (dasselbe Gerät und derselbe Inode), und startet erst dann das
Werkzeug. Dafür braucht es eine Laufzeit, die den Container auf dem eigenen Linux-Kernel
der Engine ausführt, als Benutzer der Engine: podman, rootless oder rootful, oder Docker
Engine. Wo die Prüfung nicht möglich ist, verweigert die Engine die Session und nennt die
Laufzeit: eine Laufzeit in einer virtuellen Maschine (Docker Desktop, podman machine), eine
Engine, die nicht unter Linux läuft, oder ein Container-Benutzer, der nicht der der Engine
ist (rootless Docker, Docker mit `userns-remap`). Ein Ordner, dessen Name bei der
Erstellung des Containers anderswohin führte, wird mit HTTP 409 verweigert und im
Audit-Ledger aufgezeichnet.

**Das Image.** `OLIVARES_SESSION_CONTAINER_IMAGE` benennt es. Der Standard,
`localhost/olivares-session:latest`, wird aus `packaging/container/session/Containerfile`
gebaut: eine Shell, `git`, `ssh`, `curl`, `jq` und `rg` auf Debian 13, und nichts vom
Werkzeug oder dessen Einstellungen, die der Host einbindet. Die Pakete installieren das
Rezept; bauen Sie das Image einmal, aus dem Paket oder aus einem Quell-Checkout
(`docker build` nimmt dieselben Argumente). Aus dem Paket:

```bash
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

**Wenn Sie podman nach Olivares AI installiert haben,** starten Sie den Benutzer-Manager des Kontos `olivares` vor dem Bauen einmal neu. Sonst bricht der Build beim ersten `RUN`-Schritt ab, und podman warnt mit `couldn't determine address of session bus`. Sessions laufen unter diesem Manager. Tun Sie es daher, wenn keine Session läuft. Ein Neustart des Servers bewirkt dasselbe.

```bash
sudo systemctl restart "user@$(id -u olivares).service"
```

Aus einem Quell-Checkout:

```bash
podman build -f packaging/container/session/Containerfile -t localhost/olivares-session:latest packaging/container/session
```

Image-Speicher gehören einem Benutzer: Bauen Sie es als der Benutzer, als der die Engine
läuft, und führen Sie `olivares doctor` als dieser Benutzer aus, um es zu prüfen. Solange
das Image fehlt, sagt `olivares doctor` das, die Startbereitschaft der Session meldet
`container_image_missing`, und ein Container-Start wird mit HTTP 422 verweigert, bevor
etwas startet. Benennen Sie Ihr eigenes Image mit dem Präfix `localhost/`, damit es geprüft
wird; ein anders benanntes Image zieht die Laufzeit bei der ersten Verwendung, und es wird
nicht geprüft. Ihr eigenes Image muss mit dem Werkzeugprogramm des Hosts kompatibel sein,
das in es eingebunden wird, und enthalten, was das Werkzeug aufruft: eine Shell und `git`.

**Rootless und Labels.** podman läuft rootless, wenn die Engine als ein anderer Benutzer
als root läuft, so wie der Dienstbenutzer eines Servers sie betreibt. Eine Engine, die als
root läuft, bekommt rootful Container, so wie sie root-Sessions bekommt. Auf einem Host, der
SELinux durchsetzt, tragen die Einbindungen der Session das Label `z`, das das Label des
Ordners und des Konto-Homes dauerhaft ändert; ein großer Ordner braucht Zeit zum
Neu-Labeln.

**Governance und Netzwerk.** Ein Server, der Werkzeugaufrufe mit Hooks governt (der
Standard), hält sie im Container. Das Hook-Programm und die Einstellungen des Laufs werden
schreibgeschützt eingebunden, die Managed Settings von Claude Code des Hosts werden dort
eingebunden, wo der Container sie liest (`/etc/claude-code`), und ein Hook, der im Image
nicht laufen kann (andere Architektur, kein `/bin/sh`), blockiert den Werkzeugaufruf,
statt ihn durchzulassen. Die Hooks rufen die Engine über ihre Loopback-Adresse auf. Eine
Session, die an einen Anbieter unter Anbieter gebunden ist, auch an einen lokalen
Ollama-Endpunkt, erreicht ihn über einen Proxy auf der Engine-Seite, der den Schlüssel der
Organisation behält und ihn nur Anfragen an den gebundenen Endpunkt hinzufügt;
Loopback-Relays tragen Anbieter- und Hook-Anfragen. Lassen sie sich nicht einrichten,
startet die Session nicht. Gebunden oder nicht, der Container behält das eigene Netzwerk
seiner Laufzeit, auch auf SELinux-Hosts: Ein Programm in der Session kann sich ohne diesen
Proxy direkt mit dem Netzwerk Ihrer Organisation und dem Internet verbinden, aber nie mit
dem Loopback dieses Servers. Begrenzen Sie seine übrigen Ziele, auch die Metadaten-Adressen
Ihrer Cloud, in der Firewall des Servers, und lassen Sie Port 53 an einer Adresse offen,
die der Server auch als DNS-Resolver nutzt.

**Image-Anforderungen.** Ein Werkzeug, das eine einzelne Programmdatei ist, funktioniert;
eines, das ein eigenes Verzeichnis daneben oder eine Laufzeit wie Node braucht, braucht ein
Image, das sie enthält. Das Image braucht `/bin/sh`, `git` und was das Werkzeug aufruft.
Zugewiesene Skills und Git-Worktrees brauchen native Isolation. Die Co-Lokation, das
Standard-Image, bleibt der Standard.

---

## Sicherheitshaltung (alle Topologien)

- **Veröffentlichte Ports.** Docker Compose veröffentlicht HTTPS und gRPC standardmäßig
  auf allen Host-Schnittstellen (`0.0.0.0`). Mit `OLIVARES_BIND=127.0.0.1`, wie im Befehl
  oben, beschränken Sie sie auf diesen Host. Die Engine lauscht im Container auf
  `0.0.0.0`; die Host-Port-Zuordnung steuert den Zugriff. Auch native/systemd-Listener
  binden standardmäßig alle Schnittstellen; konfigurieren Sie ihre Listen-Adressen.
- **Non-root, Least Privilege.** uid/gid 65532, schreibgeschütztes Root-Dateisystem,
  `cap_drop: ALL`, `no-new-privileges` (Docker) / die Kernel- und Namespace-Direktiven
  `Protect*`/`Restrict*`, wobei Home-Verzeichnisse und `/tmp` sichtbar bleiben, W^X erlaubt
  ist und jede Session per Landlock auf ihren Ordner eingegrenzt wird (systemd).
- **Minimal-Data, allowlist-basierte Env.** Das Kind-`claude` erbt nur eine explizite
  Allowlist (PATH, HOME, Locale…) plus das In-Memory-Inferenz-Token — **keine**
  `OLIVARES_*`-Signing-Keys, **kein** ambientes `ANTHROPIC_*`/`CLAUDE_CODE_*`, das die
  geprägte Credential überschatten könnte.
- **Verifizierte Supply Chain.** Die Engine ist cosign-signiert (verifizieren Sie sie /
  pinnen Sie per Digest); `claude` installiert aus Anthropics signierten Repos mit
  gepinntem Key-Fingerprint. Der Installer **verweigert es, eine unverifizierte Engine zu
  betreiben**, ohne Umgehung der Verifikation.
- **Verankertes Audit.** Jeder Lifecycle-Übergang und jede Workspace-Mutation wird im
  hash-verketteten, signierten Ledger per `PayloadHash` versiegelt — die Bytes von Dateien
  und der Inhalt von Frames werden nie persistiert.

## Siehe auch

- [Claude Code verbinden](/de/how-to/connect-claude-code/) — der kooperative Beobachtungspfad.
- [Sicherheit & Härtung](/de/how-to/security-hardening/) — die Baseline-Haltung der Engine.
- [Ein Release verifizieren](/de/how-to/verify-a-release/) — cosign / SBOM / SLSA-Verifikation.
- [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification) — die Install-Matrix.
