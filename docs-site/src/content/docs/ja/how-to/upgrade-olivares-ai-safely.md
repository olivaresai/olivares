---
title: "Olivares AI を安全にアップグレードする"
description: >-
  DEB、RPM、Docker Compose、Olivares AI Server における安全な
  アップグレード、事前スナップショットと DR バックアップ、ヘルスチェック、
  安全なロールバック、および Community・Engineer・Business 間のエディション移行。
---

Olivares AI のアップグレードは、データディレクトリ、監査署名鍵、TLS 資材を保持したままエンジンバイナリを置き換えます。エンジンは起動時に前方スキーママイグレーションを自動適用します。古いバイナリは新しいコアスキーマを拒否するため、アップグレード前には必ず検証済みバックアップを取得してください。

リリースチャネルやエアギャップバンドルの詳細は[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/)を参照してください。

## 1. アップグレード前のスナップショットとバックアップのベストプラクティス

通常のパッチリリースを含むあらゆるアップグレードの前に、**現在インストールされている**リリースでディザスタリカバリ用バックアップを取得します:

エンジンの稼働中、`olivares dr backup` はエンジン経由でバックアップを監査台帳に記録します。バックアップを実行するアカウントと同じアカウントで CLI に一度サインインするか（`sudo` は `root` として実行されるため、自分の非 root アカウントでのサインインでは足りません）、`--token-file <file>`（または `OLIVARES_TOKEN`）を渡します。

```bash
sudo olivares login
```

スーパー管理者アカウントでサインインするか、スーパー管理者のトークン（`olivares tokens issue --superadmin`）を使用してください。バックアップの台帳エントリはサーバー全体のものなので、組織のトークンはロールにかかわらず、バックアップの開始前に拒否されます。

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

PostgreSQL デプロイでは、`--engine postgres` とともに `--dsn`、`--owner-dsn`、`--admin-dsn`（`FORCE ROW LEVEL SECURITY` テーブルに対する `pg_dump` で必須）を指定します。バイナリを更新する前にバンドルを検証します:

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<timestamp>.drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

パスフレーズファイルや KMS キー（`--kek-key-file`）はホスト外に保管してください。systemd を使用する DEB および RPM ホストでは、パッケージアップグレード時に `/var/lib/olivares/backups/pre-upgrade/` へローカルのマイグレーション前スナップショットも保存されます（直近 3 件を保持）。PostgreSQL ホストでは `/etc/olivares/olivares.env` の `--admin-dsn` と `pg_dump` が必要です。

## 2. インストール方式別のアップグレード手順

### Debian および Ubuntu（DEB）

Community:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer または Business（`olivares activate` が設定したライセンス済みチャネルから更新）:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL、AlmaLinux、Rocky Linux、Fedora（RPM）

Community または有料エディション（SELinux targeted ホストでは `olivares` または `olivares-business` とあわせて `olivares-selinux` も更新します）:

```sh
sudo dnf upgrade 'olivares*'
```

パッケージアップグレードは、マイグレーション前スナップショットを取得したあと、稼働中の `olivares` サービスを新バージョンで再起動し、停止中のサービスは停止のままにします。

### Docker および Docker Compose

対象イメージタグをプルし、同じ永続データボリュームでコンテナを再作成します:

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

Engineer または Business で有効化されたコンテナは、サービス提供前に対応するライセンス済みビルドをデータボリューム内の `ota/` へ自動ダウンロードします。パッケージ管理された `/usr/bin/olivares` に対して `olivares upgrade` を実行しないでください（設計上、終了コード `2` で拒否されます）。

### Olivares AI Server（アプライアンス）およびスタンドアロンバイナリ

Olivares AI Server ではアプライアンス更新ユニットを実行します:

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

スタンドアロンバイナリ（`install.sh`）では、先に計画を確認してから適用します:

```sh
olivares upgrade --check
sudo olivares upgrade
```

ライセンス済みスタンドアロンバイナリでは、Community 専用の公開チャネルを参照しないよう有効なエディション（`--edition engineer` または `--edition business`）を指定してください。

## 3. アップグレード後のヘルス検証

稼働中のバージョン、チャネル状態、ホストチェックを確認します:

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

エンジンの HTTPS リスナーで liveness と readiness の両エンドポイントを確認します:

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` は HTTP サーバーが応答すること（`200 {"status":"ok"}`）を確認し、`/readyz` はノードへトラフィックを戻す前にストア接続（および該当する場合は HA リーダーシップ）が正常であることを確認します。

## 4. 安全なロールバック

`olivares upgrade --force-rollback` を使うと古い実行ファイルのインストールが許可され監査ログに記録されますが、**古いバイナリは自身がサポートするより新しいコアスキーマを拒否します**（追加のみのマイグレーションも含みます）。マイグレーション履歴を手動で編集しないでください。

スキーマ更新後にロールバックするには:

1. エンジンを停止します（`sudo systemctl stop olivares` またはコンテナ停止）。
2. 照合のため、アップグレード後のデータディレクトリ、設定、TLS 資材、外部シーラー鍵を保全します。
3. **前のリリースのバイナリ**を使って、手順 1 で取得したアップグレード前の `.drbundle` を復元します（[バックアップと復元](/ja/how-to/backup-and-restore/)を参照）。
4. 台帳の連続性と監査鍵の検証が成功したことを確認してから、前のリリースを起動し `/readyz` を再確認します。

## 5. エディション移行（Community → Engineer → Business）

エディションモデルに基づく位置づけは次のとおりです:

- **Community**（無料、AGPL-3.0）: セッション、チャット、個人プロバイダー、ターミナル、ファイル、Git、ローカルユーザー、バックアップ、アップデート、OS 閉じ込め、署名済み監査記録など、1 人または小規模サーバー向けの基本機能を提供します。
- **Engineer**（月額 US$19 または年額 US$190、アクティブサーバー 1 台）: Community のすべてに加え、マルチセッションコックピット、アクセスマップ、ルール、スキル、ナレッジ、MCP サーバー、利用量と制限、ユーザー単位のフォルダー付与、共有プロバイダー、エージェント用シークレットを含みます。
- **Business**（月額 US$99 または年額 US$990、アクティブサーバー 1 台）: Engineer のすべてに加え、組織 ID（SSO/LDAP）、グループと部門、管理者割り当てのプロバイダーと制限、メンバーポータル、他ユーザーの監視、コネクション、記録のエクスポート・保持、コンプライアンス、フリート管理を含みます。4 つの Business ファミリーすべてがユーザー数無制限で利用できます。

Community から Engineer または Business へインプレースで移行するには:

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

DEB および RPM ホストでは、`olivares activate` がライセンス済みチャネルを設定し、パッケージを `olivares-business`（Engineer と Business の両方を含む）へ切り替えます。ライセンス済みチャネルに現在のエンジンバージョンがまだ公開されていない場合は、公開後に `sudo olivares edition-switch` を実行してください。別のサーバーへライセンスを移すには、旧ホストで `sudo olivares deactivate` を実行します（または新ホストで `sudo olivares activate --transfer` を実行、30 日あたり最大 3 回まで）。

ライセンスが無効化または失効しても、保存済みデータは引き続き閲覧・エクスポート・削除が可能で、有料ルートは再有効化まで `403 edition_required` を返します。
