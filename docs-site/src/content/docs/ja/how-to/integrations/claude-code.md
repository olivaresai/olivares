---
title: Claude Code を統合する
description: >-
  Olivares AI の外で人が起動する Claude Code のためのページです。その動作をサーバーに記録し、ツールを呼び出す前に毎回サーバーに確認させます。
---

Olivares AI で開始するセッションには、このページの設定は必要ありません。[Olivares AI で Claude Code を実行する](/ja/how-to/run-claude-code-with-olivares/)を参照してください。

このページは、サーバーが動作しているコンピューターで、人が自分のターミナルから起動する Claude Code を対象としています。内容は 2 つに分かれています。どちらも単独で機能し、すべてのエディションに両方が含まれます。

| 部分 | すること | しないこと |
|---|---|---|
| コネクター `claude` | 各セッションを記録します。使用したツール、読み書きしたファイル、トークン、コストが対象です。 | 何も止めません。 |
| フック `olivares claude-hook` | ツールを呼び出す前に毎回サーバーに確認します。応答がなければツールは実行されません。 | Claude Code が起動したプログラムのその後の動作は追跡しません。 |

## Claude Code の動作を記録する

1. コンソールで **ユーザー > 管理 > コネクタ** を開き、**コネクタを追加** を選択します。インストール全体を管理するアカウントが必要です。
2. コネクター `claude` を選び、名前を入力し、**テナント** で自分の組織を選びます。ほかの項目はそのままにします。
3. **コネクタを保存** を選択します。サーバーを再起動しなくてもコネクターが起動します。
4. 各ユーザーが、自分のホームの `~/.claude` フォルダーにある `settings.json` に次の内容を追加します。ファイルにすでに `env` ブロックがある場合は、そのブロックに行を追加します。

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. Claude Code を起動して作業を依頼します。管理者には、**セッション** にそのセッションが **観測** として表示されます。

コネクターが保存するのは、ツール名、パス、トークン数、コストです。プロンプト、ツールの出力、API の本文は保存しません。

待ち受けるのはこのコンピューターだけです。gRPC は `127.0.0.1:4317`、HTTP は `127.0.0.1:4318` です。次の 2 つの場合は、**設定を追加** で設定を加えます。

- **Codex または Grok のコネクターも使う場合。** これらもポート 4318 を使うことがあります。コネクターごとに別のアドレスを設定します。このコネクターでは `http_addr`、ほかの 2 つでは `otlp_http_addr` です。
- **Claude Code が別のコンピューターで動作する場合。** `grpc_addr` にこのサーバーのアドレス、`allow_public_bind` に `true`、`auth_token` にシークレットを設定します。各 Claude Code は、そのシークレットを `OTEL_EXPORTER_OTLP_HEADERS` で送信します。受信側はデータを暗号化しないため、手前に VPN または TLS 対応のプロキシを置いてください。

## ツールを呼び出す前に毎回サーバーに確認する

この手順は Linux パッケージを対象としています。`olivares login` で管理者としてサインインし、サーバー上でコマンドを実行します。

1. `/etc/olivares/claude-rules.json` にルールを書きます。組織の ID は、`olivares auth status` の `TENANT` の行に表示されます。次の例は、ウェブページを拒否し、それ以外を許可します。

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<組織の ID>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "ここではウェブページを使えません"
             }
           ]
         }
       }
     ]
   }
   ```

2. ファイルをサーバーに指定し、サーバーを再起動します。ファイルがない場合や内容が正しくない場合、サーバーは起動せず、`journalctl -u olivares` に理由が表示されます。

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. ユーザーごとにトークンを 1 つ作成します。コマンドがトークンを表示するのは 1 回だけです。

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. ユーザーは、自分だけが読めるファイルにトークンを保存し、Claude Code を起動する前に 2 つの変数を設定します。

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. このコンピューターの全員にフックを導入します。コマンドはファイルを置き換えるため、独自のファイルがある場合は先に保存しておきます。2 つのタイムアウトは、Olivares AI で動作しているセッションの承認に答える時間を確保するためのものです。

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

これで、このコンピューターのすべての Claude Code が、ツールを呼び出す前に毎回サーバーに確認します。ユーザーが自分の設定でこれを無効にすることはできません。ユーザーやプロジェクトが追加したフックは実行されなくなり、2 つの変数がない Claude Code はツールを一切実行しません。

確認するには、そのユーザーのシェルで次を実行します。

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

応答には `"permissionDecision":"deny"` と、ルールに書いた理由が含まれます。理由が `governed PEP endpoint not configured (deny-closed)` の場合は、変数が設定されていません。

### ルール

最初に一致したルールで決まります。ファイルを変更したら、そのたびにサーバーを再起動します。

| フィールド | 内容 |
|---|---|
| `tool` | ツールの名前、または先頭部分と `*`。例: `Bash`、`mcp__*`。 |
| `resource_kind`、`mode` | ツールが触れる対象（`file`、`shell`、`http.url`、`mcp.tool`）と、読み取りか書き込みか（`read`、`write`）。 |
| `subtree`、`paths` | ルールの対象となるフォルダー、またはパスの一覧。どちらも絶対パスです。 |
| `decision` | `allow`、`ask`、`deny` のいずれか。 |
| `reason` | エージェントとユーザーが読む文。 |
| `default` | どのルールにも一致しないときの判定。省略すると `deny` になります。 |

- **Olivares AI の中でも適用されます。** Olivares AI がその組織で開始するセッションも同じルールに従います。拒否が 3 回続くか、合計 20 回に達したセッションは停止し、人の対応を待ちます。回数は `denial_budget` で変更できます。
- **`ask` は人の判断を待ちます。** Olivares AI が開始したセッションでは、要求がセッションに表示されます。外で起動した Claude Code の場合は、Claude Code が使用者に確認し、要求は **ルール > 承認** にも表示されます。
- **パスは厳密に扱われます。** パスのルールがあると、サーバーがパスを特定できない呼び出しは `ask` になります。たとえば、パスを組み立てるシェルコマンドです。
- **先にルールを試せます。** `policy` と同じ階層に `"enforcement": "observe"` と `"observe_until": "2027-01-31T00:00:00Z"` を書きます。その日時まで、サーバーは拒否するはずだった呼び出しを記録し、そのまま実行させます。
- **キルスイッチ。** **すべてのエージェントを停止** を実行すると、サーバーはすべてのツール呼び出しを拒否します。

## コンソールに表示されるもの

署名付きの記録にはサーバーの応答がすべて残り、**セッション** には記録されたセッションが管理者向けに表示されます。Olivares AI Engineer では、**アクセスマップ**、**セキュリティ** の検出結果、**正常性** のコネクターの状態が加わります。Olivares AI Business では、**コストとFinOps** の予算とコストレポートが加わります。

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Olivares AI Business の「コストとFinOps」：当月の支出、その推移、支出の内訳。">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Olivares AI Business の「コストとFinOps」：当月の支出、その推移、支出の内訳。">

## 制限

- フックが確認するのは Claude Code のツール呼び出しです。Claude Code が起動したプログラムのその後の動作は確認しません。エージェントをフォルダー内にとどめるには、Olivares AI でセッションを開始してください。[各ツールの隔離が何によって決まるか](/ja/reference/supported-tools/#隔離は接続によって決まる)を参照してください。
- 記録は各ユーザーの設定に依存し、ユーザーはブロックを削除できます。`auth_token` を設定しないかぎり、コンピューター上の別のプログラムが偽のデータを送ることができます。
