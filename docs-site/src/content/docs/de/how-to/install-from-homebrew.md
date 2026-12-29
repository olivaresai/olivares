---
title: Mit Homebrew installieren
description: >-
  Die macOS-Homebrew-Cask-Koordinate für Olivares AI, Grenzen der
  macOS-Kernel-Eingrenzung und was das Cask mit Gatekeeper tut.
draft: false
---

:::caution[macOS führt CLI und Web-Client aus; Agentensitzungen laufen unter Linux oder Docker Desktop]
macOS fehlen Linux-Kernel-Mechanismen zur Sitzungseingrenzung (`cgroup`, Speicher- und Prozessisolierung). Ein nativ auf macOS laufender Server lehnt den Start interaktiver Agentensitzungen mit **`HTTP 502`** ab; CLI, Web-Client und `--seed-demo` funktionieren weiterhin. Für echte Agentensitzungen auf einem Mac verwenden Sie [Docker Desktop](/de/how-to/docker-deployment/) oder einen [Linux-Server](/de/how-to/install-from-packages/).
:::

Das Homebrew-Cask für Release <!-- release -->`1.0.7`<!-- /release --> ist der macOS-Pfad, den `INSTALL.md` für CLI und Client-UI empfiehlt. Es installiert die signierte `olivares`-Binärdatei und hebt die Gatekeeper-Quarantäne auf. Für Linux-Server verwenden Sie [Aus einem Paket installieren](/de/how-to/install-from-packages/) oder [Mit Docker bereitstellen](/de/how-to/docker-deployment/).

:::note[Wie das Cask dem Release folgt]
Der Release-Job aktualisiert `Casks/olivares.rb` im Homebrew-Tap über `.goreleaser.yaml` `homebrew_casks:` für Release <!-- release -->`1.0.7`<!-- /release --> mit vier Plattform-Archiven, deren SHA-256-Werte der signierten `checksums.txt` entsprechen. Prüfen Sie jedes Artefakt unter [Ein Release verifizieren](/de/how-to/verify-a-release/); den Oberflächen-Manifeststand zeigt <!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release -->.
:::

## 1. Das Cask installieren

```sh
brew install olivaresai/tap/olivares
```

Homebrew prüft jeden Cask-Download gegen die aufgezeichnete SHA-256
(`INSTALL.md`). Das Cask installiert die signierte Binärdatei und **hebt die
Gatekeeper-Quarantäne auf**.

Darwin-Binärdateien sind mit cosign signiert (Supply-Chain-Vertrauen) und
**nicht von Apple notarisiert**. Ein manueller Archiv-Download wird
unter Quarantäne gestellt; das Cask erledigt das, oder Sie heben sie mit
`xattr -d com.apple.quarantine olivares` auf, wie `INSTALL.md` für den
manuellen Pfad zeigt.

## 2. Erster Start

```sh
olivares quickstart
```

Sichere Vorgaben: TLS an, Listener auf allen Schnittstellen, keine Standardanmeldedaten. Die Engine
druckt die Konsolen-URL und das einmalige Setup-Token. Weiter mit
[Ihre erste Stunde](/de/how-to/first-hour/).

Ein ephemeres synthetisches Estate (Loopback, Klartext) dient nur zum
Ansehen:

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` ist keine Produkttour. Siehe
[Ihre erste Stunde](/de/how-to/first-hour/).

## Verwandt

- [Olivares AI selbst hosten](/de/how-to/self-hosting/) — andere Installationsformen.
- [Ein Release verifizieren](/de/how-to/verify-a-release/) — cosign, SBOM, Herkunft.
- [Aus einem Paket installieren](/de/how-to/install-from-packages/) — Linux `.deb` / `.rpm` / `.apk`.
