---
title: "定期的な災害復旧とリストアドリルを実行する"
description: >-
  自動バックアップと検証をスケジュールし、隔離されたステージングホストまたは
  使い捨てデータベースで非破壊リストアドリルを実行し、復元された監査チェーンと
  RPO/RTO を記録します。
---

スケジュール済みバックアップ、オフサイト複製、`olivares dr verify`、
`olivares dr drill`、`olivares dr restore`、および `olivares audit verify` は
**すべてのエディション**: **Olivares AI Community**、**Olivares AI Engineer**、
**Olivares AI Business** で利用できます。**Olivares AI Engineer** はローカルの
トレース・メトリクス・ヘルス監視を追加し、**Olivares AI Business** は外部監査
エクスポート（`olivares audit export`、`GET /v1/audit/export`）、ツリー証明、
コンプライアンスレポート、SIEM/ITSM 送信、KMS 封緘署名鍵（CMEK、BYOK、HYOK）を
追加します。

テストされていないバックアップはバックアップではありません。定期的な非破壊リストア
ドリルにより、暗号化された `.drbundle` ファイルが保管済み KEK で復号でき、
きれいに復元され、RPO および RTO 目標内で連続性安全な監査台帳を維持できることを
証明できます。

## 自動バックアップと検証をスケジュールする

コンソールの **バックアップ** 画面（`/backups`）またはシステム管理者（`system:admin`）
トークンを使った `PUT /v1/console/dr/schedule` で自動バックアップを設定します。
エンジンはリーダー制御の定期ポンプ（`dr-backup-schedule`、
`OLIVARES_DR_SCHEDULE_INTERVAL` で制御、デフォルト `1m`、`"0"` で無効化）を
実行し、5 フィールドの cron 式を評価して結果を監査台帳に記録します。

| スケジュール項目 | 用途 | 備考 |
|---|---|---|
| `enabled` と `cron` | バックアップ周期 | 5 フィールド cron 式（例: `0 2 * * *`）。 |
| `retain_days` | ローカル保持期間 | ローカルバンドルの保持日数を指定する非負整数。 |
| `local_target` | 管理対象バックアップディレクトリ | マウント済みかつ書き込み可能である必要があり、スーパー管理者権限が必要。 |
| `verify_cron` | 定期リストアテスト周期 | 最新のスケジュール済みバックアップを自動検証し `last_verify_rto_ms` を記録。 |
| `rpo_hours` と `rto_minutes` | 復旧目標 | `rpo_exceeded` および `rto_exceeded` の算出に使用。 |
| `offsite` | S3 互換オフサイトコピー | `endpoint`、`bucket`、`region`、`prefix`、`credential_ref`、および `gfs`（`daily`、`weekly`、`monthly`、`yearly`、`keep_last`）を指定。 |
| `require_dual_control_restore` | コンソールリストアの二重管理 | コンソールからのリストアに別管理者アカウントの承認を必須化（有効化は即時、解除は待機）。 |

`GET /v1/console/dr/schedule` を読み取り、`last_run`、`next_run`、
`last_run_status`、`last_run_error`、`last_backup`、`backup_age_seconds`、
`last_verify`、`last_verify_status`、`last_verify_rto_ms`、`rpo_exceeded`、
`rto_exceeded`、および `offsite_lock`（`compliance`、`governance`、
`no_default`、`none`、または `unknown`）を監視します。

サーバーの停止や再起動で中断されたスケジュールバックアップまたはリストアテストは、理由
`interrupted`（`last_run_failure_reason`、`last_verify_failure_reason`）の `failed`
として終了し、次回の起動から数分以内にもう一度だけ実行されます。予告なく終了したサーバー
（クラッシュや停電）は、再起動時にこれを記録します。2 回目も中断された場合、次の実行は
予定時刻になります。1 つの PostgreSQL データベースを複数ノードで使う場合、実行するのは
アクティブなノードだけです。スケジュールバックアップからリストアしたサーバーも、コピーが
そのバックアップの実行中に作られたため、そのバックアップが `interrupted` の状態で起動し、
新しいバックアップを作成します。

最初のスケジュールバックアップより前に予定時刻を迎えたリストアテストには、まだテストする
対象がありません。結果は記録されず、`olivares dr status` とバックアップページにその旨が表示
され、そのバックアップの後に実行されます。予定されたバックアップがあったのに 1 つも残って
いない場合や、スケジュールバックアップが無効の場合、テストは `failed` として終了します。

## 非破壊リストアドリルを実行する

### 合成連続性ドリル

`olivares dr drill` を実行すると、本番データディレクトリに一切触れずに、スクラッチ
ディレクトリ内に一時的な署名済み台帳を生成し、バックアップし、一時環境を破棄した
うえでリストアしてチェーン全体を検証します。

```bash
olivares dr drill --events 100
```

PostgreSQL 環境では、スーパーユーザー保守用 DSN を `--scratch-dsn` に指定すると、
SQLite チェックと並行して使い捨てデータベース上で同じ往復を実行します。

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### 実 SQLite バンドルのドリル（`--from`）

本番の SQLite `.drbundle` をエンジンなし・ネットワークなしで一時ディレクトリに
復元し、台帳全体を再検証して、署名済み `dr.drill` イベントを環境の監査台帳に
封緘するには次のように実行します。

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

台帳へ `dr.drill` イベントを追記せずに実行するには `--no-record` を付けます。
終了コード `7` は、バンドルの復元とチェーン検証には成功したものの、測定された RPO
または RTO が指定した目標を超過したことを示します。

### 非破壊バンドル検証（`dr verify`）

SQLite と PostgreSQL のいずれのバンドルでも、`olivares dr verify` は一時
ディレクトリへバンドルを展開し、認証し、鍵を復号してスクラッチ環境へ復元します。

```bash
# SQLite バンドル
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL バンドル（使い捨てスクラッチ DB 使用）
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

`--scratch-dsn` を省略した場合、PostgreSQL の `dr verify` はバンドル整合性と
鍵の復号のみを確認し、台帳が復元・再検証されていない旨を報告します。

### 隔離されたステージングホストでの完全ドリル

少なくとも四半期ごとに、クリーンで隔離されたステージングホスト（本番稼働ホストでは
絶対に実行しないこと）へ実 `.drbundle` を復元し、ホスト準備、サービス起動、運用
手順書をエンドツーエンドで検証します。

1. クローンした VM では、ステージングホストが本番マシンの ID を名乗らないよう、
   リストア前に `/etc/machine-id` を再生成します。

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. ステージングホスト上の Olivares AI サービスを停止し、`olivares dr restore` を
   実行します。

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   使用中のターゲットディレクトリを置き換える場合は `--force` を、登録済み
   フォルダーを別パスに復元する場合は `--files-root <ディレクトリ>` を指定します。
   別ホスト上では有効な商用ライセンスなしでもリストアが完了するため、ステージングでの
   データベースおよび台帳整合性検証のために本番ライセンスを移行する必要はありません。

3. ステージングエンジンを起動し（`sudo systemctl start olivares`）、状態を
   確認します。

## 復元された監査チェーンとデータベース整合性を検証する

`olivares dr restore` はバンドルを認証し（`hmac-sha256-kek-v1`）、封緘された
署名鍵を復号し、SQLite または PostgreSQL ストアを復元して、復元された台帳が
連続性安全でなければ非ゼロで失敗します。ステージングエンジンの起動後、両方の
チェックを実行して運用上および暗号上の整合性を確認します。

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

`olivares audit verify -o json` を使用すると、出力をドリル証跡としてアーカイブ
できます（必要に応じて `--verify-report` でサポートバンドルにも添付できます）。

## RPO と RTO を記録する

定期検証およびステージングドリルのたびに、次の指標を記録してください。

1. **バンドルメタデータ**: バンドルファイル名、タイムスタンプ（`taken_at`）、
   SHA-256 ダイジェスト（`bundle_sha256`）。
2. **実測 RPO**: 検証済み最新バックアップの経過時間（`backup_age_seconds` または
   `dr drill --from` の `rpo_seconds`）と `rpo_hours` / `--rpo-target` の比較。
3. **実測 RTO**: 展開、認証、復号、復元、起動、台帳検証までの合計時間
   （`last_verify_rto_ms` または `dr drill` の `rto_ms`）と `rto_minutes` /
   `--rto-target` の比較。
4. **台帳証明**: `chain_ok`、テナント数、イベント数、および封緘された `dr.drill`
   監査イベントの `ledger_seq`。

バックアップ作成の詳細、鍵保管ルール、PostgreSQL リストア契約については、
[バックアップとリストア](/ja/how-to/backup-and-restore/) および
[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/) を参照してください。
