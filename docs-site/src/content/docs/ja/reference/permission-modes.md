---
title: セッションの権限
description: セッションが実行できる権限と、それぞれが Claude Code、Codex、OpenCode、Grok Build、Antigravity に渡す内容、およびツール側が代わりに確認する場面。
---

すべてのセッションは、1 つの権限のもとで実行されます。権限は、新しいセッションのフォームで名前を
選ぶか、**設定 → 権限**で選ぶか、`olivares session start --permission <name>` で指定します。
名前はどこでも同じです。

## 既定

セッションは **ファイルの編集とコマンドの実行**で開始します。エージェントは、セッションフォルダー内で
確認なしにファイルを読み取り、編集し、コマンドを実行します。それ以外のツールは拒否されます。
既定が**フルアクセス**になることはありません。フルアクセスは、1 つのセッションに対して意図的に選ぶ
もので、セッションを管理する人だけが選べます。

## フォルダーの既定

フォルダーには、そのセッションが開始するときの権限を保存できます。**ワークスペース**でフォルダーを
開き、**既定の権限**を選んで保存します。新しいセッションのフォームと `olivares session start` は、
権限を指定しなかったときにこれを使い、使ったことを表示します。自分で権限を指定した場合や、
`--template` でテンプレートを指定した場合は、そちらが優先されます。**フルアクセス**をフォルダーの
既定にするには、フルアクセスで実行するのと同じ権限が必要で、変更はすべて監査台帳に記録されます。
新しいセッションのフォームは、フルアクセスの既定を警告スタイルで表示します。コマンドラインには
それを表示する画面がないため、`olivares session start` がフォルダーからフルアクセスで開始するのは
`--permission full` を付けたときだけです。

## 各権限の動作

この表は、セッション開始時に各ツールへ渡される内容を、ツール自身の言葉で示しています。起動を
組み立てるコードから書き出しているため、表の内容がそのまま起動の内容です。

<!-- permission-table:start -->
| 権限 | 動作 | Claude Code | Codex | OpenCode | Grok Build | Antigravity |
|---|---|---|---|---|---|---|
| **読み取り専用**<br>`read-only` | 読み取りと計画のみ行います。変更はすべて拒否されます。 | `--permission-mode plan` | `sandbox read-only`, `approval on-request` | `permission deny` | `sandbox read-only`, `mode plan` | `mode default` |
| **監督あり**<br>`supervised` | 読み取り以外の操作の前に、毎回確認します。 | `--permission-mode default` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **編集を自動承認**<br>`auto-accept-edits` | 確認なしでファイルを読み取り、編集します。それ以外は確認します。 | `--permission-mode acceptEdits` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **ファイルの編集とコマンドの実行**（既定）<br>`edits-and-commands` | 確認なしでファイルの読み取りと編集、コマンドの実行を行います。それ以外のツールは拒否されます。 | `--permission-mode dontAsk`, `--allowedTools Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **自動**<br>`auto` | ツール自身の審査済みの自動モードが判断します。自動モードがないツールは、「監督あり」と同じく確認します。実行の管理権限が必要です。 | `--permission-mode auto` | 自動モードなし: 「監督あり」と同じく確認します (`sandbox workspace-write`, `approval untrusted`) | 自動モードなし: 「監督あり」と同じく確認します (`permission ask`) | 自動モードなし: 「監督あり」と同じく確認します (`sandbox workspace`, `mode default`) | 自動モードなし: 「監督あり」と同じく確認します (`mode default`) |
| **フルアクセス**<br>`full` | 確認は一切ありません。Olivares AI はセッションを引き続き隔離し、すべての操作を記録します。実行の管理権限が必要です。 | `--permission-mode bypassPermissions` | `sandbox danger-full-access`, `approval untrusted` | `permission ask` | `mode default` | `mode default` |
<!-- permission-table:end -->

## 表の読み方

- **古い名前も引き続き使えます。** `ask` は `supervised`、`edits-only` は `auto-accept-edits` です。
- **自動**は、ツール自身の審査済みの自動モードです。持っているのは Claude Code だけです。ほかの
  ツールのセッションは、「監督あり」と同様に、操作のたびに確認します。表の該当セルにもそう
  書かれています。自動は、フルアクセス以外のすべての権限と同じく、独自の承認なしで開始します。
  ツールの審査、ライブのポリシー、キルスイッチ、監査台帳が、その動作に適用されます。
- **フルアクセス**は、すべての確認を取り除きます。Olivares AI は引き続きセッションを隔離し、
  ポリシーを適用し、すべての操作を記録します。独自のサンドボックスを持つツールは、フルアクセス
  では Olivares AI が外側から隔離するため、それを使わずに動きます。
- **Claude Code 以外のツール**は、承認を Olivares AI から受けます。それらのツールが何かをしようと
  したとき、Olivares AI は権限に従って答えます。「読み取り専用」では拒否し、「ファイルの編集と
  コマンドの実行」では、読み取り・ファイル編集・コマンドのいずれでもないものを拒否します。
  権限が確認を求める場合は人に尋ね、それ以外はライブのポリシーの判断に従います。そのため、
  「編集を自動承認」や Codex のフルアクセスのように、セルにネイティブの `ask` と書かれていても、
  あなたに確認が来るという意味ではありません。Olivares AI が答えます。
- **Codex のサンドボックス**は、Codex がそれを実行できるホストで、表に示されているものです。
  実行できないホストでは、Olivares AI がセッションを自分で隔離し、Codex 自身のサンドボックス
  なしで Codex を起動します。表にはそれが示されません。
- **Antigravity** には自身の読み取り専用モードがないため、「読み取り専用」でもセルは `mode default` です。
  Antigravity が求める変更は Olivares AI が拒否し、セッションは自分のフォルダーに書き込めません。
