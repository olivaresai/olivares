---
title: "モジュール XIX: 自前の API と manage-as-code サーフェス"
description: >-
  エンジンの基盤となるサーフェス: あらゆるサーバーアクションを一つの REST/gRPC API で、
  加えてサーバー自体を宣言しバージョン管理する Terraform プロバイダー（Olivares AI Business）。API 契約とは何か、
  プロバイダーが何を管理するか、そして各々の限界。
---

> REST API は Olivares AI Community でも利用できます。Terraform プロバイダーは Olivares AI Business のデプロイ用成果物です。ソースとリリースパッケージは Olivares AI Business チャネルで提供されます。


モジュール XIX はエンジンに後付けされた機能ではありません。それはエンジンのサーフェスそのもの**で
ある**。他のすべてのモジュールは同じファーストパーティ API を通じて外界に到達し、Web UI は並行する
別物ではなく、まさにその契約の上のプレゼンテーションレイヤーです。本ページは、そのサーフェスが
現在何を公開し、サーバーをコードとしてどう管理するか、その実際の境界と共にリファレンス
します。

## API 契約

エンジンは `/v1` 配下で一つの REST API を話し（chi ルーター、堅牢化された `http.Server`）、
その**焦点を絞った凍結された gRPC ミラー**を話します（`olivares.api.v1`: サーバー情報、エージェントの
読み取り／作成、監査検証、加えて標準のヘルスサービス）。gRPC は意図的なサブセットであって完全な
パリティではありません。新しいエンドポイントはまず REST に着地します。両方のケーブルは**同じ**
`authenticate → resolve-tenant → authorize` チェーンを実行し、エラーを同一にマッピングするため、
not-found はどちらのワイヤー上でもクロステナントのリソースと区別がつきません。

REST サーフェスは、製品が作成したスキーマから直接 [API リファレンス](/reference/api/) で
レンダリングされる **OpenAPI 3.1 契約**として公開されます。そのドキュメントが安定コアサーフェスの
記録上の契約です。モジュールルートは別の **beta** ドキュメントとして
[module-route リファレンス](/reference/api-beta/) で公開されます（以下の限界を参照）。
同じ機能はターミナルからも駆動できます（[CLI リファレンス](/ja/reference/cli/)
を参照）。なぜなら CLI はエンジンであって、その上のラッパーではないからです。

## 認証とワイヤー

認証は **JWT ではなく不透明なサーバーサイドベアラートークン**です。
トークンは用途別にプレフィックス
されます（セッション対 API キー）; サーバーは公開セレクターとシークレットの SHA-256 のみを
永続化し、シークレットを定数時間で比較します。manage-as-code ワークフローにとって重要な帰結:
トークンは**即座に失効可能**で、**クレームやシークレットを運ばず**、暗号パースの攻撃サーフェスを
追加しません。API トークンは `(tenant, role)` にバインドされるか、バインドされないシステムレベルの
資格情報です; テナントヘッダーがバインドされたトークンと食い違うリクエストは拒否され、決して
サイレントに拡大されません。

## manage-as-code: Terraform プロバイダー

`terraform-provider-olivares` プロバイダーは**独立した Go モジュール**であり純粋な REST
クライアントです。エンジンコアやコネクター SDK を決してインポートせず、大きなプロバイダーの依存
ツリーをコアのサプライチェーンの外に保ちます。エンドポイント、機密の API トークン、オプションの
テナントで設定され、意図的に小さく宣言されたオブジェクトのセットを管理します:

| 種別 | 名前 | 管理対象 |
|---|---|---|
| resource | `olivares_agent` | エージェントのカタログ定義（完全な CRUD + インポート） |
| resource | `olivares_policy` | ガバナンスポリシー宣言 |
| resource | `olivares_agent_identity_binding` | エージェントの非人間アイデンティティへのバインディング |
| resource | `olivares_deployment` | デプロイメント**定義**（望ましい状態、宣言的） |
| resource | `olivares_budget` / `olivares_notification_route` | 支出の予算; 通知ルート |
| resource | `olivares_model_access` / `olivares_model_group` | モデルを許可または拒否するルール; 名前付きのモデルグループ |
| resource | `olivares_capability_config` | MCP サーバーへの接続 |
| resource | `olivares_rbac_grant` / `olivares_workspace` | ユーザー、グループ、サービスアカウントのロール; ワークスペース |
| data source | `olivares_policies` / `olivares_identities` | ガバナンス下のロスターの読み取り専用ビュー |
| data source | `olivares_access_edges` | R/RW アクセスマップと permitted-vs-observed ドリフト |
| data source | `olivares_deployment` / `olivares_server_info` | デプロイメント定義; エンジンメタデータ |
| data source | `olivares_budgets` / `olivares_inventory` | 支出の予算; 調整済みインベントリ |

これらがプロバイダーが提供する**唯一の**リソースとデータソースです。`olivares_deployment` の宣言は
望ましい状態をサーバーに記録します。インフラに**触れません**; apply パスは
モジュール VII (Olivares AI Business) に属し、デナイクローズドなシームです。

:::caution[限界]
- **`olivares_deployment` は宣言する; デプロイしない。** このリソースはモジュール VII のルートを
  通じてデプロイメント*定義*を書き込みます。実際のインフラに対するライブな `apply`/`retire` は、
  Olivares AI Business の機能（Olivares AI Community は `501` を返す）であり、オペレーターがエグゼキューターをプロビジョニングするまで **`503` を返すデナイクローズドなシーム**
  です。HCL でデプロイメントを宣言しても、あなたの estate を変更することは決してありません。
- **安定 OpenAPI はワイヤーの全体ではない。** 安定コアサーフェスは公開された
  契約（`/openapi.json`）にあります。モジュールルート（例えばアクセスマップとドリフトの読み取り、
  プロバイダーが使うガバナンスおよびデプロイメントのルート）は、別の **beta**
  ドキュメント（`/openapi.beta.json`、
  [module-route リファレンス](/reference/api-beta/)）として公開されます。それらのフィールドレベルの形は、
  安定スキーマではなく製品の型付きインターフェースの中に存在します。
- **gRPC は凍結されたサブセットであって、完全な API ではない。** ファーストパーティの自動化のために
  いくつかの読み取り／作成と監査の操作をミラーします; REST に存在するからといってエンドポイントが
  gRPC に存在すると仮定しないでください。
- **プロバイダーのサーフェスは意図的に小さい。** 4 つのリソースと 5 つのデータソースであり、IaC として
  API 全体ではありません。そのセットの外にあるものは、現在 HCL で宣言されるのではなく REST/CLI で
  管理されます。
- **ライセンスが Engineer と Business を有効にする。** REST API はすべてのエディションで利用できます。機能が必要とするエディション未満では、そのルートはコード `edition_required` とエディション名を添えて `403` を返します。保存済みのデータは、モジュールのページが示す範囲で読み取れます。
:::

## デフォルトで安全

提供エンジンはデフォルトで安全です: TLS はオン（何も供給されなければ初回ブート時に自己署名証明書が
生成される）、バインドはデフォルトで localhost、ローカルでのリッスンは認可の**免除ではありません**。
新規インストールには資格情報がありません。ワンタイムのセットアップトークンを stdout にミントし、
最初の管理者が作成されるまですべての保護されたエンドポイントを拒否します。監査は追記専用で
ハッシュチェーン化されており、Ed25519 で署名されたチェックポイントが、チェックポイント以前の
履歴の書き換えを暗号学的に検知可能にします。

## イベンティングプラットフォーム（モジュール XIX のアウトバウンド側）

イベンティングプラットフォームが出荷されて以来（`modules/eventing`）、モジュール XIX のサーフェスは
**テナントのセルフサービス・イベントサブスクリプション**も含みます: バスイベントのカタログ
（`edge.observed`、`cost.sampled`、`finding.reported`、`audit.recorded`、…）に対する型付き
サブスクリプションで、**永続的な at-least-once デリバリー**（バックオフ付きリトライ、デッド
レターキュー、カーソルからのリプレイ）を、HMAC 署名された webhook または
SIEM シンク (Olivares AI Business) へ提供します。Webhook サブスクリプションは Olivares AI Engineer の一部です。通知モジュール（XV、Olivares AI Engineer）は依然としてオペレーターがプロビジョニングした宛先への アラート*ルーター*です; イベンティングはインテグレーター向けのプラットフォームです。 付随する読み取り専用の**ポスチャーエクスポート**（`modules/posture-export`、Olivares AI Business）は、外部のガバナンスツールが製品のグラウンドトゥルースのポスチャー（アクセスグラフ、ドリフト、インベントリー、
ファインディング）を ref/ハッシュ/リレーションのみとしてポーリングできるようにし、エクスポート
自体が監査されます。

## 関連

- [API リファレンス](/reference/api/): コアサーフェスのレンダリングされた OpenAPI 3.1 契約。
- [API 安定性ポリシー](/ja/reference/api-stability/): このサーフェスのバージョン管理、非推奨／サンセット
  のシグナリング、サポート期間。
- [クライアント SDK を使う](/ja/how-to/use-the-client-sdks/): ファーストパーティの
  Go/Python/TypeScript クライアント。
- [CLI リファレンス](/ja/reference/cli/): `olivares` バイナリからの同じ機能。
- サーバーをコードとして管理する (Olivares AI Business): Terraform プロバイダーガイド。
- モジュール VII: デプロイメント (Olivares AI Business): `olivares_deployment` が
  作用する場所（Olivares AI Business。`503` シーム）。
- [モジュールカタログ](/ja/reference/modules/overview/): Govern/Observe 対 Actuate の区分。
- [限界](/ja/start/honesty-and-limits/): 現在何が作用し何が作用しないか。
- [アーキテクチャ概要](/ja/explanation/architecture/overview/): このサーフェスが乗るエンジン
  レイヤー。
