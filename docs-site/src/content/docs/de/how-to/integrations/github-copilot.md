---
title: GitHub Copilot integrieren
description: >-
  Unmodifizierte GitHub Copilot CLI unter Olivares AI aus jedem Browser betreiben: ACP-Registry-Installation, private Device-Code-Anmeldung, OS-Abschottung, Inline-Freigaben und Ed25519-Audit.
---

Olivares AI führt die **offizielle GitHub Copilot CLI** (`@github/copilot`, `copilot --acp`) unmodifiziert auf Ihrem Linux-Server aus und stellt sie in Ihrer Browser-Konsole bereit. Jede Session läuft in einem eigenen abgeschotteten Betriebssystemprozess mit Inline-Freigaben, einem privaten Profilverzeichnis und einem fälschungssicheren, Hash-verketteten Ed25519-Audit-Protokoll.

Schließen Sie zuerst [Ihre erste Stunde](/de/how-to/first-hour/) ab. Für die tägliche Session-Steuerung siehe [Eine Anbieter-Session betreiben](/de/how-to/operate-provider-sessions/).

## GitHub Copilot installieren und verifizieren

Olivares AI installiert GitHub Copilot aus der offiziellen Agent Client Protocol (ACP) Registry (`github-copilot-cli`, unterstützt `>=1.0.115 <2.0.0`, was die plattformspezifische native Binärdatei `@github/copilot-linux-x64` oder `@github/copilot-linux-arm64` lädt). Das Upstream-Paket wird weder verändert noch gebündelt.

Unter **KI-Werkzeuge** (`/agent-tools`) in der Konsole oder über die Server-CLI:

```sh
olivares tool install github-copilot
olivares tool list -o json
```

Die Installationsquittung erfasst Paketversion, gemessenen Digest und `--version`-Probe. Vor jedem Start wird die Binärdatei erneut verifiziert.

## Mit Ihrem GitHub-Konto anmelden

GitHub Copilot läuft **ausschließlich über seine eigene GitHub-Anmeldung** im privaten Profilverzeichnis des Benutzers (`COPILOT_HOME`, Standard `~/.copilot`). Es kann nicht mit einem Schlüssel aus **Anbieter** betrieben werden, da die Anfragen von GitHub Copilot direkt an GitHub-Endpunkte gehen statt über den Server-Proxy mit versiegeltem Schlüssel, und persönliche Anbieter-Abonnements niemals zwischen Benutzern geteilt werden.

1. Öffnen Sie **KI-Werkzeuge** (`/agent-tools`), wählen Sie **GitHub Copilot** und starten Sie die Anmeldung (`copilot login --device-code`).
2. Olivares AI zeigt den Gerätecode und den `github.com`-Verifizierungslink an, sodass Sie die Autorisierung aus jedem Browser vornehmen können - auch auf einem entfernten oder Headless-Server.
3. Die Zugangsdaten werden in Ihrem privaten `COPILOT_HOME` gespeichert und von allen anderen Benutzern auf dem Server isoliert.

## Eine gesteuerte Session starten

Öffnen Sie **Sitzungen → Neue Sitzung**, wählen Sie **GitHub Copilot**, Ihr angemeldetes Profil und Ihren Projektordner und starten Sie. Oder per CLI:

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI startet `copilot --acp` im Rückfragemodus `agent` (`https://agentclientprotocol.com/protocol/session-modes#agent`) mit deaktiviertem `allow_all` (`OffOptions`), sodass GitHub Copilot Freigabeabfragen nicht umgehen kann. Verwaltete MCP-Server (Olivares AI Engineer) der Session werden über ACP (`SessionMCP`) angebunden.

## Abschottung, Freigaben und Audit

- **Linux-OS-Abschottung:** Jede Session läuft in eigenen Linux-User-, Netzwerk- und Mount-Namespaces mit Seccomp-Filterung, Landlock-Ordnerabschottung (Schreibzugriff auf den gewählten Projektordner beschränkt) sowie Host-SELinux- oder AppArmor-Durchsetzung.
- **Inline-Freigaben:** Im Modus **Beaufsichtigt** pausieren Dateibearbeitungen und Shell-Befehle für Ihr explizites **Einmal genehmigen** oder **Ablehnen** in der Browser-Konsole (mit Web-Push-Benachrichtigungen bei geschlossenem Tab) oder `Allow? [y/N]` in der CLI. Siehe [Steuern und genehmigen](/de/how-to/govern-and-approve/).
- **Ed25519-signiertes Audit:** Jeder Session-Start, jede Freigabeentscheidung und jede Tool-Ausführung wird im unveränderlichen, Hash-verketteten und Ed25519-signierten Audit-Ledger unter **Audit-Hauptbuch** (`/audit`) protokolliert; Tokens und Zugangsdaten werden dabei geschwärzt.

## Editionsgrenzen

| Funktion | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Offizielle GitHub-Copilot-CLI-Installation, Device-Code-Anmeldung und privates `COPILOT_HOME` | Enthalten | Enthalten | Enthalten |
| Browser-Konsole, echtes Multi-Tab-Terminal, Dateien, Diff, Git und PRs | Enthalten | Enthalten | Enthalten |
| Linux-Namespace-, Landlock-, SELinux/AppArmor-Abschottung, Inline-Freigaben, Ed25519-Audit | Enthalten | Enthalten | Enthalten |
| Multi-Session-Cockpit, verwaltete MCP-Server, Egress-DLP/Guardrails, Budgets pro Person | - | Enthalten | Enthalten |
| SSO/LDAP/Keycloak, Abteilungsfreigaben, eigene Cedar-Richtlinien, AI Runtime Firewall, Audit-Export, Flottenverwaltung | - | - | Enthalten |

Hinweise zur Host-Härtung und zum Ledger-Export finden Sie unter [Sicherheitshärtung](/de/how-to/security-hardening/).
