---
title: "読み取り専用 DB ロールと承認ゲートで AI エージェントを統制する"
description: "最小権限の読み取り専用 SQL ロールと Olivares AI の承認ゲート・署名付き監査検証を組み合わせ、安全なスキーマ移行を実現します。"
draft: false
---

AI コーディングエージェントは遅いクエリの調査、スキーマ確認、SQL マイグレーションの作成を数分でこなしますが、本番環境で未レビューの `DROP TABLE`、`TRUNCATE`、またはロックを伴うテーブル変更が一度でも実行されると障害につながります。最も安全な運用パターンは、データベース作業を **最小権限ロールによる読み取り専用調査** と **人間が承認し改ざん検知可能な監査台帳に記録されるマイグレーション実行** の 2 段階に厳格に分離することです。

本プレイブックでは、PostgreSQL のロール分離と Olivares AI のガバナンス機能を Community・Engineer・Business の各エディションで組み合わせる手順を説明します。

:::note[エディション対応]
Olivares AI の全エディション（Community・Engineer・Business）に、OS 隔離セッション、デフォルト拒否の RBAC、重要操作に対する 2 名以上の異なる人間による承認下限を備えた承認エンジン、緊急停止、フックおよび MCP 呼び出しのフェイルクローズ検証、Git 公開承認、密封シークレットストア、ローカル監査台帳検証（`olivares audit verify`）が含まれます。管理対象 MCP サーバー、セッションシークレット、読み取り専用 PostgreSQL コンテンツコネクタ、アクセスマップには **Olivares AI Engineer** が必要です。管理対象データベース接続、カスタム承認ポリシー、外部 Cedar/OPA ポリシーエンジン、オフボックス監査エクスポートには **Olivares AI Business** が必要です。
:::

## アーキテクチャ：調査と変更の厳格な分離

対話型の AI エージェントセッションに本番またはステージング環境への直接の書き込み権限を与えてはいけません。状態の読み取りとスキーマ変更の間に明確な境界を設けます。

| フェーズ | データベース権限 | Olivares AI の統制機能 | エディション |
|---|---|---|---|
| **1. スキーマおよび障害調査** | 読み取り専用 SQL ロール（`SELECT` のみ、`default_transaction_read_only = on`、`statement_timeout` 上限設定） | OS 隔離セッション、密封シークレットストア、フックおよび MCP のフェイルクローズ検証 | Community, Engineer, Business |
| **2. 統制コンテキストとドリフト検知** | 読み取り専用 PostgreSQL コンテンツコネクタ（`olivares.pg-content`）および `pgaudit` によるアクセス観測 | 統制ナレッジ検索、管理対象 MCP サーバー、アクセスマップ（許可済み vs 観測済み） | Engineer, Business |
| **3. マイグレーション作成とレビュー** | エージェントセッション内に書き込み接続を持たせない | マイグレーション SQL ファイルに対する Git 公開承認（`push`、プルリクエスト、マージ） | Community, Engineer, Business |
| **4. マイグレーション実行** | 対話セッション外で保持する専用マイグレーションロール | 計画ハッシュに紐づいた期限付き承認リクエスト、サーバー側での職務分掌、重要操作の 2 名承認下限 | Community（固定下限）, Business（カスタム承認ポリシー、管理対象 DB 接続） |
| **5. 変更後の検証** | 読み取り専用の確認クエリ | Ed25519 署名付き監査台帳（`olivares audit verify`）、SIEM プル型エクスポート | Community（ローカル検証）, Business（オフボックス出力） |

## 1. 最小権限の読み取り専用 SQL ロールを作成する

プロンプトの誤りやツール呼び出しの不具合があってもデータを変更できないよう、まずデータベース側で制限を強制します。PostgreSQL で調査専用の読み取りロールを作成し、ロール自体に読み取り専用トランザクションとタイムアウトを固定します。

```sql
-- 対象データベースで管理者として実行します。
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- セッションレベルで誤った書き込みや長時間クエリを防止します。
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- スキーマ権限を明示的に制限し、public への CREATE は付与しません。
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

資格情報を登録する前に、書き込みが拒否されることを確認します。

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL は `default_transaction_read_only` に `on` を返し、`CREATE TEMP TABLE` を `ERROR: cannot execute CREATE TABLE in a read-only transaction` で拒否する必要があります。

アドホック SQL を実行させる代わりに、業務テーブルの行を統制されたナレッジ文書として検索させたい場合は、読み取り専用 PostgreSQL コンテンツコネクタ（`olivares.pg-content`、Olivares AI Engineer）を使用してください。`SELECT` 専用検証、起動時の `READ ONLY` セッション検証、最小権限ロールの 3 層で保護されます。詳細は Postgres を統制されたコンテキストソースとして接続する（Olivares AI Engineer） を参照してください。

## 2. データベース資格情報をトランスクリプトに残さない

接続文字列をプロンプト、共有リポジトリ内の `.env` ファイル、またはシェル履歴に貼り付けてはいけません。

- **Community：** 資格情報はサーバーの密封ストアに保管し、個人用シークレットはプライベートボールトに保存します。Olivares AI が保持するシークレットは、ログ、トランスクリプト、監査台帳、バックアップに平文で出力されません。
- **Engineer：** 読み取り専用資格情報を個人に付与されたセッションシークレットとして登録し、管理者管理の MCP サーバー経由で DB ツールを提供します。シークレットの利用は利用者・セッションとともに監査台帳へ記録され、値自体は記録されません。
- **Business：** 個人・グループ・部署ごとに管理対象データベース接続と管理対象セッション資格情報を構成し、エージェントが生の DB 資格情報を直接受け取らないようにします。

## 3. スキーマ移行を Git と承認ゲート経由に統一する

エージェントがスキーマ変更（インデックス追加、カラム変更、マイグレーションファイル作成など）を必要とする原因を特定した場合も、エージェントのセッションは読み取り専用ロールのまま維持し、2 つの独立したチェックポイントを通過させます。

1. **マイグレーションを Git にコードとして記述する。** エージェントに冪等な SQL マイグレーション（例：`CREATE INDEX CONCURRENTLY` を用いた `migrations/20261215_add_orders_idx.sql`）を作成させ、セッション内で差分を確認します。Olivares AI の Git 公開承認を使い、`push` とプルリクエスト作成に明示的な人間の承認を要求します。
2. **計画ハッシュに紐づいた承認リクエストを作成する。** インフラ変更やマイグレーション実行を行う統制アクションは Olivares AI の承認エンジンを通過します。各リクエストは正確な計画ハッシュに紐づき、フェイルクローズかつ有効期限付きで開始されます。
3. **職務分掌を徹底する。** 承認リクエストを開くコンポーネントは、人間の承認者プールに含まれない専用サービスアカウントで実行します。Olivares AI は職務分掌、同一承認者の重複防止、期限切れ無効化をサーバー側で強制するため、申請者が自身のリクエストを承認したり、システムトークンで承認したり、期限切れリクエストを有効化したりすることはできません。
4. **重要なマイグレーションに 2 名承認下限を適用する。** 全エディションで、重要アクションおよび緊急停止の解除には異なる 2 名の人間による承認が必要です。Olivares AI Business では、カスタム承認ポリシーでリスク段階や変更記録との紐づけを設定したり、制限専用の Cedar/OPA ルール（`OLIVARES_PDP_ENGINE=cedar` または `opa`）を重ねて承認済みメンテナンス時間外の破壊的 DDL を遮断したりできます。

:::caution[マイグレーションロールを調査に流用しない]
`ai_migrator` ロールは対話型エージェントセッションから隔離してください。承認済みのマイグレーションは、承認決定が監査台帳に記録された後に、統制されたデプロイランナーまたは監査対象のオペレーター手順からのみ実行します。
:::

## 4. ドリフト監視と監査台帳の検証

マイグレーション実行後、データベース状態と Olivares AI 監査記録の暗号学的整合性の両方を確認します。

1. **ローカル監査台帳の整合性を検証する（全エディション）。** Olivares AI ホスト上でローカル検証コマンドを実行し、追記専用・ハッシュ連鎖・Ed25519 署名付きの台帳が改ざんされていないことを確認します。

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **最小権限ドリフトを確認する（Olivares AI Engineer および Business）。** PostgreSQL の `pgaudit` ログと Olivares AI アクセスマップを組み合わせ、許可された権限と観測された R/RW アクセスを比較します。調査用 ID に予期しない書き込み試行があれば、緊急停止を発動して資格情報を失効させます。
3. **証跡をオフボックスに保管する（Olivares AI Business）。** `GET /v1/audit/export`（`cef`、`leef`、`syslog`、`otlp`、`ocsf`）で署名付き台帳を SIEM や WORM ストレージへ取り込み、監査人がオフラインで承認チェーンを再検証できるようにします。

## 関連ガイド

- [統制と承認（Human-in-the-Loop）](/ja/how-to/govern-and-approve/)：RBAC ロール、制限専用 Cedar/OPA ポリシー境界、承認エンジンの保証。
- Postgres を統制されたコンテキストソースとして接続する（Olivares AI Engineer）：ACL マッピングと RLS 継承を備えた 3 層の読み取り専用 PostgreSQL 取り込み。
- [デプロイのハードニング](/ja/how-to/security-hardening/)：安全なデフォルト設定、承認用サービスアカウント、オフボックス証跡保管。
