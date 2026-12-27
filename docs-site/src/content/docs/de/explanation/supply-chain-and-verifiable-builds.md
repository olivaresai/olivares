---
title: Integrität der Lieferkette und überprüfbare Builds
description: >-
  Was beweist, dass ein Release von Olivares AI echt ist, was der
  Installationsbefehl für Sie prüft und wie ein Release gebaut wird.
---

Olivares AI arbeitet mit Ihren Repositories, Ihren Terminals und Ihren KI-Werkzeugen. Bevor Sie es
starten, müssen Sie wissen, dass das Programm wirklich von diesem Projekt gebaut wurde. Jedes Release
von Olivares AI Community bringt diesen Beweis mit, und Sie brauchen keine Lizenz, um ihn zu prüfen.
Die Befehle stehen unter [Überprüfen, was Sie heruntergeladen haben](/de/how-to/verify-a-release/).

## Was beweist, dass ein Release echt ist

| Was Sie herunterladen | Was die Echtheit beweist |
|---|---|
| Archive, Pakete und das Windows-Setup | `checksums.txt` enthält den SHA-256-Wert jeder Datei. Der Release-Workflow signiert diese Liste mit cosign, und die Signatur nennt den Workflow und die Version |
| Dieselben Dateien | `multiple.intoto.jsonl`, die SLSA-Build-L3-Provenance: der Commit und der Workflow, aus denen sie entstanden sind |
| Pakete aus `packages.olivares.ai` | Die Signatur des Paket-Repositorys |
| Das Container-Image | Seine Signatur, seine Provenance und sein Digest |
| Die Images von Olivares AI Server (ISO, QCOW2, OVA) | Der SHA-256-Wert in `SHA256SUMS-server` derselben Version. Er zeigt, dass die Datei vollständig und unverändert ist, aber nicht, wer sie gebaut hat |

Jedes Release sagt auch, was es enthält. Beide Dokumente sind signiert und hängen am
Container-Image:

- `olivares.spdx.sbom.json` ist die Software-Stückliste (SBOM): jede Komponente, im SPDX-Format.
- `olivares.vex.openvex.json` ist das OpenVEX-Dokument: welche bekannten Schwachstellen das Release
  betreffen und wo das Programm den betroffenen Code nie aufruft.

Das Windows-Setup hat kein Authenticode-Zertifikat, und Apple hat die macOS-Programme nicht
notarisiert. Windows warnt deshalb vor einem unbekannten Herausgeber. Für beide ist die signierte
Liste der Prüfsummen der Beweis.

## Was der Installationsbefehl prüft

Das Installationsskript unter `https://olivares.ai/olivares/install.sh` prüft alles, was es
herunterlädt, und überspringt diesen Schritt nie:

- Auf einem unterstützten Linux-Server prüft es als root zuerst den Schlüssel des Paket-Repositorys
  und richtet dann dieses signierte Repository ein.
- In anderen Fällen lädt es das Archiv herunter und prüft dessen Signatur mit cosign. Fehlt cosign
  auf Ihrem Rechner, lädt es eine feste Version herunter und prüft zuerst deren SHA-256-Wert.

Das Skript selbst kommt über HTTPS zu Ihnen. So lesen Sie es, bevor Sie es ausführen:

```sh
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sudo sh install.sh
```

## Upgrades

Ein Upgrade wird genauso geprüft. Wenn Sie ein Paket installiert haben, prüft der Paketmanager die
Signatur des Repositorys. Wenn Sie nur das Programm installiert haben, prüft `olivares upgrade` ein
signiertes Manifest und den SHA-256-Wert des neuen Programms, bevor es das alte ersetzt. Ein Wechsel
zu Olivares AI Engineer oder Olivares AI Business läuft genauso ab.

`olivares upgrade --bundle ./release-bundle --check` prüft in jeder Edition ein Offline-Bundle und
ändert nichts. Die Installation aus einem Bundle gehört zu Olivares AI Enterprise.

## Wie ein Release gebaut wird

- **Feste Eingaben.** Die Versionen von Go, der Go-Module und der JavaScript-Pakete sind festgelegt.
  Die Basis-Images sind per Digest festgelegt, die fremden Schritte des Release-Workflows per Commit.
  Die einzige Ausnahme ist der SLSA-Generator: Sein Prüfprogramm braucht eine Version, keinen Commit.
- **Ein einziges statisches Programm.** Es enthält keinen C-Code und keine lokalen Pfade, und sein
  Datum ist das Datum des Commits.
- **Prüfungen, die ein Release stoppen.** Ein Release stoppt, wenn der Go-Code eine Funktion mit
  einer bekannten Schwachstelle aufruft, wenn ein JavaScript-Paket des Produkts eine hohe oder
  kritische hat oder wenn in den Dateien ein Geheimnis steht. Jede Ausnahme ist schriftlich
  festgehalten und hat ein Enddatum.

Der FIPS-140-3-Build und das STIG-Image gehören zu Olivares AI Business.
