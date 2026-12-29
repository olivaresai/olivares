---
title: "設定リファレンス"
description: "Olivares AI サーバーの検証済み設定サーフェス：serve フラグ、環境変数、ストア選択、そして標準で出荷されるセキュアなデフォルト。"
---

:::note[Olivares AI Business]
監査エクスポート（`GET /v1/audit/export`、`olivares audit export`）、ツリー証明（`olivares audit tree verify`、`olivares audit tree prove`）、ディレクトリアーカイブ、外部アーカイブの検証には Olivares AI Business が必要です。署名付き台帳、その読み取り、`olivares dr backup`、自分の台帳の確認（`olivares audit verify`、`GET /v1/audit/verify`）は、どのエディションでも利用できます。他のエディションでは、Olivares AI Business のルートとコマンドは HTTP 501 または終了コード 9 を返します。監査転送および監査セグメントを含む DDIL 転送にも Olivares AI Business が必要です。
:::

0.1 以降、KMS で封印した署名鍵と設定ファイル（CMEK）には Olivares AI Business バイナリが必要です。オペレーターが用意した署名鍵と `keys status` は Olivares AI Community に残ります。保管の宣言 BYOK（`OLIVARES_KEY_CUSTODY=byok`）と HYOK（`OLIVARES_LEDGER_CUSTODY=hyok`）、ホスト外でのチェックポイント署名（`OLIVARES_LEDGER_SIGNER`）、`olivares audit key-transition` には Olivares AI Business バイナリが必要で、Olivares AI Community は終了コード 9 で拒否します。Olivares AI Community は CMEK が設定された環境で、ストアを開く前や鍵を作成する前に処理を拒否します。`dr backup` と `keys unseal` には、お客様の KMS と Olivares AI Business を使用してください。復旧に有効なライセンスは不要です。

このページは、エンジン — `olivares` という名前の単一 Go バイナリ — の設定サーフェスを文書化します。`serve` サブコマンドが受け付けるフラグ、エンジンが起動時に読み取る環境変数、ストアとポリシー決定点がどのように選択されるか、そして設定がまったくない状態で有効になるセキュアなデフォルトをカバーします。

ここに列挙されたすべては、エンジン自身のコマンド定義とコンポジションルートから取られています。設定がソースで確認できない場合、それは列挙されません。これらのデフォルトの背後にある概念的なセキュリティ姿勢については [セキュリティモデル](/ja/explanation/security/security-model/) を、実行可能なエンドツーエンドのパスについては [セルフホスティング](/ja/how-to/self-hosting/) を参照してください。

:::note[設定の哲学]
エンジンは、肥大化した設定ファイルではなく、フラグと環境変数で設定されます。エンジンが読み取るすべての変数は以下に列挙され、ソース自体から生成されます。実際のソースを配線するシークレットは、環境変数で参照されるオペレータ保持のファイルに留まり — 決してストアには入りません。デフォルトは fail closed になるよう選ばれています：TLS オン、デフォルト認証情報なし、単回使用のセットアップトークン。バインドはデュアルスタックのワイルドカード（`:8443`、`:8444`）です。これはサーバーであり、安全性はバインドによるものではありませんでした。
:::

**NATS イベント配信:** Core NATS ブリッジと NATS JetStream には Olivares AI Business Identity & Scale が必要です。Olivares AI Community はプロセス内でイベントを配信します。

## 保存されるトレース設定

システム管理者は、**設定 → トレース** または `olivares config tracing get` と `olivares config tracing set` で、
同じデプロイの設定を管理できます。例:

```sh
olivares config tracing set --endpoint https://collector.example:4318 --protocol http/protobuf --enabled
olivares config tracing set --enabled=false
```

変更はセッションを再起動せずに動作中のノードに適用され、次回の起動後も残ります。トレースは既定で無効です。
エクスポートを無効にしても、W3C トレースの伝播とセッション自体の集計は続きます。既存の `OLIVARES_OTEL_*` と
OpenTelemetry の環境変数は引き続き優先されます。設定の応答には優先されている名前が並び、`olivares doctor` は自分の
プロセスの環境にあるものを示します。保存した設定を使うには、エンジン側の変数を取り除いてください。コレクターの URL に
認証情報、クエリ、フラグメントを含めることはできません。SDK の既存の認証情報の渡し方は、運用者が引き続き使えます。
平文の通信は、信頼できるコレクターのネットワークでのみ使ってください。

### セッションのトレースに含まれるもの

スパンは OpenTelemetry の GenAI セマンティック規約（ステータス: Development）に従います。1 つのセッションの
`invoke_agent`、`execute_tool`、`chat` のスパンは同じトレースに入ります。

| スパン | 1 つにつき |
| --- | --- |
| `invoke_agent {driver}` | セッションの実行。起動から終了まで（トレースのルート） |
| `execute_tool {tool}` | 統制されたツール呼び出しの判定。結果は `ai.olivares.tool.decision` に入る |
| `load_skill {skill}` | 保存された割り当てで固定されたスキル |
| `chat {model}` | 推論プロキシ経由のモデル呼び出し |

どのスパンにもセッションの実行参照である `gen_ai.conversation.id` が付くため、コレクターでその値を検索すると
セッションが見つかります。`load_skill` のスパンは独立したトレースで、割り当てがセッションを対象とするときだけ会話を
示します。`execute_tool` のスパンは認証済みの呼び出し元にだけ作られます。トレースが無効なときに始めたセッションでは、
再起動するまでモデルとツールのスパンがそのトレースに入りません。実行参照とエージェント名はスパンと一緒にホストの外に
出るため、SaaS の送信先はそれらを受け取ります。メッセージとツール引数の内容（`gen_ai.input.messages`、
`gen_ai.output.messages`、`gen_ai.tool.call.*`）は規約では任意で、Olivares AI が付けることはありません。

### 外部の OTLP 送信先

4 つの送信先がこれらのトレースを受け付けます。パスのある URL はそのまま使われるので、HTTP だけに対応する送信先には
トレース用の完全なパスを指定してください。認証情報は URL ではなく、標準の変数 `OTEL_EXPORTER_OTLP_HEADERS` で渡します
（シェルにキーを入力せず、シークレットのファイルまたはマネージャーから設定してください）。Jaeger はメトリクスの
エクスポートに 404 を返し、エンジンがそれをログに残しますが、トレースには影響しません。ローカルの送信先は平文で、
`--collector-insecure` が必要です。信頼できるネットワークでのみ使ってください。

| 送信先 | プロトコル | `--endpoint` | 認証 |
| --- | --- | --- | --- |
| Jaeger | gRPC `:4317` または HTTP `:4318` | `localhost:4317`（`grpc`）または `http://localhost:4318`（`http/protobuf`） | localhost では不要 |
| Langfuse | HTTP/protobuf のみ | `https://cloud.langfuse.com/api/public/otel/v1/traces`（セルフホスト v3.22 以降: `http://localhost:3000/api/public/otel/v1/traces`） | `Authorization=Basic <base64 pk:sk>` と `x-langfuse-ingestion-version=4` |
| Arize Phoenix | gRPC `:4317` または HTTP `:6006` | `localhost:4317`（`grpc`）または `http://localhost:6006/v1/traces`（`http/protobuf`） | 既定では不要 |
| Opik | HTTP/protobuf のみ | `https://www.comet.com/opik/api/v1/private/otel/v1/traces`（セルフホスト: `http://localhost:5173/api/v1/private/otel/v1/traces`） | クラウド: `Authorization`、`projectName`、`Comet-Workspace` ヘッダー |

```sh
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Basic ${AUTH_STRING},x-langfuse-ingestion-version=4"  # AUTH_STRING: base64 of pk:sk, from your secrets file
olivares config tracing set --endpoint https://cloud.langfuse.com/api/public/otel/v1/traces \
  --protocol http/protobuf --enabled
```

## `serve` サブコマンド

`olivares serve` は REST/web HTTP サーバーと gRPC サーバーを 1 つのプロセスで実行し、Web UI は API と同じオリジンから提供されます。以下のフラグは、そのコマンドへの検証済み設定入力です。

| フラグ | デフォルト | 目的 |
| --- | --- | --- |
| `--listen` | `:8443` | HTTP リッスンアドレス（REST API + 組み込み Web UI）。 |
| `--login-trusted-proxies` | `$OLIVARES_LOGIN_TRUSTED_PROXIES`、未設定なら空 | パスワードログインの試行回数制限のアドレスと、リクエストの転送されたホストおよびスキームについて信頼するプロキシの CIDR。フラグに明示的な空の値を指定すると環境変数の値を無効にします。ネットワークポリシー、セッション、監査では引き続きトランスポート接続の相手を使用します。 |
| `--grpc-listen` | `:8444` | gRPC リッスンアドレス（サーバー / コレクタインジェスト API）。 |
| `--data-dir` | `$OLIVARES_DATA_DIR`、既存の `./olivares-data` インストール、なければ `$XDG_DATA_HOME/olivares` または `~/.local/share/olivares` | データディレクトリ：監査署名鍵、TLS 素材、そして（SQLite の場合）ストアファイル。 |
| `--engine` | `sqlite` | ストアエンジン：`sqlite` または `postgres`。 |
| `--dsn` | 空（データディレクトリ内の SQLite ファイル） | ストア接続文字列。 |
| `--checkpoint-interval` | `1h` | すべてのテナントチェーンにわたって署名済み監査チェックポイントを書き込む頻度。`0` で無効化。 |
| `--insecure` | オフ | HTTP/gRPC を平文で提供します。危険。ローカルホスト開発専用。 |
| `--seed-demo` | オフ | デモ/E2E 用に合成サンプル estate をロードします。非 loopback バインドでは起動を拒否します。 |

TLS はデフォルトでオンです。`--tls-cert`/`--tls-key` が供給されない場合、エンジンは、いずれのリスナーが接続を受け入れる前に、データディレクトリに自己署名証明書を一度だけ事前に確実に用意するため、HTTP サーバーと gRPC サーバーは同じ証明書を使い、どちらも平文にフォールバックしません。自己署名証明書を生成するとき、`cert_fingerprint_sha256`（証明書のダイジェスト。ブラウザーが表示するもの）と `pin_sha256`（リーフ証明書の SPKI のダイジェスト）をログに記録します。`--pin-sha256` は後者を base64 または16進で受け取ります。証明書フィンガープリントは別のダイジェストです。どちらの書き方でも 32 バイトなので解析自体は通り、その後ハンドシェイクで `TLS SPKI pin mismatch` として失敗し、そのエラーが使うべき値を示します。

:::caution[`--insecure` は意図的に loopback 専用]
`--insecure` は平文の HTTP と gRPC を提供し、これは Bearer トークンを wire 上にさらすことになります。gRPC のパスは **fail closed** です：`--insecure` の外では、サーバーは黙って劣化するのではなく、平文リスナーの構築を拒否します。`--insecure` は、ローカル開発中に `127.0.0.1` に対してのみ使用し、公開されたアドレスでは決して使用しないでください。唯一の例外は、TLS を終端するプロキシだけが到達できるコンテナです。そこでは `OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true` を設定します（[プロキシをコンテナで動かす](/ja/how-to/docker-deployment/#プロキシをコンテナで動かす)）。
:::

:::danger[`--seed-demo` は合成であり、自己防衛する]
`--seed-demo` は、**公開された、ソースツリー内のパスワード** を持つデモ管理者と、捏造された estate データをプロビジョニングします。これはデモと E2E 専用です。エンジンは非 loopback リスナー上でのその起動を拒否します：`--listen` または `--grpc-listen` のいずれかが loopback アドレスでない場合、コマンドはエラーで終了します。使い捨てのデータディレクトリを使い、実際のデータには決して向けないでください。
:::

完全なフラグの一覧 — 分散デプロイメントで使われる Postgres 専用および相互 TLS のフラグを含む — は [CLI リファレンス](/ja/reference/cli/) にあります。このページは共通の設定サーフェスを文書化します。一部の高度なフラグは、[アーキテクチャ概要](/ja/explanation/architecture/overview/) で説明されるマルチノードトポロジを統治します。

## 環境変数

以下の 3 グループは、オペレーターが最初に遭遇する変数とその動作です。その後に、バイナリより古くならないようエンジン自身のソースから生成された完全な一覧が続きます。

### データディレクトリ

| 変数 | 効果 |
| --- | --- |
| `OLIVARES_DATA_DIR` | `--data-dir` が指定されない場合のデフォルトデータディレクトリ。どちらもない場合、エンジンは既存の `./olivares-data` インストールを使い、なければ `$XDG_DATA_HOME/olivares` または `~/.local/share/olivares` を使います。カレントワーキングディレクトリは決して使いません — そこに秘密鍵を残してしまうからです。 |

データディレクトリは、監査署名鍵、TLS 証明書と鍵、そして — SQLite エンジンの場合 — ストアファイルを保持します。再起動をまたいで永続化してください。

### 実際のソースの配線

| 変数 | 効果 |
| --- | --- |
| `OLIVARES_SOURCES_CONFIG` | エンジン起動前に、実際の観測ソースと ID ロスタープロバイダを配線する JSON ファイルへのパス。 |

`OLIVARES_SOURCES_CONFIG` は、新しいサーバーに最初のシグナルソースを渡し、起動のたびに ID ロスタープロバイダを渡します。エンジンは起動中、ランタイムの起動 **前に** このファイルを読み取ります。起動時に自身のリストに `sources` や `documents` がなければ、ファイルのものをそのリストにコピーします。リストにある間は、ファイルのその部分を無視します。リストから最後の 1 つを削除するときは、ファイルからも削除してください。削除しないと、次の起動時に再び取り込まれます。変更するには、コンソールを使うか、サーバーを停止してから [`olivares sources set`](/ja/reference/cli/#command-olivares-sources-set) を使います。`identity` と、`documents` のうち `plugin` のあるエントリは、起動のたびに読み取ります。シークレットの設定には `env:NAME` のような参照を書き、シークレットそのものは書きません。

起動時は、変数が未設定の場合と、ファイルが指定されている場合を区別します：

- **欠落した** 変数は空の設定を生み、エンジンは実際には何も配線されていないと警告します。
- 指定されたファイルが**存在しない、読み取れない、または有効な JSON でない**場合、`olivares serve` は**終了コード `1` で終了**します。エラーは `load sources operator config: OLIVARES_SOURCES_CONFIG` で始まり、`refusing to start instead of silently omitting operator configuration` を含みます。
- 設定されたが **空の** ソースリストは、いかなるコネクタもインジェストしないと警告するため、estate はライブトラフィックなしで動作します。黙って健全に見えることはありません。
- 空の **ID** リストは、ロスターが空のままであり、ロスター同期が no-op であると警告します。

ファイルを指定した場合は、パス、読み取り権限、または JSON を修正して再起動してください。エンジンはオペレーター設定を黙って省略することを拒否します。 アクセスマップをデータで満たすには、少なくとも 1 つのソースを設定してください — [ソースを接続する](/ja/how-to/connect-a-source/) と、OpenTelemetry および MCP 経由の協調的な Claude Code パスについては [Claude Code を接続する](/ja/how-to/connect-claude-code/) を参照してください。

### 認可決定点（PDP）

**エディション:** 外部 PDP は Olivares AI Business の機能です。Olivares AI Community ビルドは、`OLIVARES_PDP_ENGINE` に `cedar`、`opa`、またはその他のエンジン値が設定されていると起動を拒否します。拒否メッセージは Olivares AI Business を示し、終了コード 9 で終了します。未設定、空、または `none` はどのエディションでも有効です。

認可ポリシー決定点（policy decision point）はコンポジションルートで環境によって選択されます。ネイティブの属性ベースアクセス制御（ABAC）エンジンとロールベースアクセス制御（RBAC）が常に統治します。外部 PDP は、選択された場合、アクセスを決して広げることのできない追加の **制限専用（restrict-only）** レイヤーです。

| 変数 | 効果 |
| --- | --- |
| `OLIVARES_PDP_ENGINE` | 外部 PDP を選択します：`cedar`、`opa`、または `none`（空または `none` はネイティブ ABAC のみを意味します）。 |
| `OLIVARES_PDP_CEDAR_FILE` | Cedar エンジン専用：オペレータの Cedar ポリシーファイルへのパス。 |
| `OLIVARES_PDP_OPA_URL` | OPA エンジン専用：Open Policy Agent エンドポイントのベース URL。 |
| `OLIVARES_PDP_OPA_PATH` | OPA エンジン専用：決定のパッケージとルール（`olivares/allow` など）。この例では、サーバーはそのエンドポイントの `/v1/data/olivares/allow` に問い合わせます。 |
| `OLIVARES_PDP_OPA_TOKEN` | OPA エンジン専用：OPA エンドポイント用の Bearer トークン。 |

1 つの継ぎ目（seam）の背後に 2 つのアダプタが座っています：**組み込み Cedar** 評価器（プライマリの、純 Go のパス）と、**OPA-over-HTTP** アダプタです。オペレータは 1 つのエンジンを選びます。どちらも、組み込み RBAC がすでに行った決定を、制限することはできても決して広げることはできません。

:::note[外部 PDP の設定が無効な場合はモジュール群を構築できません]
`OLIVARES_PDP_ENGINE` で外部エンジンを明示的に選択し、その設定が無効な場合、モジュール群を構築できません。`serve` を含む、モジュール群を構築するコマンドは、黙ってネイティブ認可のみに切り替えるのではなく、設定エラーを報告します。設定を修正してください。明示的な `none` は、制限を追加することしかできない外部レイヤーを使用せず、ネイティブ ABAC と RBAC による強制を維持して動作するという意図的な選択です。自動的なフォールバックでも、必須の外部ポリシーの代替でもありません。

セレクターが未設定、空、または `none` の場合は引き続き有効で、ネイティブ認可を使用します。`cedar` ではポリシーファイル名は省略可能です。`OLIVARES_PDP_CEDAR_FILE` が未設定または空の場合や、読み取り可能な空のファイルを指定した場合は、有効な空のオーバーレイになります。OPA アダプタの構築時にはネットワークリクエストを送信せず、エンドポイントへの到達可能性も確認しません。
:::

deny-by-default モデル、アクセスグラフの閲覧が持つ特権的な性質、そしてすべての認可読み取りがどのように監査されるかについては、[セキュリティモデル](/ja/explanation/security/security-model/) を参照してください。

`OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` には、`origin`、`key`、`values` フィールドを持つルールの JSON 配列を設定します。各ルールは、指定した HTTP(S) オリジン、baggage キー、秘密情報を含まない値との完全一致のみを許可します。上限は JSON 16 KiB、32 ルール、各ルール 8 値で、キーと値はそれぞれ 1～64 ASCII バイトです。`traceparent` と `tracestate` の継続はこのポリシーとは別であり、宛先の認可も別です。

<!-- BEGIN GENERATED olivares-env-reference: regenerate with `bash scripts/check-config-env-docs.sh --write`; do not edit by hand -->

### Complete variable reference

The table below is generated from the product's own sources: 396 variables and 12 runtime-constructed families, covering the engine, the CLI and the connectors. It is regenerated and checked against those sources on every change, so it does not fall behind the binary.

**Required** means the feature that reads the variable does not start without it; most variables are optional and the engine runs with none of them set.

| Variable | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_ACME_DNS01_FILES` | No | none | Set by the engine on its DNS-01 helper, never by an operator: the engine's own program re-executed with `--acme-dns01-helper-v1` to build a DNS provider that reads its credentials only from files. It is the number of anonymous memory files the helper fills with that provider's credentials, never a credential itself. Only the helper reads it; the helper's environment is written whole by the engine, so a value an operator sets is never seen. |
| `OLIVARES_ACME_DNS01_PROVIDER` | No | none | Set by the engine on its DNS-01 helper, never by an operator: the engine's own program re-executed with `--acme-dns01-helper-v1` to build a DNS provider that reads its credentials only from files. It names that provider (for example `designate`), never a credential. Only the helper reads it; the helper's environment is written whole by the engine, so a value an operator sets is never seen. |
| `OLIVARES_ACTIVATE_AT_START` | No | none | Set by the engine, never by an operator: marks the `olivares activate` a server runs at its start for `OLIVARES_ACTIVATION_KEY_FILE`, so that run activates and does not restart the server it is part of. |
| `OLIVARES_ACTIVATION_KEY_FILE` | No | none | Path to a file holding the activation key from the license email, for a container (a Compose secret) or a Kubernetes pod (a Secret). A server with no activation activates with it at its start, with no prompt; an activated server renews its license with it. The key is never copied into the data directory. |
| `OLIVARES_ACTOR` | No | none | Default `--actor` for the decision-bearing eventing verbs, so a scripted change still records who made it. |
| `OLIVARES_ADMIN_DSN` | No | none | Privileged connection string the Kubernetes operator uses for schema migration, separate from the least-privilege runtime role. |
| `OLIVARES_AGENTCORE_EXPORT_CONFIG` | No | none | Path to the JSON configuration of the AgentCore usage export. |
| `OLIVARES_AGENT_GATEWAY_CONFIG` | No | none | Path to the JSON configuration of the MCP agent gateway. |
| `OLIVARES_AIRGAP` | No | `false` | Enables fail-closed zero-egress air-gap mode (`1` or `true`), wrapping outbound HTTP transports to allow only loopback and `OLIVARES_AIRGAP_ALLOW_CIDRS`, disabling online update and tool release checks, and blocking online vendor tool downloads. |
| `OLIVARES_AIRGAP_ALLOW_CIDRS` | No | none | Comma- or whitespace-separated list of IP addresses or CIDR prefixes (for example local inference servers or on-prem identity providers) permitted for outbound connections while `OLIVARES_AIRGAP=1` is active. Loopback is always permitted. |
| `OLIVARES_AIRGAP_TPM_NV_INDEX` | No | `0x01800001` | Hex or decimal TPM 2.0 NV monotonic counter index used for hardware-anchored Olivares AI Enterprise offline leases. |
| `OLIVARES_ALLOW_CLEARTEXT` | No | none | Dangerous opt-in: lets a request carrying a credential reach a NON-loopback host over plain HTTP, for surfaces with no --allow-cleartext flag of their own. |
| `OLIVARES_APPROVAL_BRIDGE_CONFIG` | No | none | Path to the JSON configuration of the bridge that routes approvals to an external system. |
| `OLIVARES_APPROVAL_ESCALATION_CONFIG` | No | none | Path to the JSON file of fallback groups: the group asked to decide an approval nobody decided in time, when the policy that governs it names none. Read only by the Olivares AI Business edition; a Community server refuses to start with it. A file that cannot be read or parsed stops the start. |
| `OLIVARES_APPROVAL_SWEEP_INTERVAL` | No | `30s` | How often pending approvals are swept for expiry and escalation, as a Go duration. `0` disables the pump. |
| `OLIVARES_AUDIT_ARCHIVE_CONFIG` | No | none | Path to the JSON settings for the Olivares AI Business Regulated Operations `s3archive` sink. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_AUDIT_ARCHIVE_DIR` | No | none | Root directory for the `dir` archive sink. |
| `OLIVARES_AUDIT_ARCHIVE_INTERVAL` | No | `24h` | How often sealed audit segments are archived, as a Go duration. |
| `OLIVARES_AUDIT_ARCHIVE_RETAIN_DAYS` | No | `2555` | How long archived audit segments are retained, in days. |
| `OLIVARES_AUDIT_ARCHIVE_SEGMENT_EVENTS` | No | none | How many events a sealed archive segment holds before the next one is started. |
| `OLIVARES_AUDIT_ARCHIVE_SINK` | No | none | Where sealed audit segments are archived: unset for off, `dir` for a local directory, `s3archive` for object storage in Olivares AI Business Regulated Operations. |
| `OLIVARES_AUDIT_LEGALHOLD_INTERVAL` | No | none | How often the long-horizon legal-hold sweep runs, as a Go duration. |
| `OLIVARES_AUDIT_LEGALHOLD_RECONCILE` | No | none | Boolean switch, not a file path, for the long-horizon legal-hold reconciler that places object-lock legal holds on the archived audit segments of tenants under an active legal hold. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts; a change takes effect after a restart. Only a value `strconv.ParseBool` accepts as true, such as `true` or `1`, turns it on; unset, false and unparsable values leave it off without an error. It also stays off unless the audit archive is configured on a sink that can place object-lock legal holds. |
| `OLIVARES_AUDIT_META_BLINDING` | No | none | Whether audit metadata commitments are written blinded, and how strictly that is required. |
| `OLIVARES_AUDIT_SIGNING_KEY` | No | none | The Ed25519 key that signs every audit event, inline: a PKCS#8 PEM or the base64 of the 64-byte key. Prefer the file form so the key never sits in a process environment. |
| `OLIVARES_AUDIT_SIGNING_KEY_FILE` | No | none | Path to the operator-held Ed25519 key that signs every audit event: a PKCS#8 PEM (`openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the 64-byte key, readable by the service account and not by others (0640 root:olivares or 0600 olivares). Keep a copy with the backups: a restore needs it. |
| `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the audit signing key wrapped by a key management service, unwrapped at boot. |
| `OLIVARES_AUDIT_SPOOL_MAX_BYTES` | No | none | Upper bound on the on-disk audit spool before the full-spool rule applies. |
| `OLIVARES_AUDIT_SPOOL_ON_FULL` | No | none | What happens when the audit spool is full: the deny-closed posture refuses the write rather than dropping the record. |
| `OLIVARES_AUTHZEN_ALLOWED_CIDRS` | No | none | Comma-separated CIDR ranges allowed to reach the AuthZEN endpoints. Unset leaves the endpoint reachable wherever the listener is. |
| `OLIVARES_AUTHZEN_DISABLED` | No | none | Set to a true value to turn the AuthZEN decision endpoint off. |
| `OLIVARES_AUTHZEN_EXPORT_DISABLED` | No | none | Set to a true value to turn the AuthZEN export endpoint off. |
| `OLIVARES_AUTHZEN_SEARCH_DISABLED` | No | none | Set to a true value to turn the AuthZEN search endpoints off while leaving decisions on. |
| `OLIVARES_BASE_URL` | No | none | Public base URL of this engine, used where an absolute link back to it has to be produced. |
| `OLIVARES_BRIDGE_CONFIG` | No | none | Path to the JSON configuration of the bidirectional Slack, Teams and webhook thread bridge receiver. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_BUS_CONFIG` | No | none | Path to the JSON configuration of the message bus the engine publishes on. |
| `OLIVARES_CAEP_TRANSMITTER_CONFIG` | No | none | Path to the JSON configuration of the CAEP transmitter that pushes shared-signal events. |
| `OLIVARES_CATALOG_SIGNING_KEY` | No | none | Catalog signing key, inline. Prefer the file form. |
| `OLIVARES_CATALOG_SIGNING_KEY_FILE` | No | none | Path to the catalog signing key. |
| `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the catalog signing key wrapped by a key management service. |
| `OLIVARES_CIRCUIT_BREAKER_CONFIG` | No | none | Boolean switch, not a file path despite the `_CONFIG` suffix, for the runtime circuit breaker; its per-tenant rules are not set here. Read only by the Olivares AI Business edition (AI Runtime Security), when the engine starts; a change takes effect after a restart. Unset or a `strconv.ParseBool` false value leaves the breaker off. A value that is not a boolean is logged as an error and also leaves it off. A true value turns it on when module data is available; otherwise a warning is logged and it stays off. |
| `OLIVARES_CI_TRUST_CONFIG` | No | none | Path to the JSON file of CI trust rules (at most 1 MiB, not writable by group or others) that lets a CI job exchange its platform's OIDC token for a short-lived token at POST /v1/auth/ci/token. Read only by Olivares AI Business (Identity & Scale), when the engine starts; a change takes effect after a restart. Unset leaves the route off; set but unusable, the exchange answers 503. |
| `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG` | No | none | Path to the JSON configuration of the administrative actuator that applies changes at the model provider. |
| `OLIVARES_CLAUDE_ADMIN_KEY` | No | none | Administrative API key used to read identity posture from the model provider. |
| `OLIVARES_CLAUDE_ERASER_CONFIG` | No | none | Path to the JSON configuration of the erasure actuator that carries out deletion requests. |
| `OLIVARES_CLAUDE_FILES_CONFIG` | No | none | Path to the JSON configuration of the provider file inventory scan. |
| `OLIVARES_CLAUDE_INFERENCE_KEY` | No | none | API key the engine uses for its own inference calls; `ANTHROPIC_API_KEY` is read when it is unset. Unset (both) leaves the inference-backed features that need it off. For a routing policy run through `POST /v1/m/models/routing-policies/{id}/execute` or Ask Olivares, the organization's provider records win: when an active record the asking person may use serves the policy, the call runs on that record's key, with its spend held and recorded for the person; this key serves the policy (Anthropic targets only) only when no such record does, so a provider added in the console is never bypassed by a key set by hand. |
| `OLIVARES_CLAUDE_WORKSPACE_ID` | No | none | Workspace whose identity posture is read, when the administrative key spans several. |
| `OLIVARES_CLI_CONFIG` | No | none | Path to the CLI configuration file, replacing the default per-user location. Used by hermetic automation. |
| `OLIVARES_CLI_TRAMPOLINE` | No | none | Set to `1` inside a re-executed child process so the binary runs the requested subcommand instead of the outer test harness. |
| `OLIVARES_CODEX_HOOK_ACCOUNT` | No | none | Account the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_AGENT` | No | none | Agent identity the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_ORG` | No | none | Organization the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the Codex hook enforcement point server. |
| `OLIVARES_CODEX_HOOK_TENANT` | No | none | Tenant the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_TOKEN` | No | none | Token the Codex hook client presents to the enforcement point. |
| `OLIVARES_CODEX_HOOK_URL` | No | none | Base URL of the enforcement point the Codex hook client calls. |
| `OLIVARES_COMMUNICATION_ACTIVATION` | No | none | REQUESTED K3 communication activation (`on` or `off`; default off), read at boot only by Olivares AI Engineer and Olivares AI Business; a Community binary logs once that the variable is ignored. `on` binds the local outbox pump witness and enables the dual runtime credential posture before the first leadership election; whether a communication credential can actually be minted is decided per launch from the EFFECTIVE readiness conjunction (store proof, sealer, directory resolver, permissions, pump), never from this flag alone. `on` needs both keyring files below; when either is not declared, cannot be opened or does not load, boot continues with K3 OFF and the cause visible (composition log, pump lane verdict `custody_unavailable`, non-effective readiness) while core, K1 and K2 serve. Only an unrecognized value is a configuration error. Where several servers share one database, a server that loses the lead for a moment keeps its sessions; with `on` it ends them when it leads again, because its new turn revokes the credentials that such a session holds. |
| `OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE` | Yes | none | Path to the JSON keyring the communication content sealer loads at boot (cmd/olivares/boot.go). Secret-bearing, so it is a file rather than a value: sealed message bodies are verified against the keys it carries, and an engine started without it cannot open content sealed by a peer that had one. |
| `OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE` | Yes | none | Path to the JSON keyring (`olivares.communication-cursor-keyring.v1`) that signs and verifies inbox cursor navigation tokens, loaded at boot through the same custody mechanism as the content keyring. Read only by Olivares AI Engineer and Olivares AI Business; a Community binary logs once that the variable is ignored. Secret-bearing, so it is a file rather than a value; a rotated-out key marked `retired_at` keeps verifying for the token retention window and is dropped afterwards, and a restart never mints a fresh key. |
| `OLIVARES_COMMUNICATION_TOKEN` | Yes | none | The session's own communication credential, injected by the session launcher and read by message commands. Reserved on the launch path; operators must not supply it. Its value is always redacted. |
| `OLIVARES_COMPUTER_USE_CONFIG` | No | none | Path to the JSON policy file of the computer-use gate. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves the gate off; a file that cannot be read or parsed makes it deny all computer use until the file is fixed and the engine is restarted. |
| `OLIVARES_CONFIG_STRICT` | No | none | Set to `1` to make `olivares config effective` and `config validate` reject any unrecognized `OLIVARES_*` key. |
| `OLIVARES_CONSOLE_APPROVED_PORT` | No | none | Server image only, written by the root console-port step for the product service: the console port the step labeled and opened for this start. The engine serves it only when it matches the saved port; otherwise it keeps the port in force. Not an operator setting. |
| `OLIVARES_CONSOLE_IN_FORCE` | No | none | Server image only, written by the root console-port step: the console port that was labeled and open before this start, which the engine keeps serving when the requested port was refused. Not an operator setting. |
| `OLIVARES_CONSOLE_PORT_OPERATION` | No | none | Server image only, written by the root console-port step: the identifier of the port change it applied for this start, which the engine checks against the step's own unit before it serves a new port. Not an operator setting. |
| `OLIVARES_CONSOLE_PORT_REFUSAL` | No | none | Server image only, written by the root console-port step: why a requested console port was refused (base64), shown in Settings › Server address while the console keeps its port. Not an operator setting. |
| `OLIVARES_CONTENT_FIREWALL_CONFIG` | No | none | Path to the JSON policy file of the content firewall that inspects inference traffic in the inline proxy. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves that inspection off; a file that cannot be read or parsed makes the firewall deny every request it inspects until the file is fixed and the engine is restarted. |
| `OLIVARES_CONTEXT_MAX_TOKENS` | No | none | Upper bound on the context a governed session may assemble, in tokens. |
| `OLIVARES_CONTEXT_STRATEGY` | No | none | Which strategy assembles a governed session's context when the bound is reached. |
| `OLIVARES_CREDENTIAL_MINTER_CONFIG` | No | none | Path to the JSON configuration of the per-server upstream credential minter (RFC 8693 token exchange) of the MCP gateway. Secret-bearing, so it is a file rather than a value. Under an Olivares AI Enterprise contract, the licensed engine reads this file at startup when it builds the gateway for an upstream URL. Unset keeps the static upstream credential; a file that cannot be read or parsed denies every upstream credential until the file is fixed and the engine is restarted. |
| `OLIVARES_DATA_DIR` | No | none | Data directory used when `--data-dir` is not given: audit signing key, TLS material and, for SQLite, the store file. |
| `OLIVARES_DB_MAX_CONNS` | No | none | Upper bound on pooled database connections. Unset leaves the driver default. |
| `OLIVARES_DECOY_CREDENTIALS_CONFIG` | No | none | Path to the JSON file that turns on decoy credentials: credential-shaped files with random per-session values planted in a session home, and a high-severity finding when a tool call names one or a request carries its value. Read only by the Olivares AI Business edition (AI Runtime Security). The file may be `{}`; `stop_session` makes a touch deny the call and end the session. Unset leaves the control off; a file that cannot be read or parsed makes launches refuse to start until it is fixed and the engine is restarted. |
| `OLIVARES_DEPLOY_EXECUTOR_CONFIG` | No | none | Path to the JSON configuration of the executor that applies deployment changes. |
| `OLIVARES_DR_KEK_FILE` | No | none | Path to a raw 32-byte key-encryption key for backups, for the path where a key management service does the unwrapping. |
| `OLIVARES_DR_LEAVE_OUT` | No | none | Comma-separated names of files and folders at the top of the data directory that are the administrator's own: a backup leaves them out and records them in its manifest instead of exiting 7. A name the server keeps is never left out. |
| `OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE` | No | none | Path to the file holding the offsite access key id, so the credential stays out of the environment. |
| `OLIVARES_DR_OFFSITE_BUCKET` | No | none | Offsite bucket for disaster-recovery bundles. Setting it turns offsite replication on. |
| `OLIVARES_DR_OFFSITE_ENDPOINT` | No | none | S3-compatible endpoint for offsite replication. Unset means AWS S3 in the configured region. |
| `OLIVARES_DR_OFFSITE_PREFIX` | No | none | Key prefix for bundles inside the offsite bucket. |
| `OLIVARES_DR_OFFSITE_REGION` | No | none | Region for offsite replication. |
| `OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE` | No | none | Path to the file holding the offsite secret access key. |
| `OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE` | No | none | Path to the file holding an offsite session token, for temporary credentials. |
| `OLIVARES_DR_PASSPHRASE_FILE` | No | none | Path to the backup passphrase file, from which the backup key-encryption key is derived. |
| `OLIVARES_DR_SCHEDULE_INTERVAL` | No | none | How often the scheduled backup runs, as a Go duration. |
| `OLIVARES_DSN` | No | none | Store connection string injected by the Kubernetes operator into the engine it manages. |
| `OLIVARES_DURABLE_BUS_CONFIG` | No | none | Path to the JSON configuration of the durable bus, for at-least-once delivery across replicas. |
| `OLIVARES_ELICITATION_MEDIATOR_CONFIG` | No | none | Path to the JSON policy file of the MCP elicitation mediator. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves mediation off; a file that cannot be read or parsed makes the mediator deny every elicitation until the file is fixed and the engine is restarted. |
| `OLIVARES_EMBEDDINGS_BASE_URL` | No | none | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_DIM` | No | none | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_GEO` | No | none | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_KEY` | No | none | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_MODEL` | No | none | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_BASE_URL` | No | none | Endpoint the openai embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_BASE_URL` | No | none | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_DIM` | No | none | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_GEO` | No | none | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_KEY` | No | none | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_MODEL` | No | none | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_DIM` | No | none | Vector dimension the openai provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_GEO` | No | none | Region or data-residency hint sent to the openai provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_KEY` | No | none | Api key for the openai embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_MODEL` | No | none | Embedding model requested from the openai provider. |
| `OLIVARES_EMBEDDINGS_PROVIDER` | No | none | Which embeddings provider is used, pinning one instead of taking the first that is configured. |
| `OLIVARES_EMBEDDINGS_REQUIRE` | No | none | Set to a true value to make a missing or unusable embeddings provider a refusal rather than a degraded index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_BASE_URL` | No | none | Endpoint the self-hosted embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_DIM` | No | none | Vector dimension the self-hosted provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_GEO` | No | none | Region or data-residency hint sent to the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_KEY` | No | none | Api key for the self-hosted embeddings provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_MODEL` | No | none | Embedding model requested from the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_BASE_URL` | No | none | Endpoint the voyage embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_VOYAGE_DIM` | No | none | Vector dimension the voyage provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_VOYAGE_GEO` | No | none | Region or data-residency hint sent to the voyage provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_KEY` | No | none | Api key for the voyage embeddings provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_MODEL` | No | none | Embedding model requested from the voyage provider. |
| `OLIVARES_EVALS_MONITOR_WINDOW` | No | none | Time window the evaluation monitor scores, as a Go duration. |
| `OLIVARES_EVENTING_ALLOW_LOOPBACK` | No | none | Set to a true value to allow loopback destinations. Single-box development only, because the default refusal is what blocks server-side request forgery. |
| `OLIVARES_EVENTING_DISPATCH_INTERVAL` | No | `15s` | How often queued events are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_EVENTING_EGRESS_POLICY` | No | none | Path to the JSON policy that decides which destinations outbound events may reach. A policy that does not parse leaves eventing unwired rather than open. |
| `OLIVARES_EVENTING_RETENTION` | No | `168h` | How long delivered events are kept for replay, as a Go duration. |
| `OLIVARES_EVENTING_SECRET_KEY` | No | none | Key that encrypts eventing subscription signing secrets at rest. |
| `OLIVARES_EXECUTION_ENVIRONMENT_ID` | No | none | Explicit execution-environment reference for this node, read at boot by cmd/olivares/providerprofiles.go. Unset, the engine generates one identity once into `execution-environment-id` in the data directory (0600, atomic exclusive create) and reuses it; set, the value must be 1..256 printable bytes with no whitespace, colon or vertical bar, and a malformed value refuses boot instead of degrading in silence. It is REQUIRED on a topology with only shared state and no node-local data directory: there, without it, profiled session launches stay deny-closed. |
| `OLIVARES_EXTRA_ARGS` | No | none | Extra `serve` arguments appended by the packaged service unit, for operators who configure the daemon through an environment file. |
| `OLIVARES_FINOPS_ADMISSION_LEGACY_WRITERS_STOPPED_AT` | No | none | Instant every writer of the earlier FinOps admission build stopped, as an RFC 3339 time in UTC ending in `Z`. Read once at startup. Recovery retires a claim those writers left, but only once five minutes have passed since this instant and only while no row they left is dated later; empty, the default, or text that is not such an instant retires none. |
| `OLIVARES_GITPUBLISH_SWEEP_INTERVAL` | No | `1m` | How often the Git publication sweep settles stale dispatches and re-observes uncertain publications, as a Go duration. `0` disables it. |
| `OLIVARES_GIT_ACCEPTED` | No | none | Set by the engine on its Git guard subprocess, never by an operator: path to the person's Git acceptance file written by the engine alone. |
| `OLIVARES_GIT_CACHE` | No | none | Set by the engine on its Git guard subprocess, never by an operator: directory holding the guard's copies of accepted repository hooks. |
| `OLIVARES_GIT_EXEC_PATH` | No | none | Set by the engine on its Git guard subprocess, never by an operator: Git's own exec path (`git --exec-path`), where the real `git` binary and its helpers live. |
| `OLIVARES_GIT_FOLDER` | No | none | Set by the engine on its Git guard subprocess, never by an operator: registered workspace or run folder the process runs in, which `core.worktree` must remain inside. |
| `OLIVARES_GIT_FOLDERS` | No | none | Set by the engine on its Git guard subprocess, never by an operator: newline-separated list of every registered folder visible to the guard. |
| `OLIVARES_GIT_GUARD` | No | none | Set by the engine on its Git guard subprocess, never by an operator: non-empty makes the engine binary run as the Git guard regardless of its argv[0] name. |
| `OLIVARES_GIT_HOOKS` | No | none | Set by the engine on its Git guard subprocess, never by an operator: set to `none` in shared folders so Git runs no repository hooks. |
| `OLIVARES_GIT_REAL` | No | none | Set by the engine on its Git guard subprocess, never by an operator: path to the real `git` binary bound inside the guard's mount namespace when one is active. |
| `OLIVARES_GROK_HOOK_ACCOUNT` | No | none | Account the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_AGENT` | No | none | Agent identity the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_ORG` | No | none | Organization the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the Grok Build hook enforcement point server. Absent mounts nothing; a path given must be readable and valid or startup fails closed. |
| `OLIVARES_GROK_HOOK_TENANT` | No | none | Tenant the Grok Build hook client acts in. |
| `OLIVARES_GROK_HOOK_TOKEN` | No | none | Bearer credential the Grok Build hook client presents to the enforcement point. |
| `OLIVARES_GROK_HOOK_URL` | No | none | Endpoint of the enforcement point the Grok Build hook client calls; unset denies, deny-closed. |
| `OLIVARES_GUARDIAN_SWEEP_INTERVAL` | No | none | How often the guardian sweep runs, as a Go duration. `0` disables it. |
| `OLIVARES_HANDED_OVER_FROM` | No | none | Set by the engine, never by an operator: the image's own program, recorded when a container or pod start hands over to the licensed build in the data volume, so a restart in place runs the image's program again and picks up a newer licensed build. |
| `OLIVARES_HA_LEADER_GATE` | No | none | Set to `1` to make background loops run only on the elected leader, so a multi-replica deployment does not run them twice. Olivares AI Business edition only: a Community binary with this set refuses to start and names Olivares AI Business. |
| `OLIVARES_HA_LEADER_LABEL` | No | none | Label this replica publishes when it holds leadership, so an operator can route to the leader. Olivares AI Business edition only: a Community binary with this set refuses to start and names Olivares AI Business. |
| `OLIVARES_HITL_CONFIG` | No | none | Path to the JSON configuration of the human-in-the-loop review path. |
| `OLIVARES_HOOK_FIREWALL_CONFIG` | No | none | Path to the JSON configuration of the data-loss firewall that runs inside the hook. Unset leaves that half off. |
| `OLIVARES_HOOK_PEP_ACCOUNT` | No | none | Account the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_AGENT` | No | none | Agent identity the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the hook enforcement point server. |
| `OLIVARES_HOOK_PEP_ORG` | No | none | Organization the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TENANT` | No | none | Tenant the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TOKEN` | No | none | Token the Claude Code hook client presents to the enforcement point. |
| `OLIVARES_HOOK_PEP_URL` | No | none | Base URL of the enforcement point the Claude Code hook client calls. |
| `OLIVARES_IMAGE_PORT_HANDOFF` | No | none | Server image only, set to `1` by the product unit's drop-in: the engine takes its console port from the root console-port step's approval instead of binding the saved port itself. Ignored in a container and outside the image. |
| `OLIVARES_IMAGE_VERSION` | No | none | Set by the engine, never by an operator: the version of the image a container or pod started from, passed to the licensed build it handed over to, which fetches the licensed build of that version when it differs. |
| `OLIVARES_INCIDENTLOOP_CONFIG` | No | none | Path to the JSON configuration of the incident close-the-loop subscriber. Read by the Olivares AI Business edition. |
| `OLIVARES_INFERENCE_PROXY_CONFIG` | No | none | Path to the JSON configuration of the governed inference proxy. |
| `OLIVARES_INGEST_TOKEN` | No | none | Bearer token the collector ingest endpoint requires from telemetry senders. |
| `OLIVARES_INSECURE` | No | none | Set to `1` to let the CLI talk to a plaintext or untrusted-TLS endpoint. Local development only. |
| `OLIVARES_INSTANCE_ID_FILE` | No | none | Path to a file holding this deployment's instance identity, 64 hex characters (the Helm chart and the operator create it in a Secret). Servers that read the same identity are one server to the license service. Without it a server is known by its machine ID or, where it has none (a container), by an identity kept in the data directory. `olivares activate --transfer` moves an existing activation to it. |
| `OLIVARES_INVITE_MAIL_DESTINATION` | No | none | Name of the email destination in the notification file, scoped to no tenant, that invitations are mailed through. Without it, and without a declared console address, invite mode is unavailable. |
| `OLIVARES_KEY_CUSTODY` | No | none | Olivares AI Business edition only. Custody posture required of the audit signing key: whether a raw on-disk key is accepted or a wrapped one is demanded. Community refuses to run with `byok` or `cmek`; unset is valid in every edition. |
| `OLIVARES_KEY_WRAP_AWS_KEY_ID` | No | none | Olivares AI Business edition only. Key identifier in AWS KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AWS_REGION` | No | none | Olivares AI Business edition only. Region of the AWS KMS key. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_NAME` | No | none | Olivares AI Business edition only. Key name in Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_VERSION` | No | none | Olivares AI Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN` | No | none | Olivares AI Business edition only. Token used against Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token used against Azure Key Vault (re-read on each call). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_AZURE_VAULT_URL` | No | none | Olivares AI Business edition only. Azure Key Vault URL. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_KEY` | No | none | Olivares AI Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN` | No | none | Olivares AI Business edition only. Token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that wraps the signing keys. Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_KMIP_CA_FILE` | No | none | Olivares AI Business edition only. Path to the PEM CA bundle pinning the KMIP server TLS certificate. Required together with `OLIVARES_KEY_WRAP=kmip`, `OLIVARES_KEY_WRAP_KMIP_ENDPOINT`, `OLIVARES_KEY_WRAP_KMIP_KEY_ID`, `OLIVARES_KEY_WRAP_KMIP_CLIENT_CERT_FILE`, and `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE`. Readable by `olivares` (`0644` or `0640 root:olivares`). |
| `OLIVARES_KEY_WRAP_KMIP_CIPHER_MODE` | No | `aes-gcm` | Olivares AI Business edition only. KMIP wrapping cipher mode for `OLIVARES_KEY_WRAP=kmip`: `aes-gcm` (default; authenticates the envelope metadata together with the wrapped key) or `aes-kw` (RFC 3394 NIST Key Wrap). Both modes were tested against Cosmian KMS 5.30.0. |
| `OLIVARES_KEY_WRAP_KMIP_CLIENT_CERT_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client certificate for mutual TLS to the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. Readable by `olivares` (`0644` or `0640 root:olivares`). A certificate file that also holds the private key is not kept out of sessions' reach unless `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE` names the same file. |
| `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for mutual TLS to the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_KMIP_ENDPOINT` | No | none | Olivares AI Business edition only. KMIP server `host:port` (defaults to port `5696` when no port is given) for `OLIVARES_KEY_WRAP=kmip`. Required with `OLIVARES_KEY_WRAP_KMIP_KEY_ID` and the three KMIP TLS file variables. |
| `OLIVARES_KEY_WRAP_KMIP_KEY_ID` | No | none | Olivares AI Business edition only. KMIP Unique Identifier of the symmetric AES-256 key encryption key in the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. |
| `OLIVARES_KEY_WRAP_KMIP_PROTOCOL_VERSION` | No | `2.1` | Olivares AI Business edition only. OASIS KMIP wire protocol version for `OLIVARES_KEY_WRAP=kmip`: `2.1` (default), `2.0`, or `1.4` (`2.1` and `2.0` tested against Cosmian KMS 5.30.0; `1.4` not tested in this release). |
| `OLIVARES_KEY_WRAP_KMIP_TLS_SERVER_NAME` | No | none | Olivares AI Business edition only. Optional TLS SNI and server-certificate hostname override for `OLIVARES_KEY_WRAP=kmip` when connecting by IP address or internal proxy name. |
| `OLIVARES_KEY_WRAP_OLD` | No | none | Olivares AI Business edition only. Previous key management backend during a rewrap migration, so keys wrapped by it can still be unwrapped. Every `OLIVARES_KEY_WRAP_*` setting has a matching `OLIVARES_KEY_WRAP_OLD_*` twin (for example `OLIVARES_KEY_WRAP_OLD_VAULT_ADDR`, `OLIVARES_KEY_WRAP_OLD_KMIP_ENDPOINT`, and the corresponding `*_CA_FILE` and `*_CLIENT_CERT_FILE` variables), read only by CLI rewrap, rotate, and unseal ceremonies; the secret-bearing `*_FILE` twins are listed individually below. Variables exported only in an operator's shell are unknown to the engine; keep such credential files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token for the previous Azure Key Vault backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token for the previous Google Cloud KMS backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_KMIP_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for the previous KMIP backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the JWT file for the previous Vault or OpenBao Transit backend during a rewrap migration (`jwt` or `oidc` auth; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_K8S_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the Kubernetes service account JWT file for the previous Vault or OpenBao Transit backend during a rewrap migration (`kubernetes` auth; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_SECRET_ID_FILE` | No | none | Olivares AI Business edition only. Path to the AppRole `secret_id` file for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the bearer token file for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_ADDR` | No | none | Olivares AI Business edition only. Base HTTPS URL of the HashiCorp Vault or OpenBao server (for example `https://vault.example.internal:8200`). Required with `OLIVARES_KEY_WRAP=vault-transit`, `OLIVARES_KEY_WRAP_VAULT_KEY`, and an auth configuration (`token` or `approle` tested against HashiCorp Vault 1.18.5 and OpenBao 2.7.4). |
| `OLIVARES_KEY_WRAP_VAULT_ALLOW_INSECURE_HTTP` | No | `false` | Olivares AI Business edition only. Boolean (`true` or `false`) permitting a plain `http://` URL in `OLIVARES_KEY_WRAP_VAULT_ADDR`. Local development only; keep `false` in production. |
| `OLIVARES_KEY_WRAP_VAULT_AUTH` | No | none | Olivares AI Business edition only. Authentication method for `OLIVARES_KEY_WRAP=vault-transit`: `token` (default when `OLIVARES_KEY_WRAP_VAULT_TOKEN` or `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE` is set) or `approle` (tested); `kubernetes`, `jwt`, and `oidc` are accepted, but not tested in this release. |
| `OLIVARES_KEY_WRAP_VAULT_AUTH_MOUNT` | No | none | Olivares AI Business edition only. Override for the Vault or OpenBao auth backend mount path when using `OLIVARES_KEY_WRAP_VAULT_AUTH` (defaults to `approle`, `kubernetes`, or `jwt`). |
| `OLIVARES_KEY_WRAP_VAULT_CA_FILE` | No | none | Olivares AI Business edition only. Path to the PEM CA bundle pinning the HashiCorp Vault or OpenBao TLS certificate for `OLIVARES_KEY_WRAP=vault-transit`. Readable by `olivares` (`0644` or `0640 root:olivares`). |
| `OLIVARES_KEY_WRAP_VAULT_CLIENT_CERT_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client certificate for optional mutual TLS to HashiCorp Vault or OpenBao. Set together with `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE`. Readable by `olivares` (`0644` or `0640 root:olivares`). A certificate file that also holds the private key is not kept out of sessions' reach unless `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE` names the same file. |
| `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for optional mutual TLS to HashiCorp Vault or OpenBao. Set together with `OLIVARES_KEY_WRAP_VAULT_CLIENT_CERT_FILE`. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_DERIVED` | No | `false` | Olivares AI Business edition only. Boolean (`true` or `false`) enabling Transit key derivation context for `OLIVARES_KEY_WRAP=vault-transit`. Set `true` only when the Transit key was created with `derived=true`; Vault and OpenBao reject `context` on non-derived keys. |
| `OLIVARES_KEY_WRAP_VAULT_JWT` | No | none | Olivares AI Business edition only. Inline JWT for `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` (not tested in this release). Prefer `OLIVARES_KEY_WRAP_VAULT_JWT_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the JWT for `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` (re-read per login; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_JWT_ROLE` | No | none | Olivares AI Business edition only. Vault or OpenBao JWT/OIDC auth role name required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` and `OLIVARES_KEY_WRAP_VAULT_JWT_FILE` (or `OLIVARES_KEY_WRAP_VAULT_JWT`; not tested in this release). |
| `OLIVARES_KEY_WRAP_VAULT_K8S_JWT_FILE` | No | `/var/run/secrets/kubernetes.io/serviceaccount/token` | Olivares AI Business edition only. Path to the Kubernetes service account JWT file for `OLIVARES_KEY_WRAP_VAULT_AUTH=kubernetes` (re-read per login; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_K8S_ROLE` | No | none | Olivares AI Business edition only. Vault or OpenBao Kubernetes auth role name required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=kubernetes` (not tested in this release). |
| `OLIVARES_KEY_WRAP_VAULT_KEY` | No | none | Olivares AI Business edition only. Single-segment Transit key name (for example `olivares-kek`) in Vault or OpenBao. Required with `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_MOUNT` | No | `transit` | Olivares AI Business edition only. Transit secrets engine mount path in Vault or OpenBao for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_NAMESPACE` | No | none | Olivares AI Business edition only. Optional `X-Vault-Namespace` header sent on Vault or OpenBao auth and Transit calls for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_ROLE_ID` | No | none | Olivares AI Business edition only. AppRole `role_id` required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=approle` and `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE` (or `OLIVARES_KEY_WRAP_VAULT_SECRET_ID`). |
| `OLIVARES_KEY_WRAP_VAULT_SECRET_ID` | No | none | Olivares AI Business edition only. Inline AppRole `secret_id` for `OLIVARES_KEY_WRAP_VAULT_AUTH=approle`. Prefer `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the AppRole `secret_id` for `OLIVARES_KEY_WRAP_VAULT_AUTH=approle` (re-read per login; preferred over inline `OLIVARES_KEY_WRAP_VAULT_SECRET_ID`). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_TLS_SERVER_NAME` | No | none | Olivares AI Business edition only. Optional TLS SNI and server-certificate hostname override for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_TOKEN` | No | none | Olivares AI Business edition only. Inline Vault or OpenBao bearer token for `OLIVARES_KEY_WRAP_VAULT_AUTH=token`. Prefer `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the Vault or OpenBao bearer token for `OLIVARES_KEY_WRAP_VAULT_AUTH=token` (re-read on each call; preferred over inline `OLIVARES_KEY_WRAP_VAULT_TOKEN`). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_CUSTODY` | No | none | Olivares AI Business edition only. Custody posture required of the ledger checkpoint signer, the ledger counterpart of the audit key posture. Community refuses to run with `hyok`; unset is valid in every edition. |
| `OLIVARES_LEDGER_KMS_AWS_KEY_ID` | No | none | Olivares AI Business edition only. Key identifier in AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_REGION` | No | none | Olivares AI Business edition only. Region of the AWS KMS key. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG` | No | none | Olivares AI Business edition only. Signing algorithm requested from AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_NAME` | No | none | Olivares AI Business edition only. Key name in Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION` | No | none | Olivares AI Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN` | No | none | Olivares AI Business edition only. Token used against Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token used against Azure Key Vault to sign audit checkpoints (re-read on each call). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_KMS_AZURE_VAULT_URL` | No | none | Olivares AI Business edition only. Azure Key Vault URL. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_KEY` | No | none | Olivares AI Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN` | No | none | Olivares AI Business edition only. Token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_SIGNER` | No | none | Olivares AI Business edition only. Off-box checkpoint signer to use: which key management backend signs audit checkpoints instead of a local key. Community refuses to run with any value except unset, `on-box` or `ed25519`. |
| `OLIVARES_LICENSE` | No | none | License document itself, inline, for deployments that cannot mount a file. |
| `OLIVARES_LICENSED_BUILD_RECHECK` | No | `1h` | In a container or pod whose licensed build is not yet offered for the image's version, how often the engine asks the license service again, as a Go duration. |
| `OLIVARES_LICENSE_PATH` | No | none | Path to the license document on disk. Takes effect before the inline form. |
| `OLIVARES_LICENSE_PUBKEY` | No | none | Public key the engine verifies the license signature against. |
| `OLIVARES_LICENSE_SERVICE` | No | `https://licenses.olivares.ai` | Base URL of the license activation service. Must be an HTTPS address (HTTP is accepted only for loopback addresses in tests). Licenses still verify against the public key embedded in the build. |
| `OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS` | No | none | Set to `1` to make live ingest inspect observed references, which costs more per event. |
| `OLIVARES_LOGIN_ENFORCEMENT` | No | none | Break-glass switch, not a file path, for login enforcement (require-SSO and the login IP allow-list). Read by every build when the engine starts; a change takes effect after a restart. `off`, `0`, `false`, `no` or `disabled`, in any letter case and ignoring surrounding whitespace, selects the operator break-glass; unset or any other value leaves enforcement to the posture stored through the console. A build that links the enforcement component then stops enforcing that posture regardless of what is stored, and logs a warning. A build that does not link it records the same deliberate selection: the engine skips the startup refusal it would otherwise make when this deployment has enforcement history and a posture configured, and appends a durable operator-recovery event when the node is promoted. |
| `OLIVARES_LOGIN_TRUSTED_PROXIES` | No | none | Comma-separated IPv4/IPv6 proxy CIDRs trusted to supply X-Forwarded-For for the password-login throttle address, and X-Forwarded-Host and X-Forwarded-Proto for the address a request came to (passkey relying party, step-up default, same-origin check, links). Empty trusts none: those headers from any other peer are ignored. The --login-trusted-proxies flag takes precedence, including an explicit empty value. Invalid CIDRs or empty list entries refuse startup. Read once at startup; policy, session and audit keep the transport peer. See docs/SECURITY-HARDENING.md for the 8192-byte and 64-entry request bounds. |
| `OLIVARES_LOG_LEVEL` | No | none | Minimum log level the engine emits: `debug`, `info`, `warn` or `error`. |
| `OLIVARES_MCP_TASK_KILLSWITCH_SWEEP` | No | none | How often a running MCP task is re-checked against the kill switch, as a Go duration. |
| `OLIVARES_METRICS_ALLOWED_CIDRS` | No | none | Comma-separated CIDR ranges allowed to scrape the metrics endpoint. |
| `OLIVARES_METRICS_TOKEN` | No | none | Bearer token the metrics endpoint requires. Unset leaves the endpoint unauthenticated behind whatever the listener exposes. |
| `OLIVARES_MODEL_GATEWAY_CHAT_MODE` | No | `disabled` | Activation mode for synchronous governed Chat dispatch. Unset or `disabled` keeps it off; `development_precheck` opts into the existing non-atomic, fail-open routing precheck, not a hard monetary budget. Any other value stops startup. |
| `OLIVARES_MODEL_GATEWAY_PROFILES_CONFIG` | No | none | Path to the local JSON file of immutable model-gateway execution profiles. Unset loads no profiles; an unreadable or invalid file stops startup. |
| `OLIVARES_NHI_ACTUATORS_CONFIG` | No | none | Path to the JSON configuration of the actuators that act on non-human identities. |
| `OLIVARES_NIS2INCIDENT_CONFIG` | No | none | Path to the JSON configuration of NIS2 incident reporting. Read by the Olivares AI Business edition. |
| `OLIVARES_NOTIFY_CONFIG` | No | none | Path to the JSON list of notification destinations. Secret-bearing, so it stays out of the store. |
| `OLIVARES_NOTIFY_DISPATCH_INTERVAL` | No | none | How often queued notifications are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_OIDC_CLIENT_ID` | Yes | none | OIDC client id for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_CLIENT_SECRET` | Yes | none | OIDC client secret for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_GROUPS_CLAIM` | No | none | ID-token or UserInfo claim carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_OIDC_ISSUER` | Yes | none | OIDC issuer URL. Required when the protocol is `oidc`. |
| `OLIVARES_OLLAMA_CONTAINER_IMAGE` | No | `docker.io/ollama/ollama:latest` | Image `olivares tool start ollama --container` runs through Podman or Docker, with the engine's models directory mounted at `/models`. On an AMD host with this unset, the ROCm build is used. Read at start; the value must be an image name, not an option. An NVIDIA GPU is given as `--gpus all`, which needs the NVIDIA container toolkit on the host (on Podman, its CDI spec from `nvidia-ctk cdi generate`); without it the start fails. |
| `OLIVARES_ONBOARDING_CONFIG` | No | none | Path to the JSON configuration of the onboarding readiness assessor. Read by the Olivares AI Business edition each time `olivares enterprise readiness` runs, not when the engine starts. `{}` selects the standard profile. Unset, or a file that cannot be read or parsed, makes that command report that onboarding readiness is not configured. |
| `OLIVARES_ORCH_CADENCE_INTERVAL` | No | none | How often the orchestration cadence loop runs, as a Go duration. `0` disables it. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_DISPATCH_CONFIG` | No | none | Path to the JSON configuration for orchestration dispatch targets. |
| `OLIVARES_ORCH_WORKFLOW_INTERVAL` | No | `15s` | How often the orchestration workflow loop advances waiting runs, as a Go duration. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_WORKFLOW_MAX` | No | none | Upper bound on concurrently advancing workflow runs. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_WORKFLOW_STEPS_MAX` | No | none | Upper bound on the steps one workflow run may take, which stops a loop from running forever. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_OTA_PUBKEY` | No | none | Public key the engine verifies a downloaded update bundle against. |
| `OLIVARES_OTEL_ENABLED` | No | none | Set to a true value to export traces to the endpoint of `OLIVARES_OTEL_ENDPOINT` (Olivares AI Business). Setting an endpoint turns export on as well. The local traces of Olivares AI Engineer need no setting. |
| `OLIVARES_OTEL_ENDPOINT` | No | none | OTLP endpoint traces are exported to. Falls back to the standard `OTEL_EXPORTER_OTLP_ENDPOINT`. |
| `OLIVARES_OTEL_GENAI_COMPAT` | No | none | Set to a true value to also emit the generative-AI semantic-convention attributes on spans. |
| `OLIVARES_OTEL_INSECURE` | No | none | Set to a true value to export traces over plaintext. Local development only. |
| `OLIVARES_OTEL_PROTOCOL` | No | none | OTLP protocol used for export. Falls back to the standard `OTEL_EXPORTER_OTLP_PROTOCOL`. |
| `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` | No | `[]` | JSON array of exact HTTP(S) origin, baggage key and non-secret control values allowed through the mounted AnthropicHTTPClient; empty denies baggage. Invalid policy reports a bounded reason once at construction and suppresses baggage without blocking inference. |
| `OLIVARES_OTEL_SAMPLE_RATIO` | No | none | Fraction of traces sampled, between 0 and 1. |
| `OLIVARES_OTEL_SERVICE_NAME` | No | none | Service name reported on exported traces. |
| `OLIVARES_PDF_RENDER_TIMEOUT` | No | `30s` | Maximum time one render of a PDF report may take, by Chromium or by the built-in writer, as a positive Go duration with units. Read by the reporting add-on for each render; with a value that is not a positive duration the default is used and the log says so. Raise it on slow hosts where a render does not fit the default. |
| `OLIVARES_PDP_CEDAR_FILE` | No | none | Olivares AI Business edition only. Path to the Cedar policy file, for the `cedar` decision point. |
| `OLIVARES_PDP_ENGINE` | No | none | Olivares AI Business edition only. External policy decision point to add on top of the native engine: `cedar`, `opa` or `none`. Community refuses serving with `cedar`, `opa` or any other engine value; unset, blank or `none` is valid there. |
| `OLIVARES_PDP_OPA_PATH` | No | none | Olivares AI Business edition only. Package and rule of the decision, such as `olivares/allow`: the server then asks the Open Policy Agent endpoint for `/v1/data/olivares/allow`. |
| `OLIVARES_PDP_OPA_TOKEN` | No | none | Olivares AI Business edition only. Bearer token for the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_URL` | No | none | Olivares AI Business edition only. Base URL of the Open Policy Agent endpoint, for the `opa` decision point. |
| `OLIVARES_PG_DIRECT_DSN` | No | none | PostgreSQL direct primary connection string bypassing transaction poolers (such as PgBouncer) for session-locked leader election, migrations, DR coordination, and disposition barriers. Accepts a file:/env: reference; required when OLIVARES_PG_POOL_MODE=transaction. Maintenance and DR commands (dr restore, db directory, pg_dump over AdminDSN) always require direct primary DSNs. |
| `OLIVARES_PG_POOL_MODE` | No | `session` | PostgreSQL connection pooling mode: `session` or `transaction` (PgBouncer transaction pooling with tx-local search_path re-pinning and mandatory OLIVARES_PG_DIRECT_DSN separation). |
| `OLIVARES_PII_TOKENS_CONFIG` | No | none | Path to the JSON configuration of the reversible PII token flow for session MCP tools. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves tool arguments and results untouched; a file that cannot be read or parsed makes the engine refuse every token restore and withhold every session tool result until the file is fixed and the engine is restarted. |
| `OLIVARES_PIV_CONFIG` | No | none | Path to the JSON configuration for Olivares AI Business Identity & Scale smart-card privileged login. Community refuses serving with this setting; data backup remains available. |
| `OLIVARES_PLAIN_HTTP_BEHIND_PROXY` | No | none | Serves plain HTTP on the API and gRPC listeners, for a server behind a reverse proxy that terminates TLS: `true` or `false`. It is `--insecure --insecure-allow-public-bind` as one setting, for a container. The server refuses to start with it unless `OLIVARES_PUBLIC_URL` is the https:// address of the proxy. Nothing on those ports is encrypted, so never publish them. `--insecure`, given with either value, wins over this variable. Read at start-up only, by `serve`. |
| `OLIVARES_PLUGIN` | No | none | Handshake cookie an out-of-process connector plugin must present. Set by the engine when it launches the plugin, not by the operator. |
| `OLIVARES_POLICY_MAX_STALENESS` | No | none | How stale a cached policy decision may be before it is refused, as a Go duration. |
| `OLIVARES_POLICY_SIGNING_KEY` | No | none | Policy bundle signing key, inline. Prefer the file form. |
| `OLIVARES_POLICY_SIGNING_KEY_FILE` | No | none | Path to the policy bundle signing key. |
| `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the policy signing key wrapped by a key management service. |
| `OLIVARES_PQC_POSTURE_CONFIG` | No | none | Path to the JSON configuration of the post-quantum posture assessor. Read by the Olivares AI Business edition each time `olivares enterprise pqc-posture` runs, not when the engine starts. `{}` selects CNSA 2.0 with a 2033 target year. Unset, or a file that cannot be read or parsed, makes that command report that PQC posture is not configured. |
| `OLIVARES_PRIVATE_TEMP_V1` | No | none | Set by the engine on a confined session's child, never by an operator: it carries the child's private temporary directories from its launch to its process init, which removes it before the session's program starts. A value a launch names itself is dropped. |
| `OLIVARES_PUBLIC_URL` | No | none | The address a browser reaches this console at, as scheme://host[:port]. It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of the listen address. The --public-url flag wins over this variable, and passing that flag empty clears it. Read at start-up only: a change takes a restart. Refused values are reported by field and failure class and are never echoed, and support bundles keep this value redacted. |
| `OLIVARES_RATELIMIT_CONFIG` | No | none | Path to the JSON rate-limit policy the engine applies to its own endpoints. Without it, each person of an organization writes up to 20 requests per second (bursts of 40) and reads up to 50 (bursts of 100), and the people of one organization together up to 1000 writes per second (bursts of 2000) and 2500 reads (bursts of 5000); the policy's tiers `default` and `organization` change them. |
| `OLIVARES_RATELIMIT_STORE` | No | none | Where rate-limit counters live, which decides whether limits are per replica or shared. |
| `OLIVARES_RENDER_INSPECTOR_CONFIG` | No | none | Path to the JSON policy file of the inspector for rendered MCP App content. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves that inspection off; a file that cannot be read or parsed makes the inspector deny all rendered content until the file is fixed and the engine is restarted. |
| `OLIVARES_REPORTING_CONFIG` | No | none | Path to the JSON configuration of the reporting add-on. Read by the Olivares AI Business edition. |
| `OLIVARES_REPORTING_SCHEDULE_INTERVAL` | No | none | How often scheduled reports are generated, as a Go duration. |
| `OLIVARES_REPORT_CACHE_DIR` | No | none | No longer used: the server keeps generated reports in memory, for up to an hour. Remove the setting, and delete the report files an earlier version left in the directory. |
| `OLIVARES_REPORT_MAIL_DESTINATION` | No | none | Name of the email destination in the notification file that scheduled reports are mailed through, as the schedule's tenant: the destination's tenants list applies. Read only by the Olivares AI Business edition. Without it, or without a declared console address, a schedule refuses recipients. |
| `OLIVARES_RETENTION_GOVERNOR_CONFIG` | No | none | Path to the JSON configuration of the regulatory retention-floor governor. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts. Unset enforces no retention floor; a file that cannot be read or parsed floors every retention class at 100 years until the file is fixed and the engine is restarted. |
| `OLIVARES_RETENTION_SWEEP_INTERVAL` | No | none | How often the retention sweep deletes data past its retention window, as a Go duration. Read only by the Olivares AI Business edition; Community runs no sweep and ignores it. |
| `OLIVARES_RTBF_DEPTH_CONFIG` | No | none | Path to the JSON configuration of the RTBF crypto-shred coordinator. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts. Unset leaves open-core crypto-shredding unchanged; a file that cannot be read or parsed blocks every shred until the file is fixed and the engine is restarted. |
| `OLIVARES_SAML_ACS_URL` | Yes | none | Assertion consumer service URL of this service provider, where the identity provider posts the assertion. |
| `OLIVARES_SAML_EIDAS_MIN_LOA` | No | none | Minimum eIDAS Level of Assurance URI required on SAML assertions (`http://eidas.europa.eu/LoA/substantial` or `http://eidas.europa.eu/LoA/high`). Unset leaves eIDAS LoA enforcement off. |
| `OLIVARES_SAML_EMAIL_ATTRIBUTE` | No | none | Assertion attribute carrying the user's email. Unset tries the common attribute names. |
| `OLIVARES_SAML_GROUPS_ATTRIBUTE` | No | none | Multi-valued assertion attribute carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_SAML_IDP_METADATA_URL` | No | none | Identity-provider metadata URL, from which the SAML endpoints and certificate are read. |
| `OLIVARES_SAML_IDP_SSO_URL` | No | none | Identity-provider single sign-on URL, for the path where metadata is not fetched. |
| `OLIVARES_SAML_SP_CERT_PEM` | No | none | Service-provider encryption certificate in PEM, published as the encryption key descriptor. |
| `OLIVARES_SAML_SP_ENTITY_ID` | Yes | none | Entity id this engine presents as the SAML service provider. Required when the protocol is `saml`. |
| `OLIVARES_SAML_SP_KEY_PEM` | No | none | Service-provider encryption private key in PEM, which decrypts encrypted assertions. |
| `OLIVARES_SAML_SP_SIGN_CERT_PEM` | No | none | Service-provider signing certificate in PEM, published as the signing key descriptor. |
| `OLIVARES_SAML_SP_SIGN_KEY_PEM` | No | none | Service-provider signing private key in PEM, which signs authentication requests. |
| `OLIVARES_SANDBOX_RUNTIME_CONFIG` | No | none | Path to the JSON configuration of the sandbox runtime that isolates agent execution. |
| `OLIVARES_SECRETREF_AWS_REGION` | No | none | Region used for AWS Secrets Manager references. Falls back to `AWS_REGION` and `AWS_DEFAULT_REGION`. |
| `OLIVARES_SECRETREF_AZURE_API_VERSION` | No | none | Azure Key Vault API version requested. |
| `OLIVARES_SECRETREF_AZURE_TOKEN` | No | none | Token used against Azure Key Vault. |
| `OLIVARES_SECRETREF_AZURE_TOKEN_FILE` | No | none | Path to the file holding the token used against Azure Key Vault for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_AZURE_VAULT_URL` | No | none | Default Azure Key Vault URL for references that do not name one. |
| `OLIVARES_SECRETREF_GCP_ENDPOINT` | No | none | Endpoint override for Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_PROJECT` | No | none | Default Google Cloud project for Secret Manager references that do not name one. |
| `OLIVARES_SECRETREF_GCP_TOKEN` | No | none | Token used against Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_TOKEN_FILE` | No | none | Path to the file holding the token used against Google Secret Manager for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_INFISICAL_ENV` | No | none | Default Infisical environment for references that do not name one. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN` | No | none | Token used against Infisical. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN_FILE` | No | none | Path to the file holding the token used against Infisical for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_INFISICAL_URL` | No | none | Base URL of the Infisical server secret references resolve against. |
| `OLIVARES_SECRETREF_INFISICAL_WORKSPACE_ID` | No | none | Default Infisical workspace for references that do not name one. |
| `OLIVARES_SECRETREF_K8S_APISERVER` | No | none | Kubernetes API server secret references resolve against. |
| `OLIVARES_SECRETREF_K8S_CA_FILE` | No | none | Path to the certificate authority bundle used to verify the Kubernetes API. |
| `OLIVARES_SECRETREF_K8S_TOKEN_FILE` | No | none | Path to the service-account token file used against the Kubernetes API. |
| `OLIVARES_SECRETREF_VAULT_ADDR` | No | none | Address of the HashiCorp Vault server secret references resolve against. Falls back to `VAULT_ADDR`. |
| `OLIVARES_SECRETREF_VAULT_NAMESPACE` | No | none | Vault namespace secret references resolve in. Falls back to `VAULT_NAMESPACE`. |
| `OLIVARES_SECRETREF_VAULT_TOKEN` | No | none | Token used against HashiCorp Vault. |
| `OLIVARES_SECRETREF_VAULT_TOKEN_FILE` | No | none | Path to the file holding the token used against HashiCorp Vault for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRET_STORE_KEY` | No | none | Key that encrypts operator secrets held in the store. |
| `OLIVARES_SERVERTOOL_EGRESS_CONFIG` | No | none | Path to the JSON grants file of the egress gate for provider server tools (web search, web fetch, code execution) in the inline proxy. Read only by the Olivares AI Business edition (AI Runtime Security). Unset keeps those tools observe-only; a file that cannot be read or parsed denies every recognized egress server tool until the file is fixed and the engine is restarted. |
| `OLIVARES_SERVER_URL` | No | none | Base URL of the engine the CLI talks to, when `--server` is not given. |
| `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN` | No | none | Listen address of the agent enrollment endpoint, as `host:port`: the server-only TLS endpoint where a node agent enrolls with a one-use token before it holds a certificate. Read at startup. Set it together with `OLIVARES_SESSIONS_AGENT_LINK_LISTEN`: one without the other stops the start. With neither set, Olivares AI Business listens on `:7444` on every interface, and Olivares AI Engineer on loopback for this server's own node. A Community binary has no such listener and refuses to serve while it is set. |
| `OLIVARES_SESSIONS_AGENT_LINK_LISTEN` | No | none | Listen address of the agent link, as `host:port`: the mutual-TLS endpoint that enrolled node agents dial. Read at startup. Set it together with `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN`: one without the other stops the start. With neither set, Olivares AI Business listens on `:7443` on every interface, and Olivares AI Engineer on loopback for this server's own node. A Community binary has no such listener and refuses to serve while it is set. |
| `OLIVARES_SESSIONS_MANAGED_STOP_ADMISSION_TIMEOUT` | No | `10s` | Maximum time to admit a managed Stop request, as a positive Go duration with units. Read at startup; invalid or nonpositive values prevent startup. This does not bound process teardown. |
| `OLIVARES_SESSIONS_SFTP_LISTEN` | No | none | Address (`host:port`) on which the engine accepts SFTP and SCP to a folder. Unset, nothing listens and the console shows no Connect card. It needs the operating system's `sftp-server` (on Debian and Ubuntu the `openssh-sftp-server` package, which the Olivares package only suggests: install it with `sudo apt install --no-install-recommends openssh-sftp-server` so that it brings no SSH server; on the rpm family the `openssh-server` package, which you install yourself and which the Olivares package does not pull in) and Landlock; without them it stays off and says why in the log. With SELinux enforcing, choose a port that no other service has in `semanage port -l` and label it once before you restart; the SELinux guide and the server's log give the command that checks the port and labels it. |
| `OLIVARES_SESSION_BUDGET_AVAILABILITY` | No | none | Whether session budget enforcement is required, and what happens when the budget service cannot answer. |
| `OLIVARES_SESSION_CONFINEMENT` | No | `auto` | Whether session launches require full process and filesystem confinement (`required`) even on a single-person server, refusing to start when a private PID and mount namespace cannot be built instead of falling back to the host process view. `auto` (or unset) uses a private process view wherever available and allows the single-person fallback only where a host cannot mount a private `/proc`. |
| `OLIVARES_SESSION_CONTAINER_IMAGE` | No | `localhost/olivares-session:latest` | Image that container sessions (`isolation=container`) run in. It must hold what the tool shells out to, such as git and a shell, and run the host's tool program, which is mounted into it read-only. |
| `OLIVARES_SESSION_CONTAINER_RUNTIME` | No | `auto` | Container runtime for `isolation=container` and for `olivares tool start ollama --container`: `auto` uses podman, then docker, whichever is installed; `podman` or `docker` pins one; `off` turns both off. Read at engine start. |
| `OLIVARES_SESSION_CONTEXT_AVAILABILITY` | No | none | Whether session context governance is required, and what happens when the context service cannot answer. |
| `OLIVARES_SESSION_KILLSWITCH_SWEEP` | No | `15s` | How often an active session is re-checked against the kill switch, as a Go duration. `0` leaves only the check at launch. |
| `OLIVARES_SESSION_MAX_PER_USER` | No | `0` | Most sessions one person may have running at once; the next launch is refused with a 429 and one sentence. `0` sets no cap. Resuming a session counts as a launch. |
| `OLIVARES_SESSION_MEMORY_MAX` | No | `50%` | Memory ceiling of each session, as systemd's `MemoryMax=` takes it: `8G`, `50%` of the host's memory, or `infinity`. A session that passes it, swap included, is killed alone while the engine and the other sessions keep running. It needs a user manager for the engine's user (the deb and rpm packages enable one for `olivares`, and a user service installed with `--user` asks for one; elsewhere `sudo loginctl enable-linger <user>`) and a session confined by Landlock with a mount namespace of its own. The engine checks when it starts: a host that cannot give either starts sessions without the ceilings and says why, in the engine's log, on each session, in the console's security posture and in `olivares doctor` (session-ceilings), with the step that gives them. |
| `OLIVARES_SESSION_PEP_TOKEN_FILE` | No | none | Path to the file holding the token the session enforcement point requires. |
| `OLIVARES_SESSION_PEP_URL` | No | none | Base URL of the policy enforcement point a governed agent session calls before acting. |
| `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN` | No | none | Pinned official Antigravity ACP (`agy_acp_server.par`) executable the session runtime may operate; unset, the Antigravity ACP build installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_BASE_URL` | No | none | Base URL the launched session runtime calls back to. |
| `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN` | No | `claude` | Executable the session runtime launches. |
| `OLIVARES_SESSION_RUNTIME_CODEX_BIN` | No | none | Explicit override selecting the official Codex executable instead of the newest verified managed install or `codex` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_CURSOR_BIN` | No | none | Pinned official Cursor CLI (`agent`) executable the session runtime may operate; unset, the Cursor CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GEMINI_BIN` | No | none | Pinned official Gemini CLI executable the session runtime may operate; unset, the Gemini CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GROK_BIN` | No | none | Explicit override selecting the official Grok executable instead of the newest verified managed install or `grok` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` | No | none | Explicit override selecting the official OpenCode executable instead of the newest verified managed install or `opencode` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` | No | none | Path to the file holding the session runtime's credential, refreshed by rotation. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_TTL` | No | `15m` | Lifetime of a minted session runtime credential, as a Go duration. |
| `OLIVARES_SESSION_RUNTIME_WIF` | No | none | Whether the session runtime takes its credential from workload identity federation instead of a token file. |
| `OLIVARES_SESSION_RUNTIME_WIF_RULE` | No | none | Which federation rule the session runtime exchanges its workload identity under. |
| `OLIVARES_SESSION_STARTS_AT_ONCE` | No | `0` | How many session tools may be launched, and how many may initialize, at the same moment on this server. Starts beyond it wait in a queue, and a waiting session shows its place among the waiting sessions of the same person, in the console and in `olivares session show`. A person with no other session starting waits only for a place to launch, never for another person's tool to initialize, and a Claude Code session holds its place only while it is launched. Every other tool initializes once at a time in each tool home, whatever this says. `0` or unset lets the host decide: one per processor, at most one per GiB of memory, at least one. Read at engine start. |
| `OLIVARES_SESSION_TASKS_MAX` | No | `16384` | Most processes and threads one session may have, as systemd's `TasksMax=` takes it. Past it the session cannot fork. Applied through the same scope as `OLIVARES_SESSION_MEMORY_MAX`, on the same conditions; too small a value shows as "Failed to fork". |
| `OLIVARES_SESSION_TMP_MAX` | No | `1G` | Most that each of a session's and a terminal's own `/tmp` and `/var/tmp` may hold: a size with `K`, `M`, `G` or `T` (powers of 1024), from `1M`; each may also hold one file or directory per 4 KiB of it. Every confined session, terminal and tool command has a `/tmp` and a `/var/tmp` of its own, in memory, that no other session or terminal sees, its person's included, and that goes with it: a session's AI tool and its terminal each have their own, and share the session's folder and the person's `$TMPDIR`. A write past the limit fails in that session alone with "No space left on device", and what it holds counts toward `OLIVARES_SESSION_MEMORY_MAX`. A session in a container gets the same size limit (its number of files is the container runtime's default). On a host that cannot give a session a view of only its own processes, `/tmp` and `/var/tmp` stay the server's and are not writable, and the session's confinement says so. Any other value refuses every session launch, naming the setting. Read at each launch. |
| `OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX` | No | `olivares/` | Prefix of the branch a session gets when it is started with a new git worktree; git checks the resulting branch name. |
| `OLIVARES_SESSION_WORKTREE_DIR` | No | none | Directory that holds the git worktrees of sessions started with a new worktree; the default is session-worktrees in the data directory. |
| `OLIVARES_SETUP_TOKEN` | No | none | The one-time setup token of the first page, chosen by whoever installs the server in place of the one it makes and prints in its log: at least 32 random characters, for example from `openssl rand -hex 32`. The server refuses to start with a short or guessable one. Read at start-up only while no account exists, and useless after that. Anyone who administers the container can read it there; `OLIVARES_SETUP_TOKEN_FILE` keeps it in a file. |
| `OLIVARES_SETUP_TOKEN_FILE` | No | none | Path to a file holding the setup token, for a Compose or Kubernetes secret, in place of `OLIVARES_SETUP_TOKEN`; the server refuses to start with both. |
| `OLIVARES_SIEM_FORWARD_INTERVAL` | No | none | How often signed ledger records are forwarded to the configured SIEM, as a Go duration. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_SOURCES_CONFIG` | No | none | Path to the JSON file that wires real observation sources and identity roster providers before the engine starts. |
| `OLIVARES_SSO_PROTOCOL` | No | none | Single sign-on protocol to wire: `oidc` or `saml`. Unset means no federation, and the endpoints report it rather than half-wiring one. |
| `OLIVARES_SSO_SECRET_KEY` | No | none | Key that encrypts the federation client secret and service-provider private keys at rest. |
| `OLIVARES_TARGET_BINDING_KEY` | No | none | Key that binds an orchestration target to this deployment, inline. Prefer the file form. |
| `OLIVARES_TARGET_BINDING_KEY_FILE` | No | none | Path to the orchestration target binding key. |
| `OLIVARES_TENANT` | No | none | Default tenant for CLI commands, when `--tenant` is not given. |
| `OLIVARES_THREATINTEL_CONFIG` | No | none | Path to the JSON configuration of threat-intelligence ingest. Read by the Olivares AI Business edition. |
| `OLIVARES_THREATINTEL_SIGNING_KEY` | No | none | Signing key for threat-intelligence bundles the engine publishes. |
| `OLIVARES_TOKEN` | No | none | API token the CLI authenticates with, when no token flag such as `--token-file` is given. |
| `OLIVARES_TOOL_MIRROR_DIR` | No | none | Directory containing `tools-index.v1.json` and SHA-256 verified official AI tool archives for offline or air-gapped installation. Defaults to `<data-dir>/airgap/tools` when `OLIVARES_AIRGAP=1` is active. |
| `OLIVARES_TOOL_PIN_CONFIG` | No | none | Path to the optional JSON configuration (`require_pin_approval`) of the MCP tool-pin store, which the Olivares AI Business edition runs whether or not this is set. Read when the engine starts. Unset keeps trust on first use; a file that cannot be read or parsed requires operator approval for unknown tools until the file is fixed and the engine is restarted. |
| `OLIVARES_TOOL_RELEASE_CHECK` | No | none | Turns on the background check of each installed AI tool's newest release, which shows «Update to x» on the AI tools page. Off by default. On (`true` or `1`), a served, writable engine asks each installed tool's vendor release channel every 6 hours, starting at boot; nothing else is sent. Read when the engine starts. |
| `OLIVARES_TOTP_SEED_KEY` | No | none | Base64-encoded 32-byte key that seals TOTP seeds at rest. Set the same key on HA nodes; when unset, the engine creates a private totp-seed.key in its data directory. |
| `OLIVARES_UPDATE_CHANNEL` | No | none | Release channel the update check asks for, such as `stable`. |
| `OLIVARES_UPDATE_ENDPOINT` | No | none | Base URL the update check queries. Unset leaves the update check off. |
| `OLIVARES_UPGRADE_TOKEN` | No | none | Download token `olivares upgrade` presents when fetching a build from a credentialed repository. |
| `OLIVARES_VECTOR_API_KEY` | No | none | API key for the external vector index. |
| `OLIVARES_VECTOR_BACKEND` | No | none | Which vector index backs knowledge search. Unset keeps the in-process index, which is the air-gapped default. |
| `OLIVARES_VECTOR_DIM` | No | none | Vector dimension of the index, which has to match the embeddings model. |
| `OLIVARES_VECTOR_DSN` | No | none | Connection string for the external vector index. |
| `OLIVARES_VECTOR_NAMESPACE` | No | `knowledge_ann` | Table or collection the vector index writes to. |
| `OLIVARES_VECTOR_TIMEOUT` | No | none | Per-request timeout for the vector index, as a Go duration. |
| `OLIVARES_VOICE_CALL_CONFIG` | No | none | Path to the JSON configuration of the inbound voice webhook. |
| `OLIVARES_VOICE_DISPATCH_CONFIG` | No | none | Path to the JSON configuration of outbound voice dispatch. |
| `OLIVARES_WEBAUTHN_ORIGINS` | No | none | Comma-separated origins accepted for WebAuthn ceremonies. |
| `OLIVARES_WEBAUTHN_RPID` | No | none | WebAuthn relying-party id for the privileged-login flow. It has to match the site's registrable domain. |
| `OLIVARES_WEBAUTHN_RP_NAME` | No | none | Display name of the WebAuthn relying party, as shown by the authenticator. |
| `OLIVARES_WIF_BASE_URL` | No | none | Endpoint the workload identity exchange is performed against. |
| `OLIVARES_WIF_REFRESH_SLACK` | No | `60s` | How long before expiry a federated credential is refreshed, as a Go duration. |
| `OLIVARES_WIF_SPIFFE_SOCKET` | No | none | Path to the SPIFFE workload API socket the engine fetches its identity from. |
| `OLIVARES_WIF_TRUST_DOMAIN` | No | none | SPIFFE trust domain accepted for workload identity. |
| `OLIVARES_WORK_OUTBOX_INTERVAL` | No | none | How often the work-kernel outbox is drained, as a Go duration. `0` disables the pump. |
| `OLIVARES_WORK_SESSION_ID` | No | none | Session identity set by the engine in a launched tool; session show, events and peers resolve self or current from it. It does not grant permissions. |
| `OLIVARES_WORK_TOKEN` | No | none | The session's own scoped work credential, injected by the session launcher and read by work commands. Operators must not supply it. Its value is always redacted. |

### Variable families

These prefixes name families whose member variables are built at runtime: the per-provider and per-backend keys the engine composes from a provider name. The concrete members it composes are in the table above.

| Prefix | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_CODEX_HOOK_` | No | none | Family prefix for the Codex hook client and server settings listed above. |
| `OLIVARES_CREDENTIAL_` | No | none | Family prefix for the variables the credential broker sets on a session's child to locate its helpers (the generated ssh configuration, one proxy URL per API credential). The session reads them; the engine does not. OLIVARES_CREDENTIAL_MINTER_CONFIG shares the prefix and is the engine's own input, documented on its own row. Olivares AI Business. |
| `OLIVARES_EMBEDDINGS` | No | none | Family stem for the unprefixed embeddings settings, which configure the OpenAI-compatible provider. |
| `OLIVARES_EMBEDDINGS_` | No | none | Family prefix from which the per-provider embeddings keys are built, by appending the provider name and then the setting. |
| `OLIVARES_GROK_HOOK_` | No | none | Family prefix for the Grok Build hook client and server settings listed above. |
| `OLIVARES_KEY_WRAP` | No | none | Olivares AI Business edition only (Olivares AI Engineer and Olivares AI Community do not include it). Key management backend that wraps signing keys and sealed operator configs: `aws-kms`, `gcp-kms`, `azure-kv`, `vault-transit` (tested against HashiCorp Vault 1.18.5 and OpenBao 2.7.4 Transit with `token` and `approle` auth), or `kmip` (tested against Cosmian KMS 5.30.0 over OASIS KMIP 2.1/2.0 with mutual TLS). Always run `olivares keys status --verify-envelopes` before removing any plaintext signing key. |
| `OLIVARES_KEY_WRAP_` | No | none | Olivares AI Business edition only. Family prefix from which the per-backend key-wrapping keys are built. |
| `OLIVARES_OTEL_` | No | none | Family prefix for the trace export settings listed above. |
| `OLIVARES_SAML_` | No | none | Family prefix for the SAML federation settings listed above. |
| `OLIVARES_SECRETREF_` | No | none | Family of settings for external secret-reference backends, including token-file references. |
| `OLIVARES_SESSION_RUNTIME_` | No | none | Family prefix for the session runtime settings listed above. |
| `OLIVARES_WORK_` | No | none | Family prefix for the per-run values the engine passes into a launched work session, including `OLIVARES_WORK_RUN_REF` (run reference) and `OLIVARES_WORK_SESSION_ID` (session reference). Set by the engine per run, not by the operator. |

<!-- END GENERATED olivares-env-reference -->

## Olivares AI Engineer と Business の設定ファイル

有償エディションの 3 つの機能は、プラットフォーム運用者がサーバー上に書き、環境変数で指定する JSON ファイルを読み取り
ます。イベントの送信先ポリシー（Olivares AI Engineer と Olivares AI Business）と、スマートカードによるサインインおよび
送信する CAEP イベント（Olivares AI Business）です。deb または rpm のインストールでは、変数を
`/etc/olivares/olivares.env` に設定し、ファイルを `olivares` アカウントが読めるようにして（例: `/etc/olivares/` の下、
所有者 `root`、グループ `olivares`、モード `0640`）、サービスを再起動します。エンジンは起動時に各ファイルを読み取りま
す。指定されたファイルが読めない場合、または有効な JSON でない場合は、変数とパスを示すメッセージとともに起動が止まりま
す。エンジンは知らないキーを無視するため、綴りは下の例で確認してください。

### イベントの送信先: `OLIVARES_EVENTING_EGRESS_POLICY`

Webhook（Olivares AI Engineer と Olivares AI Business）と SIEM のサブスクリプション（Olivares AI Business）は、テナン
トが選んだ送信先へイベントを送ります。新規にインストールしたサーバーでは、運用者がこのポリシーを書くまで、そうしたサブ
スクリプションはすべて拒否されます。拒否メッセージは、プラットフォーム運用者が先にイベントの送信先を承認する必要がある
と伝えます。ファイルは送信先を許可します:

```json
{
  "default": {
    "allow": [
      { "host": "siem.example.com", "ports": [{ "low": 443, "high": 443 }] },
      { "host": "*.hooks.example.com" },
      { "cidr": "10.20.0.0/16" }
    ]
  },
  "tenants": {
    "<tenant id>": { "allow": [{ "host": "soc.example.net" }] }
  }
}
```

- `default` は、`tenants` にエントリのないすべてのテナントに適用されます。`tenants` のエントリ（キーはテナント ID）
  は、そのテナントについて既定を置き換えます。既定に追加されるのではありません。`default` も `tenants` もない
  ファイルは拒否されます。テナント ID ではない `tenants` のキーも拒否されます。空の `allow` リストは何も許可しません。
- 各ルールは `host` と `cidr` のどちらか一方だけを設定します。`host` はホスト名です。`example.com` はそのホスト
  だけを許可し、`*.example.com` はそのサブドメインを許可しますが `example.com` 自体は許可しません。`cidr` は、
  アドレスがそのネットワーク内にある送信先を許可します。`ports`（`low`–`high` の範囲のリスト）はルールをそれらの
  ポートに限定します。指定しなければすべてのポートが許可されます。
- 名前がプライベート、ループバック、その他の予約済みアドレスに解決される送信先は、`host` ルールがその名前を許可
  していても拒否されます。自組織のネットワーク上の SIEM に配信するには、そのアドレスを含む `cidr` ルール
  （例: `10.20.0.15/32`）を追加してください。

サーバーを再起動する前にファイルを確認します。`config validate` はサーバーと同じようにファイルを読み、サーバーが拒否するルールを示します。

```sh
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares config validate
```

リリースからインストールしたサーバーでは、ポリシーは最初の起動から強制適用されます。
`sudo olivares eventing egress status --data-dir /var/lib/olivares` は
`mode: enforced (as classified; not yet decided)` と、テナントごとに強制適用でブロックされる記録済み送信先の数を表示し
ます。この判断を確定させ、モードが `policy_optional`（ポリシーがなければすべての送信先を許可するモード）に変わらないよ
うにするには、`/etc/olivares/olivares.env` に設定したパスで次の 2 つのコマンドを実行します。これらのコマンドはそのファ
イルをデータディレクトリのためだけに読むので、`sudo env` でサービスと同じポリシーのパスを渡します:

```sh
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares eventing egress actuate --data-dir /var/lib/olivares --mode enforced --reason "<change reference>" --assert-writers-upgraded
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares eventing egress status --data-dir /var/lib/olivares
```

`--assert-writers-upgraded` は、サブスクリプションを書き込むすべてのサーバーがこのバージョンを実行していることを記録し
ます。`actuate` は `egress destination control is now enforced` と応答し、その後 `status` は
`mode: enforced (committed to enforcement — one-way)` とポリシーファイルを表示します。この判断は取り消せません。
`actuate` をもう一度実行すると `nothing to do` と応答します。コマンドの環境にポリシーのパスがないと、送信先ポリシーが
設定されていないため `actuate` は拒否します。`actuate` はエンジンと同じようにストアを開き、メモリ 4 GiB のサーバーで 2〜6 分かかり
ました。`status` はエンジンを起動せずにストアを直接読み取り、数秒で応答します。サービスは動き続け、再起動は不要です。

### スマートカードによるサインイン: `OLIVARES_PIV_CONFIG`

PIV または CAC スマートカードは、セキュリティキーと同じように、カードのクライアント証明書でサインイン済みの
ユーザーのセッションを特権保証レベルへ引き上げます。ファイルは、カードを発行する認証局を指定し、証明書の
サブジェクトにラベルを付けます:

```json
{
  "client_ca_file": "/etc/olivares/piv-ca.pem",
  "cert_role_map": [
    { "subject_regexp": "^CN=[^,]+,OU=Platform Operators,O=Example$", "role": "platform-operator" }
  ],
  "allow_ocsp_unknown": false
}
```

- `client_ca_file` は必須です。少なくとも 1 つの CA 証明書を含み、`olivares` アカウントが読める PEM ファイルです。
  ない場合は `is missing client_ca_file` で起動が止まります。読めないファイルや証明書を含まないファイルでも起動は
  止まり、メッセージはそのファイルを示します。
- `cert_role_map` の各エントリには、`CN=…,OU=…,O=…` の形の証明書サブジェクトと照合される Go の正規表現
  `subject_regexp` と、`role` が必要です。最初に一致したエントリが、カードの状態が報告するラベルになります。
  ラベルは何の権限も与えません。その人ができることは、組織内のロールで決まります。無効な正規表現のエントリや
  ロールのないエントリがあると起動は止まります。
- `allow_ocsp_unknown: true` は、OCSP レスポンダーに到達できないときにカードを通します。ラボ以外では `false` の
  ままにしてください。

このファイルがあると、HTTPS リスナーはブラウザーに任意のクライアント証明書を求めます。TLS が必要なため、
`--insecure` で起動したサーバーにはスマートカードの経路はありません。サービスの起動が続けて何度も失敗すると、
systemd は再試行をやめます（`Start request repeated too quickly`）。次の `sudo systemctl restart olivares` の前に
`sudo systemctl reset-failed olivares` を実行してください。

### 送信する CAEP イベント: `OLIVARES_CAEP_TRANSMITTER_CONFIG`

CAEP トランスミッターは、エージェントのリスクに関する Security Event Token（サーキットブレーカーによるエージェントの
一時停止、エージェントセッションの失効）に署名し、Shared Signals のレシーバーへ送信します（RFC 8935）。システム管理者は、
コンソールの **AI Runtime Security** で、値の代わりに保存済みシークレットの名前を使って設定できます。この変数は
その設定より優先されます。変数にはファイルへのパス、または JSON そのものを指定します:

```json
{
  "issuer": "https://olivares.example.com",
  "private_key_b64": "<base64 of a 32-byte Ed25519 seed>",
  "receivers": [
    {
      "url": "https://ssf.example.com/events",
      "audience": "https://ssf.example.com",
      "auth_header": "Bearer <token>"
    }
  ]
}
```

- `receivers` がない場合、トランスミッターは無効のままで、エンジンは `caep-tx: no receivers configured` を
  ログに記録します。空のオブジェクト `{}` も有効で、同じ結果になります。
- `issuer` の既定値は `urn:olivares:caep-transmitter` です。
- `audience` は、そのレシーバー向けイベントの `aud` です。既定値は `url` です。
- `private_key_b64` がない場合、エンジンは起動のたびに作る鍵で署名し、その公開鍵をログに記録します。レシーバーは
  再起動のたびに新しい鍵を登録し直す必要があるため、固定のシードを設定してください。標準 base64 で 32 バイトで
  ないシードでは、トランスミッターは無効のままとなり、ログに警告が出ます。
- このファイルは秘密を含みます。`0640`、`root:olivares` に保ってください。

プリセットに含まれる場合、`olivares enterprise enable` はこれらのキーを持つスマートカードと CAEP のファイルの
テンプレートを用意します。有効になる前に値を記入してください。

## ストア選択

エンジンは `--engine` からストアエンジンを選択します。

| エンジン | 使うべき場面 | 備考 |
| --- | --- | --- |
| `sqlite`（デフォルト） | 単一バイナリ、単一ノード、エアギャップ環境のインストール。 | 純 Go の組み込みストア。外部依存ゼロ。`--dsn` がない場合、ストアファイルはデータディレクトリに置かれます。 |
| `postgres` | マルチテナントおよびスケールアウトのデプロイメント。 | 行レベルセキュリティのテナント分離を追加します。最小権限のアプリケーションロールが必要です。 |

SQLite はデフォルトであり、外部サービスを必要としません。`postgres` を選ぶと、テナントを分離する行レベルセキュリティの最後の砦をオプトインします：エンジンは、Postgres スーパーユーザーまたは `BYPASSRLS` ロールに対しては、そのガードが明示的にオーバーライドされない限り **起動を拒否** します。なぜなら、そのようなロールはテナント分離の最後の砦を無効化してしまうからです。Compose の Postgres オーバーレイは初回 init 時に最小権限のアプリケーションロールをプロビジョニングするため、この最後の砦は本物です。

:::tip[デフォルトのストアは意図的に退屈である]
SQLite はここでおもちゃのデフォルトではありません。それは単一ノードトポロジのためのエアギャップ対応・依存ゼロのストアであり、ワンコマンドの Docker Compose デプロイメントが実行するストアです。マルチテナント分離や水平スケールが必要になったとき、それより前ではなく、そのとき Postgres に移行してください。[セルフホスティング](/ja/how-to/self-hosting/) と [アーキテクチャ概要](/ja/explanation/architecture/overview/) を参照してください。
:::

## 監査チェックポイント間隔

監査台帳（audit ledger）は追記専用、ハッシュチェーン化（hash-chained）されており、Ed25519 署名されたチェックポイントによって固定されます。`--checkpoint-interval` は、すべてのテナントチェーンにわたって署名済みチェックポイントが書き込まれる頻度を制御します（デフォルト `1h`、`0` でチェックポイント作成を無効化）。ストアが閉じる前に最終シャットダウンチェックポイントが書き込まれるため、チェーンは間隔のときだけでなくクリーンシャットダウン時にも固定されます。エンジンは初期セットアップの完了時と起動のたびにもチェックポイントを書き込むため、新しいサーバーは最初のエントリから証明されます。署名済みエクスポートと転送のパスは 監査を Splunk に転送する (Olivares AI Business) でカバーされています。

## セキュアなデフォルト

これらは、`serve` を超える設定がない状態で有効になる姿勢です。これらは製品のデフォルトのセキュリティスタンスであり、オプションの堅牢化ではありません。

| 領域 | デフォルト | 意味するところ |
| --- | --- | --- |
| 認証情報 | 出荷なし | デフォルトのユーザー名やパスワードは存在しません。ユーザーのいない初回起動時、エンジンは単回使用のセットアップトークンを発行し、それを標準出力のみに出力します — ログには決して出力しません。 |
| 初回起動セットアップ | ワンタイムトークン | 管理者はそのトークンで最初のユーザーを作成し、その後ログインします。トークンは一度だけ表示され、単回使用です。 |
| トランスポート | TLS オン | HTTP と gRPC はデフォルトで TLS 越しに提供されます。何も供給されない場合は自己署名証明書がデータディレクトリに生成され、その証明書フィンガープリントと `--pin-sha256` の値の両方がログに記録されます。 |
| バインドアドレス | すべてのインターフェース | `--listen` と `--grpc-listen` はデフォルトで `:8443` と `:8444` です。エンジンを自ホストだけに制限するには、意図的に `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` を渡します。 |
| 平文モード | オフ | `--insecure` が平文を提供する唯一の方法であり、gRPC のパスは劣化するのではなく fail closed します。ローカルホスト開発専用に意図されています。 |
| デモシード | オフ | `--seed-demo` はデフォルトでオフであり、公開パスワードのデモ管理者を発行するため、いかなる非 loopback バインドも拒否します。 |
| テレメトリのホームコール | オフ | エンジンはホームに電話をかけません。ベンダーへのテレメトリチャネルは存在せず、稼働の副作用として何かが送信されることもありません。アウトバウンド接続は、あなたが設定したソースに対して、実行したときの `olivares upgrade` に対して、および Engineer または Business ライセンスでアクティベートしたサーバーのライセンスリースに対して存在します（`olivares upgrade` は `--endpoint` や `--bundle` で他を指さない限り更新チャネルに接続します）。これが、egress ゼロでの [エアギャップインストール](/ja/how-to/air-gap-install/) を可能にするものです。 |

:::caution[デフォルトで到達可能、意図して制限]
デフォルトのバインドはすべてのインターフェースで接続を受け付けます。これはサーバーであり、守っているのは TLS 有効、デフォルト認証情報なし、単回使用のセットアップトークンです。制限するほうが意図的なオペレータの決定です — バイナリなら `--listen 127.0.0.1:8443`、Compose スタックなら `OLIVARES_BIND=127.0.0.1`。非 loopback バインドを `--insecure` と組み合わせてはいけません。エンジンはその組み合わせを拒否します。
:::

### 初回起動、実際には

新規インストールでは、エンジンはワンタイムのセットアップトークンを含む `FIRST-BOOT SETUP` ブロックを標準出力に出力します。管理者はそれを使って最初のユーザーを作成し、その後認証します。Docker Compose の下では、トークンはコンテナログから読み取られます：

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
# then open https://localhost:8443 (self-signed TLS by default)
```

セットアップエンドポイントとログインエンドポイントは製品の OpenAPI 契約の一部です。[API リファレンス](/reference/api/) を参照してください。それらの背後にある不透明（opaque）なセッションおよび API キートークンモデルは、[セキュリティモデル](/ja/explanation/security/security-model/) で説明されています。

## このページがカバーしないこと

これは検証済みの共通設定サーフェスです。マルチノードおよび相互 TLS トポロジのためのすべての高度なフラグを列挙するものでは **ありません** — それらは、[アーキテクチャ概要](/ja/explanation/architecture/overview/) で説明され [CLI リファレンス](/ja/reference/cli/) に完全に列挙される、分散およびエアギャップのデプロイメントに属します。設定が設計段階またはトポロジ固有のものである場合、それは安定したつまみとしてここに提示されるのではなく、そちらで文書化されます。

製品が観測する範囲の境界と、カバレッジがどこでティア分けされるかについては、[限界](/ja/start/honesty-and-limits/) を読んでください。
