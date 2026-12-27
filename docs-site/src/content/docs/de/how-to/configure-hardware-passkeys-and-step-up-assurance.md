---
title: "Hardware-Passkeys und Step-up-Assurance konfigurieren"
description: >-
  WebAuthn/FIDO2-Hardware-Passkeys einrichten, Relying Party und vertrauenswürdige
  Proxy-Header festlegen, minimale AAL-Step-up-Assurance für privilegierte Aktionen
  durchsetzen und die auditierte Passkey-Wiederherstellung in Olivares AI prüfen.
---

**Edition:** Lokale Konten, WebAuthn/FIDO2-Hardware-Passkeys, TOTP, die administrative Step-up-Richtlinie (`GET/PUT /v1/auth/step-up-policy`), die Host-lokale Passkey-Wiederherstellung (`olivares admin recover`) sowie die manipulationssichere Audit-Prüfung (`olivares audit verify`) sind in **jeder Edition** enthalten - **Olivares AI Community**, **Olivares AI Engineer**, **Olivares AI Business** und **Olivares AI Enterprise**. Föderierte OIDC/SAML-Anmeldung mit vorgelagertem AAL2-MFA-Claim-Mapping und CAEP-Sitzungs-Assurance-Herabstufung erfordern **Olivares AI Business** oder **Olivares AI Enterprise**.

## Warum Hardware-Passkeys und Step-up-Assurance erzwingen

Kompromittierte Passwörter, abgefangene Sitzungs-Cookies und geleakte Bearer-Tokens sind der schnellste Weg, um Geheimnisse, Governance-Richtlinien, Identity Provider oder TLS-Zertifikate zu verändern. Olivares AI trennt **schreibgeschützte Statusbeobachtung** klar von **Deny-Closed-Step-up-Durchsetzung**:

- **Beobachtung ist schreibgeschützt:** Das Auflisten registrierter Passkeys (`GET /v1/auth/webauthn/credentials`) oder das Abfragen der aktiven Richtlinie (`GET /v1/auth/step-up-policy`) liefert ausschließlich Metadaten - niemals privates Schlüsselmaterial oder Zugangsdaten.
- **Step-up-Durchsetzung verweigert geschlossen (Deny-Closed):** Wenn eine privilegierte Aktion `StepUpSatisfied` prüft, fällt ein nicht lesbarer Richtlinienspeicher geschlossen auf `passkey` (AAL3) zurück und liefert HTTP `503 policy_unavailable`, statt das Gate abzuschwächen. API-Bearer-Tokens (`AAL 0`) erfüllen Step-up unter keiner Richtlinie. Eine erhöhte AAL3-Assurance läuft nach einem harten 15-Minuten-Fenster (`StepUpTTL`) ab und fällt automatisch auf `AAL1` zurück. Ebenso verweigern Laufzeitkontrollen, der Claude-Code-Hook-PEP und verwaltete MCP-Tool-Aufrufe, geschlossen, wenn eine Sitzung widerrufen oder die Engine nicht erreichbar ist.

## Assurance-Stufen und Step-up-Richtlinien

Olivares AI verwendet das AAL-Vokabular aus NIST SP 800-63B-4 als technisches Zielbild (ohne formale NIST/FIPS-Konformität zu beanspruchen):

| Stufe | Nachweis | Gültigkeit und Grenzen |
|---|---|---|
| `AAL1` | Passwort-Anmeldung oder föderierte Anmeldung ohne verifizierte vorgelagerte MFA-Claims | Basis-Assurance der Sitzung; erfüllt niemals `totp`- oder `passkey`-Step-up. |
| `AAL2` | Verifizierte vorgelagerte OIDC/SAML-MFA (`amr: ["mfa"]`, konfiguriertes `acr` oder SAML `https://refeds.org/profile/mfa`; **Business/Enterprise**) | Erfüllt die `totp`-Step-up-Richtlinie bei vorhandenem `sso` + `mfa`; erfüllt niemals `passkey` (AAL3). |
| `AAL3` | Direkt von der Engine verifizierte WebAuthn/FIDO2-Zeremonie mit Benutzerverifizierung (`POST /v1/auth/webauthn/authenticate`) oder validiertes PIV/CAC-Client-Zertifikat | Hartes 15-Minuten-Fenster (`StepUpTTL`); nach Ablauf fällt die effektive Assurance automatisch auf `AAL1` zurück. |

Die deploymentweite Richtlinie `admin_step_up` legt fest, was administrative Aktionen über die Erstanmeldung hinaus verlangen:

| Richtlinienwert | Anforderung für privilegierte Aktionen | Aussperrschutz |
|---|---|---|
| `none` | Aktive menschliche Sitzung (`AAL1`+); Routen, die nur eine Person akzeptieren, lehnen API-Tokens bei jedem Richtlinienwert ab | Solange noch keine Richtlinie gespeichert wurde (`default: true`), fragt `default_asks` Administratoren mit funktionsfähigem Passkey an der aktuellen Konsolenadresse dennoch nach einem Passkey. |
| `totp` | Mit TOTP angemeldete Sitzung, In-Place-Erhöhung via `POST /v1/auth/totp/step-up`, verifizierte `AAL2`-SSO-MFA oder frisches `AAL3` | Zum Aktivieren von `totp` muss die aktuelle Sitzung TOTP bereits nachgewiesen haben (sonst `409 totp_sign_in_required`). |
| `passkey` | Frisches `AAL3`-Hardware-Passkey- oder PIV-Step-up innerhalb des 15-Minuten-`StepUpTTL`-Fensters | Zum Aktivieren von `passkey` sind ein registrierter Passkey (`409 passkey_not_enrolled`) und ein frischer Passkey-Nachweis an der aktuellen Konsolenadresse erforderlich (`403 step_up_required`). |

## Schritt 1: Konsolen-URL und WebAuthn Relying Party festlegen

WebAuthn-Zeremonien binden sich kryptografisch an die Relying-Party-ID (ein reiner Domainname - niemals eine IP-Adresse) und die exakte Browser-Origin (`scheme://host[:port]`).

1. **Kanonische Konsolen-URL** in `/etc/olivares/olivares.env` (oder per `--public-url` beim Start) deklarieren:

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   Wenn `OLIVARES_PUBLIC_URL` gesetzt ist, leitet Olivares AI daraus die Relying-Party-ID (`olivares.example.com`) und die Origin (`https://olivares.example.com`) ab. Ist die deklarierte Adresse eine IP oder ein Ein-Label-Hostname (außer `localhost`), schlagen WebAuthn-Zeremonien explizit mit HTTP `503` fehl, anstatt stillschweigend einem `Host`-Header zu vertrauen.

2. **Optional explizite WebAuthn-RP-Werte pinnen** (z. B. für mehrere Origins oder einen eigenen Anzeigenamen am Authentikator):

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   Explizite Relying-Party-Angaben werden beim Start streng geprüft: ungültige Domains, IP-Adressen oder leere Origins verhindern den Start, statt stillschweigend zurückzufallen.

3. **Hinter einem Reverse-Proxy die vertrauenswürdigen Proxy-CIDRs angeben**, damit `X-Forwarded-Host` und `X-Forwarded-Proto` nur von Ihrem Proxy akzeptiert werden:

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   Alternativ beim Start `--login-trusted-proxies 10.0.10.0/24` übergeben und den Dienst nach Änderungen neu starten:

   ```bash
   sudo systemctl restart olivares
   ```

## Schritt 2: Primären und Backup-Hardware-Passkey registrieren

Jede Administratorin und jeder Administrator sollte vor der Aktivierung der `passkey`-Richtlinie **mindestens zwei unabhängige Hardware-Authentikatoren** registrieren (einen FIDO2-Schlüssel für den Alltag und einen physisch sicher verwahrten Backup-Schlüssel).

1. Melden Sie sich mit einer Administrationssitzung (keinem API-Token) an der Olivares AI Console unter `https://olivares.example.com` an.
2. Öffnen Sie die Kontosicherheitseinstellungen und registrieren Sie den primären Hardware-Schlüssel. Im Hintergrund durchläuft der Browser zwei Schritte:
   - `POST /v1/auth/webauthn/register/options`: erzeugt die WebAuthn-Challenge (`{"publicKey": ...}`).
   - `POST /v1/auth/webauthn/register`: verifiziert die Attestation mit Benutzerverifizierung, speichert das Credential (`{"credential": ..., "name": "YubiKey Primary"}`) und protokolliert `auth.webauthn.register` im Audit-Ledger.
3. Wiederholen Sie die Registrierung unmittelbar für den zweiten Hardware-Schlüssel (`"YubiKey Backup"`).
4. Prüfen Sie die registrierten Credentials (ausschließlich Metadaten - `id`, `name`, `created_at` und `backup_eligible`):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. Testen Sie die Discoverable-Passkey-Anmeldung in einem privaten Browserfenster (`POST /v1/auth/webauthn/sign-in/options` und `POST /v1/auth/webauthn/sign-in`). Da die Optionen keine Allow-List enthalten, verraten sie niemals, ob ein Konto existiert.

:::note[Schutz des letzten Passkeys]
Bei aktiver `passkey`-Richtlinie verlangt `DELETE /v1/auth/webauthn/credentials/{id}` ein aktives Step-up und verweigert das Löschen des **letzten verbleibenden** Passkeys, damit sich kein Konto selbst aussperrt. Registrieren Sie stets zuerst einen Ersatzschlüssel, bevor Sie einen verlorenen oder rotierten Schlüssel entfernen.
:::

## Schritt 3: Minimale Step-up-Assurance für privilegierte Aktionen durchsetzen

1. **Aktuelle Step-up-Richtlinie abfragen** (erfordert Systemadministrationsrechte):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. **Aktive Sitzung direkt auf `AAL3` anheben** durch eine WebAuthn-Assertion (`POST /v1/auth/webauthn/authenticate/options`, gefolgt von `POST /v1/auth/webauthn/authenticate`; liefert `{"ok": true, "aal": 3}` und protokolliert `auth.stepup` im Ledger).

3. **Deployment-Richtlinie auf `passkey` setzen**:

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   Richtlinienänderungen greifen auf dem schreibenden Knoten sofort und auf weiteren Knoten innerhalb der 5-Sekunden-Cache-TTL. Ein Herabsenken oder Deaktivieren der Richtlinie verlangt zuerst die Erfüllung der aktuell aktiven Stufe.

### Durch Step-up geschützte privilegierte Oberflächen

| Bereich | Beispiel-Endpunkte | Anforderung |
|---|---|---|
| Vault und versiegelte Geheimnisse | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | `AAL3` für Schreibvorgänge erforderlich |
| Step-up- und TOTP-Richtlinien | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | Step-up / `AAL3` erforderlich; auditiert als `auth.stepup.policy` |
| Föderation / SSO-Posture | `DELETE /v1/console/sso/require-sso` | Superadmin + Step-up |
| Mitglieder, Rollen und Einladungen | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | Administratives Step-up der angemeldeten Person; ein API-Token handelt im Rahmen seiner Rolle |
| Gruppen, Grants, benutzerdefinierte Rollen und Cedar-Richtlinien (Olivares AI Business) | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, Veröffentlichen, Zurückrollen oder Deaktivieren einer Cedar-Richtlinie | Administratives Step-up der angemeldeten Person; ein API-Token handelt im Rahmen seiner Rolle. `POST /v1/m/governance/rbac/grants` verlangt es nur, wenn der Grant administrieren darf |
| Personen und Gruppen über SCIM (Olivares AI Business) | `POST /v1/scim/v2/Users`, `PUT`, `PATCH` oder `DELETE /v1/scim/v2/Users/{id}`, `PUT` oder `PATCH /v1/scim/v2/Groups/{id}` | Administratives Step-up der angemeldeten Person; das API-Token des IdP handelt im Rahmen seiner Rolle |
| Teilen eines Tresors (Olivares AI Business) | `PUT /v1/m/governance/vaults/{id}/shares` | Administratives Step-up; API-Tokens werden abgelehnt |
| API-Tokens mit Administrationsrechten (`admin`, `owner` oder Superadmin) | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | Administratives Step-up der angemeldeten Person, die das Token bezieht |
| Serveradresse, TLS und ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | Systemadmin + konfiguriertes `totp`/`passkey`-Step-up (`409 address_strands_passkeys` verhindert Verweisung) |
| DR-Backups und Authentikatoren | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | Step-up / `AAL3` erforderlich; auditiert |

## Schritt 4: Kontowiederherstellung und Audit-Trail prüfen

Verliert eine Administratorin oder ein Administrator den einzigen Hardware-Passkey bei aktiver `passkey`-Richtlinie, stellen Sie das Konto lokal auf dem Engine-Host wieder her - niemals durch Abschwächen der deploymentweiten Richtlinie:

1. **Zuerst den Dienst `olivares` stoppen.** Der Store hat nur einen Writer, bei SQLite wie bei PostgreSQL:

   ```bash
   sudo systemctl stop olivares
   ```

2. **Host-lokale Passkey-Wiederherstellung** mit expliziter Operator-Kennung und Begründung ausführen:

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   In einer einzigen auditierten Transaktion (`auth.webauthn.recover`) entfernt dieser Befehl alle Passkeys der Person und beendet sämtliche aktiven Sitzungen. Die Step-up-Richtlinie, andere Konten, das Passwort und API-Tokens bleiben unverändert - aktive API-Token-IDs werden ausgegeben, sodass Sie kompromittierte Tokens sofort per `olivares tokens revoke <token-id>` widerrufen können.

3. **Engine wieder starten.** Das betroffene Konto meldet sich per Passwort an, registriert einen neuen Hardware-Passkey und führt das Step-up durch.

4. **Manipulationssicheren Audit-Trail prüfen**:

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   Prüfen Sie, dass `auth.webauthn.register`, `auth.stepup`, `auth.stepup.policy` und (nach einer Übung) `auth.webauthn.recover` im System-Ledger erscheinen und `olivares audit verify` eine lückenlose Kette bestätigt.

:::caution[Administrative API-Tokens nur aus einer Step-up-Sitzung beziehen]
Ein API-Token trägt `AAL 0` und erfüllt Step-up nie, egal ob `admin_step_up` auf `none`, `totp` oder `passkey` steht. Was es darf, hängt von der Route ab:

- **Routen, die nur eine Person akzeptieren**, lehnen jedes API-Token mit `403 step_up_required` ab: zum Beispiel Onboarding und Passwort-Resets, SSO-Konfiguration, Konnektoren und Secrets, Lizenz und Updates, Serveradresse und Zertifikat sowie das Herunterladen, Wiederherstellen und Löschen von Backups.
- **Routen, die auch Automatisierungen aufrufen dürfen**, akzeptieren ein API-Token im Rahmen der Rolle, mit der es ausgestellt wurde, und verlangen das Step-up nur von Personen: zum Beispiel eine Rolle ändern, ein Mitglied entfernen oder eine Einladung zurückziehen und, in Olivares AI Business, einer Gruppe eine Rolle oder ein Mitglied geben.

Bei der zweiten Art erfolgt das Step-up deshalb beim Bezug des Tokens. Wer als angemeldete Person ein Token mit der Rolle `admin` oder `owner` oder ein Superadmin-Token ausstellt oder rotiert oder die eigene Sitzung gegen ein solches Token eintauscht, muss zuvor das administrative Step-up erfüllen. Tokens mit einer niedrigeren Rolle verlangen keines, außer bei Personen, die über einen Grant administrieren (Olivares AI Business): Ein Token behält die Grants seines Inhabers. Bereits ausgestellte Tokens funktionieren weiter. Listen Sie sie mit `olivares tokens ls` auf und widerrufen Sie nicht mehr benötigte mit `olivares tokens revoke <token-id>`.
:::

## Fehlerbehebung im Betrieb

| Symptom | Ursache | Maßnahme |
|---|---|---|
| Jede WebAuthn-Zeremonie scheitert hinter einem Reverse-Proxy mit HTTP `403` | Der Proxy leitet `X-Forwarded-Proto: https` nicht weiter oder sein CIDR fehlt in `--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` | Server-Log nach `api: webauthn ceremony refused` (`rp_id`, `origins`) prüfen, Proxy-CIDR ergänzen, `OLIVARES_PUBLIC_URL` setzen und `olivares` neu starten. |
| WebAuthn antwortet mit HTTP `503` bei Registrierung oder Anmeldung | Die Konsolenadresse ist eine IP-Adresse oder ein Ein-Label-Hostname und kann keine Relying Party sein | Konsole über einen DNS-Domainnamen erreichen und `OLIVARES_PUBLIC_URL=https://<domain>` setzen. |
| `PUT /v1/auth/step-up-policy` liefert `409 passkey_not_enrolled` oder `403 step_up_required` | Der Aussperrschutz verlangt einen registrierten Passkey und eine frische `AAL3`-Zeremonie an der aktuellen Konsolenadresse | Hardware-Passkey registrieren, `POST /v1/auth/webauthn/authenticate` abschließen und die Richtlinienänderung innerhalb von 15 Minuten wiederholen. |
| Privilegierter Schreibzugriff liefert nach zuvor erfolgreichen Aufrufen `403 step_up_required` | Das 15-Minuten-`StepUpTTL`-Fenster ist abgelaufen (Herabstufung auf `AAL1`) oder es wurde ein API-Bearer-Token verwendet | In-Place-Passkey-Step-up in einer interaktiven Browser-Sitzung erneut ausführen (keine Neuanmeldung nötig). |
| Ausstellen, Rotieren oder Eintauschen eines Tokens liefert `403 step_up_required` | Das Token hätte Administrationsrechte (`admin`, `owner` oder Superadmin oder jede Rolle, wenn Sie über einen Grant administrieren), und Ihre Sitzung hat das administrative Step-up nicht erfüllt | Step-up abschließen und die Anfrage wiederholen oder eine niedrigere Rolle anfordern (beim Austausch `scope=write` oder `scope=read`). |
| `PUT /v1/server/address` liefert `409 address_strands_passkeys` | Der neue Hostname würde bestehende Passkeys bei aktiver `passkey`-Richtlinie unbrauchbar machen | `OLIVARES_WEBAUTHN_RPID` auf eine gemeinsame übergeordnete Domain pinnen oder vor dem Wechsel gültige Passkeys für die Zieldomain registrieren. |
| Step-up-Route antwortet mit `503 policy_unavailable` | Die Engine konnte den Richtlinienspeicher nicht innerhalb des 2-Sekunden-Timeouts lesen und verweigerte geschlossen | Speicherzustand und Latenz prüfen; Anfrage nach Erholung wiederholen - es wurde nichts verändert. |

## Weiterführende Seiten

- [Sicherheitshärtung](/de/how-to/security-hardening/)
- [Remote-Konsole](/de/how-to/remote-console/)
- [Port und TLS-Zertifikat ändern](/de/how-to/change-port-and-certificate/)
- [Sicherheitsmodell](/de/explanation/security/security-model/)
- [CLI-Referenz](/de/reference/cli/)
- [Konfigurationsreferenz](/de/reference/configuration/)
- [API-Fehler](/de/reference/api-errors/)
