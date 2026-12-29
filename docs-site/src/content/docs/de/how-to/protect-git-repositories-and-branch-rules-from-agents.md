---
title: "Git-Repositories und Branch-Regeln vor KI-Agenten schützen"
description: >-
  Verhindern Sie mit Olivares-AI-Git-Guards, isolierten Worktrees und
  regulierter Git-Veröffentlichung, dass autonome Coding-Agenten Force-Pushes
  ausführen, Branch-Schutz umgehen, CI-Workflows manipulieren oder .git/config
  und Hooks vergiften.
---

Um Git-Repositories und Branch-Regeln vor autonomen Coding-Agenten zu schützen, kombinieren Sie vier von der Engine durchgesetzte Kontrollen in Olivares AI: Isolieren Sie Agenten-Änderungen in eigenen Git-Worktrees (`olivares session start --worktree`) mit eingeschränkten Workspace-Mount-Modi, lassen Sie das integrierte `gitguard` aktiv, damit Agenten weder `.git/config` noch Git-Hooks vergiften können, prüfen Sie nicht vertrauenswürdige Repository-Agentenkonfigurationen (`olivares agent workspace project-config`) und leiten Sie alle Remote-Pushes, Pull Requests und Merges über das `gitpublish`-Modul, sodass Forge-Tokens serverseitig versiegelt bleiben und Force-Pushes, Schreibzugriffe auf geschützte Branches, CI-Workflow-Änderungen sowie Secret-Leaks vor dem Versand abgelehnt werden.

## Editionsfunktionen für Repository- und Branch-Schutz

| Funktion | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| Workspace-Mount-Modi (`rw`, `ro`, `write_no_delete`) und `--subpath` | Enthalten | Enthalten | Enthalten |
| Inhaltsklassifizierung von Workspaces (`--dlp label`, `--dlp deny`) | Nicht enthalten | Enthalten | Enthalten |
| Isolierte Git-Worktrees (`--worktree`, `--worktree-from`) und Diff-Prüfung committeter Änderungen (`olivares session diff`) | Enthalten | Enthalten | Enthalten |
| `gitguard`-Abfangschicht (`.git/config`-Allowlist, Hook-Isolierung, `olivares git trust`) | Enthalten | Enthalten | Enthalten |
| Prüfung nicht vertrauenswürdiger Repository-Agentenkonfiguration (`project-config`, `approve-project-config`) | Enthalten | Enthalten | Enthalten |
| Regulierte Git-Veröffentlichung (`gitpublish`-Modul: Präfix-gebundener Push, Compare-and-Swap-Lease, CI-Pfadschutz, Secret-Scan, PR, Merge) | Enthalten | Enthalten | Enthalten |
| Zugriffsgraph-Drift und Sicherheitsbefunde über Git-Konnektoren | Nicht enthalten | Enthalten | Enthalten |
| Externe rein einschränkende Cedar/OPA-Policies für `gitpublish`-Aktionen, benutzerdefinierte Freigabestufen und SIEM-Audit-Export | Nicht enthalten | Nicht enthalten | Enthalten |

## 1. Agenten-Änderungen in Worktrees isolieren und sensible Pfade begrenzen

Begrenzen Sie zunächst, was ein Agent auf der Festplatte überhaupt berühren darf, bevor er einen einzigen Befehl ausführt.

### Workspaces mit minimalen Mount-Modi registrieren

Schränken Sie beim Registrieren eines Repository-Ordners das Löschen ein und begrenzen Sie die File-API auf unkritische Unterpfade:

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

Die Werte `label` und `deny` von `--dlp` schalten die Inhaltsklassifizierung ein, die zu Olivares AI Engineer und Olivares AI Business gehört. In Olivares AI Community werden Ordner ohne sie registriert; die Option lautet dort `--dlp off`.

- `--mode write_no_delete` erlaubt Sessions das Erstellen und Bearbeiten von Dateien, verweigert jedoch Löschen, Umbenennen und Verschieben. Nutzen Sie `--mode ro` für reine Lese-Analysen.
- `--subpath` beschränkt die Workspace-File-API auf die angegebenen relativen Unterpfade (wiederholbar) und hält sensible Verzeichnisse außerhalb dieser Oberfläche.
- `--dlp deny` blockiert Lesezugriffe, die Workspace-DLP-Regeln treffen, und auditiert jeden Versuch.

### Schreibende Sessions in isolierten Git-Worktrees starten

Starten Sie schreibende Sessions stets mit `--worktree` (und optional `--worktree-from <commit-or-branch>`):

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

Die Engine erstellt einen eigenen Worktree auf einem neuen Branch und lässt den registrierten Workspace-Checkout sowie den Ziel-Branch unberührt. Prüfen Sie den committeten Worktree-Diff vor jeder Veröffentlichung über die CLI oder API:

```bash
olivares session diff <session-ref>
```

## 2. Vergiftete `.git/config`, Hooks und Repository-Agentenkonfigurationen blockieren

Da mehrere Sessions und Benutzer auf dem Server dasselbe Benutzerkonto teilen können, verhindert Gits eigene `safe.directory`-Besitzprüfung nicht, dass ein Agent einen bösartigen `.git/config`-Filter, ein Alias, einen Credential-Helper oder einen Hook schreibt, der beim nächsten `git`-Aufruf einer Person ausgeführt wird.

### Wie `gitguard` jeden Git-Aufruf schützt

In Olivares AI Community und höheren Editionen läuft jeder `git`-Befehl im Terminal einer Person und in den eigenen Git-Operationen der Engine über das `gitguard`-Binary (an erster Stelle im `PATH` und im Mount-Namespace über das echte `git` sowie Gits Exec-Pfad gebunden).

| Kategorie | Verhalten von `gitguard` |
| --- | --- |
| **Ohne Freigabe erlaubt** | Standard-Repository-Formatschlüssel, Commit-Identität (`user.name`, `user.email`), Branch-Tracking, `core.worktree` innerhalb des registrierten Ordners, exakte `git lfs install --local`-Filtereinträge sowie Remotes mit `http`, `https`, `ssh`, `git` oder reinen lokalen Pfaden. |
| **Bis zur menschlichen Freigabe verweigert** | Benutzerdefinierte Filter, Aliase, Hooks, `file://`- oder `ext::`-Transport-Helper, Remote-URLs/Hosts/Pfade mit führendem `-`, URL-Rewrites oder unlesbare Konfigurationsdateien. |
| **Dauerhaft blockiert** | Jede `.git/config`, die eine andere Datei einbindet (`include.path` / `includeIf.*`). Keine Freigabe kann sie zulassen (`409 git_repository_cannot_be_accepted`). |
| **Auf Befehls-Ebene fixiert (`GIT_CONFIG_COUNT`)** | `core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper`, `http.proxy`, `http.extraHeader` und `protocol.ext.allow=never` werden auf die eigenen Werte der Person gezwungen. In gemeinsam beschreibbaren Ordnern wird `core.hooksPath` auf `/dev/null` gesetzt. |

Wenn `gitguard` ein Repository ablehnt, prüfen Sie die markierten Schlüssel oder Hooks und akzeptieren Sie den exakten SHA-256-Digest nur mit einem angemeldeten menschlichen Konto:

```bash
olivares git trust /srv/projects/app/.git
# Freigabe bei Bedarf später widerrufen:
olivares git trust /srv/projects/app/.git --undo
```

API-Tokens, Session-Credentials, delegierte Zugangsdaten und Agenten-Identitäten werden mit `403 git_trust_person_only` abgewiesen. Jede spätere Änderung an `.git/config` oder Hooks ändert den Digest und hebt das Vertrauen sofort auf (`409 git_repository_changed`), wobei `sessions.git_trust.accept` und `sessions.git_trust.undo` im Audit-Ledger vermerkt werden.

### Nicht vertrauenswürdige Repository-Agentenkonfigurationen prüfen

Vor dem Start einer Session prüft die Engine im Repository mitgeführte Agentenkonfigurationen (`settings.json` im Ordner `.claude`, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/`, `opencode.json`, `.opencode/`) auf Schlüssel, die Programme ausführen oder Datenverkehr umleiten können. Wird ein Schlüssel markiert, gibt der Session-Start `409` zurück, bis eine Person den exakten Hash prüft und freigibt:

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

Die Freigabe weist Agenten-Identitäten ab und protokolliert `sessions.workspace.approve-project-config` im Audit-Ledger.

## 3. Force-Pushes und Branch-Umgehungen mit `gitpublish` verhindern

Legen Sie niemals Forge-Push-Tokens in Agenten-Sessions oder Runner-Umgebungen ab. Nutzen Sie stattdessen das `gitpublish`-Modul (in Olivares AI Community enthalten und bei Neuinstallationen standardmäßig aktiv; falls deaktiviert, mit `olivares modules on gitpublish` aktivieren).

### Forge-Zugangsdaten auf dem Server versiegeln

Binden Sie ein Remote an den Workspace, sodass das Token in der Engine versiegelt bleibt und niemals in eine Session gelangt:

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

Unterstützte Werte für `--kind` sind `github`, `gitlab`, `gitea`, `forgejo` und `git` (nur Push).

### Serverseitige Branch- und Verlaufsregeln von `gitpublish`

Vor jedem Remote-Schreibvorgang prüft `gitpublish` Aufruferberechtigung, Zielregeln und Host-Preflight Fail-Closed:

| Schutzmechanismus | Durchsetzungsverhalten | Ablehnungscode |
| --- | --- | --- |
| **Schutz des Standard-Branch** | Lehnt Pushes auf den Standard-Branch der Forge ab. | `422 default_branch_refused` |
| **Prüfung geschützter Branches** | Fragt den Branch-Schutz bei der Forge ab; lehnt geschützte Branches ab und schließt bei Abfragefehlern Fail-Closed. | `422 protected_branch_refused` |
| **Branch-Präfix-Begrenzung** | Pushes dürfen nur unter dem `push_prefix` des Ziels landen (zum Beispiel `olivares/`) und niemals auf konfigurierten `merge_bases`. | `422 ref_not_allowed` |
| **Anti-Force-Push-Lease** | Erfordert `--expected-old` passend zur aktuellen Branch-SHA (leer reserviert nur einen noch nicht existierenden Branch) und verhindert blindes Überschreiben der Historie. | `409 stale_lease` |
| **Schutz für CI-Workflow-Pfade** | Lehnt Pushes oder Pull Requests ab, die geschützte CI-Workflow-Pfade (wie `.github/workflows/` oder `.gitlab-ci.yml`) ändern. | `422 workflow_change_refused` |
| **Commit-Secret-Scanning** | Prüft jeden Commit, den der Push senden würde, nicht nur den letzten, auf Zugangsdaten (`secret.credential`), bevor jemand um Genehmigung gebeten wird. Die Ablehnung nennt jede Datei und jeden Commit. Ändern oder schreiben Sie diesen Commit neu: Wird der Schlüssel erst in einem späteren entfernt, bleibt er im Verlauf. Einen Commit, den das Remote-Repository schon hat, lassen Sie unverändert und bringen den Branch auf den Stand des Remote-Repositorys. | `403 secret_detected` |
| **Merge-SHA-Pinning und SoD** | `olivares gitpublish merge` erfordert `--expected-head` passend zur geprüften SHA, `gitpublish:merge:admin` mit AAL3 und verweigert das Mergen eines PR, den die eigene Session des Aufrufers nach einer Freigabe veröffentlicht hat. | `409 head_mismatch`, `403 separation_of_duty` |

### Über regulierte Intents pushen, Pull Requests öffnen und mergen

```bash
# 1. Exakten Commit und Tree mit Compare-and-Swap-Lease auf einen Präfix-Branch pushen
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. Pull Request in eine zugelassene Merge-Basis öffnen
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. Nach menschlichem Review durch eine zweite Person die exakt geprüfte Head-SHA mergen
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

In Olivares AI Business lassen sich zusätzlich Cedar-`forbid`-Regeln oder OPA-Policies über `publication:push`, `publication:open_pull_request` und `publication:merge` legen.

## 4. Repository- und Branch-Schutz verifizieren

1. **`gitguard`-Ablehnung testen:** Fügen Sie einen nicht freigegebenen `core.fsmonitor` oder einen Test-Hook in ein Test-Repository in einem registrierten Ordner ein und führen Sie `git status` im Terminal aus. Prüfen Sie, dass `gitguard` die Ausführung verweigert und die `olivares git trust`-Eingabeaufforderung ausgibt. Prüfen Sie, dass ein API-Token `POST /workspaces/{ref}/git-trust` nicht aufrufen kann (`403 git_trust_person_only`).
2. **`gitpublish`-Branch- und Lease-Guards testen:** Versuchen Sie einen Push auf `refs/heads/main` und bestätigen Sie die Ablehnung (`422 ref_not_allowed` / `default_branch_refused`). Versuchen Sie einen Push mit falscher `--expected-old`-SHA und bestätigen Sie `409 stale_lease`.
3. **Veröffentlichungs-Intents und Ledger-Integrität prüfen:**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## Häufig gestellte Fragen

### Kann ein Agent `olivares git trust` ausführen, um seinen eigenen Hook freizugeben?

Nein. `POST /workspaces/{ref}/git-trust` und `olivares git trust` erfordern eine angemeldete menschliche Identität. Agenten-Identitäten, API-Tokens, Session-Credentials und delegierte Zugangsdaten werden mit `403 git_trust_person_only` abgewiesen.

### Ersetzt `gitpublish` Branch-Schutzregeln auf GitHub, GitLab, Gitea oder Forgejo?

Nein. Belassen Sie Branch-Schutzregeln und verpflichtende menschliche Reviews auf der Forge aktiv. `gitpublish` bietet Defense-in-Depth auf Seiten von Olivares AI, indem Pushes auf ein Nicht-Basis-Präfix (`olivares/`) beschränkt, Zugangsdaten vom Agenten ferngehalten, CI-Workflow-Änderungen und geleakte Secrets blockiert und Funktionstrennung beim Mergen erzwungen werden.

### Was passiert, wenn ein Remote-Push in ein Timeout läuft und das Ergebnis ungewiss ist?

`gitpublish` protokolliert Anfragen, Beobachtungen und Bestätigungen getrennt und wiederholt einen ungewissen Intent niemals blind. Nutzen Sie `olivares gitpublish intents get <intent-id>` und `olivares gitpublish intents reconcile <intent-id>`, um den Remote-Host erneut auszulesen, bevor Sie weitere Schritte einleiten.

### Schützt `gitguard` manuelle `git`-Befehle, die außerhalb von Olivares AI laufen?

Nein. `gitguard` schützt `git`-Befehle innerhalb von Olivares-AI-Terminals, Sessions und Engine-Worktree-Operationen. Manuelle `git`-Befehle direkt auf dem Host außerhalb von Olivares AI werden von `gitguard` nicht abgefangen.

## Nächste Schritte

- [Referenz zur regulierten Git-Veröffentlichung](/de/reference/modules/gitpublish/)
- [Session-Runtime-API (Worktrees, Projektkonfiguration und Git-Guard)](/de/reference/session-runtime-api/)
- [Rezept: Human-in-the-Loop-Freigaben](/de/how-to/cookbook/hitl-approvals/)
- [Rezept: Deny-closed-Policies (Cedar / OPA)](/de/how-to/cookbook/deny-closed-policies/)
