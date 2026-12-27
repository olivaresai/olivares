<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI ist ein KI-Server für mehrere Personen: eine Familie, ein kleines Team oder ein Unternehmen.** Sie installieren ihn einmal auf einem Linux-Rechner, und jede Person arbeitet im Browser mit Claude Code, Antigravity, OpenCode, Codex oder einem lokalen Modell.

Jede Person hat ihre eigene Anmeldung, ihre Konten und ihre Sitzungen. Die Arbeit läuft weiter, wenn Sie den Laptop zuklappen, und Sie können sie am Telefon fortsetzen.

[![Version](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=Version)](https://github.com/olivaresai/olivares/releases/latest)
[![Lizenz: AGPL-3.0](https://img.shields.io/badge/Lizenz-AGPL--3.0-28282B)](../../LICENSING.md)
[![Fragen: Discussions](https://img.shields.io/badge/Fragen-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · **Deutsch** · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Eine Claude-Code-Sitzung in der Konsole von Olivares AI. Sie hat eine verspätete Zertifikatswarnung behoben, zwei Go-Dateien bearbeitet und die Tests ausgeführt. Rechts stehen ihre zwei Subagenten, in der Seitenleiste drei weitere Sitzungen.">
</picture>

<sub>Eine Claude-Code-Sitzung auf Olivares AI. Das Werkzeug, die Änderungen und die Tests sind echt; die Worte des Modells folgen einem Skript.</sub>

</div>

## Installieren

Auf dem Linux-Server:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Der erste Befehl installiert das signierte Paket und startet den Dienst. Der zweite zeigt ein einmaliges Einrichtungstoken.

1. Öffnen Sie `https://<server>:8443` auf einem beliebigen Computer. Der Browser warnt einmal, weil der Server sein Zertifikat selbst signiert: `https://<server>:8443/trust` zeigt, wie Sie ihm vertrauen. Hat der Server eine Firewall, öffnen Sie Port 8443.
2. Fügen Sie das Token ein und legen Sie den Administrator an.
3. Installieren Sie unter **KI-Werkzeuge** ein Tool und melden Sie sich an. Ein API-Schlüssel oder ein lokales Modell kommt unter **Anbieter**.
4. Wählen Sie unter **Sitzungen** einen Ordner und starten Sie.

Getestet auf AlmaLinux, Rocky Linux und RHEL 10, Fedora 44 und 45, Debian 12 und 13, Ubuntu 24.04 und 26.04 sowie openSUSE Leap 16 (mit [eigenen Schritten](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**Andere Wege:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/de/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [apt-, dnf- und apk-Repositorys](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [ein fertiges Server-Image](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [aus dem Quellcode](../INSTALL-OTHER-WAYS.md#from-source) · [alle](../INSTALL-OTHER-WAYS.md)

## Der Unterschied zu einem Tool, das Sie mit `npx` starten

- **Linux schottet jede Sitzung ab.** Jede hat eigene Namensräume für Benutzer, Netzwerk und Prozesse, dazu Landlock und seccomp. Kann der Server das nicht einrichten, startet die Sitzung nicht.
- **Ihre API-Schlüssel erreichen den Agenten nie.** Der Schlüssel bleibt auf dem Server. Der Agent bekommt ein Token, das nur für seine eigene Sitzung gilt.
- **Ein Server für mehrere Personen und die Tools mehrerer Hersteller.** Die Zahl der Personen ist nicht begrenzt. Beginnen Sie in Claude Code und machen Sie in OpenCode oder Codex weiter: Eine neue Sitzung startet mit einer Zusammenfassung der ersten, die Sie bearbeiten können.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Wir installieren jedes Tool unverändert, vom Herausgeber oder aus der ACP Registry. GLM Agent ist ein Community-Projekt, kein Produkt von Z.ai. Lokale Modelle laufen über Ollama, vLLM, llama.cpp oder LM Studio. Neben dem Agenten haben Sie Terminals auf dem Server, die Dateien, das Diff jeder Änderung und Git bis zum Pull Request. Sie beantworten seine Fragen im Browser, ein Schalter stoppt alle Sitzungen, und ein signiertes Protokoll hält fest, was gelaufen ist. [Was jedes Tool kann](https://docs.olivares.ai/de/reference/supported-tools/).

## Was es nicht tut

- **Es bringt keine eigene KI mit.** Sie nutzen Ihre Abonnements, Ihre API-Schlüssel oder eigene Modelle und bezahlen deren Hersteller direkt.
- **Unter macOS oder Windows führt es allein keine Sitzungen aus.** Dort braucht es Docker Desktop oder WSL 2.
- **Es ist keine Firewall.** Eine Sitzung erreicht, was Ihr Netzwerk zulässt, nur nicht den Server selbst.
- **Es verbirgt eine persönliche Anmeldung nicht vor dem eigenen Tool.** Wenn Sie sich mit Ihrem Abonnement bei Claude Code anmelden, liegt diese Anmeldung in Ihrem privaten Ordner auf dem Server, so wie auf Ihrem Laptop.
- **Für eine Person mit einem Laptop ist es nicht der schnellste Weg.** Nehmen Sie dafür direkt das Tool des Herstellers.

## Editionen

- **Olivares AI Community**, kostenlos und Open Source: alles auf dieser Seite.
- **Olivares AI Engineer**, 19 US$ im Monat: viele Sitzungen auf einem Bildschirm, gemeinsame Anbieter und Ordner, Regeln, Skills, Wissen und Nutzungslimits.
- **Olivares AI Business**, 99 US$ im Monat: Anmeldung mit der Identität Ihres Unternehmens, Abteilungen, Kosten pro Person und Nachweise für Audits.

Der Preis gilt pro Server, nie pro Person. [Vergleichen](https://olivares.ai/de/pricing). Für mehrere Organisationen oder einen Standort ohne Internet gibt es Olivares AI Enterprise, per Vertrag.

## Fragen Sie, oder sagen Sie uns, wo es hakte

- Eine Frage oder eine Installation, die hängen blieb: [Discussions](https://github.com/olivaresai/olivares/discussions)
- Ein Fehler: [öffnen Sie ein Issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Eine Sicherheitslücke: vertraulich, wie beschrieben in [`SECURITY.md`](../../SECURITY.md)

## Mehr

[Schnellstart](https://docs.olivares.ai/de/start/quickstart/) · [Dokumentation](https://docs.olivares.ai/de/) · [Sicherheitsmodell](https://docs.olivares.ai/de/explanation/security/security-model/) · [Architektur](../ARCHITECTURE.md) · [Roadmap](../ROADMAP.md) · [Änderungen](../../CHANGELOG.md) · [Mitmachen](../../.github/CONTRIBUTING.md) · [Unterstützen](https://github.com/sponsors/olivaresai)

Olivares AI Community braucht keinen Lizenzschlüssel und sendet keine Telemetrie. Server und Konsole stehen unter AGPL-3.0; SDK, Konnektoren und Clients unter Apache-2.0 ([Lizenzen](../../LICENSING.md)). Es kommt ohne Gewährleistung ([Haftungsausschluss](../../DISCLAIMER.md)).
