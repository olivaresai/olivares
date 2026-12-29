---
title: Dokumente
description: Lokale MarkItDown-Konvertierung nach Markdown; Originaldateien bleiben erhalten, optionale lokale OCR.
---

**Edition:** jede Edition, von Olivares AI Community an aufwärts.

Lokale MarkItDown-Konvertierung nach Markdown; Originaldateien bleiben erhalten, optionale lokale OCR.

PDF-, DOCX-, PPTX-, XLSX-, HTML-, CSV-, JSON-, XML-, EPUB- und ZIP-Dokumente werden lokal durch Microsoft MarkItDown konvertiert. Hängen Sie eine Datei im Sitzungs-Composer an, laden Sie sie unter Meine Dateien hoch oder referenzieren Sie ein Dokument im Sitzungsordner mit `@pfad` (`@"pfad mit leerzeichen.pdf"` bei Leerzeichen). Der Agent erhält Markdown als nicht vertrauenswürdigen Dokumentinhalt. Bildanhänge behalten ihre native Bildübertragung bei, solange OCR ausgeschaltet ist.

Die Konvertierung erhält das Original. Daneben wird eine Markdown-Begleitdatei angelegt; Sitzungs-Uploads und `@`-Referenzen verwenden einen eindeutigen Dateinamen, sodass frühere Dateien unberührt bleiben. Das Modul Dokumente ist bei Neuinstallationen aktiviert und lässt sich unter Einstellungen > Module ausschalten. Ein deaktiviertes Modul oder ein fehlender Konverter lehnt explizite Uploads und CLI-Konvertierungen ab. Zuvor konvertierte Anhänge bleiben verfügbar.

Nur Referenzen auf Binärdokumente (PDF, DOCX, PPTX, XLSX, EPUB und ZIP) werden automatisch aufgelöst. Textformate wie JSON bleiben reiner Text. Lässt sich eine Referenz nicht sicher öffnen, konvertieren oder mit einer Markdown-Begleitdatei versehen, wird die Nachricht unverändert ohne Auflösung gesendet. Innerhalb konvertierter Inhalte werden Referenzen niemals rekursiv aufgelöst.

Auf dem Engine-Host erzeugt `olivares files convert report.pdf` die Datei `report.pdf.md` und gibt deren Pfad aus. `--json` gibt `{"path":"..."}` aus. Eine bestehende Begleitdatei wird nie ersetzt. Die Exitcodes lauten 0 bei Erfolg, 1 bei Konvertierungsfehler und 2 bei ungültigen Argumenten.

Der mitgelieferte Konverter hat keinen Netzwerkzugriff, keine Plugins und keine Anbieter-Zugangsdaten. Die Engine übergibt über stdin ausschließlich die begrenzten Dokumentbytes, keinen Benutzerordner. Linux Landlock ABI 3 oder neuer sowie der Offline-Syscall-Filter sind erforderlich. Wo SELinux erzwingt sowie unter Debian und Ubuntu mit AppArmor läuft der Konverter zusätzlich in einer eigenen Domäne bzw. unter einem eigenen Profil (`olivares_documents_t`, `olivares-documents`); `olivares doctor` meldet das unter `document-converter-confinement`, und eigene AppArmor-Regeln gehören in `/etc/apparmor.d/local/olivares-documents`. Für Ein- und Ausgabe gilt eine Obergrenze von 64 MiB. Der Konverterprozess hat ein Wanduhr-Zeitlimit von 30 Sekunden, ein CPU-Limit von 25 Sekunden und ein Adressraum-Limit von 768 MiB. Bei konfigurierter OCR stehen pro an den OCR-Endpunkt gesendeter Seite 60 Sekunden (5 Sekunden für den Verbindungsaufbau) zur Verfügung, und die gesamte Konvertierung einschließlich OCR endet nach 120 Sekunden. Der Composer hängt Dokumente bis 64 MiB an; für Bilder bleibt das Limit der Werkzeuge von 3,75 MiB bestehen. Fehlende Formatabhängigkeiten, Confinement-Fehler und leere Ergebnisse bei nicht gescannten Formaten führen zu einem Fehler.

Server-ISO- und Container-Images enthalten den per Hash fixierten Python-Abhängigkeitsabschluss aus `modules/documents/requirements.txt`; während der Konvertierung werden keine Python-Pakete installiert. MarkItDown steht unter der MIT-Lizenz; die Lizenzen der Abhängigkeiten werden mit deren installierten Distributionsmetadaten ausgeliefert.

## Scanned pages and OCR

OCR ist optional und standardmäßig ausgeschaltet. Aktivieren Sie Scanned documents (OCR) unter Einstellungen > Module, nachdem ein Administrator `document_ocr` in der bestehenden JSON-Datei `OLIVARES_SOURCES_CONFIG` der Engine gesetzt hat. Das Ausschalten von OCR stellt die reine MarkItDown-Konvertierung wieder her und unterbindet OCR-Anfragen. Das Modul Dokumente bleibt der einzige Konvertierungspfad und kann unter Einstellungen > Module deaktiviert werden. Fügen Sie beispielsweise dieses Feld mit dem Digest des bereits bereitgestellten Modells in die Datei ein:

```json
{
  "document_ocr": {
    "endpoint": "http://127.0.0.1:10000/v1",
    "model": "Unlimited-OCR-2@sha256:<64 lowercase hex digits>"
  }
}
```

Stellen Sie Unlimited-OCR 2 vor dem Aktivieren dieser Einstellung über den Modell-Bereitstellungspfad Ihrer Installation bereit. Verifizieren und fixieren Sie die Gewichte per SHA-256 und stellen Sie diesen unveränderlichen Snapshot anschließend über SGLang mit dem passenden digest-qualifizierten `--served-model-name` bereit. Bei der Konvertierung werden niemals Pakete installiert oder Gewichte heruntergeladen, auch nicht beim Sitzungsstart. Der Endpunkt steht unter Kontrolle des Administrators; der bereitgestellte Alias deklariert den fixierten Snapshot dieser Installation und ist keine Fernattestierung der Gewichte. Modellcode und Gewichte stehen unter der MIT-Lizenz. Befolgen Sie die [Upstream-Anleitung für das Serving](https://github.com/baidu/Unlimited-OCR) für das erforderliche SGLang-Wheel und die GPU-Einrichtung. CPU-Inferenz eignet sich nur für einseitige Tests.

Nur Seiten ohne Text werden zur OCR gesendet. Der Offline-Helfer erkennt PDF-Textschichten und rendert solche Seiten mit den bereits paketierten PDF-Abhängigkeiten. Bilder werden im selben abgeschotteten Helfer dekodiert und skaliert. Bei aktiver OCR behalten PDF-Begleitdateien Seitenzahlen und Textseiten bei. Ohne Endpunkt verwenden PDFs die ursprüngliche MarkItDown-Ausgabe und deren Grenzen; ein PDF ohne extrahierten Text schlägt mit dem benannten Fehler `this page has no text layer; OCR is off (Settings > Modules)` fehl, ohne dass eine Netzwerkanfrage erfolgt. Die native Übertragung von Bildanhängen bleibt bestehen, bis OCR konfiguriert ist und das Modul Dokumente läuft; bei konfigurierter OCR erhält der Agent die Markdown-Begleitdatei des Bildes.

Ein Endpunkt muss eine Loopback-Adresse, `localhost` oder eine diesem Engine-Host zugewiesene literale IP-Adresse verwenden. Entfernte OCR-Endpunkte werden abgelehnt. Proxys und Weiterleitungen sind deaktiviert. Zugangsdaten in der URL, Query-Strings und Fragmente werden zurückgewiesen. Endpunktfehler, leere Antworten und zu große Ausgaben lehnen die Konvertierung mit einem benannten Fehler ab. Ein- und Ausgabe bleiben auf 64 MiB begrenzt; gerenderte Bilder sind auf 2048 Pixel an der längsten Kante beschränkt.

Lokale CLI-Konvertierungen nutzen denselben Pfad: `olivares files convert scan.pdf --ocr-endpoint http://127.0.0.1:10000/v1 --ocr-model Unlimited-OCR-2@sha256:<digest>`. Der Endpunkt muss lokal sein; das Modell-Flag deklariert den bereitgestellten Snapshot und prüft keine ausgelieferten Gewichte. Ohne Flags ist OCR ausgeschaltet. In beiden Modi bleiben die Originale erhalten.
