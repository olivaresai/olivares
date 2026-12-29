---
title: Wo Olivares AI zu Ihrem IdP passt
description: >-
  Olivares AI ist kein Identitätsanbieter. Jede Edition hat eigene Konten.
  Olivares AI Business meldet Personen zusätzlich über Ihren Identitätsanbieter an
  und liest die Identitäten Ihrer Personen und Agenten.
sidebar:
  order: 3
---

Olivares AI ist kein Identitätsanbieter (IdP) und ersetzt Ihren nicht. Diese Seite sagt, wie sich
Personen in jeder Edition anmelden und was der Server aus Ihrem Verzeichnis liest.

## Personen

- **Jede Edition hat eigene Konten.** Eine Person meldet sich mit einem Passwort oder einem Passkey
  an, und der Server verwaltet das Konto. Die Zahl der Konten ist nicht begrenzt.
- **Olivares AI Business bindet Ihren Identitätsanbieter an.** Personen melden sich über einen
  OIDC- oder SAML-Anbieter an, zum Beispiel Keycloak, Okta oder Microsoft Entra ID.
- **Identity & Scale, eine Familie von Olivares AI Business, bindet Ihr Verzeichnis an.** Dazu
  gehören LDAP und Active Directory, mehrere Anbieter gleichzeitig, Gruppen, die eine Rolle vergeben,
  und SCIM: Wer Ihr Verzeichnis verlässt, verliert auch den Zugriff auf Olivares AI.

In Olivares AI Community und Olivares AI Engineer melden sich Personen mit den Konten des Servers an.
Wenn Sie versuchen, einen Identitätsanbieter hinzuzufügen, lehnt der Server das ab und nennt die
Edition, die ihn enthält.

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="Personen in Olivares AI Business: jede Person mit ihrer Rolle, ihren Konten und ihrer letzten Aktivität, daneben die Rechte jeder Rolle.">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="Personen in Olivares AI Business: jede Person mit ihrer Rolle, ihren Konten und ihrer letzten Aktivität, daneben die Rechte jeder Rolle.">

## Agenten

Cloud-Plattformen geben inzwischen jedem Agenten eine eigene Identität. Mit Identity & Scale liest
Olivares AI Business diese Identitäten:

| Registry | Was der Server liest |
|---|---|
| Microsoft Entra Agent ID | Agenten und ihre Blueprints, Besitzer und Sponsoren. Ein Blueprint, der sich mit einem Geheimnis anmeldet, wird als Befund gemeldet |
| AWS AgentCore Identity | Agenten und ihre Workload-Identitäten |
| Google Agent Identity | Agenten und ihre SPIFFE-ID |
| SPIRE | Die Workloads, die Ihr SPIRE-Server registriert hat, aus einem Export, den Sie bereitstellen |

An der Registry ändert das nichts. Ohne Zugangsdaten liest der Server nichts.

Die [Zugriffskarte](/de/reference/glossary/#zugriffskarte), ab Olivares AI Engineer, zeigt, welche Identität hinter jedem Zugriff
steht und [wie sicher der Server](/de/reference/glossary/#zuordnung) dabei ist.

## Was gleich bleibt

Sie behalten Ihren Identitätsanbieter, Ihr Verzeichnis und Ihre Agenten-Registry. Nichts zieht um:
Der Server läuft auf Ihrer eigenen Infrastruktur und liest sie direkt.

Es gibt keine verpflichtende Telemetrie. Olivares AI Community ruft Olivares AI nie auf. Olivares AI
Engineer und Olivares AI Business aus dem Onlinekauf erneuern ihre Lizenz bei
`licenses.olivares.ai`, und ein Vertrag für Olivares AI Enterprise kann eine Lizenz enthalten, die
keinen Aufruf braucht.
[Was Ihr Netzwerk verlässt](/de/explanation/security/security-model/#self-hosted-der-kunde-bestimmt-was-seinen-perimeter-überschreitet)
nennt jeden Fall.
