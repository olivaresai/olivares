---
title: "Browser-Konsole und Desktop-/Mobile-PWA einrichten und verwalten"
description: >-
  Olivares AI Browser-Konsole und installierbare PWA auf Workstations,
  Smartphones und Tablets nutzen: HTTPS-Zertifizierungsstelle über /trust
  vertrauen, per LAN, VPN oder SSH-Tunnel verbinden, Sitzungen geräteübergreifend
  fortführen und Freigaben mobil prüfen.
---

Olivares AI läuft auf Ihrem Server und wird über den Browser bedient - auf den Arbeitsplätzen muss weder ein separates Desktop-Programm noch eine lokale Agent-Laufzeit installiert werden. Jede Edition umfasst die Browser-Konsole, das Onboarding über `/trust`, die Sitzungsverwaltung und persönliche Freigaben.

:::note[Editionsgrenzen]
- **Jede Edition (Community, Engineer, Business):** Browser-Konsole, installierbare Progressive Web App (PWA), Zertifikats-Onboarding unter `/trust`, Sitzungen, Terminals, Datei-/Git-Ansichten sowie eigene Freigaben.
- **Olivares AI Engineer & Business:** **Sitzungs-Cockpit** (mehrere Sitzungen nebeneinander, Live-Terminal-Bereiche und Freigabe des nächsten Schritts direkt aus dem Raster).
- **Olivares AI Business:** Live-Freigabe einer Sitzung für benannte Gäste und flottenweite Verwaltung von Workstation-Einstellungen.
:::

## 1. HTTPS-Vertrauen auf jedem Gerät herstellen (`/trust`)

Standardmäßig lauscht der Server auf **Port 8443** und verwendet ein Zertifikat seiner eigenen `Olivares AI local CA` (sofern Sie kein Unternehmenszertifikat hochgeladen oder `--tls-cert` und `--tls-key` übergeben haben). Klicken Sie Browser-TLS-Warnungen niemals weg - Browser blockieren Passkeys sowie Service-Worker-/PWA-Installationen auf nicht vertrauenswürdigen Ursprüngen.

1. Öffnen Sie `https://<server-name>:8443/trust` auf der Workstation, dem Smartphone oder dem Tablet. Die Seite erkennt das Client-System (Windows, macOS, Linux, Firefox, Android oder iOS) und zeigt die passenden Schritte an.
2. Vergleichen Sie den auf `/trust` angezeigten **SHA-256**-Fingerabdruck (unter Windows zusätzlich **SHA-1**) mit dem Fingerabdruck aus dem Startpanel des Servers (`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` oder `docker logs olivares`).
3. Laden Sie das öffentliche CA-Zertifikat (`GET /v1/server/ca.crt`) herunter und installieren Sie es im Vertrauensspeicher des Betriebssystems oder Browsers. Bei Vorabprüfung im Terminal:

```sh
curl --insecure --output olivares-ca.crt https://<server-name>:8443/v1/server/ca.crt
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

Weichen die Fingerabdrücke ab, brechen Sie ab und installieren Sie das Zertifikat nicht. Starten Sie nach der Installation den Browser neu und öffnen Sie `https://<server-name>:8443` mit gültigem TLS-Schloss.

Nutzt Ihr Server ein Unternehmenszertifikat einer betrieblichen oder öffentlichen CA (`olivares certificate upload --cert chain.pem --key server-key.pem` oder **Einstellungen › Serveradresse › Zertifikat › Hochladen**), meldet `/trust`, dass keine lokale CA installiert werden muss.

## 2. Konsole als Desktop- oder Mobile-PWA installieren

Die Konsole stellt ein Web-App-Manifest (`/site.webmanifest`, `display: standalone`) und einen Service Worker (`/sw.js`) bereit. Nach der Installation läuft sie in einem eigenen Anwendungsfenster ohne Browser-Tabs:

- **Desktop (Chrome / Edge):** Öffnen Sie `https://<server-name>:8443`, wählen Sie das **Installieren**-Symbol in der Adressleiste (oder Menü › **Streamen, speichern und teilen › Seite als App installieren**) und bestätigen Sie.
- **Desktop (Safari unter macOS):** Wählen Sie **Ablage › Zum Dock hinzufügen…** und bestätigen Sie.
- **iPhone / iPad (Safari):** Nachdem Sie der lokalen CA unter **Einstellungen › Allgemein › VPN & Geräteverwaltung** vertraut und unter **Einstellungen › Allgemein › Info › Zertifikatsvertrauenseinstellungen** das volle Vertrauen aktiviert haben, öffnen Sie `https://<server-name>:8443` und tippen auf **Teilen › Zum Home-Bildschirm**.
- **Android (Chrome):** Nachdem Sie die CA unter **Einstellungen › Sicherheit › Verschlüsselung & Anmeldedaten › Zertifikat installieren › CA-Zertifikat** installiert haben, öffnen Sie `https://<server-name>:8443` und tippen auf **App installieren** (oder **Zum Startbildschirm hinzufügen**).

## 3. Verbindung über LAN, VPN oder SSH-Tunnel

- **LAN und VPN:** Stellen Sie sicher, dass TCP-Port `8443` (oder `443` bei Umstellung mit `olivares port set 443` bzw. vorgeschaltetem Reverse-Proxy) aus den Client-Subnetzen und VPN-Pools erreichbar ist. Port `8444` dient ausschließlich gRPC-Telemetrie-Kollektoren - Browser benötigen ihn nicht.
- **Passkeys und DNS-Namen:** Browser führen WebAuthn-Passkey-Zeremonien nur auf einem DNS-Namen mit Punkt aus (z. B. `ai.example.lan`), niemals auf einer reinen IP-Adresse. Hinterlegen Sie Ihren DNS-Namen über `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` oder unter **Einstellungen › Serveradresse**.
- **SSH-Tunnel als Ausweichweg:** Wenn Sie den Server per IP-Adresse ohne deklarierten DNS-Namen erreichen, leiten Sie Port `8443` auf Loopback weiter:

```sh
ssh -L 8443:127.0.0.1:8443 <user>@<server>
```

Öffnen Sie `https://localhost:8443`. Die lokale CA des Servers deckt `localhost` stets ab, sodass über den Tunnel sowohl sauberes TLS als auch Passkeys funktionieren.

## 4. Sitzungskontinuität über Arbeitsplätze hinweg

Sitzungen laufen in OS-isolierten Prozessen auf dem Engine-Host, nicht im Browserspeicher:

- Wenn Sie das Browser- oder PWA-Fenster schließen, den Laptop sperren oder vom Büro-PC auf ein Notebook wechseln, laufen aktive Agent-Turns auf dem Server weiter.
- Öffnen Sie im Browser erneut **Sitzungen** (oder führen Sie im Terminal `olivares session follow <session-name>` aus), um wieder an die Live-Ausgabe und den Gesprächsverlauf anzuschließen.
- Aktivieren Sie **Browser-Benachrichtigungen** auf der **Start**- oder **Sitzungen**-Ansicht, damit die Desktop-PWA Sie informiert, sobald ein Turn endet oder ein Agent auf Freigabe wartet.

## 5. Freigaben auf Smartphone oder Tablet prüfen und entscheiden

Läuft eine Sitzung im Modus **Überwacht** (unter **Was der Agent tun darf**) oder erreicht ein Policy-Freigabe-Gate, pausiert der Tool-Aufruf auf dem Server bis zur menschlichen Entscheidung:

1. Öffnen Sie die PWA auf Ihrem Smartphone oder Tablet und wechseln Sie zu **Regeln** (oder direkt in die wartende Sitzung).
2. Prüfen Sie die ausstehende Anfrage: den genauen Befehl oder Dateipfad, die Zielreichweite und die auslösende Regel.
3. Wählen Sie **Einmal genehmigen** oder **Ablehnen** (optional mit Begründung). Auf schmalen Bildschirmen reduzieren sich komplexe Force-Directed-Graphen (etwa der Capabilities-Verdrahtungsgraph in Olivares AI Engineer) automatisch auf eine kompakte Zusammenfassung, während Freigabe-Aktionen sowie **Unterbrechen** / **Stopp** zugänglich bleiben.
4. Im Terminal lässt sich dieselbe Warteschlange beantworten mit:

```sh
olivares session approve <session> <request-id>
olivares session deny <session> <request-id> --note "Restrict to staging workspace"
```

Unbeantwortete Anfragen werden nach Ablauf der serverseitigen Frist fail-closed abgelehnt.
