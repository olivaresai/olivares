---
title: Die Konsole außerhalb Ihres LANs erreichen
description: Die lokalen Zugriffsangaben der Konsole prüfen und für den Fernzugriff ein privates Tailnet oder einen benannten Tunnel verwenden.
---

Öffnen Sie als Systemadministrator **Einstellungen → Anmeldung und Sicherheit → Konsolenzugriff**.
Die Karte zeigt die HTTP/HTTPS- und gRPC-Listener, die lokalen Adressen, den Transport, die
öffentliche URL und die Richtlinie der zusätzlichen administrativen Authentifizierung.
`olivares doctor` ergänzt eine Prüfung `console-exposure` aus dem gespeicherten Startdatensatz.
Mit einer gespeicherten CLI-Anmeldung für diese lokale Engine liest es auch die aktuelle Richtlinie;
andernfalls meldet es die Richtlinie als `not read`. Die authentifizierte API ist
`GET /v1/console/exposure`.

**Die Erreichbarkeit von außen ist nicht verifiziert.** Ein Listener oder eine deklarierte URL
beweist nicht, dass ein Telefon außerhalb Ihres Netzes den Dienst erreichen kann. Vergleichen Sie
die gemeldeten Listener-Adressen mit den aktuellen Sockets des Hosts:

```sh
ss -ltn
```

Bevor Sie eine verwaltete öffentliche URL speichern, aktivieren Sie unter **Zusätzliche administrative Authentifizierung** einen
Authenticator-Code oder einen Passkey. Die Richtlinie `none` wird abgelehnt. Die zusätzliche
Authentifizierung lässt sich nicht auf `none` absenken, solange eine verwaltete öffentliche
Freigabe verzeichnet ist. Der erste Start und seine geschützte Einrichtung funktionieren weiter.

Wählen Sie den endgültigen HTTPS-Hostnamen, bevor Sie Passkeys registrieren: Passkeys sind an den
Hostnamen der vertrauenden Partei (Relying Party) gebunden und funktionieren nach einem Wechsel
dieses Hostnamens möglicherweise nicht mehr. Verwenden Sie für die zusätzliche administrative
Authentifizierung einen Authenticator-Code, während Sie eine neue Adresse einrichten, und
registrieren Sie danach von der endgültigen Adresse aus einen Passkey.

## Privater Zugriff über ein Tailnet

1. Installieren Sie einen Tailscale-Client auf dem Server und dem Telefon und melden Sie sich mit
   Ihrem eigenen Tailnet-Konto an.
2. Konfigurieren Sie [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve) so,
   dass es den lokalen Listener der Engine weiterleitet. Verwenden Sie einen vertrauenswürdigen
   HTTPS-Ursprung und prüfen Sie dessen Zertifikat; der HTTPS-Hostname von Serve ist die Adresse,
   die das Telefon öffnet. Serve ist privat für Ihr Tailnet; Funnel macht einen Dienst öffentlich.
3. Prüfen Sie die Route mit `tailscale serve status`. Speichern Sie die HTTPS-Adresse unter
   **Konsolenzugriff → Öffentliche URL**, wenn Olivares AI diese Adresse bekannt geben soll. Das
   Speichern hält die Adresse fest; starten Sie die Engine neu, um sie anzuwenden. Das Speichern
   konfiguriert Tailscale nicht. Ein ausdrückliches `--public-url` oder `OLIVARES_PUBLIC_URL` hat
   Vorrang vor der gespeicherten Adresse.
4. Schalten Sie auf dem Telefon das WLAN aus, lassen Sie Tailscale verbunden und öffnen Sie diese
   Adresse. Melden Sie sich an und starten Sie eine Sitzung, um zu prüfen, dass die Live-Aktivität
   weiter gestreamt wird.

Der Browser muss dem HTTPS-Zertifikat vertrauen. In einem unterstützten mobilen Browser installieren
Sie die Konsolen-PWA mit **App installieren** oder **Zum Startbildschirm hinzufügen**.

## Öffentlicher Zugriff über einen benannten Cloudflare Tunnel

Erstellen Sie in Ihrem Cloudflare-Konto einen remote verwalteten benannten Tunnel mit einem stabilen
HTTPS-Hostnamen, der auf den tatsächlichen lokalen Listener der Engine geleitet wird. Konfigurieren
Sie in Cloudflare das Vertrauen in das Ursprungszertifikat für diesen Listener. Verwenden Sie einen
benannten Tunnel: Cloudflares
[Quick Tunnels unterstützen keine Server-Sent Events](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/),
die die Konsole für die Live-Aktivität verwendet.

Auf einem Olivares AI Server führen Sie den Connector mit Docker Compose aus. Die Server-Images
enthalten Docker und sein Compose-Plugin; Olivares AI installiert, startet und überwacht den
Container nicht. Die Compose-Datei unten ist `docs/compose/cloudflared/compose.yaml` im Quellcode
von Olivares AI.

1. Legen Sie in einer geschützten Host-Sitzung das root gehörende Verzeichnis
   `/var/lib/olivares-apps/cloudflared` mit dem Modus `0700` an und speichern Sie die Compose-Datei
   unten darin als `compose.yaml`.
2. Stellen Sie das Tunnel-Token über diese Sitzung oder einen Secret-Manager unter
   `/var/lib/olivares-apps/cloudflared/tunnel-token` bereit: eine nicht leere, reguläre, root
   gehörende Datei mit dem Modus `0600`. Halten Sie das Token aus Befehlen, Umgebungsvariablen,
   Screenshots und Logs heraus.
3. Stellen Sie `/var/lib/olivares-apps/cloudflared/origin-ca.pem` in derselben geschützten
   Host-Sitzung bereit. Verwenden Sie das öffentliche `tls.crt` der Engine für ihr selbstsigniertes
   Standardzertifikat oder das Bundle der ausstellenden CA für ein CA-signiertes Zertifikat. Auch
   das muss eine nicht leere, reguläre, root gehörende Datei mit dem Modus `0600` sein, kein
   Symlink. Kopieren oder veröffentlichen Sie niemals `tls.key`.
   Der Container bindet dieses öffentliche Vertrauens-Bundle schreibgeschützt unter
   `/run/certs/origin-ca.pem` ein. Setzen Sie in den **Additional application settings → TLS** der
   Tunnel-Route **CA Pool** auf diesen eingebundenen Pfad und **Origin Server Name** auf einen
   DNS-Namen oder eine IP-Adresse aus dem Zertifikat der Engine. Lassen Sie **Disable TLS
   certificate verification** ausgeschaltet (`noTLSVerify=false`). Siehe Cloudflares
   [Parameter für das Origin-TLS](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/).
4. Aktivieren Sie die zusätzliche administrative Authentifizierung und starten Sie dann den
   Connector mit `cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`. Der Container
   liest das Token aus der schreibgeschützten Datei `/run/secrets/tunnel-token`; das Token wird
   nicht in Argumenten übergeben.
5. Speichern Sie den HTTPS-Hostnamen des Tunnels unter **Konsolenzugriff → Öffentliche URL**. Starten
   Sie die Engine neu, wenn die Antwort des Speicherns es verlangt.
6. Öffnen Sie den Hostnamen auf dem Telefon über mobile Daten, melden Sie sich an und bestätigen
   Sie die Live-Sitzungsaktivität, bevor Sie die PWA installieren.

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel [baut ausgehende Verbindungen auf](https://developers.cloudflare.com/tunnel/concepts/).
Der Connector nutzt das Netzwerk des Hosts und veröffentlicht keinen Port. firewalld ist die
Firewall des Hosts; prüfen Sie seine Zonen vor und nach dem Start:

```sh
sudo firewall-cmd --list-all
```

Für den Tunnel ist keine Eingangsregel nötig. `sudo docker compose down` stoppt und entfernt den
Container und behält das Token und das öffentliche Vertrauens-Bundle; löschen Sie beide selbst,
wenn Sie den Tunnel stilllegen. Weder der Container-Zustand noch eine gespeicherte URL beweist, dass
die externe Route funktioniert.

Um die verwaltete öffentliche URL zu entfernen, leeren Sie ihr Feld, speichern Sie und starten Sie
neu. Eine ausdrückliche öffentliche URL beim Start bleibt in Kraft, bis Sie diese Startoption
ändern. Das Entfernen der gespeicherten Adresse stoppt kein unabhängig konfiguriertes Tailnet, keinen
Tunnel und keinen Reverse-Proxy; deaktivieren Sie diese Route zusätzlich über ihren eigenen
Lebenszyklus.

Sobald eine öffentliche URL gespeichert wurde, bleibt die zusätzliche administrative
Authentifizierung erforderlich, auch nachdem die Adresse geleert oder ersetzt wurde. Laufende Knoten
verwenden bis zum Neustart möglicherweise weiter die frühere Adresse, und das Leeren eines Feldes
bestätigt nicht, dass eine externe Route gestoppt wurde.
