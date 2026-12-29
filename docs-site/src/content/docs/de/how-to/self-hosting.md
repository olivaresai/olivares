---
title: Olivares AI selbst hosten
description: >-
  Betreiben Sie Olivares AI selbst (einzelne Binärdatei, Docker Compose oder Kubernetes)
  mit sicheren Voreinstellungen: keine Standard-Anmeldedaten, ein einmaliger Setup-Token,
  TLS aktiv und keine verpflichtende Telemetrie.
---

> Deployment-Pakete werden über den Olivares AI Business-Kanal bereitgestellt; ihre Veröffentlichung ist hier nicht bestätigt. Prüfen Sie das Chart-Paket und den Herausgeber anhand der Kanalanleitung, bevor Sie das lokale Chart verwenden. Das Manifest-Beispiel nutzt eine von Olivares AI Business bereitgestellte Datei namens `business-install.yaml`. Die Installation ohne Netz erfordert Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Die Release-Artefakte von Olivares AI <!-- release -->`1.0.7`<!-- /release --> sind mit cosign / Sigstore signiert und enthalten SBOM- und SLSA-Provenienz-Attestationen. Prüfen Sie jedes heruntergeladene Artefakt vor der Ausführung.

Olivares AI ist **zuerst für den Eigenbetrieb gemacht**. Das ganze Produkt ist eine statische
Binärdatei mit eingebetteter Weboberfläche. Die einfachste Bereitstellung ist deshalb eine
einzige Datei; für mehrere Knoten und den Produktivbetrieb gibt es Compose und Kubernetes.
Jeder Weg hat dieselben sicheren Voreinstellungen: keine Standard-Anmeldedaten, ein einmaliger
Setup-Token und aktives TLS.

Es gibt keine verpflichtende Telemetrie. Olivares AI Community ruft Olivares AI nie auf. Olivares AI Engineer und Olivares AI Business aus dem Onlinekauf rufen `licenses.olivares.ai` auf, um die Lizenz zu aktivieren und ihre 72-Stunden-Lease zu erneuern. Ein Vertrag für Olivares AI Enterprise kann eine Lizenz enthalten, die der Server selbst prüft, ohne diesen Aufruf. Alles andere, was Ihr Netzwerk verlässt, richten Sie selbst ein oder starten Sie selbst: Aufrufe an Ihre Modell-APIs, SIEM- und Webhook-Ausgaben, einen externen Embedding-Anbieter, `olivares upgrade`.

Dieser Leitfaden ist die **Entscheidungsseite** zur Bereitstellung — die Optionen und
ihre sicheren Standardeinstellungen auf einen Blick. Für die schrittweise Installation
jedes Szenarios führen die Erste-Schritte-Tutorials jeden Weg von Anfang bis Ende durch:
[Single Node (systemd)](/de/tutorials/getting-started/single-node/) ·
[Docker Compose](/de/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/de/tutorials/getting-started/kubernetes/) ·
[air-gapped](/de/tutorials/getting-started/air-gapped/). Um die Artefakte zuerst
kryptografisch zu verifizieren, siehe [Überprüfen, was Sie heruntergeladen haben](/de/how-to/verify-a-release/);
für getrennte Standorte siehe
[Installation in einer air-gapped-Umgebung](/how-to/air-gap-install/).

**NATS-Ereigniszustellung:** Die Core-NATS-Brücke und NATS JetStream benötigen Olivares AI Business Identity & Scale. Olivares AI Community stellt Ereignisse innerhalb des Prozesses zu.

## Sichere Standardeinstellungen (alle Wege)

| Standard | Verhalten |
|---|---|
| **Anmeldedaten** | keine. Der erste Start gibt einen **einmaligen, nur einmal verwendbaren Setup-Token** aus (`olst_…`); damit erstellen Sie den ersten Administrator. |
| **TLS** | standardmäßig aktiviert. `--insecure` (Klartext) ist nur für die lokale Entwicklung auf localhost gedacht. |
| **Bind** | standardmäßig **alle Schnittstellen** (`:8443`, `:8444`) — dies ist ein Server. Mit `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` beschränken Sie sie auf diesen Host. |
| **Lizenz** | Im offenen (AGPL-)Binary wird die Lizenz **offline** validiert (Ed25519) und dient nur der Attestierung. sie sperrt oder degradiert das offene Produkt niemals, und das ändert sich nicht. Olivares AI Business umfasst Regulated Operations, AI Runtime Security, Compliance Packs und Identity & Scale in einem einzigen Abonnement. Kunden können jede Familie aktivieren oder deaktivieren. Olivares AI Engineer und Olivares AI Business verwenden dieselbe lizenzierte Binärdatei. Der übrige kommerzielle Code ist nicht öffentlich. |
| **Telemetry-home** | aus. Bei Olivares AI Engineer oder Olivares AI Business aus dem Onlinekauf erneuert der Server seine Lizenz innerhalb etwa einer Minute nach jedem Start bei `licenses.olivares.ai`. |

## Paket-Repository (empfohlen)

Installieren Sie Olivares AI auf einem Linux-Server aus dem signierten Paket-Repository
(`https://packages.olivares.ai`, OpenPGP-Fingerabdruck
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`). Siehe
[Aus einem Paket installieren](/de/how-to/install-from-packages/) für Alpine, direkte
Paketdownloads und Firewall-Regeln.

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

In einer POSIX-Shell ausführen (`bash`, `sh` oder `zsh`; nicht `fish`).

## Option 1 — einzelne Binärdatei

Erstellen Sie das eine statische Artefakt (reiner Go-SQLite-Store, also keine C-Toolchain) und führen Sie es aus:

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

Beim ersten Start gibt die Engine das Setup-Banner aus:

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

Erstellen Sie den ersten Administrator und melden Sie sich dann an:

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

Das Datenverzeichnis enthält die SQLite-Datenbank, den Signierschlüssel des Audit-Ledgers
und das TLS-Material — sichern und schützen Sie es.

### Das Zertifikat der Firma verwenden

Ein Browser vertraut dem Server, nachdem eine Person die eigene Zertifizierungsstelle des Servers über `https://<name>:8443/trust` installiert hat, oder sofort, wenn der Server das Zertifikat der Firma ausliefert. So liefert der Server das Zertifikat der Firma aus:

1. Speichern Sie die Adresse des Servers unter **Einstellungen › Serveradresse**. Das Zertifikat muss sie nennen.
2. Fügen Sie unter **Zertifikat** die Zertifikatskette (zuerst das Zertifikat des Servers, dann die Zwischenzertifikate, PEM) ein oder wählen Sie ihre Datei, und wählen Sie die Datei ihres privaten Schlüssels (PEM, ohne Passphrase). Die Seite zeigt den Schlüssel nie an: Sie nennt die Datei, ihre Größe und den Algorithmus des Schlüssels, etwa «RSA-Schlüssel, 2048 Bit». Eine Datei, die Kette und Schlüssel zusammen enthält, kommt in das Feld der Kette; die Seite nimmt den Schlüssel heraus.
3. Wählen Sie **Hochladen und verwenden**. Der laufende Server liefert das Zertifikat sofort aus. Er startet nicht neu.

Im Terminal tut `olivares certificate upload --cert chain.pem --key server-key.pem` dasselbe, und `olivares certificate show` zeigt das verwendete Zertifikat.

Eine Änderung erfordert die zusätzliche Prüfung für administrative Aktionen (totp oder Passkey), und das Audit-Protokoll zeichnet sie auf. Der Server lehnt einen Schlüssel ab, der nicht zum Zertifikat gehört, einen Schlüssel, der schwächer als RSA 2048 oder ECDSA P-256 ist, ein Zertifikat, das abgelaufen ist oder die Adresse des Servers nicht nennt, und eine Kette, die keine Zertifizierungsstelle erreicht. Ein abgelehnter Upload ändert nichts. Wandeln Sie eine `.pfx`- oder `.p12`-Datei zuerst in PEM um: `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` und `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`.

Der Server schreibt den Schlüssel dorthin, wo er seinen eigenen TLS-Schlüssel aufbewahrt: `tls.key` im Datenverzeichnis, nur für das Konto des Servers lesbar. Keine Route gibt ihn zurück. Solange das Zertifikat der Firma verwendet wird, behält der Server sein eigenes Paar als `tls.crt.local` und `tls.key.local`. **Eigene Zertifizierungsstelle des Servers verwenden** (oder `olivares certificate revert --yes`) holt dieses Paar zurück. Jedes Zertifikat, das ein Upload ersetzt oder eine Rückkehr entfernt, bleibt als `tls.crt.operator-<UTC>` und `tls.key.operator-<UTC>` erhalten. Der Server behält die drei neuesten dieser Paare und löscht ältere. Löschen Sie sie von Hand, wenn Sie sie nicht mehr brauchen.

### Benutzerdefiniertes Datenverzeichnis (`layout: custom`)

Das Standard-Native-Layout ist `/var/lib/olivares`. Der signierte Service-Adapter
(`install.sh --data-dir`, `scripts/install-service.sh`) lässt ein
**benutzerdefiniertes** Datenverzeichnis nach **Form** zu, nicht nach Allowlist.
Das Ownership-Manifest zeichnet `"layout": "custom"` auf
(`INSTALL.md`).

SDD 04 §6: jedes konfigurierbare Feld erklärt Owner, Schema, akzeptierte Quellen
und Validator. Hier besitzt der Adapter das dedizierte Verzeichnis; der Operator
besitzt das Elternverzeichnis. Das sind die eigenen Ablehnungstexte des Adapters
(`scripts/install-service.sh`):

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` verwendet dieselbe Zwei-Ebenen-Regel für `OLIVARES_DATA_DIR`:
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`. Es beachtet `OLIVARES_DATA_DIR` und ein ausdrücklich gewähltes
`OLIVARES_WORKSPACE_DIR`.

Die Unit rendert das Verzeichnis als `ReadWritePaths=<data-dir>`. Sie setzt
`ProtectHome=false` und `PrivateTmp=false`, daher braucht ein Verzeichnis unter `/home`,
`/root`, `/run/user`, `/tmp` oder `/var/tmp` keinen zusätzlichen Mount. Der Installer
warnt, dass `/tmp` und `/var/tmp` beim Booten oder per Timer geleert werden können.

`olivares uninstall` lässt dieses benutzerdefinierte Verzeichnis nur zu, wenn die
Unit an ihrem indexierten Pfad die Engine damit ausführt, oder wenn ein Preserve
bereits einen Uninstall-Zeugen neben der Service-Konfiguration hinterlassen hat.
Diagnostizieren Sie das aufgezeichnete AgentOps-Layout mit `olivares doctor` —
siehe [Fehlerbehebung](/de/how-to/troubleshooting/#agentops-layout-check).

Für Paketinstallationen bleibt der Standard `/var/lib/olivares`. Siehe
[Aus einem Paket installieren](/de/how-to/install-from-packages/). Unter macOS siehe
[Mit Homebrew installieren](/de/how-to/install-from-homebrew/).

## Option 2 — Docker Compose (Single Node, SQLite)

Das Repository liefert einen Compose-Stack mit:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

Die `printf`-Zeile trägt die Adresse, die von anderen Rechnern aus geöffnet wird, einmalig in `deploy/compose/.env` ein: den vollständigen Namen dieses Hosts aus `hostname -f`. Im Container sieht der Server nur den eigenen Namen des Containers; sein Zertifikat, die Adresse, die er ausgibt, und seine Passkeys richten sich daher nach `OLIVARES_PUBLIC_URL`. Wird der Server unter einem anderen Namen erreicht, ändern Sie diese Zeile in `deploy/compose/.env` vor `up`.

Für ein mandantenfähiges Postgres-Backend setzen Sie die Passwörter und legen das
Postgres-Override darüber:

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[Auf welchen Host-Schnittstellen die Ports lauschen]
Der Standardbefehl des Containers bindet `0.0.0.0` *innerhalb des Containers*; die
Port-Zuordnung auf dem Host entscheidet, wer ihn erreicht. Der Compose-Stack
veröffentlicht die Ports 8443 und 8444 standardmäßig auf jeder Host-Schnittstelle:
Setzen Sie `OLIVARES_BIND=127.0.0.1` in `deploy/compose/.env`, um sie auf den Host selbst
zu beschränken. Für einen einzelnen Container ohne Compose folgen Sie dem gehärteten
`docker run`-Rezept in [Mit Docker bereitstellen](/de/how-to/docker-deployment/). Terminiert ein
Reverse-Proxy in einem Container TLS, verwenden Sie `docker-compose.proxy.yml`, das keinen Port
veröffentlicht: [Der Proxy läuft in einem Container](/de/how-to/docker-deployment/#der-proxy-läuft-in-einem-container).
:::

## Option 3 — Kubernetes (Helm)

Deployment-Pakete werden über den Olivares AI Business-Kanal bereitgestellt; ihre Veröffentlichung ist hier nicht bestätigt. Prüfen Sie das Chart-Paket und den Herausgeber anhand der Kanalanleitung, bevor Sie das lokale Chart verwenden. Das Manifest-Beispiel nutzt eine von Olivares AI Business bereitgestellte Datei namens `business-install.yaml`. Die Installation ohne Netz erfordert Olivares AI Enterprise.

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## Eine Topologie wählen

| Topologie | Wann | Store | Event-Bus |
|---|---|---|---|
| **Einzelne Binärdatei** | Single Node, Labor, kleine estate, air-gap | SQLite (eingebettet) | in-process |
| **Verteilt** | Multi-Host, Skalierung, mandantenfähig | Postgres + RLS | in-process + **NATS-Bridge** (`OLIVARES_BUS_CONFIG`; die knotenübergreifende Zustellung ist ehrlicherweise at-most-once) |
| **Air-gapped** | kein Egress erlaubt | SQLite oder Postgres | in-process (NATS-Bridge optional innerhalb des Perimeters) |

Die **Data Plane (Collectors) läuft immer auf Ihrer Infrastruktur** — der Server
ist das Einzige, bei dem Sie wählen, wo Sie ihn hosten. Der
[Architekturüberblick](/de/explanation/architecture/overview/) erklärt die Abwägungen.

## Echte Quellen anbinden

Eine frische Installation hat eine leere estate. Verdrahten Sie echte Quellen (Postgres
pgAudit, CloudTrail, OpenTelemetry von Agenten, eBPF), damit sich die access map füllt —
siehe [eine Quelle anbinden](/de/how-to/connect-a-source/) und
[Claude Code anbinden](/de/how-to/connect-claude-code/). Für die Konfigurationsoberfläche
siehe die [Konfigurationsreferenz](/de/reference/configuration/).
