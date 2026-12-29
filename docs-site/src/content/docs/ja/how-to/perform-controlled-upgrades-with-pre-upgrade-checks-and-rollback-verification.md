---
title: アップグレード前チェックとロールバック検証を伴う制御されたアップグレードを実行する
description: >-
  セルフホスト Olivares AI 向けエンタープライズアップグレード・ロールバック手順：
  doctor とチャネル確認による事前チェック、暗号化 DR バックアップ検証、
  90 秒グレースフルドレイン仕様、バイナリ・パッケージ・Docker Compose のアップグレード、
  PostgreSQL マイグレーション確認、事前検証済みロールバック復旧。
---

## エグゼクティブサマリー

制御された Olivares AI アップグレードを実行するには、5 つの段階を順に実施します。`olivares doctor`、`olivares migrate status`、`olivares upgrade --check` でホスト状態とアップグレード可否を検証し、変更を加える前に**現在インストールされているバイナリ**で暗号化災害復旧（DR）バンドルを取得・検証し、サービス切り替え時の 90 秒間のグレースフル停止・ドレイン猶予を遵守し、デプロイ形態に応じたアップグレード（パッケージマネージャー、`olivares upgrade`、またはダイジェスト固定 Docker Compose ロールアウト）を実行したうえで、アップグレード後の稼働準備状態とリハーサル済みロールバック手順を確認します。

旧バージョンの Olivares AI バイナリは**自身が対応するより新しいコアスキーマバージョンでの起動を拒否する**ため、バイナリのダウングレードだけではデータロールバックになりません。リリースがコアスキーマを進める場合、検証済みのアップグレード前 DR バンドルとそのパスフレーズまたは KEK が必須です。

## アーキテクチャと前提条件

Olivares AI は 5 つのアップグレード経路を提供しており、いずれもデータディレクトリ（`/var/lib/olivares`）、監査署名鍵、TLS マテリアルを保持したまま、起動時に冪等なオンライン expand-contract マイグレーションを適用します。

| デプロイ形態 | サポートされるアップグレード経路 | アップグレード前スナップショットの挙動 |
|---|---|---|
| ネイティブ `deb`、`rpm`、`apk`、Arch パッケージ | ホストのパッケージマネージャー（パッケージ導入環境では `olivares upgrade` は終了コード `2` で終了） | systemd `deb`/`rpm` ホストでは `/var/lib/olivares/backups/pre-upgrade/` にローカルのマイグレーション前スナップショットを取得（最新 3 件保持。PostgreSQL ホストは `/etc/olivares/olivares.env` の `--admin-dsn` と `pg_dump` が必要） |
| systemd 上の単体ホストバイナリ | `olivares upgrade` の後に `systemctl restart olivares` | バイナリ横にタイムスタンプ付き実行ファイルバックアップを保持。データベースのバックアップは取得**しない**ため事前に `olivares dr backup` を実行 |
| ライセンス済み Olivares AI Engineer / Business | `deb`/`rpm` はライセンス済みパッケージチャネル、単体バイナリは `olivares upgrade --edition engineer` または `--edition business` | 素の `olivares upgrade` は公開 Community チャネルでエディションが落ちないよう拒否 |
| Docker または Docker Compose | 検証済みダイジェスト固定イメージを取得し、同一の `olivares-data` ボリューム上でコンテナを再作成 | ライセンス済みコンテナはサービス開始前にデータボリューム内の `ota/` へ対応するライセンスビルドを取得 |
| Kubernetes / Helm (Olivares AI Business) | 宣言的イメージ更新（`helm upgrade` または `ControlPlane` の `spec.image`） | Pod 内で `olivares upgrade` を実行しないこと（次回ロールアウトで上書きされます） |

### グレースフル停止とドレイン時間枠（90 秒）

`packaging/systemd/olivares.service`（`TimeoutStopSec=90s`、`KillMode=mixed`）と `deploy/compose/docker-compose.yml`（`stop_grace_period: 90s`）はいずれも **90 秒**の停止猶予を確保しています。制御された停止時、エンジンは最大 89 秒のシーケンスを実行します。

1. 主要 HTTP/gRPC リスナー（最大 20 秒）と補助エディションリスナー（最大 5 秒）をドレインします。
2. 最終監査台帳チェックポイントを書き込みます（最大 10 秒）。
3. 管理対象エージェントツールを終了します（最大 5 秒）。
4. ランタイムループがアクティブなセッションを停止し資格情報を失効させるまで待機します（最大 30 秒）。
5. HA リーダーシップを返上し（最大 5 秒）、エディションリソースを解放します（最大 2 秒）。
6. トレースをフラッシュし、イベントバスおよびプールを閉じます（最大 5 秒）。
7. ストアを正常にクローズします（最大 7 秒）。

`TimeoutStopSec` や `stop_grace_period` を `90s` 未満に短縮しないでください。Docker の既定値（10 秒）ではドレイン途中で `SIGKILL` が送られ、通常のアップグレードが異常終了になります。

## ステップ 1：事前の健全性・スキーマ・チャネルチェックを実行する

書き込みを伴う作業の前に、稼働中サービスの基準姿勢、現在のマイグレーション状態、対象リリースの計画を確認します。

```bash
# 1. ホスト／コンテナの状態とセッション閉じ込めを確認
olivares doctor

# 2. ローカルの準備状態を確認（終了 0 = 準備完了）
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. 現在のスキーママイグレーション状態を確認（読み取り専用）
olivares migrate status --data-dir /var/lib/olivares

# 4. ファイルを変更せずにアップグレード計画を確認
olivares upgrade --check
```

`olivares upgrade --check` が出力するステータス行を確認します。

- `up to date` または `upgrade available`：手順を進められます。
- `DOWNGRADE (blocked unless --force-rollback)`：作業を停止し、対象チャネル（`--channel stable` または `--channel security`）を確認してください。
- `UNKNOWN`：インストール済みバージョンを計測できませんでした（`noexec` マウントやソースビルドなど）。アンチロールバックと最小バージョン保護を有効に保つため `--current-version <installed-version>` を指定してください。

エアギャップ環境の場合（オフライン導入は Olivares AI Enterprise が必要。Community は読み取り専用の `--check` のみ実行可能）：

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## ステップ 2：アップグレード前の DR バックアップを取得し検証する

アップグレード前に**現在インストールされているリリース**で、台帳の連続性を保証する暗号化 DR バンドルを取得します。エンジン稼働中は `olivares dr backup` が監査台帳へバックアップを記録するため、スーパー管理者としてサインイン（`sudo olivares login`）するか `--token-file <file>` を渡してください。

### SQLite ホストデプロイ

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### PostgreSQL デプロイ（owner/app/admin ロール分離）

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Docker Compose デプロイ

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

検証済み `.drbundle` をオフサイトへ複製し、パスフレーズファイルがホスト外に安全に保管されていることを確認してから次へ進みます。

## ステップ 3：制御されたアップグレードを実行する

### 経路 A：単体 systemd バイナリ（`olivares upgrade`）

`olivares upgrade` は署名付きチャネルマニフェストを取得して Ed25519 署名をオフライン検証し、アンチロールバックと最小バージョン条件を確認し、署名済み SHA-256 ダイジェストと照合したうえで候補バイナリの `version` を検証し、旧バイナリのタイムスタンプ付き控えを残してアトミックに差し替えます。稼働中プロセスは再起動するまで変更されません。

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

帯域外セキュリティリリースを追う場合は `--channel security`、段階的ロールアウトコホートでは `--if-eligible --yes` を指定します。

### 経路 B：ネイティブパッケージ（`deb`、`rpm`、`apk`、Arch）

ホストのパッケージマネージャー（`apt-get install --only-upgrade olivares`、`dnf upgrade`、`apk upgrade` など）で新しいリリースパッケージを導入します。systemd `deb`/`rpm` ホストでは、パッケージスクリプトが `/var/lib/olivares/backups/pre-upgrade/` へ事前スナップショットを保存し、`TimeoutStopSec=90s` の範囲内でサービスを再起動します。

### 経路 C：Docker Compose（ダイジェスト固定ロールアウト）

新リリースイメージを `cosign verify` で検証し、`deploy/compose/.env` の `OLIVARES_IMAGE` を新しい `@sha256:<digest>` に更新してからプルと再作成を行います。

```bash
# シングルノード SQLite：
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# マルチテナント PostgreSQL オーバーライド：
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### 経路 D：PostgreSQL 手動権限付与構成（`migrate -> grant -> serve`）

`olivares_owner` と `olivares_app` を分離し `ALTER DEFAULT PRIVILEGES` を使わず手動でテーブル権限を付与している場合、アプリロールが読めないマイグレーションの適用は起動時に拒否されます。スキーマを明示的に適用し、DML 権限を付与してからエンジンを起動します。

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## ステップ 4：アップグレード後のデプロイを検証する

メンテナンスウィンドウを閉じる前に、すべての事後チェックを実施します。

```bash
# 1. 稼働中バージョンが対象リリースと一致することを確認
olivares version

# 2. チャネルが up to date を返すことを確認
olivares upgrade --check

# 3. 準備状態が HTTP 200（終了 0）を返すことを確認
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. 適用済みマイグレーションを確認（読み取り専用）
olivares migrate status --data-dir /var/lib/olivares

# 5. doctor を再実行し閉じ込めとサービス健全性を確認
olivares doctor
```

Docker Compose 環境では `docker compose -f deploy/compose/docker-compose.yml exec olivares ...` 経由で同じコマンドを実行してください。

## ステップ 5：ロールバック検証のリハーサルと実行

### 本番前の復旧リハーサル

本番アップグレードの前に、使い捨てディレクトリで旧バイナリがアップグレード前 DR バンドルを復元できることを実証します。

```bash
# PREVIOUS と CANDIDATE は検証済みの旧バイナリと候補バイナリ。
# DATA、RESTORED、BUNDLE、PASSPHRASE は作業用パス（RESTORED は初期状態で未作成）。
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# DATA 上で CANDIDATE を起動・サインイン・停止する。
# コアスキーマが進んだ場合、DATA 上での PREVIOUS 起動は次のエラーで失敗する：
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

`dr restore` が終了コード `0` と台帳連続性検証の成功を返すことを確認し、`$RESTORED` 上で `$PREVIOUS` を起動して元アカウントでサインインし、元の監査公開鍵とデータが維持されていることを確かめます。非破壊的な往復 RTO 確認には `olivares dr drill`（PostgreSQL は `--scratch-dsn`）も利用できます。

### 本番ロールバック手順

アップグレード後の検証に失敗した場合は、次の手順を実行します。

1. ストアへ接続している**すべてのエンジンを停止**し、事後照合のためにアップグレード後のデータディレクトリ、設定、TLS マテリアル、外部シーラー鍵を保全します。
2. **旧リリースのバイナリを用いてアップグレード前 DR バンドルを復元**します。
   - **SQLite：** 新規ディレクトリへ復元（`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`）するか、元ディレクトリを置き換える場合は `--in-place --operator <name> --reason <ticket>` を使用します。
   - **PostgreSQL：** `olivares db init` で空の復元先データベースを用意し、`--engine postgres`、`--dsn`、`--owner-dsn`、`--admin-dsn` および新しい署名鍵ディレクトリを指定して `olivares dr restore` を実行します。
3. **台帳と監査鍵の連続性検証**（`dr restore` の終了 `0`）を確認します。
4. **サービスまたは Compose ボリュームの参照先**を復元済みストアへ切り替え、バイナリまたはイメージダイジェストを旧リリースに戻して起動し、`olivares readyz` と `olivares doctor` で検証します。

## トラブルシューティング

| 症状 | 根本原因 | 対処方法 |
|---|---|---|
| Linux サーバーで `olivares upgrade` が終了コード `2` で終了する | バイナリが `deb`、`rpm`、`apk`、または Arch 管理下（`/usr/bin/olivares`）にある | ホストのパッケージマネージャーを使用する（`olivares upgrade --check` は計画表示に利用可能） |
| `olivares upgrade` が終了コード `5`（「another olivares upgrade is already installing」）で終了する | 別のアップグレードプロセスが排他ロックを保持している | 完了を待って再実行する（異常終了した場合はカーネルがロックを自動解放します） |
| `olivares upgrade --check` が `UNKNOWN` を出力する | インストール済みバージョンを計測できない（`noexec` マウントやソースビルド） | アンチロールバックと `min_ver` 保護を有効に保つため `--current-version <installed-version>` を付けて再実行する |
| ロールバック後に旧バイナリが `core schema version newer than this binary supports` で起動を拒否する | 候補リリースがコアスキーマを進めたため、バイナリの差し替えだけではマイグレーションを戻せない | 旧バイナリでアップグレード前 DR バンドルを復元する（マイグレーション履歴を手動編集しないこと） |
| エンジンが終了コード `15` で停止し systemd が再起動しない | `RestartPreventExitStatus=15` が設定／ストア拒否による再起動ループを防いでいる | `journalctl -u olivares` で原因を確認・解消してからユニットを起動する |
| `olivares.service` が `ExecCondition` により起動をスキップする | 中断されたロールバックが `/var/lib/olivares-snapshots/rollback-in-progress` を残している | ロールバックを再実行して復元を完了し、マーカーを削除する |

## セキュリティとガバナンス上の注意

- **インプレースホットパッチなし：** Olivares AI は稼働中のバイナリをホットパッチしません。無停止で反映されるのはデータ、ソース、コネクタ、シークレット、ポリシー、ライセンスであり、バイナリ更新は常に制御されたドレインと再起動で行います。
- **`--force-rollback` の監査性：** `--force-rollback` は旧実行ファイルの導入を許可して監査ログを記録しますが、コアスキーマ上限やマニフェストの `min_ver` ゲートは回避しません。
- **バイナリあたり 1 つのアップグレードエージェント：** 複数チャネルで重複するタイマーを設定せず、タイマーは最大 1 つ（`olivares upgrade --install-timer`）にとどめ、必要に応じてその単一ユニットの `--channel` を変更してください。

## よくある質問

### `olivares upgrade` はデータベースを自動バックアップしますか？

いいえ。`olivares upgrade` が保存するのは置き換えられる実行ファイルのタイムスタンプ付き控えのみです。アップグレード前には必ず `olivares dr backup` と `olivares dr verify` を実行してください。

### ロールバックするとアップグレード前バックアップ以降の書き込みはどうなりますか？

アップグレード前 DR バンドルを復元すると、ストアと監査台帳はそのバックアップ時点へ正確に戻ります。復元前にアップグレード後のストアを保全し、後続の書き込みを別途照合できるようにしてください。

### イメージ差し替えだけでロールバック可能かはどう判断しますか？

アップグレード前後で `olivares migrate status --data-dir /var/lib/olivares` を確認し、本番前に使い捨てコピーで候補リリースを必ず検証してください。コアスキーマバージョンが進んだ場合、旧バイナリはデータベースを開けず、アップグレード前 DR バンドルの復元が必要です。
