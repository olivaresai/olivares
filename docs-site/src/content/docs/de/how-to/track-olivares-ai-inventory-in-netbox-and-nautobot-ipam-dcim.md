---
title: "Selbstgehostete Olivares-AI-Enklaven in NetBox und Nautobot (IPAM/DCIM) erfassen"
description: >-
  Modellieren Sie Olivares-AI-Server, GPU-Inferenzknoten, isolierte VLANs und
  VRFs, benutzerdefinierte Felder für TLS-Zertifikatsabläufe sowie
  Egress-Allowlist-Präfixe in NetBox oder Nautobot, automatisieren Sie Firewall-
  und DNS-Konfigurationen und gleichen Sie Konfigurationsdrift ab.
---

Wenn Sie Olivares AI auf dedizierten Control-Plane-Hosts, GPU-Inferenzknoten und segmentierten Netzwerkenklaven betreiben, veralten Tabellenkalkulationen und manuelle Inventardateien schnell. Indem Sie Ihre Olivares-AI-Topologie in **NetBox** oder **Nautobot** pflegen, wird Ihre IPAM/DCIM-Datenbank zur verbindlichen **Source of Truth (SoT)** für Adressierung, VLAN/VRF-Isolation, Zertifikatslebenszyklen und Egress-Allowlists.

Dieses Handbuch zeigt, wie Sie Olivares-AI-Bereitstellungen in NetBox oder Nautobot modellieren, Firewall- und DNS-Konfigurationen daraus ableiten, schreibgeschützte Inventarabfragen ohne Secrets in Agenten-Sandboxes ermöglichen und Konfigurationsdrift kontinuierlich erkennen.

## 1. Olivares-AI-Server, GPU-Knoten, VLANs und VRFs modellieren

Beginnen Sie damit, die physischen und logischen Grenzen jeder Olivares-AI-Enklave abzubilden, sodass jeder Host, jeder Listener-Port und jedes Netzwerksegment eindeutig zugeordnet ist.

### Empfohlene DCIM- und IPAM-Taxonomie

| Objekttyp | Namenskonvention | Zweck in einer Olivares-AI-Enklave |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | Trennt die Routing-Tabellen von Olivares-AI-Control-Plane und Inferenz von allgemeinen Unternehmensnetzen. |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | Trennt den Olivares-AI-Go-Server (TCP `8443` HTTPS/SSE/WebSocket und `8444` gRPC) vom Ost-West-GPU-Inferenzverkehr. |
| **Präfix** | `10.240.10.0/24`, `10.240.20.0/24` | Weist deterministische Subnetze für Control-Plane-Hosts und GPU-Worker sowie `/32`-Reservierungen für virtuelle IPs zu. |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | Unterscheidet Hosts mit dem `olivares`-systemd-Dienst oder Kubernetes-Knoten von GPU-Hardware für Modellinferenz. |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | Dokumentiert aktive Sockets je Gerät oder VM für die automatische Host-Firewall-Erzeugung. |

Richten Sie bei Linux-Bereitstellungen die primäre IP jedes Geräts oder jeder VM exakt auf den DNS-Namen in `OLIVARES_PUBLIC_URL` aus (zum Beispiel `https://ai.example.lan:8443` oder `https://ai.example.lan` hinter einem Reverse-Proxy).

## 2. TLS-Zertifikatsabläufe und Egress-Allowlist-Präfixe verfolgen

Sowohl NetBox als auch Nautobot bieten **Custom Fields**, **Tags** und **Config Contexts**, damit Sicherheits- und Netzwerkteams Zertifikatsstatus und ausgehende Freigaben direkt am Host-Datensatz pflegen können.

### Benutzerdefinierte Felder für die TLS-Überwachung

Legen Sie folgende Custom Fields für `dcim.device` und `virtualization.virtualmachine` an (eingegrenzt auf die Rolle `olivares-control-plane`):

- `olivares_public_url` (`text`): Kanonische HTTPS-URL für Benutzer, Passkeys sowie OIDC/SAML-Callbacks.
- `tls_ca_mode` (`select`: `local-ca`, `enterprise-pki`, `acme-dns`): Zeigt an, ob der Host die `Olivares AI local CA`, eine hochgeladene PEM-Kette oder ein per ACME erneuertes Zertifikat ausliefert.
- `tls_cert_expiry` (`date`): Ablaufdatum (`notAfter`), befüllt aus `olivares certificate show` oder einem automatisierten TLS-Check.
- `tls_cert_sha256` (`text`): SHA-256-Fingerabdruck des aktiven Server- oder CA-Zertifikats für die unabhängige Verifizierung.

### Präfixrollen und Tags für Egress-Allowlists

Modellieren Sie freigegebene ausgehende Ziele als IPAM-Präfixe mit dem Tag `olivares-egress-allow`, statt IP-Listen manuell über Host-Firewalls zu verteilen:

- **Identity Provider (OIDC/SAML):** Dedizierte Präfixe oder FQDN-Config-Contexts für Ihre Unternehmens-IdP-Endpunkte.
- **Modellanbieter und interne Inferenz:** Präfixe für freigegebene Upstream-LLM-APIs oder Ihr internes GPU-Inferenz-VLAN (`10.240.20.0/24`).
- **SIEM- und Telemetrie-Kollektoren:** Präfixe für die Audit-Log-Weiterleitung und Prometheus-Scrape-Ziele.
- **Paket- und Update-Spiegel:** Präfixe für signierte Paket-Repositories oder interne Air-Gap-Spiegel.

## 3. Automatisierte Firewall- und DNS-Konfiguration erzeugen

Sobald Geräte, Dienste und Egress-Präfixe in NetBox oder Nautobot gepflegt sind, nutzen Sie deren GraphQL- oder REST-API, um deterministische Infrastrukturkonfigurationen zu generieren.

### Enklaven-Endpunkte per GraphQL abfragen

Sowohl NetBox als auch Nautobot stellen einen GraphQL-Endpunkt (`/graphql/`) bereit, der Control-Plane-Hosts, primäre IPs und Egress-Präfixe in einem einzigen Aufruf liefert:

```graphql
query OlivaresEnclaveIntent {
  device_list(role: "olivares-control-plane", status: "active") {
    name
    primary_ip4 { address }
    custom_field_data
  }
  prefix_list(tag: "olivares-egress-allow", status: "active") {
    prefix
    description
  }
}
```

Übergeben Sie die JSON-Antwort an Ihre Konfigurationsmanagement-Pipeline (Ansible, Terraform oder CI-Templates), um:

1. **Interne DNS-Einträge zu pflegen:** Erzeugen Sie `A`- und `PTR`-Einträge passend zu `olivares_public_url`, damit Browser und Passkeys exakt den Hostnamen des Zertifikats auflösen.
2. **Host- und Perimeter-Firewall-Regeln zu rendern:** Erlauben Sie eingehendes TCP `8443` (oder `443` über einen Proxy) aus autorisierten Benutzernetzen, beschränken Sie TCP `8444` auf registrierte Kollektor-Subnetze und begrenzen Sie ausgehenden Verkehr aus `vlan-410-ai-control` strikt auf Präfixe mit dem Tag `olivares-egress-allow`.
3. **Reverse-Proxy- oder Kubernetes-Gateway-Backends zu aktualisieren:** Halten Sie Upstream-IP-Listen bei jedem Knotentausch synchron.

## 4. Schreibgeschützte Agenten-Inventarabfragen ohne Secrets ermöglichen

KI-Coding- und Betriebsagenten müssen häufig Infrastrukturfragen beantworten (etwa welches VLAN `olivares-prod-01` hostet oder welche Egress-Präfixe freigegeben sind), ohne Zugangsdaten zu erhalten, die Netzwerkzustände ändern oder aus einer Sandbox abfließen könnten.

Setzen Sie ein **Zero-Secret-Sandbox-Muster** um:

1. **Streng schreibgeschütztes Token in NetBox oder Nautobot anlegen:** Binden Sie das Token an eine Gruppe mit ausschließlichen `view`-Rechten auf `dcim`, `ipam` und `virtualization`: ohne Zugriff auf Secrets, Benutzerkonten oder Schreibaktionen.
2. **Token außerhalb von Agenten-Sandboxes halten:** Hinterlegen Sie das NetBox/Nautobot-Token ausschließlich in einem kontrollierten serverseitigen Connector oder schreibgeschützten HTTP/MCP-Gateway außerhalb der Ausführungsumgebung des Agenten. Übergeben Sie das Token niemals als Umgebungsvariable an einen Agenten-Container.
3. **Restrict-only-Richtlinien und RBAC in Olivares AI durchsetzen:** Legen Sie per RBAC fest, welche Rollen die Inventarabfrage nutzen dürfen, erzwingen Sie schreibgeschützte HTTP-Methoden (`GET` bzw. reine Lese-GraphQL-Queries) und protokollieren Sie jede Abfrage samt Akteur im strukturierten Audit-Log von Olivares AI.

## 5. Drift zwischen produktiven Enklaven und Source of Truth abgleichen

Eine Source of Truth verliert ihren Wert, sobald die reale Infrastruktur davon abweicht. Planen Sie einen regelmäßigen Abgleich (per systemd-Timer, Kubernetes CronJob oder Nautobot Job), der den Live-Zustand von Olivares AI gegen NetBox/Nautobot prüft:

```sh
# Beispiel: aktives Zertifikatsablaufdatum auf einem Olivares-AI-Host prüfen
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

Prüfen Sie vier Drift-Kategorien:

- **Zertifikats-Drift:** Vergleichen Sie das reale `notAfter`-Datum mit `tls_cert_expiry` und lösen Sie einen Alarm aus, wenn das Zertifikat in weniger als 30 Tagen abläuft oder sich der Fingerabdruck unerwartet ändert.
- **Host- und Adress-Drift:** Gleichen Sie aktive Hosts sowie Ergebnisse von `olivares readyz` und `olivares doctor` mit aktiven Geräten der Rolle `olivares-control-plane` ab.
- **Nicht verwaltete Listener:** Melden Sie jeden Host in `vlan-410-ai-control`, der Ports außerhalb von `8443/tcp` und `8444/tcp` öffnet.
- **Egress-Präfix-Drift:** Vergleichen Sie aktive Firewall-Regelsätze (`nft list ruleset` oder Perimeter-ACL-Exporte) mit den `olivares-egress-allow`-Präfixen und lehnen Sie undokumentierte Regeln ab.

## 6. NetBox vs. Nautobot für Olivares-AI-Enklaven

| Funktion | NetBox | Nautobot |
| --- | --- | --- |
| **IPAM/DCIM-Grundmodell** | Ausgereifte Standorte, Racks, Geräte, VRFs, VLANs, Präfixe und Dienste direkt ab Werk. | Aus NetBox entstanden, mit flexiblen Standort-Hierarchien sowie nativen Status- und Beziehungsmodellen. |
| **GraphQL- und API-Abfragen** | Schreibgeschützte GraphQL-API sowie umfassende REST-API für CI/CD und Leseabfragen. | Gespeicherte GraphQL-Queries und REST-API, gezielt für Netzwerkautomatisierungs-Pipelines ausgelegt. |
| **Automatisierung und Drift-Jobs** | Event Rules, Webhooks und Custom Scripts für Validierung und externe Trigger. | Integriertes Jobs-Framework mit Git-Synchronisation für geplante Drift-Abgleiche. |
| **Datenvalidierung und Governance** | Custom Validation Rules, Custom Fields und vollständiges Änderungsprotokoll. | Data Validation Engine, Custom Fields und feingranulare Beziehungsregeln. |
| **Beste Eignung für Olivares AI** | Teams, die bereits NetBox für Rechenzentrums-DCIM und schlanke Webhook-Pipelines einsetzen. | Teams, die integrierte geplante Jobs, Git-gestützte Config Contexts und native SoT-Aggregation wünschen. |

## Verifizierungs-Checkliste

- [ ] Jeder Olivares-AI-Control-Plane-Host und GPU-Inferenzknoten ist mit eindeutiger VRF, VLAN, primärer IP und `Device Role` erfasst.
- [ ] Benutzerdefinierte Felder (`olivares_public_url`, `tls_ca_mode`, `tls_cert_expiry`, `tls_cert_sha256`) sind gepflegt und stimmen mit `olivares certificate show` überein.
- [ ] Alle freigegebenen ausgehenden Ziele (IdP, Modellanbieter, SIEM, Paketspiegel) tragen das Tag `olivares-egress-allow` und steuern die generierten Firewall-Regeln.
- [ ] Interne DNS-Einträge für `OLIVARES_PUBLIC_URL` werden aus dem IPAM erzeugt und aus Client-Subnetzen fehlerfrei aufgelöst.
- [ ] Agenten-Inventarabfragen nutzen ein schreibgeschütztes NetBox/Nautobot-Token außerhalb der Sandbox, abgesichert durch Olivares-AI-RBAC und protokolliert im Audit-Log.
- [ ] Ein geplanter Drift-Abgleich prüft Zertifikatsabläufe, offene Ports und Egress-Regelsätze gegen die Source of Truth.

## Weiterführende Dokumentation

- [Olivares AI im Netzwerk installieren](/de/how-to/install-on-your-network/)
- [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)
- [Sicherheitshärtung](/de/how-to/security-hardening/)
- [Self-Hosting-Leitfaden](/de/how-to/self-hosting/)
