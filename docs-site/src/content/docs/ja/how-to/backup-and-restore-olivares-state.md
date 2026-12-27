---
title: "Olivares AI の状態をバックアップおよびリストアする"
description: >-
  Olivares AI ワークステーションおよびサーバー向けの完全な状態インベントリと復旧プレイブック。
  SQLite と PostgreSQL のスナップショット、KEK とシーラー鍵の管理、オフサイト複製、
  鍵ローテーション、olivares dr による検証済みリストアを解説します。
---

Olivares AI では、クリーンなマシンでの完全なバックアップとリストア、定期バックアップ、オフサイト複製、およびストア鍵のローテーションは **Olivares AI Community** に含まれており、**すべてのエディション**（Olivares AI Community、Olivares AI Engineer、Olivares AI Business）で動作します。Olivares AI のエディション別データ保管ルールに基づき、Olivares AI Community より上位の機能によって書き込まれたデータはすべてデータベースと `olivares dr backup` バンドル内に保持されるため、ライセンス適用済みサーバーへリストアするとデータ損失なく再度アクセスできます。**Olivares AI Business** では、オフボックスのチェックポイント署名（`OLIVARES_LEDGER_SIGNER`）、強制 KMS 鍵保管（`OLIVARES_KEY_CUSTODY`、`OLIVARES_LEDGER_CUSTODY`）が追加されます。`GET /v1/audit/verify` と `olivares audit verify` はどちらもすべてのエディションで利用できます。

Olivares AI のバックアップは単なる生データベースのコピーではありません。リストアされた監査台帳がエンドツーエンドで検証できるよう、すべてのバンドル（`*.drbundle`）は**テナントごとのハッシュチェーン連続性**と**署名鍵の保管状態**を保持する必要があります。台帳の連続性を証明できない場合、`olivares dr restore` は非ゼロで終了します。

## 1. Olivares AI の状態に含まれるもの

`olivares dr backup` は、ストアスナップショット、暗号学的アイデンティティ、ホスト固有の状態を gzip 圧縮バンドルにまとめ、ストアスナップショットを 1 MiB の AES-256-GCM チャンク（`aes-256-gcm-chunked-v1`）で封緘し、マニフェストを鍵暗号化鍵（KEK）で認証します（`hmac-sha256-kek-v1`）。

| 状態クラス | バンドルに含まれる内容 | 注記と保管ルール |
|---|---|---|
| **ストアスナップショット** | SQLite（`VACUUM INTO`）または PostgreSQL（`pg_dump --format=custom`）、あるいは `--pitr-ref` メタデータポインタ | サポートされる PostgreSQL メジャーバージョンは **15、16、17、18** です。PITR コンパニオンはストアのバイトを含まず WAL アーカイブと併用します |
| **署名鍵とキーリング** | `*-signing.key`（`audit-signing.key`、`catalog-signing.key`、`policy-signing.key`）、`memory-portability.key`、`communication-content-keyring.json`、`communication-cursor-keyring.json` | バンドル KEK で暗号化されます。キーリングはパーミッション `0400`、`0440`、`0600`、または `0640` の通常ファイルである必要があります。運用者管理の `OLIVARES_AUDIT_SIGNING_KEY_FILE` や BYOK/CMEK ラップ鍵はバンドル外に留まります（`operator_keys`） |
| **シーラー鍵とプローブ** | `secret-store.key`、`totp-seed.key`、`sso-secret.key`、`eventing-secret.key`、および HMAC-SHA-256 プローブ | `OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY`、`OLIVARES_EVENTING_SECRET_KEY` で指定される鍵はデプロイメント所有となりエスクローされません。リストア時にも同じ値を設定してください |
| **実行環境 ID** | `execution-environment-id` | プロバイダーアカウントを紐づけます。ターゲット側で `OLIVARES_EXECUTION_ENVIRONMENT_ID` に異なる値が設定されていると、リストアは書き込み前に拒否します |
| **TLS および ACME マテリアル** | データディレクトリ内の `tls.crt`、`tls.key`、ローカル CA、`.local` バックアップペア、および ACME 更新状態（`acme.json`、`acme-account.key`、`acme-credential-namespace`） | 外部の `--tls-cert` / `--tls-key` パスはデプロイメント所有のままで、`not_included` に記載されます |
| **サーバー状態ファイル** | `sftp-host-key`、`enterprise-activation.audit.jsonl`、`enterprise-activation.audit.draining.jsonl`、`upgrade-audit.log` | バンドル KEK で封印（`O_NOFOLLOW`：シンボリックリンクのファイルは除外され `not_included` に記載）。モード `0600`・エンジン所有者・ホストの SELinux ラベル付きで復元されます |
| **ライセンス保管情報** | `license.key`、`license-trust.json`、`activation-refresh.json`、`channel-credential.tok`、`connect/`（識別ファイル） | `/etc/machine-id` が一致する場合のみ有効状態で復元されます。別ホストでは信頼ドキュメントのみが復元されます（`sudo olivares activate --transfer` または `sudo olivares license install <file>`）。`connect/` 内のホスト固有ロックは規則により除外されます。`OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` の指定はデプロイメント所有のまま残ります |
| **ツールホーム、モジュールストア、フォルダー** | `profile-homes`、`tool-logins`、`tools`、`tools.jobs`、`session-skill-homes`、`accounts`、`gitpublish`、`skills`、`enterprise-activation.d`、`session-checkpoints`、`outside-stores`、エディション宣言モジュールストア（Engineer / Business の `session-cockpit`：SQLite では `VACUUM INTO` でスナップショット取得、PostgreSQL ではノード鍵・証明書を保持）および登録済みフォルダーのコピー。データディレクトリ自身のフォルダーでは、セッショントークンと、サーバーのシークレットストアが保持する値がマスクされます。そこにある AI ツール自身のサインイン情報と登録済みフォルダーは、そのままコピーされ、バンドルの KEK で封印されます | 除外され `not_included` に記載：`session-attachments`、`session-worktrees`（未コミットの変更を含む）、`terminal-history`、データツリーとしての `connect/`、`backup: false` またはシンボリックリンク経路の登録フォルダー、未登録フォルダーでのセッション作業ディレクトリ（`session-workspaces`、`local-node-workspaces`）、モデルダウンロード（`ollama`、`model-servers`）、SMB 資格情報 `/etc/olivares/netfolders/<name>.cred`。データディレクトリ直下のシンボリックリンクのサブツリー根はリンク先をたどり実ディレクトリとして復元されます。未宣言エントリは種別 `unknown` で記録され、バンドルはそれを除いて書き出し保持されたうえで、`OLIVARES_DR_LEAVE_OUT` に指定しない限り CLI は終了コード `7`、API ジョブは `failure_reason: "unknown_content"` 付きの `failed` になります |

:::note[本番 PostgreSQL における運用者管理の監査鍵]
`postgres-prod` セットアッププロファイルでは、サーバーは `/etc/olivares/pki/audit-ed25519.pem`（`OLIVARES_AUDIT_SIGNING_KEY_FILE`）でイベントに署名します。バンドルは公開フィンガープリント（`operator_keys`）のみを記録し秘密鍵自体は保持しないため、`/etc/olivares/pki/audit-ed25519.pem` をバンドルと併せて（ただし DR KEK とは別の場所に）バックアップしてください。
:::

## 2. DR KEK の選択と保護

`olivares dr backup`、`dr verify`、`dr restore` の各コマンドは、**ちょうど 1 つ**の鍵暗号化鍵（KEK）ソースを必要とします。

- **Argon2id パスフレーズファイル:** `--passphrase-file <path>` または `OLIVARES_DR_PASSPHRASE_FILE`
- **生の 32 バイト鍵ファイルまたは base64（KMS 経由）:** `--kek-key-file <path>` または `OLIVARES_DR_KEK_FILE`

KEK がなければ、署名鍵もストアスナップショットも復号できません。KEK は `.drbundle` ファイルとは別のシステムに保管してください。

初回起動時、保存済みバックアップスケジュールがない環境では日次スケジュール（`02:00 UTC`、30 日保持、毎週日曜 `03:00 UTC` のリストア検証）が作成され、`OLIVARES_DR_PASSPHRASE_FILE` が未設定であれば `<data-dir>/backups/` に `<data-dir>/dr-recovery.key` で封緘して書き出されます。状態を確認し、コピーを別ホストへ退避してください。

```bash
sudo -u olivares olivares dr status
```

定期バックアップを専用のローカルマウントポイント（`/mnt/olivares-backups/<uuid>` など）へ向けるには次のように実行します。

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# データディレクトリの backups/ フォルダーへ戻す場合:
sudo olivares dr target --default
```

## 3. 一貫性のあるバックアップの取得

`olivares serve` の稼働中に `olivares dr backup` を実行すると、エンジン API 経由でシステム監査台帳にバックアップイベントが記録されます。superadmin アカウントでサインインするか（root 所有パッケージでは `sudo olivares login`）、superadmin トークン（`olivares tokens issue --superadmin`）を `--token-file <file>` または `OLIVARES_TOKEN` で渡してください。

### SQLite（ワークステーションおよび単一ノードサーバー）

SQLite バックアップは WAL 上で `VACUUM INTO` を使用するため、`serve` の稼働中でも安全に実行できます。

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

有効なシーラー鍵（`OLIVARES_SECRET_STORE_KEY` や `secret-store.key`）がストアと一致しない場合、`dr backup` はバンドルを書き込む前に拒否します。

### PostgreSQL（論理スナップショットまたは PITR コンパニオン）

PostgreSQL では `pg_dump` が `row_security=off` を維持するため、アプリケーションロールで実行すると `FORCE ROW LEVEL SECURITY` により中断されます。`file:` または `env:` 参照で `--dsn`、`--owner-dsn`（owner/app 分離構成時）、`--admin-dsn`（`NOSUPERUSER BYPASSRLS`）を指定してください。

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

`olivares dr backup` にはさらに 2 つの PostgreSQL フローがあります。

- **事前作成ダンプ（`--snapshot-file <path>`）:** 外部で作成した `pg_dump --format=custom` ファイルを鍵およびチェーン先端マニフェストとともにパッケージ化します（マルチテナントマニフェストを完全にするため `--admin-dsn` も引き続き渡してください）。
- **ポイントインタイムリカバリ用コンパニオン（`--pitr-ref <uri>`）:** ストアバイトを含めず鍵とマニフェストのみのコンパニオンバンドルを作成し、継続的 WAL アーカイブと組み合わせます（`deploy/postgres/backup/pitr-setup.md`）。

標準およびコンテナ環境のスケジュール詳細は、[バックアップとリストア](/ja/how-to/backup-and-restore/) を参照してください。

## 4. オフサイト複製と保持ポリシー（3-2-1）

保護対象のホスト上のみに置かれたバンドルは災害復旧になりません。S3 互換バケット（AWS S3、Cloudflare R2、MinIO、Wasabi）へ直接複製し、Grandfather-Father-Son（GFS）保持で整理してください。

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

S3 Object Lock 対応バケットでランサムウェア耐性を持たせるには、書き込み用と削除用の資格情報を分離します。

1. `s3:DeleteObject` を持たない書き込み資格情報で、少なくとも 1 つの `--gfs-*` 期間を指定して `dr backup ... --offsite-immutable` を実行します。各バンドルは最短の GFS 期間中 `COMPLIANCE` モードでロックされます。
2. 別の管理ホストから専用の削除用資格情報で `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` を実行します。

既存のオフサイトバンドルは `olivares dr push`、`olivares dr ls --offsite`、`olivares dr pull` で直接管理できます。

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. インシデント前の検査・検証・ドリル

復号せずにバンドルの非秘密マニフェスト（エンジン、テナント、チェーン先端、`not_included` パス）を確認します。

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

非破壊でバンドルを検証します（展開・復号し、一時環境にリストアして、すべてのイベント署名・チェックポイント・チェーン先端を検証します）。

```bash
# SQLite（データベースサーバー不要）:
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL（--scratch-dsn 経由で一時データベースとロールを作成）:
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

実際の SQLite バンドルで SLO 目標に対する RTO を計測し、署名済み `dr.drill` 監査イベントを記録するには次のように実行します。

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. 状態のクリーンなリストア

リストア中に稼働中のライターがストアやファイルと競合しないよう、実行中のエンジンを停止してからリストアします。`--data-dir` に対してエンジンが応答している場合、`olivares dr restore` は何も変更せず拒否します。

### リストア前の確認事項

1. 復元先ホストに同じ（または互換性のある新しい）リリースの Olivares AI をインストールします。
2. クローンした仮想マシンでは、元のマシン ID を引き継ぐ意図がない限り、リストア前に `/etc/machine-id` を一意化します（`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`）。
3. デプロイメント所有のシーラー鍵（`OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY`、`OLIVARES_EVENTING_SECRET_KEY`）と `OLIVARES_EXECUTION_ENVIRONMENT_ID` を元環境と同じ値に設定します。
4. PostgreSQL では、運用者管理の監査署名鍵を `/etc/olivares/pki/audit-ed25519.pem`（`0640`、グループ `olivares`）に配置し、`olivares setup` または `olivares db init` でデータベースロールを作成します。
5. PostgreSQL 15、16、17、18 では、既存環境を置き換えるリストアの前に `postgresql.conf` で `max_locks_per_transaction = 256` を設定して PostgreSQL を再起動します。

### SQLite でのリストア

既存の SQLite 環境では `--in-place` を使い、現在のストアと鍵を `*.pre-restore-<timestamp>` として退避する前にステージングと検証を行います。

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

代替ホスト上で登録済みフォルダーを別の親ディレクトリ配下に展開する必要がある場合は、`--files-root /srv/olivares-folders` を追加してください。

### PostgreSQL でのリストア

分離ディレクトリインベントリルーチンを含むバンドルをリストアする場合は、ターゲットデータベース（`.../postgres` ではなく `.../olivares` など）を指す `--superuser-dsn` を渡し、検証完了後にその一時スーパーユーザー DSN ファイルを削除します。

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

エンジンを起動せずにローカルのリストア制御状態を確認するには、`olivares dr restore-status --data-dir /var/lib/olivares -o json` を実行します。

### リストア後の検証

1. サービスが正常に起動したことを確認し、`olivares doctor` と `olivares dr status` を確認します。
2. CLI から監査台帳を再検証し、オフボックスに控えたチェックポイントピンと照合します。
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. PostgreSQL で eventing ライターフェンス（**Olivares AI Engineer** および **Business**）を使用している場合は、強制適用されていることを確認します。
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. 有償エディションで別サーバーへリストアした場合は、ライセンスの移管またはインストールを実行します（`sudo olivares activate --transfer` または `sudo olivares license install <file>`）。

## 7. ストア暗号化鍵のローテーションと復旧

`secret-store.key`（プロバイダー鍵、エージェントが使うシークレット、接続資格情報、個人保管庫項目を封緘）は、エンジン停止中に `olivares keys rotate-store` でローテーションできます。

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- マルチノード PostgreSQL レプリカのように `OLIVARES_SECRET_STORE_KEY` を環境変数で供給している場合は、`--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key` を渡し、どのノードも起動する前に全ノードの `OLIVARES_SECRET_STORE_KEY` を更新してください。
- ローテーションが中断して `secret-store-next.key` が残った場合は、`olivares keys rotate-store` を再実行して完了するか、まだどのシークレットも再封緘されていなければ `--abandon` を渡します。
- すべてのバックアップとノードからストア鍵が完全に失われた場合のみ、エンジン停止中に `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>` を実行して復号不能なシークレットを削除し、監査台帳に記録した上で資格情報を再登録してください。
- 署名鍵の保管状態と KMS エンベロープはいつでも `olivares keys status`（または設定済み KMS バックエンドに対して検証する `--verify-envelopes`）で確認できます。

## 関連ガイド

- [バックアップとリストア](/ja/how-to/backup-and-restore/)
- [アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/)
- [デプロイのセキュリティ強化](/ja/how-to/security-hardening/)
- [トラブルシューティング](/ja/how-to/troubleshooting/)
