---
title: Qwen Code integrieren
description: >-
  Unmodifiziertes Qwen Code unter Olivares AI aus jedem Browser betreiben: ACP-Registry-Installation, Proxy mit versiegeltem Schlüssel für OpenAI-kompatible oder Ollama-Modelle, OS-Abschottung, Inline-Freigaben und Ed25519-Audit.
---

Olivares AI führt die **offizielle Qwen-Code-CLI** (`@qwen-code/qwen-code`, `qwen --acp --experimental-skills`) unmodifiziert auf Ihrem Linux-Server aus und stellt sie in Ihrer Browser-Konsole bereit. Jede Session läuft in einem eigenen abgeschotteten Betriebssystemprozess mit Inline-Freigaben, versiegelten Anbieter-Zugangsdaten und einem fälschungssicheren, Hash-verketteten Ed25519-Audit-Protokoll.

Schließen Sie zuerst [Ihre erste Stunde](/de/how-to/first-hour/) ab. Für die tägliche Session-Steuerung siehe [Eine Anbieter-Session betreiben](/de/how-to/operate-provider-sessions/).

## Qwen Code installieren und verifizieren

Olivares AI installiert Qwen Code aus der offiziellen Agent Client Protocol (ACP) Registry (`qwen-code`, unterstützt `>=0.28.4 <1.0.0`, läuft auf Node.js 22 oder neuer). Die Upstream-CLI wird weder verändert noch gebündelt.

Unter **KI-Werkzeuge** (`/agent-tools`) in der Konsole oder über die Server-CLI:

```sh
olivares tool install qwen-code
olivares tool list -o json
```

Die Installationsquittung erfasst Paketversion, Digest und `--version`-Probe. Vor jedem Session-Start wird die ausführbare Datei erneut verifiziert.

## Verbindungsart wählen

Qwen Code authentifiziert sich über seine ACP-Methode `openai` oder über sein privates Profilverzeichnis (`QWEN_HOME`, Standard `~/.qwen`; Workspace-Skills unter `.agents/skills`):

1. **OpenAI- oder OpenAI-kompatibler Anbieter (`openai`, `openai_compatible`):** Hinterlegen Sie API-Schlüssel und Endpunkt unter **Anbieter** (`/providers`). Siehe [Einen Anbieter hinzufügen](/de/how-to/add-a-provider/).
2. **Lokale Modelle (`ollama`):** Verweisen Sie mit einem Anbietereintrag auf einen erreichbaren Ollama-Endpunkt samt Modellnamen - ohne API-Schlüssel.

Bei Verwendung eines Schlüssels aus **Anbieter** **behält Olivares AI den echten Schlüssel auf dem Server**. Der Qwen-Code-Prozess erhält ein flüchtiges `olivares-session-...`-Token in `OPENAI_API_KEY` und das gebundene Modell in `OPENAI_MODEL` (Standard `qwen3.5-plus` für `openai_compatible`, sofern kein Modell festgelegt ist). Der Proxy der Engine injiziert den echten Schlüssel erst nach TLS-Prüfung auf dem konfigurierten Endpunkt. Der echte Schlüssel gelangt niemals in die Kindprozess-Umgebung, Logs, Transkripte oder Backups, und das Session-Token läuft mit dem Startende ab.

## Eine gesteuerte Session starten

Öffnen Sie **Sitzungen → Neue Sitzung**, wählen Sie **Qwen Code**, Ihr Anbieterprofil und Ihren Projektordner und starten Sie. Oder per CLI:

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI startet Qwen Code im Rückfragemodus `default` (niemals `auto`, `auto-edit` oder `yolo`), sodass vor Dateibearbeitungen oder Shell-Befehlen eine explizite Freigabe erforderlich ist. Die Modellauswahl wird über ACP-`configOptions` (`CarriesModel`) übergeben, Session-MCP-Server werden über ACP (`SessionMCP`) angebunden.

## Abschottung, Freigaben und Audit

- **Linux-OS-Abschottung:** Jede Session läuft in eigenen Linux-User-, Netzwerk- und Mount-Namespaces mit Seccomp-Filterung, Landlock-Ordnerabschottung (Schreibzugriff auf den gewählten Projektordner begrenzt) sowie Host-SELinux- oder AppArmor-Durchsetzung.
- **Inline-Freigaben:** Im Modus **Beaufsichtigt** pausieren Dateibearbeitungen und Shell-Befehle für Ihr explizites **Einmal genehmigen** oder **Ablehnen** in der Browser-Konsole (mit Web-Push-Benachrichtigungen bei geschlossenem Tab) oder `Allow? [y/N]` in der CLI. Siehe [Steuern und genehmigen](/de/how-to/govern-and-approve/).
- **Ed25519-signiertes Audit:** Jeder Session-Start, jede Freigabeentscheidung und jede Tool-Ausführung wird im unveränderlichen, Hash-verketteten und Ed25519-signierten Audit-Ledger unter **Audit-Hauptbuch** (`/audit`) protokolliert; Geheimnisse und Session-Tokens werden dabei geschwärzt.

## Editionsgrenzen

| Funktion | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Offizielle Qwen-Code-Installation und privates `QWEN_HOME` | Enthalten | Enthalten | Enthalten |
| Browser-Konsole, echtes Multi-Tab-Terminal, Dateien, Diff, Git und PRs | Enthalten | Enthalten | Enthalten |
| Eigene OpenAI-, OpenAI-kompatible oder Ollama-Anbieter mit Proxy mit versiegeltem Schlüssel | Enthalten | Enthalten | Enthalten |
| Linux-Namespace-, Landlock-, SELinux/AppArmor-Abschottung, Inline-Freigaben, Ed25519-Audit | Enthalten | Enthalten | Enthalten |
| Multi-Session-Cockpit, geteilte Organisations-Anbieter, verwaltete MCP-Server, Egress-DLP/Guardrails, Budgets pro Person | - | Enthalten | Enthalten |
| SSO/LDAP/Keycloak, Abteilungsfreigaben, eigene Cedar-Richtlinien, AI Runtime Firewall, Audit-Export, Flottenverwaltung | - | - | Enthalten |

Hinweise zur Host-Härtung und zum Ledger-Export finden Sie unter [Sicherheitshärtung](/de/how-to/security-hardening/).
