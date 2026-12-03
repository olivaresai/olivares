---
title: プロバイダーを追加して Claude Code・Codex・Antigravity・OpenCode を起動する
description: >-
  API キーをサーバーに登録し、何も消費せずに接続をテストし、
  プロバイダープロファイルに紐づけて最初のセッションを起動します
  — コンソールからも CLI からも。
---

このページは**プロバイダー**プレーンの最初の 1 時間です。API キーをどこに置くのか、
それが動くとどうやって分かるのか、そしてそれを使ってセッションがどう起動するのか。

サーバー上の環境変数は引き続き最初の問いへの答えの 1 つであり、その変数は今も動き
ます。ただし、それはもう唯一の道ではなく、新しい運用者が最初に取る道でもありません。

## 3 つの言葉の意味

それぞれ 1 文で説明します。製品がこれらを混同していたこと、そして製品が返す拒否が
これらを別々の名前で呼ぶことが理由です。

| 言葉 | 何であるか |
|---|---|
| **プロバイダー** | API キーまたはローカルモデルのエンドポイント、任意の `base_url`、そして種類（`anthropic`、`openai`、`xai`、`gemini`、`openai_compatible`、`ollama`）。 |
| **プロバイダープロファイル** | このマシン上の識別子です。どの公式 CLI が、どの設定ホームとユーザーホームの下で動くか。 |
| **セッション** | 起動された 1 つの子プロセスです。1 つのプロファイルの下で、1 つのプロバイダーの資格情報を使います。 |

## コンソールからの最初のセッション

新規インストールでは、管理者は **ツール** 配下の **プロバイダー** で Anthropic または OpenAI の
キー、あるいは Ollama のエンドポイントを追加できます。接続テストに成功すると、Olivares AI はそれ
ぞれ Claude Code、Codex、OpenCode を準備します。必要に応じてツールをインストールし、データボ
リューム内のホームを使ってプロファイルを解決します。**新しいセッション** を選び、プロンプトを
入力して開始してください。ファイルシステムパスの指定は不要です。

準備に失敗した場合も、プロバイダーの登録は保存されたまま残ります。**セットアップを再試行** は
インストール済みのツールと対応するプロファイルを再利用し、キーの再入力は求めません。ツールの
インストールにはシステム管理権限が必要であり、プロファイルの解決にはプロファイル書き込み権限が
必要です。既存のホームの登録も、高度な構成向けに引き続き利用できます。既存のツールログインや
プロファイル選択ルールもそのまま適用されます。

## 1. プロバイダーを追加する

### コンソールから

1. 上部バーの **ツール** を開き、**プロバイダー** を選びます。
2. ページ見出しの **APIキーを追加** を選びます。
3. プロバイダーを選び、選択肢の中で見分けられる名前を付け、キーを貼り付けます。自分
   のゲートウェイを指す場合を除き、エンドポイントは空のままにします。
   `openai_compatible` のプロバイダーはエンドポイントが必須です。想定できる公式の
   エンドポイントが存在しないからです。
4. 確定します。

エンジンはキーを保存時に封印し、4 文字のヒントを返します。**キーは二度と返されません。**
書き込んだ直後であっても同じです。失った場合は交換してください。取り戻す読み取りは
存在しません。

### CLI から

```sh
# キーは標準入力から読み取ります。フラグの値になることは決してありません。フラグは
# 資格情報をシェルの履歴とプロセステーブルに残します。
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# あるいは自分のシェルの環境変数から:
ANTHROPIC_KEY=sk-ant-... olivares provider add \
  --kind openai --name "Codex" --key-env ANTHROPIC_KEY
```

## 2. 接続をテストする

```sh
olivares provider test prv_01J8ABCDEF
```

このテストは、プロバイダーにどのモデルを提供しているかを尋ねます。**補完は一切送信せ
ず、何も消費しません。**

答えは 3 つのうちの 1 つで、それぞれ別の問いです。

| 結果 | 意味 | すべきこと |
|---|---|---|
| `ok` | プロバイダーが応答し、資格情報を受理しました。 | 何もありません。紐づけてください。 |
| `refused` | プロバイダーが応答し、資格情報を拒否しました。 | キーを交換してください。 |
| `unreachable` | 応答が得られませんでした。 | エンドポイント、ネットワーク、プロキシを確認してください。**これはキーについて何も示しません。**再生成しないでください。 |

テストしていないプロバイダーは **未テスト** と表示され、動作しているとは決して表示さ
れません。資格情報の登録は意図であり、テストは事実です。

### セルフホストモデルを確認する

ベンダーのプリセットがないセルフホストの `openai_compatible` プロバイダーでは、
`olivares provider test <ref> --deep` を実行します。API で対応するエンドポイントは
`POST /v1/m/sessions/providers/{ref}/test?deep=true` です。このオプトイン検査はトークンを生成し、
利用量を消費する場合があります（プローブの 10 秒タイムアウト内で、出力上限 64 トークンのリクエスト
を 3 回送信します）。サーバーが複数のモデルを返す場合は、先にデフォルトモデルを設定してください。

保存される `capabilities` 観測にはテストしたモデル名が記録され、`tools`、`streaming`、`usage`、
`max_context` が報告されます。コンテキスト長はサーバーの `max_model_len` または
`context_length` メタデータから取得され、0 は不明を意味します（実測の上限ではありません）。
コンソールではデフォルトモデルの横にこれらの結果が表示されます。機能検査の失敗は終了コード 7、
古いエンジンで結果が欠落している場合は終了コード 8 になります。通常のテストは既存の接続終了コード
を維持し、補完リクエストを送信しません。再テスト、デフォルトモデルの変更、キーの交換、または
エンドポイントの変更を行うと、前回の機能観測は消去されます。

ツール検査では `tool_choice: auto` で無害な関数の呼び出しをモデルに依頼します。関数名を強制すると
vLLM の自動パーサーを迂回してしまい、起動フラグの不足を見逃すおそれがあるためです。有効なツール
呼び出しが観測されない場合は、選択したモデルに対する `--enable-auto-tool-choice` と
`--tool-call-parser` を確認してください。詳細は
[vLLM のツール呼び出しドキュメント](https://docs.vllm.ai/en/latest/features/tool_calling/) を
参照してください。返された関数が実際に実行されることはありません。

## 3. プロファイルを登録してプロバイダーを紐づける

明示的に指定するホームのパスは、サーバーを動かしているマシン上に
あらかじめ存在している必要があります。サーバーはそこで検証し、明示的に指定された
ホームが欠けていても作成しません。空の代替ホームは、誰も設定していない
プロバイダー識別子をセッションに与えてしまいます。

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` は、子プロセスのプロバイダー識別子がどこから来るかを決めます。2 つの
値はフォールバックの連鎖ではありません。

- `provider_account_home`: プロファイル自身のホームに保存済みのログイン。Olivares AI は
  何も注入せず、そのファイルを読むこともありません。
- `managed_injection`: エンジンが供給する資格情報。プロバイダーが紐づいていれば、その
  プロバイダーのものです。

このショートカットは検出・登録・プロバイダーの紐づけをまとめて行います。
`--config-home` と `--user-home` のどちらも指定しない場合、エンジンがホームを管理します。
`--provider` がなければ、そのドライバーの新しいセッションが使うプロファイルを選びます。
`--provider` があれば、専用のホームを持つプロファイルを作成します。

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

このショートカットを使う前に、**AI ツール**からツールをインストールしてください。
プロバイダーのアカウントへのログインは行いません。

あとから紐づける（または紐づけ直す）には:

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

エンジンは、プロファイルのドライバーが読めない資格情報を拒否します。Claude のプロファ
イルに OpenAI のキーを紐づけると、両方の名前を挙げた拒否になります。紐づけの時点でも、
起動の時点でも同じです。ハンドシェイクの途中で失敗するセッションにはなりません。

| プロバイダーの種類 | 読み取れるドライバー | 独自の `base_url` を指定する場合 |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build は自身のサインインでのみ動作します。**プロバイダー**のキーでは動作しません。キーはサーバーに保管され、Grok Build のリクエストはサーバーを経由しないためです。xAI 自身のアドレスの `xai` キーで OpenCode を使うか、**AI ツール**で Grok Build にサインインしてください。このリリースでは、独自の `base_url` を持つ `xai` キーで動作するツールはありません。

`anthropic`、`openai`、`xai` では、OpenCode は提供元のエンドポイントのみを受け付けます。`base_url` は空のままにしてください。`openai_compatible` のゲートウェイには `codex` を使います。`ollama`、および `base_url` がループバックまたはプライベートアドレスのプレーン `http`（例: `http://127.0.0.1:8080/v1`、vLLM や llama.cpp）であるローカルの `openai_compatible` サーバーには `codex` または `opencode` を使います。`base_url` には `/v1` を含めます。

Google のツールである Antigravity は、Google 自身の API アドレスで `gemini` プロバイダー
キーを使います。独自のエンドポイントは受け付けません。**AI ツール** から、または
`olivares tool install antigravity` でインストールします。Google が公開しているとおり、
ACP Registry から入手されます。独自のサインインでは、Google アカウント
（`--method oauth-personal`、既定）、Google Cloud の Gemini Enterprise（`oauth-business`）、
Vertex AI / Agent Platform（`agent-platform`）を選べます。Google Cloud の 2 つの方法では `--gcp-project <project>` と `--gcp-location <region>`（`us-central1` や `global` など）も必要です。表示されたリンクでサインイン
した後、`olivares tool login antigravity --account <name>` はブラウザーのアドレスバーに
あるリダイレクト URL を求めます。

Gemini CLI も Google 自身の API アドレスで `gemini` プロバイダーキーを使い、独自のエンドポイントは
受け付けません。**AI ツール** から、または `olivares tool install gemini` でインストールします。
公式のポータブルバンドルにはエンジンホスト上の Node.js 20 以降が必要です。まずは API キーから始め
てください。2026 年 6 月 18 日以降、Gemini CLI は有料の Gemini API キー、または Gemini Code
Assist Standard / Enterprise アカウントで動作し、無料の個人 Google アカウント、Google AI Pro、
Google AI Ultra では動作しなくなりました。Code Assist の Google アカウントを使う場合は、Gemini
プロファイルを作成して `olivares tool login gemini --account <name>` を実行します。各プロファイルは
専用のネイティブ `.gemini` 認証ホームを持ちます。API キープロファイルは、ネイティブの Google、
Vertex、またはゲートウェイ設定との競合がある場合、別の資格情報を勝手に選ぶのではなく拒否します。

## 4. 最初のセッションを起動する

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp deny
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--provider-profile` はプロファイルを明示的に選択します。プロファイルを使った起動が
有効な場合、省略するとエンジンが既定のツールである Claude Code のプロファイルを
解決します。ツール自体でログイン済みならそのログイン用のプロファイルを、そうで
なければ互換性のあるプロバイダーレコード用のプロファイルを再利用または作成します。
これには `sessions:profile:write` 権限が必要です。この権限がなければプロファイルを
明示的に選択してください。プロファイルの解決時と起動時の拒否は引き続き適用されます。

コンソールでは同じ道筋が **オンボーディング → エージェントと最初のセッション**、または
**セッション → 新しいセッション** です。

## 交換と失効

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # その場で封印し直す
olivares provider rm prv_01J8ABCDEF --yes               # 取り消せません
```

交換は同じ参照の下で値を置き換えるので、紐づいたすべてのプロファイルはそのまま動き、
**次の**起動が新しいキーを使います。すでに走っているセッションは、起動時の資格情報を
保持します。以前の接続テスト結果は消去されます。すでに存在しない資格情報について測った
判定は、それを置き換えた資格情報の証拠にはなりません。

失効は封印された値を破棄し、今後のすべての起動を**名前を挙げて**拒否します。レコードと
紐づけは意図的に残します。黙って何も指さなくなったプロファイルは、誰も設定していない
プロファイルのように読めてしまうからです。ここでの失効は、プロバイダー側のキーを失効さ
せません。それは各社のコンソールで行ってください。

## Olivares AI Server 上のローカルモデルランタイム

Olivares AI Server（アプライアンス、SELinux enforcing）では、ループバックアドレスのプロバイダーに紐づいたセッションは、ポリシーがローカルモデルランタイム用にラベルを付けたポートにのみ到達できます。11434（Ollama）、1234（LM Studio）、8000（vLLM）、8080（llama.cpp の `llama-server`）です。別のポートのランタイムについては、root として一度ラベルを付けてください:

```bash
semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
# If the base policy already labels that port (semanage port -l | grep -w 11435), modify it instead:
semanage port -m -t olivares_model_runtime_port_t -p tcp 11435
```

それまではセッションは起動せず、そのエラーにこのコマンドが示されます。

## エンジンが拒否するもの、そしてその理由

| 表示 | 意味 |
|---|---|
| `provider credentials cannot be stored on this deployment` | 封印された保管庫が接続されていません。エンジンは保護できないキーを保存する代わりに、保存を拒否します。 |
| `the provider connection test is not available` | プローブが接続されていません。**起動には影響しません。** |
| `a … credential is not readable by driver …` | 種類とドライバーが一致していません。上の表を参照してください。 |
| `the provider this profile is bound to is revoked` | 有効なプロバイダーを紐づけてください。 |
| `this launch has two endpoints` | 配備の推論ゲートウェイと、プロバイダー自身の `base_url` の両方が適用されます。どちらかを外してください。エンジンは選びません。 |
| `the registered provider credential could not be opened` | 起動は拒否されます。**ホストの資格情報にフォールバックしません。**それは、あなたが選んでいないアカウントでセッションを走らせることになります。 |

## 環境変数と、それが今も効く場所

プロバイダーを指定しない `managed_injection` の Claude プロファイルでは、
`OLIVARES_SESSION_RUNTIME_WIF` または `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` が
ホストの推論資格情報を提供します。プロバイダーに紐づいたプロファイルはその資格情報を使い、
取得できない場合はホストの資格情報に切り替えずに起動を拒否します。
`provider_account_home` のプロファイルは許可されたツールのログインを使い、
どちらの変数も必要ありません。

## 関連

- [プロバイダーとツール](/reference/providers-and-tools/)
- [プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/)
- [最初の 1 時間](/ja/how-to/first-hour/)
- [CLI リファレンス](/ja/reference/cli/)
