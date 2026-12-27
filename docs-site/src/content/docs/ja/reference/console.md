---
title: コンソールリファレンス — 全画面と必要な権限
description: >-
  Olivares AI コンソールが公開するすべてのルートを、コンソールのエリアごとに
  まとめ、それぞれに必要な RBAC 権限と、製品内ヘルプリンクが開くリファレンスページを
  掲載します。コンソール自身のルート一覧から生成されています。
---

:::note[エディション]
OIDC または SAML プロバイダーによる SSO、SCIM、ディレクトリソース（LDAP、Okta/Entra、エージェント・ワークロード IdP）、管理対象アイデンティティのライフサイクルはアイデンティティインベントリを埋めるもので、Olivares AI Business が必要です。アイデンティティインベントリの閲覧はすべてのエディションで利用できます。Access Map とセキュリティ検出結果は Olivares AI Engineer と Olivares AI Business に含まれます。一般的なソース取り込み、リソースカタログ、ローカルアカウント・ロール・バインディング、ポリシーと承認は Olivares AI Community でも利用できます。有料コンソールパネルと CLI コマンドは表示されず、その公開 API ルートは HTTP `501` を返します。モジュールを有効にしても Olivares AI Business 実装は追加されません。
:::

このページはコンソールの地図です。アプリケーションがマウントする**すべてのルート**を、
選抜でも、誰かが覚えていて文書化したものだけでもなく、principal が開くために必要な
権限と詳細情報の参照先とともに列挙します。

コンソールのナビゲーションは**左サイドバーひとつ**です。サイドバーには**セッション**、**ファイル**、**ツール**、続いて**その他**が並び、その他を開くと下に**概要**、**ルール**、**使用量**、**監査**、**ユーザー**、**セキュリティ**、**運用**が表示されます。設定は一番下にあり、エディションとライセンスは設定のセクションです。その他は最初は閉じていて、その下の場所は、開いているときや待っているものがあるとき（承認待ちがあるルール）は表示されたままです。各画面は 1 つの場所に属し、画面の上のリンク行はその場所のほかの画面を並べます。場所は、権限で少なくとも 1 つの画面を開けるときだけ表示され、Olivares AI Business の画面は Olivares AI Business エディションでだけ表示されます。サイドバーはアイコンだけに折りたたんで、また開けます。狭い画面では、同じサイドバーがメニューボタンからドロワーとして開きます。上部バーには、ページのタイトル、検索（⌘K または Ctrl+K）、通知、アカウントメニューがあります。コマンドパレットは同じ画面を同じ権限で検索します。以前のエリアディレクトリのアドレス（`/areas/…`）は、その画面を今持つ場所を、クエリとフラグメントを保ったまま開きます。

新規インストールでは、最初の作業だけが一覧に表示されます（概要、セッション、AI ツール、
承認、セットアップウィザード、設定）。それ以外の画面はプレビューです。
アドレス、API、CLI はそのまま動作し、ナビゲーション、コマンドパレット、ショートカットには
表示されません。アップグレード前から存在するインストールでは、これまでどおりすべての画面が
表示されます。管理者がモジュールを選択したインストール（次回の起動から）と、デモデータを
使うインストールも同様です。

このページは**生成物**です。一覧は `web/src/features/route-census.json` から取得されます。
これは `registry.route-conservation.test.ts` がビルド済みルーターに対して固定する
append-only な一覧であり、画面が追加、移動、消失すれば、このページも必ず変わります。
各画面の名前と 1 行説明は、コンソールと同じ翻訳カタログから取得した**コンソール自身の
文字列**です。ここで読む内容は製品で目にする内容と同じです。以下の表は、それらの行をエリアごとにまとめ、概要を先頭に、サインイン、
セットアップ、アカウントを最後に置きます。以前の 9 つのエリアディレクトリのアドレスは、機能
レジストリの外にマウントされたルートと同じ表にあり、それぞれ対応する場所へリダイレクトします。

:::note[権限を強制するのはこの表ではなくエンジン]
`必要な権限` 列は、エンジンが返す実効権限に基づき、コンソールがルートを提示する前に
確認する権限を示します。エンジンは、コンソール外からのリクエストも含め、API
リクエストを独立して認可します。項目が表示されることは、そのモジュールが設定済みで
実行準備が整っていることを保証しません。
[ロールと権限](/ja/reference/modules/vi-governance/)を参照してください。
:::

## このページの読み方

- **画面** — 画面の上のリンク行とコマンドパレットで使われる名前。
- **パス** — デプロイしたコンソールの origin 配下の URL。これは公開 contract です。
  ブックマーク、runbook のディープリンク、ドキュメントの相互参照はいずれもこの文字列を
  使います。
- **必要な権限** — RBAC 権限。`any signed-in user` は、すべての認証済み
  principal に開かれたルートを意味します。**no sign-in** は、セッションが存在する前に
  提供されることを意味します。
- **リファレンス** — その画面でコンソール自身のヘルプリンクが開くページ。

以下の見出しは、ルート一覧が画面をまとめるレジストリのエリアです。インフラ、AI、データと
コンテキスト、作業とコミュニケーション、自動化、セキュリティとアイデンティティ、
デリバリー、監督、システムと設定。

<!-- BEGIN GENERATED olivares-console-routes: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

コンソールは **74 ルート**を公開します。以下の表に、必要な権限と、製品内
ヘルプリンクが開くリファレンスページとともに、すべて掲載されています。
Engineer または Business と記された画面は、そのエディションと上位のエディションに含まれます。
Community のコンソールでは、その画面のアドレスを開くと、必要なエディションが示されます。

### 概要

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| 概要 | `/now` | 環境全体の概要と健全性を一覧表示 | any signed-in user | [ドキュメントホーム](/ja/) |

### インフラ

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| 設定済みリソース | `/estate` | 設定した内容と、作業項目を含む各要素の依存関係。 | `tenant:admin` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| 検出されたリソース · **[Engineer](https://olivares.ai/pricing)** | `/inventory` | コネクターが観測したエージェント・MCPサーバー・モデルと、それぞれを最後に確認した時刻。 | `inventory:catalog:read` | reference/modules/i-inventory (Olivares AI Engineer) |
| ワークスペース | `/workspace` | 1 つのワークスペースにスコープされたエージェント、セッション、リソース、アクティビティ | `sessions:workspace:read` | [reference/modules/xx-multi-tenancy](/ja/reference/modules/xx-multi-tenancy/) |

### AI

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| エージェントツール | `/agent-tools` | セッションが使うアカウントを確認します。ツールのインストールとサインインはデプロイ管理者のみです | `sessions:account:read` | [how-to/add-a-provider](/ja/how-to/add-a-provider/) |
| セッションを運用 | `/agentops` | セッションを開始し、Olivares が見つけたものも含めて、それぞれの動きを追います | `sessions:run:read` | [how-to/run-claude-code-with-olivares](/ja/how-to/run-claude-code-with-olivares/) |
| モデル運用 · **[Engineer](https://olivares.ai/pricing)** | `/model-operations` | 所有モデル、admission、デプロイメント | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| モデル · **[Engineer](https://olivares.ai/pricing)** | `/models` | モデル、ルーティング、ガバナンス | `models:catalog:read` | reference/modules/x-models (Olivares AI Engineer) |
| プラットフォーム · **[Engineer](https://olivares.ai/pricing)** | `/platforms` | プロバイダーのプラットフォーム面、コンプライアンスマトリクス、プラットフォーム別モデルライフサイクル。参照情報であり、お使いのサーバーではありません | `models:platforms:read` | reference/modules/x-models (Olivares AI Engineer) |
| プロバイダーアカウント | `/provider-accounts` | 名前付きのプロバイダーアカウントを一覧し、既存のプロバイダープロファイルをアカウントとして採用する | `sessions:account:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| ソースバインディング | `/provider-bindings` | 構成済みソースをプロバイダープロファイルにリンクする | `sessions:profile-binding:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| プロバイダープロファイル | `/provider-profiles` | セッションの起動元となるプロバイダーのホームを登録、管理し、その設定を必要に応じて読み取る | `sessions:profile:write` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| プロバイダー | `/providers` | セッションの起動に使う API キーとエンドポイントを登録し、テスト・交換・失効を行う | `sessions:provider:read` | [how-to/add-a-provider](/ja/how-to/add-a-provider/) |
| レート制限 · **[Engineer](https://olivares.ai/pricing)** | `/rate-limits` | Anthropic のレート制限インベントリ（読み取り専用） | `models:ratelimits:read` | reference/modules/x-models (Olivares AI Engineer) |
| サンドボックス · **[Engineer](https://olivares.ai/pricing)** | `/sandbox` | 隔離されたエージェントのテストとリプレイ | `sandbox:run:read` | reference/modules/xvii-sandbox (Olivares AI Engineer) |
| セッション | `/sessions` | セッションを開始し、Olivares が見つけたものも含めて、それぞれの動きを追います | `sessions:live:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| 音声 · **[Engineer](https://olivares.ai/pricing)** | `/voice` | 音声およびリアルタイムセッション | `voice:session:read` | reference/modules/xvi-voice (Olivares AI Engineer) |
| ワークスペーステンプレート · **[Engineer](https://olivares.ai/pricing)** | `/workspace-templates` | 再利用可能なセッション設定スナップショット: フック、設定、コネクタ、ポリシー。 | `sessions:template:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |

### データとコンテキスト

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| エージェントアーティファクト · **[Engineer](https://olivares.ai/pricing)** | `/agent-artifacts` | スキル、MCP 拡張、指示ファイル：レジストリ、posture、サプライチェーン BOM | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| MCP とスキル · **[Engineer](https://olivares.ai/pricing)** | `/capabilities` | MCP サーバー、スキル、ツールを統制 | `capabilities:catalog:read` | reference/modules/v-capabilities (Olivares AI Engineer) |
| カタログ · **[Business](https://olivares.ai/pricing)** | `/catalog` | キュレーションされ承認されたエージェントと capability | `catalog:entry:read` | reference/modules/xiv-catalog (Olivares AI Business) |
| ナレッジ · **[Engineer](https://olivares.ai/pricing)** | `/knowledge` | ナレッジベース、RAG、データリネージ | `knowledge:kb:read` | reference/modules/viii-knowledge (Olivares AI Engineer) |

### 作業とコミュニケーション

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| コミュニケーション · **[Engineer](https://olivares.ai/pricing)** | `/communications` | 人とセッションの間のメッセージと、それを運ぶチャネル | `sessions:channel:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| チャネル管理 · **[Engineer](https://olivares.ai/pricing)** | `/communications/administration` | チャネルとそのアクセスを管理します。これによってメッセージを読めるようになることはありません | `sessions:channel:admin` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| ハンドオフ · **[Engineer](https://olivares.ai/pricing)** | `/communications/handoffs` | 他の人があなたに引き継ごうとしている作業：内容を読んでから、承諾または拒否します | `sessions:delivery:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| コミュニケーション受信箱 · **[Engineer](https://olivares.ai/pricing)** | `/communications/inbox` | 自分に送られたメッセージ：1 件ずつ開いて確認応答します | `sessions:delivery:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| 新しいチャネル · **[Engineer](https://olivares.ai/pricing)** | `/communications/new` | チャネルを作成し、誰が使えるかを選択 | `sessions:channel:write` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| プロトコルバインディング · **[Engineer](https://olivares.ai/pricing)** | `/communications/protocol-bindings` | エージェントを他のエージェントや MCP サーバーに接続し、各接続が機能しているかを確認 | `sessions:protocol-binding:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| コックピット · **[Engineer](https://olivares.ai/pricing)** | `/sessions/cockpit` | 作業中のセッションを一度に。あなたを待っているものが先頭です | `sessions:run:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| セッションのスケジュール · **[Engineer](https://olivares.ai/pricing)** | `/sessions/schedules` | 所有者に代わって決まった間隔で開始するセッションと、開始が拒否された理由 | `sessions:schedule:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |
| 作業 · **[Engineer](https://olivares.ai/pricing)** | `/work` | 共有作業：項目、依存関係、受け入れ、決定 | `sessions:work:read` | [reference/modules/ii-sessions](/ja/reference/modules/ii-sessions/) |

### 自動化

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| アラート · **[Engineer](https://olivares.ai/pricing)** | `/alerting` | findings を宛先へルーティングし、配信を確認 | `notify:route:read` | reference/modules/xv-notify (Olivares AI Engineer) |
| Webhook とイベント · **[Engineer](https://olivares.ai/pricing)** | `/eventing` | アウトバウンド Webhook サブスクリプション、配信ログ、デッドレターキュー。 | `eventing:subscription:read` | reference/modules/eventing (Olivares AI Engineer) |

### セキュリティとアイデンティティ

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| アクセスマップ · **[Engineer](https://olivares.ai/pricing)** | `/access-map` | 各エージェントが読み書きするもの（R/RW） | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| ポリシーのエクスポート · **[Business](https://olivares.ai/pricing)** | `/agentcore-export` | このテナントのガバナンスルールを Cedar ポリシーとして AWS AgentCore へ投影する計画・確認・適用。計画では何も書き込みません | `governance:agentcore-export:admin` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| 管理ポリシー · **[Engineer](https://olivares.ai/pricing)** | `/claude-policy` | 管理ポリシー、フック、MCP、サンドボックス、policy-as-code | `governance:claude-policy:read` | [how-to/connectors/claude-code-hooks-pep](/ja/how-to/connectors/claude-code-hooks-pep/) |
| エージェントのリスク | `/agent-risk` | 各エージェントに許可された操作、そのリスク、およびそれに関する判断。 | `governance:agent-risk:read` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| アイデンティティ | `/identities` | 各操作の主体となるアイデンティティ、グループ、エージェントの関連付け。手動で管理するか、ディレクトリから取り込みます。 | `governance:identity:read` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| ユーザー | `/identity` | SSO、SCIM、エージェントが使うアイデンティティ | `user:read` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| 推論プロキシ · **[Engineer](https://olivares.ai/pricing)** | `/inference-proxy` | プロキシゲート、エグレス DLP ルール、デバイス承認 | `inferenceproxy:config:read` | reference/modules/inferenceproxy (Olivares AI Engineer) |
| キルスイッチ | `/killswitch` | 緊急停止、2 人体制による復旧、guardian containment | `governance:killswitch:admin` | [how-to/cookbook/kill-switch-drill](/ja/how-to/cookbook/kill-switch-drill/) |
| 権限 | `/permissions` | アイデンティティ、ロール、承認 | `governance:identity:read` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| ルーチンポリシー · **[Engineer](https://olivares.ai/pricing)** | `/routine-policies` | Claude Code ルーチンの頻度下限、同時実行上限、承認要件、cron allowlist。 | `governance:routine:read` | [reference/modules/vi-governance](/ja/reference/modules/vi-governance/) |
| セキュリティ · **[Engineer](https://olivares.ai/pricing)** | `/security` | ガードレール、フォレンジック、異常 | `security:finding:read` | reference/modules/ix-security (Olivares AI Engineer) |

### デリバリー

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| Git 公開 | `/git-publication` | 承認済みの Git ターゲットを通じてコミットのプッシュ、プルリクエストの作成、マージを行う | `gitpublish:target:read` | [reference/modules/gitpublish](/ja/reference/modules/gitpublish/) |

### 監督

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| 導入状況 · **[Business](https://olivares.ai/pricing)** | `/adoption` | 生産性、受け入れ、モデル構成 | `adoption:metrics:read` | reference/modules/claudeadoption (Olivares AI Business) |
| サプライチェーン | `/attestation` | リリースアテステーション：SLSA、SBOM、VEX、Scorecard | `observability:attestation:read` | [how-to/verify-a-release](/ja/how-to/verify-a-release/) |
| 監査台帳 | `/audit` | 改ざん検知可能な証跡台帳 | `audit:read` | reference/modules/ix-security (Olivares AI Engineer) |
| ダッシュボード · **[Business](https://olivares.ai/pricing)** | `/dashboards` | 経営指標とレポート | `tenant:admin` | reference/modules/xxi-executive-dashboards (Olivares AI Business) |
| 評価 · **[Engineer](https://olivares.ai/pricing)** | `/evals` | 品質、評価、リグレッション | `evals:run:read` | reference/modules/xii-evals (Olivares AI Engineer) |
| 健全性と SLA · **[Engineer](https://olivares.ai/pricing)** | `/health` | エージェントと MCP の稼働時間および SLA | `health:status:read` | reference/modules/xxii-health (Olivares AI Engineer) |
| オブザーバビリティ · **[Engineer](https://olivares.ai/pricing)** | `/observability` | 標準別の取り込み健全性とトレースのドリルダウン | `health:status:read` | reference/modules/observability (Olivares AI Engineer) |
| 運用 | `/operations` | ホスト、そのディスク、稼働中のセッションとその使用量を、24 時間、7 日間、30 日間で表示します。 | `health:status:read` | [reference/console](/ja/reference/console/) |
| リーチ · **[Engineer](https://olivares.ai/pricing)** | `/reach` | 各ツールが到達できる接続先と、承認待ちの接続先を確認できます。 | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| 保持期間 · **[Business](https://olivares.ai/pricing)** | `/retention` | 記録クラスごとの保持期間、それを適用するスイープ、封印された証明書 | `compliance:retention:read` | reference/modules/xiii-compliance (Olivares AI Business) |
| 予算 · **[Business](https://olivares.ai/pricing)** | `/stored-budgets` | 保存済みの各上限に対する消費を表示します。予約済みキャパシティは上限にカウントされます。 | `finops:budget:read` | reference/modules/xi-finops (Olivares AI Business) |
| 使用量 · **[Engineer](https://olivares.ai/pricing)** | `/usage` | 選んだ日にセッションが使った量を、各アカウントの 5 時間と週の上限と並べて表示します。 | `sessions:run:read` | [reference/console](/ja/reference/console/) |

### システムと設定

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| API Playground | `/api-playground` | サーバーの API を対話的に探索、テスト | `tenant:admin` | [reference/modules/xix-api-manage-as-code](/ja/reference/modules/xix-api-manage-as-code/) |
| バックアップ | `/backups` | 暗号化されたサーバーバックアップ。作成、スケジュール、ダウンロード、リストア | `system:admin` | [how-to/backup-and-restore](/ja/how-to/backup-and-restore/) |
| 管理 | `/console` | ユーザー、SSO/IdP、ワークスペース、エージェントグループ、ロール、シークレット、コネクター、API キー、このインストールのライセンス | `tenant:admin` | [reference/modules/xx-multi-tenancy](/ja/reference/modules/xx-multi-tenancy/) |
| ソースの差分 · **[Engineer](https://olivares.ai/pricing)** | `/console/sources/diff` | 接続された Git リポジトリのベースリビジョンとヘッドリビジョンをファイルごとに比較します | `system:admin` | [reference/console](/ja/reference/console/) |
| ログ | `/logs` | レベルやモジュールで絞り込み、検索、一時停止ができるエンジンのライブログストリーム。 | `system:admin` | [how-to/troubleshooting](/ja/how-to/troubleshooting/) |
| セットアップウィザード | `/onboarding` | 段階的なデプロイメント設定 | `system:admin` | [start/quickstart](/ja/start/quickstart/) |
| アップデート | `/updates` | このエンジンが実行しているバージョン、チャンネルの最新の署名付きリリース、そしてインストールする操作です | `system:admin` | [how-to/upgrade-and-rollback](/ja/how-to/upgrade-and-rollback/) |
| ボールト | `/vault` | パスワード、メモ、認証コード | `tenant:read` | [reference/console](/ja/reference/console/) |

### ログイン、セットアップ、アカウント

これらは機能レジストリの外側にマウントされます。**no sign-in** と記されたものは
セッションが存在する前に提供されます。そのようなコンソールルートはこれらだけです。

| 画面 | パス | 内容 | 必要な権限 | リファレンス |
|---|---|---|---|---|
| 開始ページ | `/` | 保存した開始ページを開きます。未設定の場合はセッションを開きます。 | any signed-in user | なし |
| 招待を受け入れる | `/accept-invite` | メールで届いた招待リンクの遷移先。事前のセッションなしでパスワードを設定し、ワークスペースへ参加する。 | **no sign-in** | なし |
| 新しいパスワードを設定 | `/choose-password` | 管理者が入力したパスワードを保持したままのセッションが、他の操作より先に自分のパスワードを設定する画面。設定するまでエンジンはそれ以外のリクエストを拒否する。 | **no sign-in** | なし |
| ログイン | `/login` | プロビジョニング済みアカウントのクレデンシャルまたはトークンによるログインページ。 | **no sign-in** | なし |
| デバイスをペアリング | `/pair` | 1 回限りのデバイスペアリングリンクの遷移先です。新しいデバイスは既存のセッションなしでログインします。 | **no sign-in** | なし |
| 設定 | `/settings` | ワークスペースとアカウントの設定 | any signed-in user | なし |
| 初回セットアップ | `/setup` | 新規デプロイメントを利用可能にする 1 回限りのページ。セットアップトークンを消費して最初の owner アカウントを作成する。 | **no sign-in** | なし |
| 公開ステータス | `/status-page` | ログインしていない人向けのコンポーネント健全性。ページを開いている間は自動更新される。 | **no sign-in** | なし |
| このサーバーを信頼 | `/trust` | サーバー自身の認証局を取得し、フィンガープリントを照合して、お使いのシステム向けの手順に従う画面。事前のセッションは不要。 | **no sign-in** | なし |

<!-- END GENERATED olivares-console-routes -->

## このページでは分からないこと

これは地図であって手順書ではありません。どの画面があり、どこにあり、誰が開けるかを
示しますが、タスクの手順は説明しません。タスク別の案内は
[ロール別の経路](/ja/start/paths-by-role/)または
[ハウツーガイド](/ja/how-to/self-hosting/)から始めてください。

バックエンドが operator によってプロビジョニングされるまで deny-closed である画面も、
他と同様にここへ表示されます。ルートは存在し、権限も実在します。どのモジュールが
作動し、どれがゲートされるかは[モジュール概要](/ja/reference/modules/overview/)に、
一般原則は[限界](/ja/start/honesty-and-limits/)に記録されています。エリア
ディレクトリの一覧は、能力や準備状態のライブな読み取りではありません。
