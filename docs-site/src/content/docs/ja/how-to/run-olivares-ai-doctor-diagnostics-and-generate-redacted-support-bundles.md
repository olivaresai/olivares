---
title: "olivares doctor 診断の実行とマスキング済みサポートバンドルの生成"
description: >-
  service・local・client 各ホストでの olivares doctor 実行、ヘルス・レディネスプローブの
  確認、および CLI またはコンソール API によるフェイルクローズなマスキング済み
  サポートバンドル生成のためのエンタープライズ手順書。
---

## 概要

`olivares doctor` を使用すると、秘密情報の値を一切出力することなく、ホストのインストール健全性、サービス隔離、TLS プローブ、ストア整合性、および任意の監査チェーン整合性を検証できます。インシデントのエスカレーション時には、`olivares support bundle`（またはコンソール API の `POST /v1/console/support-bundle`）を実行して、閉じた診断許可リスト、フェイルクローズな設定マスキング、全文ログスクラビング、整合性 `manifest.json`、および未マスキングのカタログ形式シークレットや PII が残存している場合に出力を拒否する最終ガードを備えたアトミックな `0600` `.tar.gz` アーカイブを生成します。

## アーキテクチャと前提条件

Olivares AI は、ライブホスト診断と外部共有可能な診断アーカイブを明確に分離しています。

| ワークフロー | コマンドまたはエンドポイント | 秘密情報の扱い | 出力 |
|---|---|---|---|
| ホスト診断 | `olivares doctor`（自動化には `-o json` を追加） | 環境ファイルの値やフック PEP URL を出力へ一切読み込まない | 構造化診断レポート（`olivares.ai/doctor/v1`）と終了コード `0` / `1` / `2` |
| ライブプローブ確認 | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | 未認証のライブネス・レディネス・公開ステータスのみ | HTTP `200` / `503` および JSON ステータス |
| CLI サポートバンドル | `olivares support bundle` | 閉じた許可リスト、フェイルクローズな `config/effective.txt`、標準リダクタ、nil シーラーによるシークレット一覧、最終ガード（`--no-redact` なし） | `manifest.json` の SHA-256 ダイジェスト付き `0600` `.tar.gz`（`olivares.support.bundle.v1`） |
| コンソール API バンドル | `POST /v1/console/support-bundle` | プロセス内データのみ（`journalctl` やループバック HTTP なし）。ステップアップ認証必須かつ監査イベントを記録 | `X-Olivares-Manifest-SHA256` ヘッダー付きのストリーム `0600` `.tar.gz` |

**前提条件:**

- 対象ホストに `olivares` CLI がインストールされていること（パッケージ版システムインストールでは `/var/lib/olivares` と `/etc/olivares/olivares.env` を読むため `sudo` を使用）。
- 初回起動時の自己署名証明書に対するライブ TLS ステータス確認では、CA ファイル（`/var/lib/olivares/tls.crt`）または初回起動ログに表示されたリーフ SPKI ピン（`pin_sha256`）。
- 共有前に生成アーカイブを検証するための `tar` と `jq`。

## ステップ 1: インストール形態に応じて `olivares doctor` を実行する

`olivares doctor` はファイルシステムからホストの形態（レポート内の `install_shape`）を自動判定します。

- `service`: 所有権マニフェストおよび/または systemd・OpenRC・launchd ユニットを持つパッケージ版／サービス管理インストール。
- `local`: サービスユニットを持たない `quickstart` または `serve` のデータディレクトリ（サービス系チェックは `not_applicable` を報告）。
- `client`: ローカルデータディレクトリを持たず、`olivares login` の保存済みコンテキストを持つ CLI 専用端末（`build-and-anchors`、リモート `/livez`、`/v1/auth/whoami`、`/v1/server-info` のバージョン一致を検証）。

パッケージ版 Linux ホストでの完全チェック:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

自動化やチケット添付向けに機械可読 JSON（`olivares.ai/doctor/v1`）を出力:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

コンプライアンスやアップグレード診断のため、特定テナントの厳格なローカル監査チェーン検証と署名付き更新チャネル検証を追加:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

`olivares serve` がデータディレクトリに記録されたストアではなく `--dsn` 経由で PostgreSQL に接続している場合は、`secret-store-key` チェックがストアを検証できるよう同じ `--engine` と `--dsn`（`file:` や `env:` 参照も可）を指定します。

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### `olivares doctor` の終了コードの解釈

| 終了コード | 意味 | 次のアクション |
|---|---|---|
| `0` | 正常 - すべての必須チェックに合格 | ホストレベルの修復は不要 |
| `1` | 欠陥を検出 - 1 件以上の必須チェックが失敗 | 各失敗チェックに表示された `remediation` 手順に従って修復 |
| `2` | 判定不能 - 必須チェックを測定できなかった（例: 非 root で `/var/lib/olivares` を読めない） | `sudo olivares doctor` で再実行するか不足している `--engine`/`--dsn` を指定 |

### このサーバーがリリースを自動で取り込むか確認する

チェック `automatic-updates` と JSON 出力の `automatic_updates` は、このサーバーが Olivares AI のリリースを自動で
インストールするかどうかを示します。

| `answer` | 意味 |
|---|---|
| `yes` | すべての条件を読み取り、満たしていることを確認した。`tool` はリリースをインストールするツール、`next_run` は次回の実行時刻。インストールするとサービスは再起動する |
| `no` | `reason` はリリースが取り込まれない理由、`command` はこのシステムでそれを変えるコマンド |
| `unknown` | `reason` は読み取れなかったもの |

`doctor` はこのためにローカルのファイルとタイマーを読み取ります。ネットワークには何も問い合わせず、何も変更しません。
「いいえ」は正当な選択なので、どの答えでも終了コードは変わりません。`GET /v1/console/health-summary` にも同じフィールドが
あります。SELinux がエンジンを制限しているホストでは、エンジンは rpm に問い合わせできず `unknown` と答えます。その場合は
そのサーバーで `sudo olivares doctor` を実行します。有効にする方法は[自動更新](/ja/how-to/install-from-packages/#自動更新)を参照してください。

## ステップ 2: ライブのヘルス・レディネス・ステータスプローブを確認する

バンドル収集前に、エンジンプロセスが稼働中であり書き込み可能かつステータスを返しているか確認します。

```bash
# ライブネスプローブ（プロセスが稼働中）
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# レディネスプローブ（ストア到達可・アクティブライター・セットアップ状態正常なら 200、それ以外は 503）
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# エンジンの CA 証明書（または --pin-sha256 <pin_sha256>）を使った CLI ステータス確認
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

`/livez` が `200` を返す一方で `/readyz` が `503` の場合、プロセスは動作していますが、ストアへの到達不可、スタンバイレプリカ状態、または初回セットアップ状態のブロック／読み取り不可（`setup_token_unreadable`）のいずれかが発生しています。

## ステップ 3: マスキング済みサポートバンドルを生成する

`olivares support bundle` は閉じた許可リストのエントリのみを収集します（`config/effective.txt`、`status/status.json`、`logs/engine.log`、`manifests/schema.json`、`manifests/dr-*.json`、`verify/report-*.json`、`secrets/inventory.txt`、`manifest.json`）。秘密鍵（`*-signing.key`、`secret-store.key`、TLS 秘密鍵）やデータディレクトリ内の任意ファイルがアーカイブへ入る経路はありません。

### systemd journald ログを含むオンラインバンドル

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

`--journal` を指定すると、`journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso`（上限 32 MiB）を実行し、複数行の PEM ブロックも捕捉できるよう全文に対して標準リダクタを適用します。

### エンジン停止時のオフラインバンドル

`--offline` で `GET /status` をスキップし、必要なセクションのみ（`config`、`status`、`logs`、`manifests`、`verify`、`secrets`）を選択します。

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### DR マニフェストと監査検証レポートの添付

非秘密の災害復旧バンドルマニフェスト（`--dr-bundle`）とマスキング対象の検証 JSON（`--verify-report`）を添付します。

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### コンソール HTTP API からのバンドル生成

ステップアップ認証を完了した管理者は、`POST /v1/console/support-bundle` から直接マスキング済みバンドルをダウンロードできます。API ハンドラはプロセス内データ（有効設定、ライブステータス、メモリ内ログリング、スキーママニフェスト注記、シークレットメタデータ）のみからアーカイブを組み立て（`journalctl` やループバック HTTP は呼び出しません）、監査レジャーに記録したうえで `X-Olivares-Manifest-SHA256` レスポンスヘッダーにマニフェストのダイジェストを返します。

## ステップ 4: 共有前にマスキングとマニフェスト整合性を確認する

外部チケットへ添付する前に、必ずアーカイブ一覧と `manifest.json` を検査してください。

```bash
# 1. ファイルモードが 0600 で、許可リストのエントリのみ含まれること（*.key がゼロ）を確認
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. マスキング件数、各セクションの SHA-256 ダイジェスト、セキュリティ注記を確認
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. config/effective.txt を抜き取り確認し、公開キーと参照文字列のみが含まれることを確認
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

`manifest.json` に `"tool_version": "olivares.support.bundle.v1"` が記載され、`file:` / `env:` / `store:` 参照が解決されずにそのまま記録されたことと署名・シーラー鍵が除外されたことを示す `notice` が含まれていることを確認してください。

## トラブルシューティング

| 症状 | 診断 | 修正 |
|---|---|---|
| `olivares doctor` が終了コード `2` で `root-checks: unknown` を返す | パッケージ版システムインストールに対して一般ユーザーで実行した | `sudo olivares doctor --mode system --data-dir /var/lib/olivares` で再実行 |
| `olivares doctor` で `secret-store-key` が失敗する | `OLIVARES_SECRET_STORE_KEY` または `secret-store.key` がストアと不一致、あるいは中断されたローテーションの `secret-store-next.key` が残っている | 一致する鍵を復元するか `olivares keys rotate-store` を完了させる。PostgreSQL `--dsn` 環境では `doctor` に `--engine postgres --dsn ...` を渡す |
| `olivares support bundle` が `refusing to emit <path>: unredacted secret/PII detected` で失敗する | フェイルクローズな最終ガードがチャネル内に残ったカタログ形式の秘密情報または PII を検出した | マスキングを回避しようとせず、指摘されたソースチャネルを確認して漏えい行を除去または修正し、バンドルを再生成する |
| オンラインの `support bundle` または `status` で TLS 検証エラーが発生する | 初回起動時の自己署名証明書がシステムのトラストストアに登録されていない | `--ca-cert /var/lib/olivares/tls.crt` または `--pin-sha256 <pin_sha256>` を指定する（本番では `--insecure` を避ける） |
| アーカイブに `logs/engine.log` が含まれない | `olivares support bundle` に `--logs` も `--journal` も指定していない | `--journal --since "24 hours ago"`（systemd）または `--logs /path/to/engine.log` を指定して再実行 |

## セキュリティとガバナンス上の注意

- **フェイルクローズな設定マスキング:** `config/effective.txt` ではキー名は保持されますが、値がそのまま出力されるのは審査済みの公開設定許可リストに載るキー（かつカタログ秘密情報や URL ユーザー情報を含まない場合）または厳密な `file:`・`env:`・`store:` 参照のみです。未知のキー、DSN、認証情報、および `OLIVARES_EXTRA_ARGS` は構造的に `[REDACTED]` に置換されます。
- **シークレット値への到達不可:** `secrets/inventory.txt` は nil シーラーでシークレットストアを開くため `Resolve`/`Get` を実行できず、メタデータ（名前、ヒント、説明、更新日時）のみを一覧化します。
- **フリーテキストチャネルの目視確認:** ログ・ステータス・検証レポートのフリーテキストマスキングはカタログ／パターンベース（API キー、JWT、Bearer トークン、PEM ブロック、クレジットカード、メールアドレス、IP、`key=value` 形式の秘密情報）です。構造のない不透明な高エントロピー文字列やカタログ外の PII がログ行やシークレット説明文に含まれている場合は検出されない可能性があるため、説明文やログに生の秘密情報を貼り付けず、外部共有前にアーカイブを目視確認してください。

## よくある質問（FAQ）

### 社内エンジニアリング向けに `--no-redact` フラグはありますか？

いいえ。マスキングとフェイルクローズな最終ガードは `olivares support bundle` と `POST /v1/console/support-bundle` の双方で無条件に有効です。

### なぜ `config/effective.txt` に `file:/etc/olivares/db.pass` や `store:smtp-pass` がそのまま表示されるのですか？

標準のシークレット参照（`file:`、`env:`、`store:`）は実体を一切解決せずに参照文字列のみを記録します。これにより、秘密情報の中身に触れることなく、どのロケータが設定されているかをサポート担当者が確認できます。

### `olivares doctor` と `olivares support bundle` はどう使い分けますか？

即時の読み取り専用ホストトリアージや自動ヘルスゲート（終了コード `0`、`1`、`2`）にはまず `olivares doctor` を実行してください。インシデント対応者やサポート担当者へ渡す、整合性ハッシュ付きでマスキング済みの可搬 `.tar.gz` スナップショットが必要な場合に `olivares support bundle` を使用します。
