---
title: "Referenz"
description: "Angaben zum Nachschlagen: Befehle, Einstellungen, Berechtigungen, Werkzeuge, Netzwerkadressen, Module und die API."
---

Hier schlagen Sie eine Angabe nach. Für eine Aufgabe nutzen Sie die [Anleitungen](/de/how-to/). Um zu verstehen, wie etwas funktioniert, lesen Sie eine [Erläuterung](/de/explanation/).

## Den Server nutzen

| Seite | Was Sie finden |
|---|---|
| [Unterstützte Werkzeuge](/de/reference/supported-tools/) | Was jedes KI-Werkzeug in Olivares AI kann |
| [Anbieter und Werkzeuge](/de/reference/providers-and-tools/) | Welche Schlüssel und Anmeldungen jedes Werkzeug akzeptiert |
| [Sitzungsberechtigungen](/de/reference/permission-modes/) | Was eine Sitzung tun darf, ohne Sie zu fragen |
| [Konsolenbildschirme](/de/reference/console/) | Jeder Bildschirm und die Berechtigung, die er braucht |
| [Module](/de/reference/modules/overview/) | Jedes Modul, was es tut und seine Edition |
| [Glossar](/de/reference/glossary/) | Die Begriffe dieser Dokumentation |

## Den Server betreiben

| Seite | Was Sie finden |
|---|---|
| [CLI](/de/reference/cli/) | Jeder Befehl und seine Optionen |
| [Konfiguration](/de/reference/configuration/) | Jede Einstellung und ihr Standardwert |
| [Netzwerkziele](/de/reference/network-destinations/) | Die Adressen, mit denen sich jedes Werkzeug verbindet |
| [Connectors](/de/reference/connectors/) | Jeder Connector und was er sehen kann |

## Auf dem Server aufbauen

| Seite | Was Sie finden |
|---|---|
| [REST-API](/reference/api/) | Die stabile API: {{core-paths}} Kernpfade |
| [Modulrouten (Beta)](/reference/api-beta/) | Die übrigen Routen der Module. Sie können sich mit jeder Version ändern |
| [API-Stabilität](/de/reference/api-stability/) | Was sich innerhalb von 1.x nicht ändert und wie eine Änderung angekündigt wird |
| [API-Fehler](/de/reference/api-errors/) | Jeder Fehlercode und was zu tun ist |
| [Sitzungs-API](/de/reference/session-runtime-api/) | Sitzungen aus Ihrem eigenen Programm starten, verfolgen und stoppen |
| [gRPC](/de/reference/grpc/) | Die gRPC-Dienste und ihre Methoden |
| [Verifizierte Connectors](/de/reference/verified-connectors/) | Wie ein Connector eines anderen Unternehmens verifiziert wird |

Ihr Server stellt seine API-Dokumente auch selbst bereit: `/openapi.json` für die stabile API und `/openapi.beta.json` für die Beta-Routen. Die Client-Bibliotheken für Go, Java, Python und TypeScript finden Sie unter [Die Client-SDKs verwenden](/de/how-to/use-the-client-sdks/).
