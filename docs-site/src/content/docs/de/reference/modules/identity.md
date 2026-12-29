---
title: Identität
description: Schreibgeschützte Identitätslage und Workload-Identity-Federation, getrennt von der Governance auswählbar.
---

**Edition:** jede Edition, von Olivares AI Community an aufwärts.

`identity` ist das Modul für die schreibgeschützte Identitätslage. Es ist bei einer frischen
Installation **standardmäßig ausgewählt** und setzt [Governance](/de/reference/modules/vi-governance/)
voraus. Sein Deskriptor ist `olivares.identity-console`; sein auswählbarer Name und sein
API-Namensraum sind `identity`. Dass es das Governance-Paket mitbenutzt, macht es nicht zum selben
Modul wie die Governance.

Die Seite **Personen** der Konsole zeigt jede Person, ihre Rolle und ihre letzte Aktivität:

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="Personen: jede Person mit ihrer Rolle, ihren Konten der KI-Werkzeuge und ihrer letzten Aktivität, daneben die Rechte jeder Rolle.">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="Personen: jede Person mit ihrer Rolle, ihren Konten der KI-Werkzeuge und ihrer letzten Aktivität, daneben die Rechte jeder Rolle.">

Jede Edition liefert den Verbindungsstatus der Anmeldung über den Identitätsanbieter einer Organisation unter `/v1/m/identity/sso`; diesen Anbieter zu konfigurieren gehört zu Olivares AI Business. Workload-Identity-Federation (WIF), die Lage externer Schlüssel und die Arbeitsbereichs-Residenz erfordern Olivares AI Business: Unterhalb von Olivares AI Business antworten ihre Routen (`/v1/m/identity/wif`, `/v1/m/identity/external-keys` und `/v1/m/identity/residency`) mit `403 edition_required` und nennen Olivares AI Business, und die Konsole blendet ihre Ansichten aus. Auch der Lebenszyklus verwalteter Identitäten, den die Governance bereitstellt, gehört zu Olivares AI Business; siehe das Ende dieser Seite. Die Auswahl von `identity` fügt einem Olivares AI Community-Build keine Olivares AI Business-Fähigkeit hinzu.

In Olivares AI Business unterscheidet der WIF-Graph zwischen deklarierter und beobachteter
Konfiguration, sofern eine Live-Quelle verfügbar ist. Das Vorhandensein eines Zertifikats ist ein
Boolean; die Antwort enthält weder Zertifikatsinhalte noch Anbieterschlüssel oder
Identitätstoken.

Das sind schreibgeschützte Ansichten. Sie erstellen oder bearbeiten keine
Federation-Objekte der Anbieter. Nicht konfigurierte Lage-Anbieter melden ihre Verfügbarkeit und
den Grund; ein leerer deklarierter Graph ist kein Beweis dafür, dass eine Live-Federation
konfiguriert ist. Die Routen erfordern `governance:idposture:read`.

Verwenden Sie **Einstellungen > Module** in der Konsole oder die CLI:

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

Der Lebenszyklus verwalteter Identitäten und die Verzeichnisautorisierung sind
Olivares AI Business-Governance-Fähigkeiten. Die Befehle zur Identitätslage stehen in der
[CLI-Referenz](/de/reference/cli/#command-olivares-identity).

Mit Olivares AI Business liest `olivares identity wif` den Federation-Graphen.
