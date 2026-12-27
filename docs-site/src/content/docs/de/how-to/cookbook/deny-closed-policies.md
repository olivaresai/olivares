---
title: "Rezept: deny-closed-Policies (Cedar / OPA)"
description: >-
  Den Restrict-only Policy Decision Point verdrahten: ein Cedar-forbid-Overlay
  oder eine permit-by-default OPA-Policy, validiert und im Dry-Run getestet vor
  der Veröffentlichung: Regeln, die Zugriff nur entziehen.
sidebar:
  order: 1
---

**Edition:** Das Erstellen und Bearbeiten eigener Cedar-Richtlinien, einschließlich permit und forbid, erfordert Olivares AI Business. Olivares AI Community setzt gespeicherte Richtlinien, eigene Rollen und begrenzte Berechtigungen weiterhin durch; Lesen und Widerrufen bleiben möglich. `DELETE /v1/m/governance/pdp/active?engine=cedar` deaktiviert nur die selbst verfasste Cedar-Richtlinie und erhält Verlauf, verwaltete Berechtigungen und übernommene Richtlinien. Integrierte Rollen, native Verweigerungsregeln und der Notausschalter bleiben in Olivares AI Community. Der externe PDP dieses Rezepts schränkt nur ein; selbst verfasste Cedar-permits können innerhalb ihres Geltungsbereichs Zugriff gewähren. Die Auswahl dieser externen Engine (`OLIVARES_PDP_ENGINE`, eine Cedar-Datei oder OPA) erfordert Olivares AI Business: Olivares AI Community verweigert den Start, wenn eine Engine ausgewählt ist.

**Ziel:** attributbasierte Restriktionen oberhalb von deny-by-default RBAC
hinzufügen, zum Beispiel „niemand listet die Provider-Schlüssel auf, ganz
gleich, was seine Rolle erlaubt".

Die eine Invariante, die man im Kopf behalten muss: Der PDP des Servers
**restringiert nur**. Die Entscheidung setzt sich als RBAC ∩ natives ABAC ∩
externer PDP zusammen: Er kann niemals gewähren, was das Rollenmodell verweigert
([das Modell](/de/how-to/govern-and-approve/#die-policy-naht-abacpdp-schränkt-nur-ein)).
Eine **veröffentlichte** Policy ist anders: Ihre `permit`-Regeln gewähren
Zugriff, schreib hier also nur `forbid`-Regeln.

## Cedar (eingebettet, primär)

Die Engine auswählen, auf die Policy-Datei verweisen und neu starten:

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

Schreib ein **forbid-Overlay**: RBAC hat bereits entschieden, und deine
`forbid`-Regeln subtrahieren davon:

```cedar
// Niemand listet die Provider-Schlüssel auf, unabhängig von der Rolle.
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code führt diese Befehle nicht aus. Ein Befehl wird nach seinem ersten Wort benannt:
// Das stoppt auch "terraform plan", nicht aber "cd infra && terraform apply".
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

Zwei Fakten zur Autorenschaft:

- Eine `permit`-Regel ist nicht nötig: In der Policy-Datei des Servers bewirkt
  sie nichts, und in einer veröffentlichten Policy gibt sie allen, die sie
  nennt, ihre Aktion, unabhängig von der Rolle.
  `permit(principal, action, resource);` gäbe allen jede Berechtigung.
- `resource.kind` ist immer in der Entscheidungseingabe vorhanden. Jedes andere
  Attribut muss mit `has` abgesichert werden, zum Beispiel `resource has tool`:
  Ein `forbid`, das ein Attribut liest, das die Anfrage nicht enthält, lehnt
  diese Anfrage ab.

## OPA (über HTTP)

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` nennt das Paket und die Regel: Der Server fragt OPA nach `/v1/data/olivares/allow`. Verfasse das Rego **permit-by-default**:

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = keine Restriktion. `false`, ein fehlendes Ergebnis oder **jeder
Transport- oder Nicht-2xx-Fehler scheitert geschlossen** (fail closed) — die
Anfrage wird verweigert, niemals stillschweigend ungoverned.

## Validieren, Dry-Run, Veröffentlichen

Das Governance-Modul stellt einen Policy-Lebenszyklus bereit, damit eine
fehlerhafte Policy niemals blind in Produktion landet:

```bash
# policy.cedar is the Cedar policy above; jq 1.6 or newer builds the JSON bodies.
# Compile-Check der Quelle:
curl -ks -X POST "$BASE/v1/m/governance/pdp/validate" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar '{engine:"cedar",$source}')"

# Eine Entscheidung OHNE Audit-Seiteneffekte vorab prüfen:
curl -ks -X POST "$BASE/v1/m/governance/pdp/dry-run" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar --argjson request '{"principal":{"kind":"user","id":"u1"},"permission":"models:keys:read","resource":{"kind":"keys"}}' \
        '{engine:"cedar",$source,$request}')"

# Dann veröffentlichen (policy-admin-Berechtigung):
curl -ks -X POST "$BASE/v1/m/governance/pdp/publish" …
```

`GET /v1/m/governance/pdp/versions` listet auf, was deployt ist;
`POST /v1/m/governance/pdp/explain` erklärt eine Entscheidung.

## Die Sicherheitseigenschaften verifizieren

- Mit einer **ungültigen** Policy-Datei neu starten: Der Server verweigert
  den Start und protokolliert den Grund. Er läuft nie ohne die konfigurierte
  Policy.
- Jede Restriktion, die der PDP anwendet, wird **auditiert** — prüfe das
  Ledger nach einer verweigerten Anfrage.

## Hinweise

- Policies werden versioniert und veröffentlicht, nicht als heiß editierte
  Dateien in Produktion betrieben — behandle die Veröffentlichung als
  geprüfte Änderung.
- Für genehmigungspflichtige (statt verweigerte) Aktionen siehe
  [HITL-Genehmigungen](/de/how-to/cookbook/hitl-approvals/).
