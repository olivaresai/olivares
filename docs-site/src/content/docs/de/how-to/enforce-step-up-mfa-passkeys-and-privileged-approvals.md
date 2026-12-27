---
title: "Step-up-MFA, Passkeys und privilegierte Freigaben erzwingen"
description: "WebAuthn-Passkeys und TOTP konfigurieren, AAL2/AAL3-Step-up-Authentifizierung für privilegierte Konsolenaktionen erzwingen und Assurance-Einträge im signierten Audit-Ledger prüfen."
---

:::note[Editionsumfang: Community, Engineer, Business und Enterprise]
**Olivares AI Community** enthält lokale Konten mit Passwörtern, WebAuthn-Passkeys (`AAL3`), TOTP-Authenticator-Apps mit 10 einmaligen Wiederherstellungscodes, die administrative Step-up-Richtlinie (`none`, `totp`, `passkey`), feste Zwei-Personen-Freigabegrenzen für kritische Aktionen und das Wiederaktivieren des Not-Aus sowie das signierte Audit-Ledger mit `olivares audit verify` (`GET /v1/audit/verify`). **Olivares AI Engineer** ergänzt verwaltete Tool-Policy-Dateien, Inline-Guardrails sowie personenbezogene Agent-Secrets und Limits. **Olivares AI Business** ergänzt Organisations-SSO (OIDC und SAML, gedeckelt auf `AAL2`), LDAP/AD, Smartcards (PIV/CAC), CAEP-Empfänger/Sender zur Assurance-Herabstufung, benutzerdefinierte Freigaberichtlinien, Break-glass sowie Audit-Export oder SIEM-Weiterleitung. **Olivares AI Enterprise** (Vertrag) ergänzt die Verwaltung mehrerer Organisationen und bereichsbezogene Zugangsdaten per Token-Exchange.
:::

Dieser Leitfaden zeigt, wie Sie WebAuthn-Passkeys und TOTP-Authenticatoren einrichten, administratives Step-up für privilegierte Konsolenaktionen konfigurieren und Assurance-Ereignisse sowie Ablehnungen im signierten Audit-Ledger prüfen.

## 1. Assurance-Stufen verstehen (`AAL1`, `AAL2`, `AAL3`)

Olivares AI verfolgt die Sitzungs-Assurance getrennt von den RBAC-Berechtigungen:

| Stufe | Wie sie erreicht wird | Hinweise |
|---|---|---|
| `AAL1` | Passwort-Anmeldung (und TOTP-Login) | TOTP fügt dem `amr` der Sitzung einen zweiten Faktor hinzu, bleibt in der AAL-Algebra jedoch `AAL1`; es ersetzt niemals `AAL3`. |
| `AAL2` | Verifizierte föderierte SSO-Assertion (OIDC/SAML, Business) | Auf `AAL2` gedeckelt, basierend auf der verifizierten Assertion des gewählten Providers und der Operator-Zuordnung. |
| `AAL3` | WebAuthn-Passkey-Authentifizierung oder Passkey-Anmeldung | `POST /v1/auth/webauthn/authenticate` hebt die aktuelle Sitzung auf `AAL3` an; `POST /v1/auth/webauthn/sign-in` stellt eine Sitzung aus, die das Passkey-Step-up für 15 Minuten trägt. |

Prüfen Sie die Step-up-Richtlinie und den Erfüllungsstatus Ihrer aktuellen Sitzung jederzeit über `GET /v1/auth/whoami` (`admin_step_up` und `step_up_satisfied`).

## 2. WebAuthn-Passkeys und TOTP aktivieren

### WebAuthn-Passkeys registrieren

Browser führen WebAuthn-Passkeys nur unter einem **Hostnamen** aus (niemals unter einer reinen IP-Adresse). Stellen Sie vor der Passkey-Pflicht einen vertrauenswürdigen TLS-Hostnamen bereit; siehe [Self-Hosting](/de/how-to/self-hosting/).

1. Öffnen Sie **Settings → Sign-in and security** (oder rufen Sie `POST /v1/auth/webauthn/register/options` gefolgt von `POST /v1/auth/webauthn/register` auf).
2. Das Registrieren des **ersten** Passkeys erfordert eine Sitzung mit zweitem Faktor oder bestätigtem Passwort (`POST /v1/auth/confirm-password`); sonst antwortet die API mit `403 password_confirmation_required`. Das Registrieren **weiterer** Passkeys erfordert Step-up.
3. Listen oder entfernen Sie registrierte Passkeys über `GET /v1/auth/webauthn/credentials` und `DELETE /v1/auth/webauthn/credentials/{id}` (Step-up erforderlich).

Wenn ein Administrator alle registrierten Passkeys verliert, nutzen Sie den lokalen Wiederherstellungsbefehl auf dem Server:

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

Dieser entfernt die Passkeys der Person und beendet deren Sitzungen, sodass sie sich anmelden und einen neuen Passkey registrieren kann.

### TOTP einrichten und Administrator-TOTP-Pflicht erzwingen

1. Starten Sie die Einrichtung über **Settings → Sign-in and security** oder `POST /v1/auth/totp/enrol` (gibt das Secret und den QR-Code einmalig zurück).
2. Aktivieren Sie den Faktor über `POST /v1/auth/totp/activate`, was den ersten Code prüft und **10 einmalige Wiederherstellungscodes** einmalig anzeigt.
3. Verpflichten Sie alle Administratoren über `PUT /v1/auth/totp/policy` zur TOTP-Einrichtung vor Abschluss des Passwort-Logins (erfordert Systemadministrationsrechte und eine `AAL3`-Sitzung). Lesen Sie die aktuelle Richtlinie über `GET /v1/auth/totp/policy`.
4. Das Entfernen eines TOTP-Faktors (`DELETE /v1/auth/totp`) erfordert ebenfalls eine `AAL3`-Sitzung.

Für die lokale Passwort-Wiederherstellung auf dem Host nutzen Sie `olivares admin password` (und `olivares admin passwordless` zum Auflisten aktiver Konten ohne Passwort).

## 3. Step-up für privilegierte Konsolenaktionen erzwingen

Administratives Step-up konfigurieren Sie unter **Settings → Sign-in and security** oder über `GET /v1/auth/step-up-policy` und `PUT /v1/auth/step-up-policy`:

| Richtlinienwert | Bedeutung |
|---|---|
| `none` | Keine gespeicherte Anforderung. Solange ungespeichert (`default: true`), fragen Rollenänderungen, Mitgliederentfernungen, Einladungen, Passkey-Änderungen und das Ändern dieser Einstellung dennoch einen Administrator mit passendem Passkey für den aktuellen Hostnamen danach (`default_asks: passkey`). |
| `totp` | Privilegierte administrative Aktionen erfordern ein TOTP- oder Wiederherstellungscode-Step-up (`POST /v1/auth/totp/step-up`). |
| `passkey` | Privilegierte administrative Aktionen erfordern ein WebAuthn-Passkey-Step-up (`AAL3`, `POST /v1/auth/webauthn/authenticate`). |

Für `PUT /v1/auth/step-up-policy` gelten zwei Sicherheitsregeln:

- **Herabsetzen oder Deaktivieren** der Richtlinie erfordert, dass die Sitzung die **aktuelle** Stufe erfüllt (sonst `403 step_up_required`).
- **Heraufsetzen** der Richtlinie erfordert, dass die Sitzung die **neue** Stufe erfüllt.
- **Öffentliche Exposition und Adressänderungen**: Das Aktivieren verwalteter öffentlicher Exposition erfordert `admin_step_up` auf `totp` oder `passkey`, und das Ändern der Konsolenadresse schlägt fehl, wenn `passkey`-Step-up aktiv ist und kein aktiver Systemadministrator einen Passkey für die neue Relying Party (`rpId`) besitzt.

### Privilegierte Aktionen mit Step-up- und `AAL3`-Pflicht

Fehlt das Step-up oder ist es abgelaufen, lehnt die Engine vor Ausführung des Handlers mit `403 step_up_required` ab:

- **Lizenz- und Serverkonfiguration**: Lizenzaktivierung (`POST /v1/console/license/activate`), SSO-Konfiguration (Olivares AI Business), Serverzertifikate, Modulauswahl und OS-Konto-Bindungen.
- **Secrets und Konnektoren**: Vault-Secret-Operationen sowie Konnektivitätstests Secret-tragender Konnektoren (die `AAL3`-Step-up erfordern).
- **Personen und Organisation**: Einladungen (`POST /v1/onboard`, `DELETE /v1/invites/{id}`), Rollenänderungen, Passwort-Resets (`POST /v1/members/{id}/password`), Suspendierung/Reaktivierung (`POST /v1/members/{id}/suspend`, `reactivate`), Mitgliederentfernung (`DELETE /v1/members/{id}`) sowie Erstellen oder Umhängen von Workspaces/Abteilungen (Abteilungen: Olivares AI Business) (`POST /v1/workspaces`, `PUT /v1/workspaces/{id}/parent`).
- **API-Tokens, Gruppen und Grants**: Ausstellen oder Rotieren eines API-Tokens mit Administrationsrechten (`POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`) oder Austausch der eigenen Sitzung gegen ein solches Token (`POST /v1/auth/token-exchange`); in Olivares AI Business auch einer Gruppe eine Rolle oder ein Mitglied geben (`PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`), einen Grant mit Administrationsrechten anlegen, eine benutzerdefinierte Rolle oder Berechtigungsgruppe bearbeiten, einen Tresor teilen, eine Person über SCIM anlegen, ändern oder entfernen und eine Cedar-Richtlinie veröffentlichen, zurückrollen oder deaktivieren. Ein bereits ausgestelltes API-Token handelt im Rahmen seiner Rolle.
- **Human-in-the-Loop-Freigaben**: Kritische Aktionen und das Wiederaktivieren des Not-Aus erfordern eine Zwei-Personen-Freigabe mit serverseitiger Separation-of-Duty (wer anfragt, kann nicht entscheiden) und zeitlichem Ablauf; siehe [Governance und Freigabe](/de/how-to/govern-and-approve/).

### Sitzung für Step-up hochstufen

- **Passkey (`AAL3`)**: Optionen über `POST /v1/auth/webauthn/authenticate/options` anfordern, WebAuthn-Assertion abschließen und an `POST /v1/auth/webauthn/authenticate` senden.
- **TOTP**: Aktuellen Authenticator-Code oder ungenutzten Wiederherstellungscode an `POST /v1/auth/totp/step-up` senden.

## 4. Assurance-Einträge im Audit-Ledger prüfen

Jede Passkey-Registrierung, -Entfernung, -Wiederherstellung, TOTP-Aktivierung, Richtlinienänderung und Step-up-Ablehnung wird im append-only, Ed25519-signierten Audit-Ledger festgehalten:

```bash
# Letzte Audit-Ereignisse auflisten
olivares audit ls

# Kryptografische Kette und signierte Checkpoints prüfen
olivares audit verify
```

Sie können System-Audit-Ereignisse auch über die API (`GET /v1/audit/system?action=<action>`) für gezielte Assurance-Aktionen abfragen:

- `auth.webauthn.register`, `auth.webauthn.unregister`, `auth.webauthn.recover`, `auth.webauthn.rename`
- `auth.totp.activate`, `auth.totp.recovery_used`, `auth.totp.reset`, `auth.totp.policy`
- Step-up-Ablehnungen (`403 step_up_required`), protokolliert als Deny-Evidenz mit `precondition: step_up_required`.

## Weiterführende Leitfäden

- [Bereitstellung härten](/de/how-to/security-hardening/)
- [Governance und Freigabe (Human-in-the-Loop)](/de/how-to/govern-and-approve/)
