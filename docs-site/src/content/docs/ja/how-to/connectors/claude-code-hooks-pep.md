---
title: "Claude Code のフックと強制（PEP）"
description: >-
  Claude Code のコネクターが、短いルールの一覧に従って自分で応答します。ツールの呼び出しを拒否するか、Claude Code の使用者に確認します。
sidebar:
  order: 5
---

このページは、ユーザーが Olivares AI の外で起動した Claude Code を対象としています。コネクター `claude` は、短いルールの一覧に従ってフックに応答できます。すべてのエディションに含まれます。

もう 1 つの方法として、フック `olivares claude-hook` があります。

| | コネクター（このページ） | フック `olivares claude-hook` |
|---|---|---|
| 判断するもの | コネクターのルール。全員に同じルールが適用されます。 | サーバー。Claude Code の使用者に応じて判断します。 |
| 各ユーザーに必要なもの | Claude Code の設定に入れるフック。 | トークンと 2 つの変数。 |
| 承認とキルスイッチ | 使いません。 | 使います。 |
| 応答がないとき | フックに `"onFailure": "block"` がなければ、ツールは実行されます。 | ツールは実行されません。 |

チームで使う場合は、2 つ目の方法を選んでください。手順は[Claude Code を統合する](/ja/how-to/integrations/claude-code/)にあります。2 つを組み合わせないでください。2 つ目の方法がインストールするファイルは、ユーザーが追加したフックを無効にします。

## 有効にする

1. [Claude Code を統合する](/ja/how-to/integrations/claude-code/)の手順で、コネクター `claude` を追加します。
2. コネクターを編集し、**設定を追加** を選択します。設定名は `enforcement`、値はルールです。

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "シェルコマンドは人が判断します" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "このコンピューターは読み取り専用です"
       }
     ]
   }
   ```

3. **コネクタを保存** を選択します。ルールが正しくない場合、コネクターは起動せず、**ステータス** は **失敗** になります。
4. 1 人のユーザーに適用する場合は、`~/.claude` フォルダーの `settings.json` にフックを追加します。コンピューターの全員に適用する場合は、管理対象の設定ファイルに追加します。Linux では `/etc/claude-code/managed-settings.json` です。

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` には Claude Code 2.1.295 以降が必要です。指定しないと、コネクターが応答しないときにツールが実行されます。コネクターに `auth_token` がある場合、フックはそれを送信する必要があります。Claude Code のドキュメントの [HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields) を参照してください。

`OLIVARES_SOURCES_CONFIG` のファイルでコネクターを設定する場合は、ルールを 1 つの文字列として `config.enforcement` に書きます。

## ルール

最初に一致したルールで決まります。どのルールにも一致しない場合、Claude Code は自分の権限設定に従って続行します。

| フィールド | 内容 |
|---|---|
| `tool` | ツールの名前、または先頭部分と `*`。例: `Bash`、`mcp__*`。 |
| `resource_kind` | ツールが扱う対象。`file`、`shell`、`http.url`、`web.search`、`mcp.tool`、`agent.task` のいずれか。 |
| `mode` | `read` または `write`。ファイル用とウェブ用のツールだけが値を持ちます。 |
| `decision` | `deny` または `ask`。`ask` では、Claude Code が使用者に確認します。 |
| `reason` | Claude Code が表示する文。 |

ルールで省略したフィールドは、すべてに一致します。必須なのは `decision` だけです。

## コンソールに表示されるもの

管理者が **セッション** でセッションを開くと、`deny` と `ask` がそれぞれ **チェック** に表示されます。セッションがフックを呼び出し続けているのにテレメトリーが 2 分間届かない場合も、同じ一覧に表示されます。Olivares AI Engineer では、これらの検出結果が **セキュリティ** にもまとまります。

## 設定ファイルを見張る

次の 3 つの設定は、サーバーのコンピューターにあるファイルを読み取るだけで、見つけたことを報告します。

| コネクター | 設定 | 報告する内容 |
|---|---|---|
| `managed-settings` | `config_path` | 管理対象の設定ファイルがない、読み取れない、または `expected_policy` と異なる。 |
| `claude` | `managed_mcp_path` | MCP サーバーが名前だけで許可されている。 |
| `claude` | `sandbox_path` | サンドボックスの設定により、コマンドがサンドボックスの外で実行できる。 |

報告は、Olivares AI Engineer のページである **セキュリティ** に表示されます。Olivares AI Community には、これを表示するページがありません。Olivares AI Engineer では、コンソールの **管理ポリシー** で管理対象の設定ファイルを検証し、書き込むこともできます。

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="管理ポリシー：あるコンピューターの設定ファイルに欠けている、ポリシーの 2 つのルール。">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="管理ポリシー：あるコンピューターの設定ファイルに欠けている、ポリシーの 2 つのルール。">

## 制限

- ルールが適用されるのは、設定にフックがある Claude Code だけです。ユーザーは自分のファイルからフックを削除できますが、管理対象の設定ファイルからは削除できません。
- ルールが確認するのはツールの呼び出しです。Claude Code が起動したプログラムのその後の動作は確認しません。エージェントをフォルダー内にとどめるには、Olivares AI でセッションを開始してください。
