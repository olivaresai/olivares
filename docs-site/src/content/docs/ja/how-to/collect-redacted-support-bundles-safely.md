---
title: "マスク済みサポートバンドルを安全に収集する"
description: >-
  CLI またはコンソールからマスク済みサポートバンドルを生成し、マニフェストの
  SHA-256 ダイジェストとマスク概要を検証して、共有前にシークレット除去の保証を
  確認します。
---

マスク済みサポートバンドルの生成とダウンロード（`olivares support bundle` および
`POST /v1/console/support-bundle`）は、**すべてのエディション**: **Olivares AI Community**、**Olivares AI Engineer**、**Olivares AI Business**
で利用できます。**Olivares AI Engineer** は商用ライセンス、署名済みリリース
チャネル、ローカルのトレース・メトリクス・ヘルス表示を追加し、
**Olivares AI Business** は営業時間内のメールサポート、外部監査エクスポート、
組織全体のコンプライアンスを追加します。

サポートバンドルは、`0600` パーミッションで作成される閉じた許可リスト方式の
`tar.gz` アーカイブです。任意のディレクトリを走査したり、鍵ファイルや
データベースバイナリをコピーしたり、シークレット参照（`file:`、`env:`、
`store:`）を解決したりすることはありません。

## サポートバンドルが収集する内容

アーカイブ内の各セクションは固定の診断許可リストから取得されます。

| アーカイブ内パス | 取得元 | マスク方針 |
|---|---|---|
| `manifest.json` | 書き込み時に生成 | `tool_version`、`olivares_version`、`created_at`、セクションごとの `sha256`、`redaction_summary`、`notice` を記録。 |
| `config/effective.txt` | 環境ファイル（`--config`）または有効な実効設定 | 公開用の非シークレットキーは保持し、未知のキーとインライン認証情報は `[REDACTED]` に置換。厳密な `file:`、`env:`、`store:` 参照はそのまま保持。 |
| `status/status.json` | `GET /status` | 自由記述および認証情報パターンをマスク。 |
| `logs/engine.log` | `--logs` ファイルや `journalctl`（`--journal`）、またはコンソールログリングバッファ | 行単位でマスク。最大 32 MiB（古いバイトはヘッダー付きで切り詰め）。 |
| `manifests/schema.json` | コンパイル済みスキーマコレクター（CLI） | 非シークレットのスキーマ一覧（API 層ではスキップ注記）。 |
| `manifests/dr-001.json` | `--dr-bundle` 入力（CLI） | 非シークレットの DR バンドルマニフェストのみを書き込み前にマスク。 |
| `verify/doctor.json` | `olivares doctor`（CLI） | マスク済み診断レポート。 |
| `verify/report-001.json` | `--verify-report` 入力（CLI） | 運用者が指定した `audit verify` またはリストア検証 JSON を書き込み前にマスク。 |
| `secrets/inventory.txt` | シークレットストアメタデータ（`List` のみ） | `NAME`、`DESCRIPTION`、`UPDATED` を列挙。シークレット値や値由来のフィンガープリントは含めません。 |

## 組み込みのシークレット除去保証

サポートバンドルビルダーは、アーカイブ書き込み前に 4 つのフェイルクローズド規則を
強制します。

1. **鍵マテリアルの拒否**: `secret-store.key`、`*-signing.key`、`*.key`、
   `*.pem` という名前の入力およびデータディレクトリ内のファイルは、読み取り前に
   拒否されます。
2. **シークレット参照の非解決**: `file:`、`env:`、`store:` ロケーターは
   `config/effective.txt` 内にリテラル文字列のまま残ります。
3. **最終コンテンツガード**: tarball を封緘する前に全セクションを機密コンテンツ
   検査に通します。未マスクのシークレットや個人情報パターンが検出された場合、
   コマンドは中断し一時アーカイブを削除します。
4. **ステータス収集のフェイルクローズド**: ライブの `GET /status` リクエストが
   失敗した場合（初回起動時の自己署名証明書など）、CLI は不完全なバンドルを黙って
   出力せず中断します。

## CLI からバンドルを収集する

サーバーホスト上で `olivares support bundle` を実行します。ローカル TLS 証明書の
検証には `--ca-cert` または `--pin-sha256` を指定し、そのホスト上の自己署名
証明書をすでに信頼している場合のみ `--insecure` を、ライブの `GET /status`
呼び出しをスキップする場合は `--offline` を指定します。

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

オフライン作業中に DR バンドルマニフェストや既存の監査検証レポートを添付する
場合は次のように実行します。

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

収集対象を絞るには、`config`、`status`、`logs`、`manifests`、`verify`、
`secrets` に対して `--include` または `--exclude` を使用します。`--dsn` が
`file:`、`env:`、`store:` 参照である場合は、サポートバンドルがシークレット参照を
解決しないため、リテラル DSN を渡すか `--exclude secrets` を指定してください。

CLI はアーカイブをモード `0600` でアトミックに書き込み、出力パスとマニフェストの
ダイジェストを表示します。

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## コンソール API からバンドルをダウンロードする

システム管理者は `POST /v1/console/support-bundle` を使用して稼働中のエンジンから
バンドルを生成・ダウンロードできます。このエンドポイントは AAL3 ステップアップ
セッションを要求し、監査イベントを記録し、`Cache-Control: no-store` を設定し、
`X-Olivares-Manifest-SHA256` レスポンスヘッダーでマニフェストダイジェストを
返します。

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## マニフェストダイジェストを検証し共有前に確認する

チケットやインシデントレポートにサポートバンドルを添付する前に、アーカイブ内の
`manifest.json` が生成時に表示されたダイジェストと一致することを確認し、マスク
概要を点検します。

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

送信前に次の点を確認してください。

1. `manifest.json` に対する `sha256sum` の出力が、CLI の
   `manifest.json sha256:...` 行または `X-Olivares-Manifest-SHA256`
   レスポンスヘッダーと一致すること。
2. `manifest.json` に次の `notice` が含まれていること:
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`。
3. `redaction_summary.total_redactions` と `sections_scrubbed` が想定どおりの
   マスクを示しており、`config/effective.txt`、`logs/engine.log`、
   `secrets/inventory.txt` を抜き取り確認して、非公開にすべきホスト名、認証情報、
   内部メモが含まれていないこと。
4. 確認が完了したら一時展開ディレクトリを削除すること（`rm -rf /tmp/inspect-bundle`）。

チケット起票前の症状別診断については、
[トラブルシューティング](/ja/how-to/troubleshooting/) と
[バックアップとリストア](/ja/how-to/backup-and-restore/) を参照してください。
