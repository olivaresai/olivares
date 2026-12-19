---
title: "Benutzerdefinierte CA-Bundles und ausgehende Corporate-TLS-Proxys konfigurieren"
description: >-
  Enterprise-Playbook zum Einbinden privater Unternehmens-Root-CAs unter Linux,
  systemd und in Containern, zur Konfiguration von HTTPS_PROXY und NO_PROXY sowie
  zur durchgängigen TLS-Verifikation für Konnektoren, Provider und isolierte Sitzungen.
---

## Zusammenfassung

Nutzen Sie dieses Playbook, um Olivares AI hinter einem ausgehenden Unternehmens-HTTPS-Proxy oder mit internen Diensten zu betreiben, die von einer privaten Enterprise-Zertifizierungsstelle (CA) signiert sind, ohne die TLS-Verifikation abzuschalten. Das Installieren Ihrer Unternehmens-Root-CA im Linux-Host-Trust-Store (oder das Setzen von `SSL_CERT_FILE` auf ein kombiniertes Root-Bundle) vererbt das Vertrauen automatisch an die Olivares-AI-Engine, Modell-Provider, Konnektoren, OIDC-Föderation und isolierte Agent-Sitzungen, während `HTTPS_PROXY` und `NO_PROXY` ausgehenden Datenverkehr über Ihren Proxy leiten, ohne lokalen Steuerungsverkehr zu stören.

## Architektur: Wie Olivares AI CA-Roots und ausgehende Proxys auflöst

Olivares AI verifiziert TLS-Zertifikate standardmäßig bei jeder ausgehenden Verbindung und aktiviert `InsecureSkipVerify` niemals, sofern ein Operator dies nicht ausdrücklich an einem einzelnen Executor oder per Entwicklungs-CLI-Flag wählt.

| Komponente | Auflösung des Trust-Stores | Verhalten bei ausgehendem Proxy |
|---|---|---|
| **Olivares-AI-Engine** (Konnektoren, Modell-Provider, Webhooks) | Go `crypto/x509`-Linux-System-Roots (`/etc/ssl/certs/ca-certificates.crt`, `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`, `/etc/ssl/cert.pem` usw.) oder `SSL_CERT_FILE` / `SSL_CERT_DIR`. | Beachtet `HTTPS_PROXY`, `HTTP_PROXY` und `NO_PROXY` (Groß- und Kleinschreibung) über Gos `http.ProxyFromEnvironment`. |
| **OIDC / Föderation** (Olivares AI Business) | Liest Host-Trust-Dateien und -Verzeichnisse (oder `SSL_CERT_FILE` / `SSL_CERT_DIR`) und überwacht Dateigröße sowie Änderungszeitstempel, sodass aktualisierte Host-Roots wirksam werden. | Beachtet Standard-Proxy-Umgebungsvariablen. |
| **Isolierte Agent-Sitzungen** (Per-Session-Egress-Proxy) | Liest `SSL_CERT_FILE` (oder das erste Linux-System-Trust-Bundle), hängt die ephemere Sitzungs-Proxy-CA an und schreibt eine Trust-Datei (`0600`), die per `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` und `GIT_SSL_CAINFO` an den Kindprozess übergeben wird. | Sitzungen laufen in einem isolierten Netzwerk-Namespace hinter dem Sitzungs-Proxy der Engine, der Loopback, Host-Adressen, Container-Bridges und `169.254.169.254` blockiert. |
| **ACME-DNS-01-Helper** | Übernimmt `SSL_CERT_FILE` und `SSL_CERT_DIR` aus der Engine-Umgebung. | Übernimmt `HTTPS_PROXY`, `HTTP_PROXY` und `NO_PROXY` aus der Engine-Umgebung. |
| **CLI (`olivares`)** | Nutzt System-Trust-Store, `--ca-cert <pfad>` oder Leaf-SPKI-Pinning (`--pin-sha256`). | Beachtet `HTTPS_PROXY` / `NO_PROXY`. |
| **Deployment-Executoren** (Kubernetes, Nomad, Docker Remote; Olivares AI Business) | Nutzt System-Roots oder explizite PEM-Pfade (`ca_file` / `remote_ca_file` / `status_ca_file`) in der Executor-Konfiguration. | Beachtet Proxy-Umgebungsvariablen, sofern nicht in `NO_PROXY` ausgenommen. |

## Voraussetzungen

Halten Sie vor dem Start bereit:

1. **PEM-kodierte Unternehmens-CA-Zertifikate** (`.crt` oder `.pem` mit `-----BEGIN CERTIFICATE-----`-Blöcken - Root-CA und ggf. erforderliche Zwischen-CAs, niemals private Schlüssel).
2. **Corporate-Proxy-URL** (z. B. `http://proxy.corp.example:3128`) sowie die genaue Liste interner Hostnamen, Domains und CIDRs, die den Proxy umgehen müssen.
3. **Host-Administratorrechte** (`sudo`) zur Aktualisierung des System-CA-Stores und zum Bearbeiten von `/etc/olivares/olivares.env` (bei paketierten systemd-/OpenRC-Installationen) oder Container-Volumes (bei Docker/Compose).

## Schritt 1: Unternehmens-Root-CA im Linux-Host-Trust-Store installieren

Die Aktualisierung des OS-Trust-Stores ist der sauberste Weg, weil öffentliche CAs neben Ihrer privaten Unternehmens-CA erhalten bleiben und von Engine, Föderation und Sitzungs-Egress-Proxys automatisch geerbt werden.

### Debian und Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Dadurch wird `/etc/ssl/certs/ca-certificates.crt` neu erzeugt.

### RHEL, Rocky Linux, AlmaLinux und Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

Dadurch wird `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem` (sowie `/etc/pki/tls/certs/ca-bundle.crt`) neu erzeugt.

### Alpine Linux (OpenRC)

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Dadurch wird `/etc/ssl/cert.pem` aktualisiert.

## Schritt 2: `SSL_CERT_FILE` und ausgehende Proxys für systemd oder OpenRC konfigurieren

Paketierte Installationen lesen Operator-Umgebungsvariablen aus `/etc/olivares/olivares.env` (`root:olivares`, bleibt bei Upgrades erhalten).

:::caution[`SSL_CERT_FILE` ersetzt das Standard-System-CA-Bundle]
Wenn Sie `SSL_CERT_FILE` setzen, lesen Gos `crypto/x509` und der Sitzungs-Egress-Proxy **ausschließlich** diese Datei statt des OS-CA-Bundles. Kontaktiert Ihre Engine sowohl interne Hosts (signiert durch Ihre Unternehmens-CA) als auch öffentliche Endpunkte (z. B. `api.anthropic.com` oder `api.github.com`) ohne TLS-aufbrechenden Proxy, müssen Sie zuvor das OS-Bundle und Ihre Unternehmens-CA zu einer kombinierten PEM-Datei zusammenfügen.
:::

### Kombiniertes CA-Bundle erstellen (bei Nutzung von `SSL_CERT_FILE`)

```bash
# Beispiel für Debian/Ubuntu (auf RHEL-Familie /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem verwenden)
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### Proxy- und Trust-Variablen in `/etc/olivares/olivares.env` eintragen

Bearbeiten Sie `/etc/olivares/olivares.env` und definieren Sie Proxy und `NO_PROXY`-Ausnahmen:

```dotenv
# Optional: nur setzen, wenn ein eigenes kombiniertes Bundle statt des OS-Trust-Stores genutzt wird
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# Ausgehender Unternehmens-Proxy
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# Loopback und interne Infrastruktur immer vom Proxy ausnehmen
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

Dienst neu starten, um die Änderungen zu übernehmen:

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## Schritt 3: Benutzerdefinierte CA-Bundles und Proxys in Container-Deployments konfigurieren

Mounten Sie in Docker- oder Docker-Compose-Deployments Ihr kombiniertes CA-Bundle schreibgeschützt in den Container und setzen Sie `SSL_CERT_FILE`, `HTTPS_PROXY` und `NO_PROXY`:

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

Wenn Sie native Sitzungen im Container ausführen, behalten Sie das `/dev/net/tun`-Device-Mapping gemäß [Mit Docker bereitstellen](/de/how-to/docker-deployment/) und [Netzwerkziele pro Tool](/de/reference/network-destinations/) bei, damit der Sitzungs-Egress-Proxy die Namespace-Isolation durchsetzt und Ihr gemountetes `SSL_CERT_FILE` übernimmt.

## Schritt 4: CLI-Clients, Kollektoren und eingehendes Engine-TLS konfigurieren

- **CLI-Vertrauen zur Engine**: Übergeben Sie `--ca-cert /pfad/zur/corp-root-ca.pem` (oder pinnen Sie das Leaf-Zertifikat mit `--pin-sha256 <hash>`) bei `olivares login`. Vermeiden Sie `--insecure` außerhalb der lokalen Entwicklung.
- **Unternehmenszertifikat auf der Konsole ausliefern**: Laden Sie Kette und privaten Schlüssel per `olivares certificate upload --cert chain.pem --key server-key.pem` hoch oder konfigurieren Sie sie in `/etc/olivares/olivares.env` über `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key`. Siehe [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/).
- **Mutual TLS für Kollektoren (Olivares AI Business)**: Übergeben Sie `--grpc-client-ca /pfad/zur/collector-ca.pem` an den Core, damit Edge-Kollektoren sich mit Client-Zertifikaten Ihrer Unternehmens-CA authentifizieren.

## Schritt 5: Vertrauenskette und ausgehende Konnektivität prüfen

Prüfen Sie PEM-Bundle und echte TLS-Handshakes über den Proxy vor der Freigabe an Benutzer:

```bash
# 1. Unternehmens-CA als gültiges PEM prüfen und Subject/Laufzeit anzeigen
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. Ausgehenden HTTPS-Aufruf über den Unternehmens-Proxy mit exakt diesem Bundle testen
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. Zustand und Diagnose der Engine prüfen
olivares readyz
olivares doctor

# 4. Dienst-Logs auf TLS- oder Proxy-Fehler prüfen
sudo journalctl -u olivares -n 100 --no-pager
```

## Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
|---|---|---|
| `x509: certificate signed by unknown authority` bei interner Forge oder IdP | Unternehmens-Root- oder Zwischen-CA fehlt im Host-Trust-Store oder in `SSL_CERT_FILE` | Vollständige CA-Kette (Root + Zwischen-CAs) zum OS-Trust-Store hinzufügen, `update-ca-certificates` / `update-ca-trust extract` ausführen und `olivares` neu starten. |
| Interne Hosts funktionieren, öffentliche Modell-Provider scheitern mit `unknown authority` | `SSL_CERT_FILE` enthält nur die private Unternehmens-CA und ersetzt öffentliche Roots | OS-CA-Bundle und Unternehmens-CA in einer Datei zusammenführen oder `SSL_CERT_FILE` entfernen und den aktualisierten OS-Trust-Store nutzen. |
| `git` in einer Agent-Sitzung scheitert an TLS, während `node` oder `curl` funktionieren | Benutzerdefinierte CA wurde nur in `NODE_EXTRA_CA_CERTS` statt im Host-Trust-Store / `SSL_CERT_FILE` hinterlegt | CA im OS-Trust-Store oder in `SSL_CERT_FILE` der Engine hinterlegen, damit der Sitzungs-Egress-Proxy automatisch `GIT_SSL_CAINFO` neben `SSL_CERT_FILE` und `CURL_CA_BUNDLE` exportiert. |
| Lokale Health-Checks, Postgres oder Loopback-Aufrufe laufen in Timeouts oder liefern `502`/`403` | Fehlende `NO_PROXY`-Einträge leiten Loopback oder interne Dienste über den Unternehmens-Proxy | `localhost,127.0.0.1,::1` und interne Hostnamen/CIDRs in `NO_PROXY` und `no_proxy` aufnehmen. |
| Proxy-Authentifizierung schlägt fehl oder Zugangsdaten erscheinen in Logs | Sonderzeichen nicht URL-kodiert oder Proxy-URL in Skripten ausgegeben | Proxy-Zugangsdaten in `/etc/olivares/olivares.env` (`0640 root:olivares`) halten, reservierte Zeichen URL-kodieren und nach Möglichkeit IP-Allowlisting oder Kerberos/mTLS-Proxys bevorzugen. |
| OIDC-Anmeldung scheitert nach Rotation der IdP-CA | Alte CA wurde entfernt, bevor die neue CA im Host-Trust-Store aktiv war | Während der Rotation neue CA zusätzlich zur alten CA installieren, `update-ca-certificates` / `update-ca-trust extract` ausführen, Anmeldungen testen und alte CA erst nach Umstellung entfernen. |

## Sicherheits- und Governance-Hinweise

- **Schutz vor Trust-Store-Manipulation**: Olivares AI verhindert, dass nicht vertrauenswürdige Workspace-Projektkonfigurationen `SSL_CERT_FILE` oder `NODE_EXTRA_CA_CERTS` überschreiben, und das MCP-Gateway (Olivares AI Engineer) bereinigt benutzerseitige `SSL_CERT_FILE`-, `SSL_CERT_DIR`-, `NODE_EXTRA_CA_CERTS`-, `REQUESTS_CA_BUNDLE`-, `CURL_CA_BUNDLE`-, `AWS_CA_BUNDLE`- und Proxy-Variablen beim Start verwalteter MCP-Server.
- **TLS-Verifikation in der Produktion niemals deaktivieren**: Verzichten Sie auf `--insecure` in der CLI und `insecure_skip_verify` in Deployment-Executoren; ein korrektes CA-Bundle bewahrt die Zertifikatsprüfung gegen Man-in-the-Middle-Angriffe.
- **`/etc/olivares/olivares.env` schützen**: Zugriffsrechte restriktiv halten (`root:olivares`, Modus `0640`), insbesondere wenn `HTTPS_PROXY` Zugangsdaten enthält.

## Häufige Fragen (FAQ)

### Muss ich `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` und `GIT_SSL_CAINFO` separat für Agent-Sitzungen konfigurieren?
Nein. Sobald die Unternehmens-CA im Linux-Host-Trust-Store installiert (oder in `SSL_CERT_FILE` der Engine gesetzt) ist, kombiniert der Per-Session-Egress-Proxy von Olivares AI das Host-Trust-Bundle mit der ephemeren Sitzungs-Proxy-CA und exportiert `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` und `GIT_SSL_CAINFO` automatisch an jede Sitzung.

### Sollte ich sowohl Großschreibung (`HTTPS_PROXY`, `NO_PROXY`) als auch Kleinschreibung (`https_proxy`, `no_proxy`) setzen?
Ja. Gos `net/http` prüft zuerst Großschreibung und fällt auf Kleinschreibung zurück, während manche Hilfsprogramme Kleinschreibung bevorzugen. Das konsistente Setzen beider Varianten vermeidet abweichendes Routing.

### Umgeht `HTTPS_PROXY` auf der Engine die Netzwerkisolation der Olivares-AI-Sitzungen?
Nein. Native Agent-Sitzungen bleiben in ihrem eigenen Netzwerk-Namespace mit Socket-Filter hinter dem Sitzungs-Egress-Proxy eingesperrt, der weiterhin Zugriffe auf Server-Loopback, Host-Adressen, Container-Netze und Cloud-Metadaten (`169.254.169.254`) blockiert.

### Wie finde ich heraus, welche Ziele Firewall und Unternehmens-Proxy für jedes Coding-Tool freigeben müssen?
Prüfen Sie [Netzwerkziele pro Tool](/de/reference/network-destinations/), das Provider-APIs, Vendor-Login-Hosts und Paket-Registries pro unterstütztem Tool auflistet.
