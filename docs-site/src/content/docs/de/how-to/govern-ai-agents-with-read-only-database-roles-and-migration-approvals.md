---
title: "KI-Agenten mit Read-Only-DB-Rollen und Freigaben steuern"
description: "Kombinieren Sie Read-Only-SQL-Rollen für KI-Analysen mit Olivares AI Freigabe-Gates und signierter Audit-Prüfung für Datenbankmigrationen."
draft: false
---

KI-Coding-Agenten analysieren langsame Abfragen, prüfen Schemata und entwerfen SQL-Migrationen in wenigen Minuten, doch ein einziges ungeprüftes `DROP TABLE`, `TRUNCATE` oder eine blockierende Tabellenänderung in der Produktion kann einen Ausfall auslösen. Das sicherste Betriebsmodell trennt Datenbankarbeit strikt in zwei Phasen: **schreibgeschützte Analyse** mit einer minimal berechtigten Datenbankrolle und **menschlich freigegebene Migrationsausführung**, die im manipulationssicheren Audit-Ledger festgehalten wird.

Dieses Playbook zeigt, wie Sie PostgreSQL-Rollentrennung mit den Governance-Kontrollen von Olivares AI über die Editionen Community, Engineer und Business hinweg kombinieren.

:::note[Editionszuordnung]
Jede Edition von Olivares AI (Community, Engineer und Business) enthält OS-isolierte Sitzungen, Deny-by-Default-RBAC, die Freigabe-Engine mit dem Zwei-Personen-Minimum für kritische Aktionen, Not-Aus, Fail-Closed-Hook- und MCP-Prüfungen, Git-Publikationsfreigaben, den versiegelten Secret-Store und die lokale Ledger-Verifikation (`olivares audit verify`). Verwaltete MCP-Server, Sitzungs-Secrets, der schreibgeschützte PostgreSQL-Content-Connector und die Access Map erfordern **Olivares AI Engineer**. Verwaltete Datenbankverbindungen, benutzerdefinierte Freigaberichtlinien, externe Cedar/OPA-Policy-Engines und Off-Box-Audit-Export erfordern **Olivares AI Business**.
:::

## Architektur: Analyse und Mutation strikt trennen

Geben Sie einer interaktiven KI-Agentensitzung niemals direkte Schreibrechte auf eine Produktions- oder Staging-Datenbank. Ziehen Sie stattdessen eine harte Grenze zwischen dem Lesen von Zuständen und Schemaänderungen:

| Phase | Datenbankberechtigung | Olivares AI Kontrolle | Edition |
|---|---|---|---|
| **1. Schema- und Incident-Analyse** | Read-Only-SQL-Rolle (nur `SELECT`, `default_transaction_read_only = on`, begrenztes `statement_timeout`) | OS-isolierte Sitzung, versiegelter Secret-Store, Fail-Closed-Hook- und MCP-Prüfungen | Community, Engineer, Business |
| **2. Gesteuerter Kontext und Drift-Erkennung** | Schreibgeschützter PostgreSQL-Content-Connector (`olivares.pg-content`) und `pgaudit`-Zugriffsbeobachtung | Gesteuertes Wissens-Retrieval, verwaltete MCP-Server, Access Map (erlaubt vs. beobachtet) | Engineer, Business |
| **3. Migrationserstellung und Review** | Keine aktive Schreibverbindung in der Agentensitzung | Git-Publikationsfreigabe (`push`, Pull Request, Merge) für SQL-Migrationsdateien | Community, Engineer, Business |
| **4. Migrationsausführung** | Dedizierte Migrationsrolle außerhalb interaktiver Sitzungen | Plan-Hash-gebundene, zeitlich begrenzte Freigabeanfrage mit serverseitiger Funktionstrennung; Zwei-Personen-Minimum für kritische Aktionen | Community (festes Minimum), Business (eigene Freigaberichtlinien, verwaltete DB-Verbindungen) |
| **5. Prüfung nach der Änderung** | Schreibgeschützte Prüf-Abfragen | Manipulationssicheres Ed25519-Audit-Ledger (`olivares audit verify`); SIEM-Pull-Export | Community (lokale Prüfung), Business (Off-Box-Export) |

## 1. Minimal berechtigte Read-Only-SQL-Rolle anlegen

Beginnen Sie auf Datenbankebene, sodass selbst ein fehlerhafter Prompt oder Tool-Aufruf keine Daten verändern kann. Erstellen Sie in PostgreSQL eine dedizierte Read-Only-Rolle für KI-Analysen und setzen Sie schreibgeschützte Transaktionen sowie Timeouts direkt auf der Rolle:

```sql
-- Als Datenbankadministrator auf der Zieldatenbank ausführen.
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- Schreibzugriffe und ausufernde Analyseabfragen auf Sitzungsebene verhindern.
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- Schemazugriff explizit einschränken; niemals CREATE auf public vergeben.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

Prüfen Sie vor dem Speichern der Zugangsdaten, dass die Rolle keine Schreiboperationen ausführen kann:

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL muss `on` für `default_transaction_read_only` zurückgeben und `CREATE TEMP TABLE` mit `ERROR: cannot execute CREATE TABLE in a read-only transaction` ablehnen.

Wenn Agenten operative Tabellenzeilen als gesteuerte Wissensdokumente statt über Ad-hoc-SQL durchsuchen sollen, binden Sie die Datenbank über den schreibgeschützten PostgreSQL-Content-Connector (`olivares.pg-content`, Olivares AI Engineer) an. Dieser erzwingt `SELECT`-Validierung, eine `READ ONLY`-Sitzungsprüfung beim Start und eine minimal berechtigte Rolle. Siehe Postgres als gesteuerte Kontextquelle (Olivares AI Engineer).

## 2. Datenbank-Zugangsdaten aus Agenten-Transkripten fernhalten

Fügen Sie Verbindungszeichenfolgen niemals in Prompts, `.env`-Dateien gemeinsamer Repositories oder die Shell-Historie ein.

- **Community:** Speichern Sie Zugangsdaten im versiegelten Server-Store und persönliche Geheimnisse in Ihrem privaten Vault. Kein von Olivares AI gehaltenes Secret erscheint im Klartext in Logs, Transkripten, im Audit-Ledger oder in Backups.
- **Engineer:** Hinterlegen Sie Read-Only-Zugangsdaten als Sitzungs-Secrets für bestimmte Personen und stellen Sie Datenbank-Tools über administratorverwaltete MCP-Server bereit. Jede Secret-Nutzung wird mit Person und Sitzung im Audit-Ledger protokolliert, niemals der Klartextwert.
- **Business:** Konfigurieren Sie verwaltete Datenbankverbindungen und verwaltete Sitzungs-Zugangsdaten für Personen, Gruppen oder Abteilungen, sodass der Agent das eigentliche Datenbank-Credential nie direkt erhält.

## 3. Schema-Migrationen über Git und Freigabe-Gates steuern

Wenn ein Agent ein Problem diagnostiziert, das eine Schemaänderung erfordert (etwa einen neuen Index, eine Spaltenänderung oder eine Migrationsdatei), bleibt die Sitzung strikt auf der Read-Only-Rolle und durchläuft zwei unabhängige Kontrollpunkte:

1. **Migration als Code in Git verfassen.** Der Agent schreibt die idempotente SQL-Migration (zum Beispiel `migrations/20261215_add_orders_idx.sql` mit `CREATE INDEX CONCURRENTLY`), und Sie prüfen den Diff in der Sitzung. Nutzen Sie die Git-Publikationsfreigabe von Olivares AI, damit Push und Pull Request eine explizite menschliche Freigabe erfordern.
2. **Plan-Hash-gebundene Freigabeanfrage öffnen.** Jede gesteuerte Aktion, die Infrastruktur verändert oder eine Migration ausführt, durchläuft die Olivares AI Freigabe-Engine. Jede Anfrage ist an den exakten Plan-Hash gebunden, öffnet Fail-Closed und hat eine Ablaufzeit.
3. **Funktionstrennung erzwingen.** Betreiben Sie die Komponente, die Freigaben öffnet, unter einem eigenen Service-Account, der niemals Teil des menschlichen Freigabe-Pools ist. Olivares AI erzwingt Funktionstrennung, Schutz vor doppelten Entscheidern und Ablaufzeiten serverseitig: Der Antragsteller kann seine eigene Anfrage nicht freigeben, ein System-Token darf gar nicht freigeben, und eine abgelaufene Anfrage wird niemals wirksam.
4. **Zwei-Personen-Minimum für kritische Migrationen anwenden.** In jeder Edition erfordern kritische Aktionen und das Wiederfreigeben des Not-Aus zwei verschiedene menschliche Freigeber. Mit Olivares AI Business können Sie zusätzlich eigene Freigaberichtlinien nutzen, um Risikostufen anzupassen, Freigaben an Change-Records zu binden oder rein einschränkende Cedar/OPA-Regeln (`OLIVARES_PDP_ENGINE=cedar` oder `opa`) vorzuschalten.

:::caution[Migrationsrolle niemals für Analysen wiederverwenden]
Halten Sie die Rolle `ai_migrator` aus interaktiven Agentensitzungen heraus. Führen Sie freigegebene Migrationen erst aus Ihrem kontrollierten Deployment-Runner oder einem dedizierten, auditierten Operator-Schritt aus, nachdem die Freigabeentscheidung im Ledger festgeschrieben wurde.
:::

## 4. Drift überwachen und das Audit-Ledger verifizieren

Prüfen Sie nach jeder Migration sowohl die Datenbankkonfiguration als auch die kryptografische Integrität des Olivares AI Audit-Ledgers:

1. **Lokale Audit-Integrität prüfen (jede Edition).** Führen Sie den lokalen Verifier auf dem Olivares AI Host aus, um sicherzustellen, dass das Append-Only-, Hash-verkettete und Ed25519-signierte Ledger unverändert ist:

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **Least-Privilege-Drift auswerten (Olivares AI Engineer und Business).** Kombinieren Sie PostgreSQL-`pgaudit`-Protokolle mit der Olivares AI Access Map, um erlaubte und beobachtete R/RW-Kanten abzugleichen. Zeigt eine Analyse-Identität einen unerwarteten Schreibversuch, lösen Sie den Not-Aus aus und widerrufen Sie das Credential.
3. **Nachweise Off-Box archivieren (Olivares AI Business).** Ziehen Sie das signierte Ledger über `GET /v1/audit/export` (`cef`, `leef`, `syslog`, `otlp` oder `ocsf`) in Ihr SIEM oder WORM-Archiv, damit Prüfer die Freigabekette offline verifizieren können.

## Weiterführende Anleitungen

- [Steuern und freigeben (Human-in-the-Loop)](/de/how-to/govern-and-approve/): RBAC-Rollen, rein einschränkende Cedar/OPA-Policy-Nahtstelle und Garantien der Freigabe-Engine.
- Postgres als gesteuerte Kontextquelle (Olivares AI Engineer): Dreistufig schreibgeschützte PostgreSQL-Anbindung mit ACL-Mapping und RLS-Passthrough.
- [Ein Deployment härten](/de/how-to/security-hardening/): Sichere Standardwerte, Approver-Service-Accounts und Off-Box-Nachweise.
