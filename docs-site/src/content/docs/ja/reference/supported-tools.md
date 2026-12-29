---
title: 対応ツールと統合の深さ
description: 各 AI ツールが Olivares AI でできること、使えるアカウントとキー、そして 1 つのタスクに複数のツールを使う 2 つのレシピ。
---

Olivares AI では 12 種類の AI ツールが動きます。どれも開発元のプログラムをそのまま使い、変更は加えていません。このページでは、セッションの中で各ツールにできることと、使えるアカウントとキーを比べます。初めてのセッションについては、[最初の 1 時間](/ja/how-to/first-hour/) をご覧ください。

## 各ツールでできること

どのツールでも、コンソールまたはコマンドラインから指示を書き、ツールが何を変更したかを確認できます。どのツールも、操作の前にあなたに確認できます。いつ確認するかは、[セッションの権限](/ja/reference/permission-modes/) で決まります。

| ツール（`--tool`） | Olivares AI のツール | スキル | 引き継ぎ | アカウントの上限 |
| --- | --- | --- | --- | --- |
| Claude Code（`claude`） | はい | はい | はい | はい |
| Antigravity（`antigravity`） | はい | はい | いいえ | 報告がある場合 |
| OpenCode（`opencode`） | はい | はい | はい | いいえ |
| Kimi Code（`kimi-code`） | はい | いいえ | いいえ | いいえ |
| Codex（`codex`） | はい | はい | はい | はい |
| Grok Build（`grok`） | はい | はい | いいえ | 報告がある場合 |
| Qwen Code（`qwen-code`） | はい | はい | いいえ | いいえ |
| Mistral Vibe（`mistral-vibe`） | はい | いいえ | いいえ | いいえ |
| Cursor CLI（`cursor`） | いいえ | いいえ | いいえ | 報告がある場合 |
| Muse Code（`muse-code`） | はい | いいえ | いいえ | いいえ |
| GLM Agent（`glm-agent`） | はい | いいえ | いいえ | いいえ |
| GitHub Copilot（`github-copilot`） | はい | いいえ | いいえ | いいえ |

- **Olivares AI のツール。** セッションは Olivares AI の MCP ツールを使えます。あなたのほかのセッションを読む、新しいセッションを開始する、メッセージを送る、プルリクエストを見守る、シークレットをあなたに求める、といったことができます。あなたより多くの権限は得られません。別のフォルダーでセッションを開始する前と、自分が開始していないセッションの読み取り、中断、停止の前には、あなたの承認を待ちます。Cursor CLI はこのツールを受け取りません。管理者がすべてのセッションのために管理する MCP サーバーは、Olivares AI Engineer に含まれます。
- **スキル。** Olivares AI Engineer に含まれます。割り当てたスキルは、サーバー自体で新しい会話が始まるときにツールへ届きます。コンテナーの中では届きません。
- **引き継ぎ。** このツールの会話を、どのツールの新しいセッションでも続けられます。コマンドは `olivares session handoff <セッション> --account <アカウント>` です。新しいセッションは、要約と会話の記録を受け取ります。要約は、先に読んで編集できます。
- **アカウントの上限。** Olivares AI は、アカウントの上限をどれだけ使ったかを表示します。たとえば、Claude Code と Codex の 5 時間の上限と週間の上限です。ツールが報告しない上限は未報告と表示され、ゼロと表示されることはありません。

インストールされているツールのバージョンが会話を読み込める場合は、セッションを停止して、後で続けられます。読み込めない場合は、Olivares AI がそのことを伝えます。代わりに空の会話を始めることはありません。

Claude Code と Codex は、それぞれ独自のプロトコルで接続します。Claude Code は、さらにフックを通じて Olivares AI に確認します。ほかのツールは Agent Client Protocol（ACP）を使います。

Olivares AI Engineer では、セッションが使用する MCP サーバーを管理できます。

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Olivares AI Engineer の「拡張機能」：セッションが使用する MCP サーバーと、承認なしで実行されるツール、事前に確認するツール。">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Olivares AI Engineer の「拡張機能」：セッションが使用する MCP サーバーと、承認なしで実行されるツール、事前に確認するツール。">

## アカウントとキー

セッションは、そのツールの自分のアカウント、または **ツール > プロバイダー** に保存したキーかローカルモデルで動きます。ツールには、**ツール > AI ツール** で、または `olivares tool login <ツール>` でサインインします。

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="AI ツール：インストール済みの各ツールとそのバージョン、使用しているアカウントとキー。">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="AI ツール：インストール済みの各ツールとそのバージョン、使用しているアカウントとキー。">

| ツール | 自分のアカウント | キー、またはローカルモデル |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google、Gemini Enterprise、または Vertex AI | Gemini API |
| OpenCode | OpenCode（Zen、Go、無料モデル）または ChatGPT | Anthropic、OpenAI、xAI、OpenRouter、DeepSeek、Mistral、Moonshot、Z.ai、Ollama、または OpenAI 互換 API を持つローカルサーバー |
| Kimi Code | Kimi | Kimi Code、Anthropic、または OpenAI 互換 |
| Codex | ChatGPT | OpenAI、OpenAI 互換、または Ollama |
| Grok Build | xAI | いいえ |
| Qwen Code | いいえ | OpenAI、OpenAI 互換、または Ollama |
| Mistral Vibe | いいえ | Mistral、または OpenAI 互換 |
| Cursor CLI | Cursor | いいえ |
| Muse Code | Meta | いいえ |
| GLM Agent | いいえ | Z.ai、OpenAI 互換、または Anthropic 互換 |
| GitHub Copilot | GitHub | いいえ |

- **いいえ** は、Olivares AI にそのツールのサインインがないこと、またはそのツールにキーを渡さないことを表します。サーバー上のツールのフォルダーに既にあるログインも使えます。
- GLM Agent は、`glm-acp-agent --setup` が保存したキーも使えます。
- Kimi Code、Qwen Code、GLM Agent、GitHub Copilot は Node.js で動きます。Olivares AI は、ツールと一緒に Node.js をインストールします。Alpine Linux では、`olivares` パッケージが Node.js をインストールします。

## 隔離は接続によって決まる

すべてのセッションは、セッションプロキシの背後にある専用のネットワーク名前空間で、ソケットフィルター
付きで動作します。フォルダーで開いたターミナルも同じです。組織のネットワークとインターネットには、
このサーバーと同じように到達します（エンジンに `/dev/net/tun` と `pasta` または `slirp4netns` がある場合は任意のプロトコルで、`/dev/net/tun` のないホストやコンテナではセッションプロキシ経由の HTTP と HTTPS のみ）。このサーバー自身のループバック、自身の
アドレス、クラウドのメタデータサービス（169.254.169.254）には到達しません。例外は起動が宣言する
エンドポイント（このサーバーの推論ゲートウェイ、プロバイダーのレコード、このサーバー上のレジストリ）
だけです。Unix ソケットは開きません。この境界をセッションに与えられないサーバーは、そのセッションを
起動しません。表は、セッションプロキシがセッションのために宣言するプロバイダーまたはベンダーのホストを
示します。そこでプロキシは認証情報を確認し、サーバーが保持するキーをセッションのトークンの代わりに
書き込みます。ファイルシステムの完全な分離を主張するものではありません。コンテナー分離は別の
オプションで、コンテナーランタイム自身のネットワークを使います。

| ツール | プロバイダーキーのセッション | ツールアカウントのセッション |
| --- | --- | --- |
| Claude Code | はい（紐づけたエンドポイント） | はい（ベンダーが文書化したホスト。Remote Control のセッションと、推論がこのサーバーのゲートウェイを通るセッションは、ベンダーのホストを宣言しない） |
| Antigravity | はい（サーバー保持キーによる Google エンドポイント） | 宣言したホストなし（ホストは未計測） |
| OpenCode | はい（紐づけたエンドポイント。インベントリの証拠のみ） | はい（認識したモデルプロバイダーのサインインホスト） |
| Kimi Code | はい（紐づけたエンドポイント） | 宣言したホストなし（ホストは未計測） |
| Codex | はい（紐づけたエンドポイント） | はい（ベンダーが文書化したホスト） |
| Grok Build | プロバイダーキーの紐づけなし | 宣言したホストなし（ホストは未計測） |
| Qwen Code | はい（紐づけたエンドポイント） | 宣言したホストなし（ホストは未計測） |
| Mistral Vibe | はい（紐づけたエンドポイント） | 宣言したホストなし（ホストは未計測） |
| Cursor CLI | プロバイダーキーの紐づけなし | はい（ベンダーが宣言したホスト。サインイン済みのターンは、プロキシ経由ではまだ計測していない） |
| Muse Code | プロバイダーキーの紐づけなし | 宣言したホストなし（ホストは未計測） |
| GLM Agent | はい（紐づけたエンドポイント） | 宣言したホストなし（ホストは未計測） |
| GitHub Copilot | プロバイダーキーの紐づけなし | 宣言したホストなし（ホストは未計測） |

上記の紐づけ対象 8 ツールすべてでのプロバイダーキーのセッションは、認証情報ヘッダー（`Authorization`、`X-Api-Key`、`X-Goog-Api-Key`、`Api-Key`、および `?key=` クエリ検証）をセッションのトークンに固定し、プロキシは紐づけられたエンドポイントに限ってサーバーが保持するキーへ差し替えます。OpenCode は、モデルから対応する
プロバイダーのホストを特定できないアカウント起動を拒否します。セッションは、組織のネットワーク経由で
依存関係を取得し、git リモートに接続します。組織のフォージへその認証情報で公開するには、サーバー
側の公開経路を使います。git worktree は変更を分離しますが、リポジトリのメタデータは共有
します。セキュリティ用のサンドボックスではありません。

## ローカルモデルとその他のツール

- **Ollama** はサーバー上でモデルを動かします。キーは不要です。Olivares AI は、Ollama のインストール、起動、モデルのダウンロードを行います。コマンドは `olivares tool install ollama`、`olivares tool start ollama`、`olivares tool pull <モデル>` です。Codex、OpenCode、Qwen Code で使えます。
- **llama.cpp** と **vLLM** も、サーバー上でモデルを動かします。インストールは自分で行い、`olivares tool start llama-cpp --model <モデル>` または `olivares tool start vllm --model <モデル>` で起動します。モデルには、サーバー上のパスか Hugging Face のリポジトリを指定します。OpenCode で使えます。
- **OpenHands** には、Olivares AI のセッションがありません。コネクターが、インベントリのために設定を読み取ります。インベントリは Olivares AI Engineer に含まれます。
- そのほかの AI ツールには、Olivares AI のセッションがありません。

キーまたはローカルモデルを保存する手順は、[プロバイダーを追加する](/ja/how-to/add-a-provider/) をご覧ください。

## レシピ: 1 つのタスクを複数のツールで競わせる

`olivares session race` は、1 つのタスクを複数のツールに渡します。各ツールは自分専用の Git worktree で作業し、すべて同じコミットから始まります。結果を比べて、1 つを残します。各ツールは自分のアカウントまたはキーを使うため、3 つのツールでは 3 回分の使用量がかかります。

1. タスクをファイルに書き、結果をどうテストするかも書きます。

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. サーバーで `olivares login` を使ってサインインし、レースを開始します。フォルダーは、コミットが 1 つ以上ある Git リポジトリの最上位のフォルダーにします。各ツールは、インストールとサインインを済ませておきます。

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   セッションの名前は `race-claude`、`race-antigravity`、`race-opencode` です。変更のたびに確認を受けるには、`--permission supervised` を追加します。Docker Compose では、コマンドの前に `docker compose exec -T olivares` を付け、`--prompt task.md` の代わりに `--prompt - < task.md` と書きます。

3. コマンドが表示するリンクを開きます。**セッションを比較** ページに、各セッションのコミットとコストが表示されます。**未コミットの変更と Git** で、まだコミットされていない内容を読み、残したいものをコミットします。

4. 次に、管理者が **これを残す** を選べます。Olivares AI は、セッションを停止し、そのブランチをフォルダーにマージし、ほかの worktree を削除します。フォルダーが変わっていて Git が fast-forward できない場合は、何もマージせず、何も削除しません。

起動しないツールがあっても、起動したセッションは残り、コマンドがそのリンクを表示します。ツールごとにアカウントやモデルを選ぶには、`olivares session start <フォルダー> --tool <ツール> --worktree` で各セッションを開始し、`--account` または `--model` を追加します。

## レシピ: 結果をレビューしてプルリクエストを開く

この例は `race-claude` の続きです。

1. セッションの **変更** で、変更内容を読みます。行へのコメントはセッションに送られます。コマンドラインから追加の依頼を送ることもできます。

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. 別の意見が必要なときは、同じブランチで別のツールを **読み取り専用** の権限で開始します。そのツールに見えるのは、コミットされた内容だけです。ブランチは `olivares session show race-claude` で確認できます。

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <ブランチ> --permission read-only
   ```

3. フォルダーの公開先を設定します。必要なのは 1 回だけです。**ファイル** でフォルダーを開き、**リモート** を選び、リポジトリと、そこへプッシュできるトークンを入力します。共有フォルダーの場合は、管理者が設定します。AI ツールのアカウントでは、リポジトリにアクセスできません。

4. セッションの作業が終わったら、公開します。

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   このコマンドは、このセッションが変更した内容を、あなたのプロフィールの名前とメールアドレスでコミットします。含めなかったものは一覧で示します。その後、プッシュは承認を 1 つ待ち、コマンドは終了コード 11 で終わります。**ルール > 承認** で承認し、同じコマンドをもう一度実行します。すると、ブランチがプッシュされ、プルリクエストが開きます。マージはしません。プッシュが [承認ポリシー](/ja/how-to/cookbook/hitl-approvals/) の対象になっている場合は、管理者の承認が必要です。

5. マージの後、`olivares session rm race-claude` は、セッションとその worktree とブランチを削除します。残さなかった結果を削除するには、`--discard-worktree` を追加します。
