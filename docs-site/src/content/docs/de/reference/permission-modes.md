---
title: Sitzungsberechtigungen
description: Die Berechtigungen, unter denen eine Sitzung laufen kann, was jede davon Claude Code, Codex, OpenCode, Grok Build und Antigravity mitgibt und wo ein Werkzeug stattdessen nachfragt.
---

Jede Sitzung läuft unter genau einer Berechtigung. Wählen Sie sie über ihren Namen im Formular
„Neue Sitzung“, unter **Einstellungen → Berechtigungen** oder mit
`olivares session start --permission <name>`. Die Namen sind überall dieselben.

## Der Standard

Eine Sitzung startet unter **Dateien bearbeiten und Befehle ausführen**: Der Agent liest und
bearbeitet Dateien und führt Befehle im Sitzungsordner ohne Nachfrage aus, und jedes andere
Werkzeug wird abgelehnt. Nie ist **Vollzugriff** der Standard. Vollzugriff wird bewusst gewählt, für
eine einzelne Sitzung, und nur von jemandem, der Sitzungen verwaltet.

## Ein Standard für einen Ordner

Ein Ordner kann die Berechtigung speichern, unter der seine Sitzungen starten. Öffnen Sie den Ordner
unter **Arbeitsbereiche**, wählen Sie **Standardberechtigung** und speichern Sie. Das Formular „Neue
Sitzung“ und `olivares session start` verwenden sie, wenn Sie keine Berechtigung nennen, und sagen
das auch. Wenn Sie selbst eine Berechtigung oder mit `--template` eine Vorlage nennen, hat das
Vorrang. Vollzugriff zum Standard eines Ordners zu machen erfordert dieselbe Befugnis wie das
Ausführen mit Vollzugriff, und jede Änderung wird im Audit-Ledger festgehalten. Das Formular „Neue
Sitzung“ bietet einen Vollzugriff-Standard im Warnstil an; eine Kommandozeile hat keinen Bildschirm,
um das zu zeigen, daher startet `olivares session start` aus einem Ordner nur mit
`--permission full` im Vollzugriff.

## Was jede Berechtigung bewirkt

Die Tabelle nennt, was jedem Werkzeug beim Start der Sitzung mitgegeben wird, in den eigenen Worten
des Werkzeugs. Sie wird aus dem Code geschrieben, der den Start zusammenstellt, und ist daher der
Start selbst.

<!-- permission-table:start -->
| Berechtigung | Was sie bewirkt | Claude Code | Codex | OpenCode | Grok Build | Antigravity |
|---|---|---|---|---|---|---|
| **Nur lesen**<br>`read-only` | Liest und plant. Jede Änderung wird abgelehnt. | `--permission-mode plan` | `sandbox read-only`, `approval on-request` | `permission deny` | `sandbox read-only`, `mode plan` | `mode default` |
| **Beaufsichtigt**<br>`supervised` | Fragt vor jeder Aktion, die kein Lesen ist. | `--permission-mode default` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Änderungen automatisch annehmen**<br>`auto-accept-edits` | Liest und bearbeitet Dateien ohne Nachfrage. Alles andere fragt nach. | `--permission-mode acceptEdits` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Dateien bearbeiten und Befehle ausführen** (Standard)<br>`edits-and-commands` | Liest, bearbeitet Dateien und führt Befehle ohne Nachfrage aus. Andere Werkzeuge werden abgelehnt. | `--permission-mode dontAsk`, `--allowedTools Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Automatisch**<br>`auto` | Der eigene geprüfte Automatikmodus des Werkzeugs entscheidet. Ein Werkzeug ohne einen solchen fragt nach, wie bei „Beaufsichtigt“. Erfordert die Verwaltung von Läufen. | `--permission-mode auto` | Kein Automatikmodus: fragt nach, wie bei „Beaufsichtigt“ (`sandbox workspace-write`, `approval untrusted`) | Kein Automatikmodus: fragt nach, wie bei „Beaufsichtigt“ (`permission ask`) | Kein Automatikmodus: fragt nach, wie bei „Beaufsichtigt“ (`sandbox workspace`, `mode default`) | Kein Automatikmodus: fragt nach, wie bei „Beaufsichtigt“ (`mode default`) |
| **Vollzugriff**<br>`full` | Nichts fragt nach. Olivares AI begrenzt die Sitzung weiterhin und protokolliert jede Aktion. Erfordert die Verwaltung von Läufen. | `--permission-mode bypassPermissions` | `sandbox danger-full-access`, `approval untrusted` | `permission ask` | `mode default` | `mode default` |
<!-- permission-table:end -->

## Die Tabelle lesen

- **Ältere Namen funktionieren weiter.** `ask` ist `supervised`, und `edits-only` ist
  `auto-accept-edits`.
- **Automatisch** ist der eigene geprüfte Automatikmodus des Werkzeugs. Nur Claude Code hat einen.
  Eine Sitzung mit einem anderen Werkzeug fragt vor jeder Aktion nach, wie bei „Beaufsichtigt“, und
  die Tabelle sagt das in der jeweiligen Zelle. „Automatisch“ startet wie jede Berechtigung außer
  Vollzugriff ohne eine eigene Genehmigung: Die Prüfung des Werkzeugs, Ihre Live-Richtlinie, der
  Kill-Switch und das Audit-Ledger gelten für das, was es tut.
- **Vollzugriff** entfernt jede Nachfrage. Olivares AI begrenzt die Sitzung weiterhin, wendet Ihre
  Richtlinie an und protokolliert jede Aktion. Die Werkzeuge, die eine eigene Sandbox haben, laufen
  bei Vollzugriff ohne sie, weil Olivares AI sie von außen begrenzt.
- **Andere Werkzeuge als Claude Code** beziehen ihre Genehmigungen von Olivares AI. Wenn eines von
  ihnen etwas tun will, antwortet Olivares AI gemäß der Berechtigung: mit einer Ablehnung unter
  „Nur lesen“ und, unter „Dateien bearbeiten und Befehle ausführen“, für alles, was kein Lesen,
  keine Dateibearbeitung und kein Befehl ist; mit einer Frage an eine Person, wo die Berechtigung
  Nachfragen vorsieht; und sonst mit der Entscheidung Ihrer Live-Richtlinie. Ein natives `ask` in
  einer Zelle, etwa bei „Änderungen automatisch annehmen“ oder bei Vollzugriff unter Codex, bedeutet
  also nicht, dass Sie gefragt werden: Olivares AI beantwortet es.
- **Die Sandbox von Codex** ist die, die die Tabelle zeigt, auf einem Host, auf dem Codex sie
  ausführen kann. Auf einem Host, auf dem das nicht geht, begrenzt Olivares AI die Sitzung selbst und
  startet Codex ohne dessen eigene Sandbox; die Tabelle zeigt das nicht.
- **Antigravity** hat keinen eigenen Nur-Lesen-Modus, daher zeigt seine Zelle auch bei „Nur lesen“
  `mode default`. Olivares AI lehnt die Änderungen ab, um die es bittet, und die Sitzung kann nicht in
  ihren Ordner schreiben.
