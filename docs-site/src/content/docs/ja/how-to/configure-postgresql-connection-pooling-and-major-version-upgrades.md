---
title: "PostgreSQLコネクションプーリングとメジャーバージョンアップグレードの設定"
description: >-
  OLIVARES_DB_MAX_CONNSによるOlivares AIのPostgreSQL接続プール設計、
  セッションモードプーリングと最小権限ロールの適用、オンラインのexpand-contractマイグレーション、
  PostgreSQL 15〜18の検証済みメジャーアップグレード手順を解説します。
---

**エグゼクティブサマリー:** Olivares AIは、`OLIVARES_DB_MAX_CONNS` により各ノードのPostgreSQLアプリケーションプールを**デフォルトで20接続**に制限します。これに加えて、HAリーダー選出、スキーママイグレーション、および任意のクロステナント管理（`--admin-dsn`）用の専用接続を使用します。PgBouncerなどのコネクションプーラーを導入する場合は、**必ずセッションプーリング（`pool_mode = session`）を使用してください**。トランザクションプーリングでは、エンジンのフェイルクローズな `search_path` 固定およびセッションレベルのアドバイザリロックが機能しません。サポート対象のメジャーバージョン（**PostgreSQL 15、16、17、18**）間のアップグレードでは、暗号化された `olivares dr` バックアップとスクラッチ検証ドリルを `olivares db check --strict` および `olivares migrate status` と組み合わせて実施します。

## アーキテクチャと前提条件

Olivares AIは、マルチテナント拡張、行レベルセキュリティ（`FORCE ROW LEVEL SECURITY`）、およびアクティブ-パッシブHA協調にPostgreSQLを使用します。プール調整やメジャーバージョンアップグレードの前に以下を確認してください。

- **サポート対象PostgreSQLメジャーバージョン:** PostgreSQL **15、16、17、18**（検証済みDRリストア制御契約は15、16、17、18を対象とします）。
- **クライアントツールの一致:** `pg_dump --version` および `pg_restore --version` が移行先PostgreSQLサーバーのメジャーバージョンと一致するよう `postgresql-client-<major>` を導入してください。
- **最小権限ロールモデル:**
  - `--dsn`（アプリケーションロール、例: `olivares_app`）: `NOSUPERUSER NOBYPASSRLS` が必須です。スーパーユーザーまたは `BYPASSRLS` ロールでは起動を拒否します。
  - `--owner-dsn`（任意のオーナー/アプリ分離、例: `olivares_owner`）: `NOSUPERUSER NOBYPASSRLS` が必須で、テーブル所有とDDLマイグレーションを担当します。
  - `--admin-dsn`（クロステナント管理ロール、例: `olivares_admin`。Olivares AI Community の起動には、このロールまたはテナントインベントリルーチンが必要）: `NOSUPERUSER BYPASSRLS` が必須で、DRバックアップ、テナントインベントリ、クロステナント処理に使用します。
- **安全なDSN参照:** DSNは `file:/etc/olivares/secrets/app.dsn`（パーミッション `0600`）または `env:DATABASE_URL` で指定し、コマンド引数へ生の認証情報を渡さないでください。

## 1. PostgreSQLコネクションプールのサイジング

各Olivares AIノードはアプリケーションプール以外の接続も開きます。すべてのノードの全接続クラスを収容できるよう、PostgreSQLの `max_connections` を設計してください。

| 接続クラス | 制御方法 | ノードあたり消費数 | 用途 |
| --- | --- | --- | --- |
| アプリケーションプール | `OLIVARES_DB_MAX_CONNS`（デフォルト `20`） | 最大 `OLIVARES_DB_MAX_CONNS` | RLS配下のテナント単位ランタイム読み書き |
| HAリーダーロック | 専用keepaliveセッション | 常時 `1` 接続 | セッションレベルのアドバイザリロック `olivares.leader.v1` を保持 |
| クロステナント管理プール | `--admin-dsn` | 上限付き管理プール | バックグラウンドのテナント一覧取得、DRダンプ、クロステナントジョブ |
| DDL / マイグレーションセッション | `--owner-dsn`（単一ロール構成では `--dsn`） | 起動時または `migrate apply` 時のみ | アドバイザリロック下でexpand-contractマイグレーションを実行 |
| DR協調ロック | 専用単一セッション | `olivares dr` 実行時のみ | アプリプールと競合せずバックアップ/リストアを直列化 |

`max_connections` の算出式は次のとおりです。

```text
max_connections >= (ノード数 * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + 運用余剰
```

デフォルトの `OLIVARES_DB_MAX_CONNS=20` と小規模な管理プールを用いる2ノードのアクティブ-パッシブHA構成では、PostgreSQL既定の `max_connections = 100` で十分な余剰を確保できます。高並列なマルチテナント環境では、サービス環境で `OLIVARES_DB_MAX_CONNS` を引き上げ、PostgreSQL側の `max_connections` も連動して増やしてください。

```bash
# 例: サービス環境ファイル (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

`OLIVARES_DB_MAX_CONNS` が未設定、0以下、または非数値の場合、Olivares AIは警告を出力し、無制限プールにせずデフォルトの `20` にフォールバックします。

## 2. 外部コネクションプーラーの安全な設定

Olivares AIは、スタートアップパケットに依存せずセッションモードのプーラー（PgBouncerなど）配下で安全に動作するよう設計されています。

1. **`pool_mode = session` を必須にする:** トランザクションモード（`pool_mode = transaction`）やステートメントモードのプーラーには決して接続しないでください。
   - **フェイルクローズな `search_path` 固定:** Olivares AIは新しい物理接続ごとに接続検証時および接続後フックの両方で `SELECT pg_catalog.set_config('search_path', $1, false)` を実行し、返り値を検証します。スタートアップパケット（`RuntimeParams`）に余計なパラメータを載せないため、プーラーが `FATAL: unsupported startup parameter` で接続を拒否することはありません。一方、トランザクションプーリングではセッション単位の `search_path` がトランザクション間で失われます。
   - **セッションレベルのアドバイザリロック:** HAリーダー選出（`olivares.leader.v1`）、マイグレーション直列化、DRリストア協調はPostgreSQLのセッションレベルアドバイザリロック（`pg_try_advisory_lock`）を使用します。トランザクションプーリングではバックエンドセッションが多重化されロック所有権が壊れます。
2. **スタートアップパラメータのサイレント破棄を避ける:** `ignore_startup_parameters` による回避策に頼らないでください。Olivares AIはすべての物理接続で `search_path` を検証し、中間層が書き換えた場合は接続を拒否します。
3. **TCP keepaliveを維持する:** Olivares AI、プーラー、PostgreSQL間のアイドルタイムアウトでリーダー選出セッションが無音切断されないようにしてください。

PgBouncerの最小構成例:

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. ロール検証とexpand-contractマイグレーション管理

エンジンやPostgreSQLのアップグレード前に、ロール権限と適用済みマイグレーションを確認します。

### 状態を変更せずにロール権限を検証する

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- 終了コード `0`: 検査したすべてのロールが起動ガードを満たしています。
- 終了コード `1`: 起動要件を満たさないロールがあります（`--dsn`/`--owner-dsn` への `SUPERUSER` や `BYPASSRLS` 付与、`--admin-dsn` の `BYPASSRLS` 欠如など）。
- 終了コード `6`: 接続またはアクセスエラーにより判定できませんでした。

### マイグレーション履歴を確認する

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AIはオンラインの **expand-contract** スキーマモデル（`schema_migrations_core` およびモジュール別トラッキングテーブル）を採用しています。`contract` マイグレーションをまたぐバイナリのダウングレードは安全ではないため、必ず事前に `migrate status` を確認してください。

### オーナー/アプリ分離での権限プリフライトを満たす

オーナー/アプリ分離構成では、起動時に最初の永続的なスキーマ変更を行う前に、`olivares_app` が新規テーブルに対する実効DML権限を持つか検査します。次のいずれかのサポート手順を選択してください。

```bash
# 方式A: 将来のテーブルへのデフォルト権限（`olivares db init --owner-role` が自動設定）
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# 方式B: 手動GRANT環境向けの明示的な3段階ロールアウト（migrate -> grant -> serve）
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` はスキーマ適用後にリスナー起動・リーダー選出を行わずに終了し、`--admin-dsn` も受け取りません。

## 4. PostgreSQLメジャーバージョンアップグレードの実行（15→16、17、18）

PostgreSQLのメジャーバージョンを上げる際は、Olivares AI固有の3点に注意してください。

1. **DRリストア制御契約:** 登録済みのDRリストア制御はPostgreSQLのメジャーバージョンに紐づきます（検証済み契約: **15、16、17、18**）。インプレースの `pg_upgrade` 後に制御は自動修復されず、カタログや権限が新バージョンと一致しない場合はDR検証で拒否されます。
2. **PostgreSQL 17+ の `pg_maintain` ガード:** PostgreSQL 17で導入された定義済みロール `pg_maintain` は `MAINTAIN` 権限を付与します。Olivares AIは `server_version_num` を確認し、実効 `MAINTAIN` / `pg_maintain` 権限を持つアプリケーションロールを拒否します。`olivares_app` に `pg_maintain` を付与しないでください。
3. **クライアントバイナリの一致:** アップグレード後のバックアップを実行する前に、Olivares AIホスト上の `pg_dump` と `pg_restore` が新メジャーバージョンと一致していることを確認してください。

### ステップバイステップ手順

1. **アップグレード前のヘルス・マイグレーション確認:**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **PostgreSQL変更前に暗号化DRバックアップを取得しスクラッチ検証を実施:**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Olivares AIノードを順次停止:**
   まずスタンバイノードを停止し、次にアクティブリーダーを停止します。リーダーは5秒の辞任期限内にアドバイザリロックを解放します。
4. **PostgreSQLをアップグレード（推奨: クリーンな移行先クラスタ＋論理リストア、または段階的 `pg_upgrade`）:**
   - **クリーンな移行先クラスタ（メジャー移行で推奨）:** 新メジャーバージョンのPostgreSQLを構築し、`olivares db init` でロールを初期化、対応する `postgresql-client-<major>` を導入したうえで検証済みDRバンドルをリストアします（オーナー/アプリ分離時は `--owner-dsn file:/etc/olivares/secrets/owner.dsn` を設定）。
   - **インプレース `pg_upgrade`:** PostgreSQL公式手順で `pg_upgrade` を実行し、`VACUUM ANALYZE` とホストの `postgresql-client-<major>` 更新を行い、定期バックアップ再開前にDRリストア構成を再検証します。
5. **ロール再検証、Olivares AI起動、アップグレード後チェック:**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # サービス起動後にレディネスとスキーマ状態を確認
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **新メジャーバージョン上で基準となる新しいDRバックアップを取得**し、`olivares dr verify --scratch-dsn ...` で検証します。

## トラブルシューティング

| 症状 | 考えられる原因 | 対処法 |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × ノード数＋リーダー/管理/運用接続が `max_connections` を超過 | 算出式に基づき `OLIVARES_DB_MAX_CONNS` を下げるか `max_connections` を引き上げる |
| `search_path reads back as ...` またはアドバイザリロック不安定で起動失敗 | プーラーが `transaction` または `statement` モード、または中間層が `search_path` を書き換えている | PgBouncerを `pool_mode = session` に変更しセッション書き換えを無効化する |
| アップグレード後に `olivares db check --strict` が終了コード `1` | `olivares_app` に `SUPERUSER`、`BYPASSRLS`、または（PostgreSQL 17+）`pg_maintain` が付与された | `olivares_app` から過剰権限を剥奪し `olivares db check --strict` を再実行する |
| 権限プリフライトエラーで起動拒否（`SQLSTATE 42501` を事前防止） | オーナー/アプリ分離でデフォルト権限または手動 `GRANT` が不足 | `ALTER DEFAULT PRIVILEGES` を設定するか `migrate apply` → `GRANT` → `serve` を実行する |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | 15〜18以外のメジャーバージョン、または `pg_upgrade` 後に旧制御が残存 | PostgreSQL 15〜18へ移行し、新メジャー上でDRバックアップ/リストアを再検証する |
| バックアップ時に `pg_dump: server version mismatch` | ホストの `postgresql-client` がアップグレード後のサーバーより古い | サーバーと一致する `postgresql-client-<major>` を導入し `pg_dump --version` を確認する |

## セキュリティとガバナンス上の注意

- **行レベルセキュリティの維持:** マイグレーションやアップグレードのエラー回避のために `--dsn` や `--owner-dsn` の `NOSUPERUSER NOBYPASSRLS` 要件を緩めないでください。`FORCE ROW LEVEL SECURITY` が無効化されます。
- **認証情報の保護:** DSNファイルはサービスユーザー所有のモード `0600` で保管し、シェル引数やsystemdユニットに生のパスワードを記述しないでください。
- **監査台帳の継続性:** メジャーアップグレード前には必ず暗号化 `olivares dr` バックアップを取得し、監査署名鍵（`OLIVARES_AUDIT_SIGNING_KEY_FILE`）とKEKを分離保管してください。

## よくある質問

### Olivares AIでPgBouncerのトランザクションプーリングは使えますか？

いいえ。Olivares AIは物理接続ごとにフェイルクローズで `search_path` を固定し、HAリーダー選出（`olivares.leader.v1`）、マイグレーション直列化、DR協調にセッションレベルのアドバイザリロックを使用します。`pool_mode = session` を使用するか、`OLIVARES_DB_MAX_CONNS` を調整してPostgreSQLへ直接接続してください。

### `OLIVARES_DB_MAX_CONNS` を設定しない場合はどうなりますか？

Olivares AIは自動的にノードあたり `20` 接続を上限とします。0以下や不正な値を設定した場合も警告を出して `20` にフォールバックします。

### DRリストア制御がサポートするPostgreSQLメジャーバージョンは何ですか？

PostgreSQL 15、16、17、18が検証済みDRリストア制御契約の対象です。ホストの `pg_dump` / `pg_restore` をサーバーのメジャーバージョンと一致させ、メジャーアップグレード後は必ずスクラッチ検証ドリルを実行してください。
