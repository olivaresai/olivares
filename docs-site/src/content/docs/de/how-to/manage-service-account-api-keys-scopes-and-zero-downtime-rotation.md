---
title: "Service-Account-API-Schlüssel, Scopes und überlappende Dual-Key-Rotation verwalten"
description: >-
  Mandantengebundene API-Tokens (olvk_) nach dem Least-Privilege-Prinzip ausstellen,
  Rollenobergrenzen und Workspace-Beschränkungen durchsetzen, überlappende Dual-Key-Rotation
  mit zwei aktiven Schlüsseln durchführen und kaskadierenden Widerruf im Audit-Trail prüfen.
---

Nicht-interaktive Workloads, CI-Pipelines, Telemetrie-Kollektoren und interne Governance-Tools, authentifizieren sich bei Olivares AI mit opaken API-Tokens mit dem Präfix **`olvk_`** (getrennt von interaktiven **`olvs_`**-Session-Tokens). Die Engine speichert ausschließlich einen Selektor und einen kryptografischen Hash, zeigt das Secret bei Ausstellung oder Rotation genau **einmal** an und setzt Mandanten-Scoping, Rollenobergrenzen sowie sofortigen Widerruf serverseitig durch. Für eine unterbrechungsfreie Rotation über verteilte Dienste stellen Sie ein überlappendes Ersatz-Token aus, rollen es auf alle Konsumenten aus, prüfen den Traffic-Wechsel über `last_used_at` und widerrufen anschließend das alte Token; nutzen Sie das einstufige `olivares tokens rotate` für sofortige Umstellungen oder Kompromittierungsfälle.

## Voraussetzungen

- Ein über HTTPS erreichbarer Olivares AI Server und ein konfigurierter `olivares`-CLI-Kontext (oder ein hauseigenes SDK).
- Eine Operator-Identität mit **`token:read`** (zum Auflisten von Tokens) und **`token:write`** (zum Ausstellen, Rotieren oder Widerrufen) im Zielmandanten, oder ein **Superadmin**-Konto für mandantenübergreifende Tokens.
- Ein Secret-Manager oder ein Dateipfad mit eingeschränkten Rechten (`0600`), um einmalig angezeigte Token-Secrets ohne Shell-Verlauf oder Prozessargumente zu speichern.

## Token-Typen, Scopes und Deny-Closed-Leitplanken

| Eigenschaft | Mandantengebundenes API-Token (empfohlen) | Ungebundenes Superadmin-API-Token |
|---|---|---|
| CLI-Befehl | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| REST-Endpunkt | `POST /v1/tokens` mit `{"name", "tenant", "role"}` | `POST /v1/tokens` mit `{"name", "superadmin": true}` |
| Geltungsbereich | Einzelner Nicht-System-Mandant (`bound_tenant_id`) | Mandantenübergreifend (schließt `--tenant` und `--role` aus) |
| Zulässige Rollen | `viewer`, `member` (Olivares AI Business), `editor`, `admin`, `owner` | Vollständiger System-Superadmin |
| Ausstellungsberechtigung | Aufrufer mit `token:write` in diesem Mandanten (unter Rollenobergrenze) | Nur uneingeschränkter Superadmin |
| Secret-Speicherung | Selektor + Hash serverseitig; Klartext einmalig angezeigt | Selektor + Hash serverseitig; Klartext einmalig angezeigt |

Die Engine setzt bei jeder Token-Operation vier Deny-Closed-Regeln durch:

1. **Rollenobergrenze**: Sie können kein Token mit einer höheren Rolle ausstellen, als Sie selbst im Zielmandanten besitzen. Die Obergrenze gilt auch danach: Bei jeder Anfrage handelt das Token mit der Rolle, mit der es ausgestellt wurde, oder mit der Rolle, die Sie in diesem Moment haben, je nachdem, welche niedriger ist.
2. **Workspace-Beschränkung**: Ein auf einen Workspace beschränkter Principal kann kein mandantengebundenes API-Token ausstellen, da API-Tokens innerhalb ihres Mandanten mandantenweit gelten und keine Workspace-Beschränkung tragen.
3. **Schutz vor mandantenübergreifenden Orakeln**: Der Versuch, ein Token außerhalb Ihrer Zuständigkeit zu rotieren oder zu widerrufen, liefert `404 Not Found` statt `403 Forbidden`, sodass die Existenz fremder Token-IDs nicht abgefragt werden kann.
4. **Dedizierte Workload-Identität**: Stellen Sie pro Dienst oder Kollektor ein eigenes Token aus, statt ein einzelnes Credential über Agenten-Pools zu teilen; geteilte Zugangsdaten verwischen die Zuordnung und vergrößern den Wirkungsbereich eines Widerrufs.

Wenn das [administrative Step-up](/de/how-to/configure-hardware-passkeys-and-step-up-assurance/) gilt, schließt eine angemeldete Person es ab, bevor sie ein Token mit Administrationsrechten (`admin`, `owner` oder Superadmin) ausstellt oder rotiert. Ein API-Token, das innerhalb seiner eigenen Rollenobergrenze ein anderes Token ausstellt oder rotiert, wird nicht danach gefragt.

## Schritt 1: Least-Privilege-API-Token ausstellen

Wählen Sie die niedrigste Rolle, die der Workload benötigt (`viewer` für Nur-Lese-Berichte, `editor` für Konfigurationsänderungen, `admin` für Mandantenbetrieb). Geben Sie JSON auf stdout aus, damit die Einmal-Warnung auf stderr die automatisierte Secret-Erfassung nicht verunreinigt:

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

Übernehmen Sie das Secret in Ihren Secret-Manager oder eine `0600`-Token-Datei und löschen Sie anschließend die temporäre JSON-Antwort. Übergeben Sie das Token bei der CLI-Anmeldung per Datei oder stdin - niemals über `--token` in argv:

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

Für Headless-Dienste und Skripte setzen Sie `OLIVARES_SERVER_URL`, `OLIVARES_TENANT` und `--token-file` (oder `OLIVARES_TOKEN` direkt aus dem Secret-Manager).

## Schritt 2: überlappende Dual-Key-Rotation (überlappende Doppel-Aktivierung)

Das einstufige `POST /v1/tokens/{id}/rotate` erzeugt den Ersatz und widerruft das vorherige Token in einer einzigen Transaktion, wodurch jede laufende Instanz mit dem alten Secret sofort fehlschlägt. Verwenden Sie für Multi-Instanz-Dienste oder zeitgesteuerte CI-Jobs eine überlappende Zwei-Token-Umstellung:

1. **Aktives Token prüfen** und `id`, `bound_tenant_id` sowie `role` notieren:

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **Zweites überlappendes Token ausstellen** mit demselben Mandanten, derselben Rolle und einer eindeutigen Generationsbezeichnung:

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **Neues Secret ausrollen** in den Secret-Manager und alle Konsumenten (CI-Runner, Kubernetes-Workloads, interne Tools) kontrolliert neu laden oder neu starten.
4. **Umstellung vor dem Widerruf verifizieren**: Prüfen Sie `GET /v1/auth/whoami` mit dem neuen Token und stellen Sie über `olivares tokens ls --tenant "<tenant-id>" -o json` sicher, dass `last_used_at` bei der neuen Token-ID fortschreitet, während die alte Token-ID mindestens einen vollständigen Polling- oder Job-Zyklus lang inaktiv bleibt.
5. **Altes Token widerrufen**, sobald keine Aufrufer mehr darauf zugreifen:

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

Der Widerruf eines Eltern-Tokens kaskadiert rekursiv auf jedes daraus ausgetauschte delegierte Token (RFC-8693 (Olivares AI Enterprise contract)-Kette über `parent_token_id`) und schließt den gesamten Delegations-Teilbaum sofort.

## Schritt 3: Notfall-Rotation in einem Schritt

Ist ein Secret kompromittiert oder wird es nur von einem einzelnen synchronen Skript genutzt, bei dem eine sofortige Ungültigkeit gewünscht ist, verwenden Sie `olivares tokens rotate`:

```bash
olivares tokens rotate "<token-id>" -o json
```

Die Engine stellt ein Ersatz-Token mit identischem `name`, `bound_tenant_id`, `role` und `expires_at` aus, widerruft das alte Token (samt delegiertem Teilbaum) in derselben Transaktion und gibt `{"token", "id", "name", "revoked_id"}` zurück.

:::caution[Transportfehler während der Rotation behandeln]
Wird `olivares tokens rotate` durch einen Netzwerk- oder Timeout-Fehler unterbrochen, fragt die CLI automatisch `GET /v1/tokens?include_revoked=true` ab und meldet, ob das alte Token noch aktiv oder bereits widerrufen ist. Wurde das alte Token widerrufen und ging das neue Secret auf dem Transportweg verloren, widerrufen Sie den verwaisten Ersatz aus `olivares tokens ls` und stellen Sie mit `olivares tokens issue` ein neues Token aus.
:::

## Schritt 4: Lebenszyklus-Ereignisse im Audit-Trail verifizieren

Jede Token-Ausstellung und jeder Widerruf schreibt ein unveränderliches Audit-Ereignis auf die Ressource `core.api_token`:

| Lebenszyklus-Aktion | HTTP-Endpunkt | Audit-Aktion | Erwartete Verifizierung |
|---|---|---|---|
| Aktive Tokens auflisten | `GET /v1/tokens` | - | Liefert nur Metadaten (`id`, `name`, `bound_tenant_id`, `role`, `last_used_at`, `created_at`); niemals Secret oder Hash |
| Inklusive widerrufener Tokens auflisten | `GET /v1/tokens?include_revoked=true` | - | Bestätigt `revoked: true` bei abgelösten Tokens |
| Token ausstellen | `POST /v1/tokens` | `token.issue` | Audit-Eintrag protokolliert Akteur, Ziel-`core.api_token`-ID und Zeitstempel |
| Token rotieren | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | Neues Token ausgestellt und altes Token (inkl. delegierter Kinder) widerrufen |
| Token widerrufen | `DELETE /v1/tokens/{id}` | `token.revoke` | Liefert `204 No Content`; nachfolgende Aufrufe mit dem alten Secret schlagen mit `401` fehl |

Prüfen Sie aktuelle Ereignisse über die REST-API oder das SDK (`get_v1_audit()` / `getV1Audit()`) und kontrollieren Sie den Status widerrufener Tokens:

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## Beobachtung versus Deny-Closed-Durchsetzung

Das Auflisten von Tokens (`GET /v1/tokens`) und das Abfragen von Audit-Logs (`GET /v1/audit`) sind **Out-of-Band-Beobachtungslesezugriffe**. Authentifizierung, Autorisierung (`token:read` / `token:write`), Rollenobergrenzen, Workspace-Beschränkungen und Token-Widerruf arbeiten **deny-closed**: Widerrufene oder außerhalb des Scopes liegende Zugangsdaten werden sofort abgewiesen, und enginegestützte Durchsetzungs-Hooks blockieren bei Nichterreichbarkeit der Engine.

## Fehlerbehebung

| Symptom | Ursache | Lösung |
|---|---|---|
| API-Token-Secret verloren | Die Engine speichert nur Selektor und Hash; Secrets lassen sich nicht wiederherstellen | Neues Token ausstellen (`olivares tokens issue`), ausrollen und verlorene Token-ID widerrufen |
| `403 Forbidden` bei `tokens issue` | Aufrufer hat kein `token:write`, die gewünschte Rolle überschreitet die eigene Rollenobergrenze oder der Aufrufer ist auf einen Workspace beschränkt | Ausstellung über einen uneingeschränkten Mandanten-`admin`/`owner` mit mindestens der Zielrolle durchführen |
| `403 step_up_required` bei `tokens issue` oder `tokens rotate` | Das Token hat Administrationsrechte, und Ihre Sitzung hat das administrative Step-up nicht abgeschlossen | Step-up in der Konsole abschließen und das Token dort anlegen oder eine niedrigere Rolle anfordern |
| `403 Forbidden` bei Aufrufen, die ein Token zuvor ausführen konnte | Die Rolle der Person, die das Token ausgestellt hat, wurde herabgestuft, und das Token handelt höchstens mit der Rolle dieser Person | Neues Token über ein Konto mit der Rolle ausstellen, die der Workload benötigt, ausrollen und das alte widerrufen |
| `401 Unauthorized` bei Aufrufen, die ein Token zuvor ausführen konnte | Die Person, die das Token ausgestellt hat, hat keine Rolle mehr im Mandanten, oder sie wechselte zwischen `viewer` und `member` (Olivares AI Business): Keine dieser beiden Rollen schließt die andere ein | Neues Token über ein Konto mit der Rolle ausstellen, die der Workload benötigt, ausrollen und das alte widerrufen |
| `404 Not Found` bei `tokens rotate` oder `tokens revoke` | Token-ID existiert nicht oder gehört zu einem Mandanten außerhalb der eigenen Berechtigung | Token-ID und aktiven Mandantenkontext mit `olivares tokens ls --include-revoked` prüfen |
| `400 Bad Request` (`cannot rotate a revoked token`) | Versuch, eine bereits widerrufene Token-ID zu rotieren | Stattdessen mit `olivares tokens issue` ein neues Token ausstellen |
| Aufruffehler bei Kombination von `--superadmin` mit `--tenant` oder `--role` | Superadmin-Tokens sind mandantenübergreifend und ungebunden | `--tenant` und `--role` bei `--superadmin` weglassen oder `--superadmin` für mandantengebundene Tokens entfernen |
| Workloads scheitern während der Rotation mit `401` | Einstufiges `tokens rotate` vor dem Ausrollen des neuen Secrets ausgeführt | Für Multi-Instanz-Dienste die überlappende Doppel-Aktivierung aus Schritt 2 verwenden |

## Betriebliche Checkliste

- [ ] Pro Dienst oder Pipeline ein dediziertes, mandantengebundenes `olvk_`-Token mit der minimal erforderlichen Rolle (`viewer`, `member` (Olivares AI Business), `editor`, `admin` oder `owner`) vergeben.
- [ ] `--superadmin`-Tokens für Routine-Automatisierung vermeiden und auf Notfall- oder Plattform-Provisionierung beschränken.
- [ ] Secrets im Secret-Manager oder in `0600`-Dateien ablegen und Skripte über `--token-file` oder `OLIVARES_TOKEN` authentifizieren, niemals über CLI-argv.
- [ ] Für Dienste mit mehreren Instanzen die überlappende Doppel-Aktivierung (`issue` → Rollout → `last_used_at` prüfen → `revoke`) nutzen.
- [ ] Nach jeder Rotation oder Deprovisionierung die Einträge `token.issue` und `token.revoke` in `/v1/audit` verifizieren.
- [ ] Regelmäßig `olivares tokens ls --include-revoked` prüfen, um ungenutzte Tokens mit veraltetem `last_used_at` zu widerrufen.

## Weiterführend

- [Die Client-SDKs verwenden (Go, Java, Python, TypeScript)](/de/how-to/use-the-client-sdks/)
- [Sicherheitshärtung](/de/how-to/security-hardening/)
- [REST-API-Referenz](/reference/api/)
