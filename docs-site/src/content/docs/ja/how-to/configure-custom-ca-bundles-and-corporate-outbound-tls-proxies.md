---
title: "カスタム CA バンドルと企業向けアウトバウンド TLS プロキシの設定"
description: >-
  Linux・systemd・コンテナ環境でプライベート企業ルート CA を信頼させ、
  HTTPS_PROXY と NO_PROXY を設定し、コネクター・プロバイダー・隔離セッション全体で
  厳格な TLS 検証を維持するためのエンタープライズ向けプレイブック。
---

## 概要

このプレイブックでは、TLS 証明書検証を無効化することなく、企業向けアウトバウンド HTTPS プロキシ配下、またはプライベート認証局（CA）で署名された社内サービスと連携して Olivares AI を運用する手順を説明します。企業のルート CA を Linux ホストのトラストストアにインストールする（または結合済みルートバンドルを `SSL_CERT_FILE` に指定する）ことで、Olivares AI エンジン、モデルプロバイダー、コネクター、OIDC フェデレーション、および隔離されたエージェントセッションへ自動的に信頼が伝播します。同時に、`HTTPS_PROXY` と `NO_PROXY` を設定することで、ローカル制御通信を妨げずに外部通信をプロキシ経由へルーティングできます。

## アーキテクチャ：Olivares AI が CA ルートとアウトバウンドプロキシを解決する仕組み

Olivares AI はすべてのアウトバウンド接続で既定で TLS 証明書を検証し、特定のエグゼキューター設定や開発用 CLI フラグで明示的にオプトインしない限り `InsecureSkipVerify` を有効化しません。

| コンポーネント | トラストストアの解決方法 | アウトバウンドプロキシの挙動 |
|---|---|---|
| **Olivares AI エンジン**（コネクター、モデルプロバイダー、Webhook） | Go `crypto/x509` の Linux システムルート（`/etc/ssl/certs/ca-certificates.crt`、`/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`、`/etc/ssl/cert.pem` など）または `SSL_CERT_FILE` / `SSL_CERT_DIR`。 | Go の `http.ProxyFromEnvironment` により `HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`（大文字・小文字両対応）を尊重。 |
| **OIDC / フェデレーション**（Olivares AI Business） | ホストの信頼ファイルおよびディレクトリ（または `SSL_CERT_FILE` / `SSL_CERT_DIR`）を読み込み、ファイルサイズと更新時刻を監視して更新済みルートを反映。 | 標準のプロキシ環境変数を尊重。 |
| **隔離エージェントセッション**（セッション別 egress プロキシ） | `SSL_CERT_FILE`（または最初の Linux システムトラストバンドル）を読み込み、実行ごとの一時プロキシ CA を追記した `0600` 権限のバンドルを作成し、`NODE_EXTRA_CA_CERTS`、`SSL_CERT_FILE`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE`、`GIT_SSL_CAINFO` として子プロセスへ渡す。 | セッションはエンジンのセッションプロキシ背後の隔離ネットワーク名前空間で実行され、ループバック・ホストアドレス・コンテナブリッジ・`169.254.169.254` を遮断。 |
| **ACME DNS-01 ヘルパー** | エンジン環境から `SSL_CERT_FILE` と `SSL_CERT_DIR` を継承。 | エンジン環境から `HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY` を継承。 |
| **CLI（`olivares`）** | システムトラストストア、`--ca-cert <path>`、またはリーフ SPKI ピニング（`--pin-sha256`）を使用。 | `HTTPS_PROXY` / `NO_PROXY` を尊重。 |
| **デプロイエグゼキューター**（Kubernetes、Nomad、リモート Docker、Olivares AI Business） | システムルート、またはエグゼキューター設定内の明示的な PEM パス（`ca_file` / `remote_ca_file` / `status_ca_file`）を使用。 | `NO_PROXY` 対象外であれば環境プロキシ変数を尊重。 |

## 前提条件

作業前に以下を準備してください。

1. **PEM 形式の企業 CA 証明書**（`-----BEGIN CERTIFICATE-----` ブロックを含む `.crt` または `.pem`。ルート CA と必要な中間 CA のみ。秘密鍵は含めないこと）。
2. **企業プロキシの URL**（例：`http://proxy.corp.example:3128`）およびプロキシを経由させない社内ホスト名・ドメイン・CIDR の正確な一覧。
3. **ホスト管理権限（`sudo`）**：OS トラストストア更新および `/etc/olivares/olivares.env`（systemd/OpenRC パッケージ環境）またはコンテナマウント設定（Docker/Compose）の編集に必要です。

## ステップ 1：Linux ホストのトラストストアに企業ルート CA をインストールする

OS トラストストアの更新は、パブリック CA を維持したままプライベート企業 CA を追加でき、エンジン・フェデレーション・セッション egress プロキシのすべてに自動継承されるため最も確実です。

### Debian / Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

これにより `/etc/ssl/certs/ca-certificates.crt` が再生成されます。

### RHEL / Rocky Linux / AlmaLinux / Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

これにより `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`（および `/etc/pki/tls/certs/ca-bundle.crt`）が再生成されます。

### Alpine Linux（OpenRC）

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

これにより `/etc/ssl/cert.pem` が更新されます。

## ステップ 2：systemd / OpenRC で `SSL_CERT_FILE` とアウトバウンドプロキシを設定する

パッケージ版は `/etc/olivares/olivares.env`（`root:olivares`、アップグレード時も保持）から環境変数を読み込みます。

:::caution[`SSL_CERT_FILE` は既定のシステム CA バンドルを置き換えます]
`SSL_CERT_FILE` を設定すると、Go の `crypto/x509` およびセッション egress プロキシは OS の CA バンドルの代わりに**そのファイルのみ**を読み込みます。TLS 復号・再署名を行わない構成で、社内ホスト（企業 CA 署名）とパブリックエンドポイント（`api.anthropic.com` や `api.github.com` など）の両方へ接続する場合は、OS バンドルと企業 CA を連結した 1 つの PEM ファイルを作成してください。
:::

### 結合 CA バンドルの作成（`SSL_CERT_FILE` を使用する場合）

```bash
# Debian/Ubuntu の例（RHEL 系では /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem を使用）
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### `/etc/olivares/olivares.env` にプロキシと信頼設定を追加する

`/etc/olivares/olivares.env` を編集し、企業プロキシと `NO_PROXY` 除外リストを設定します。

```dotenv
# 任意：OS トラストストアの代わりにカスタム結合バンドルを使う場合のみ指定
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# アウトバウンド企業プロキシ
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# ループバックおよびプロキシを経由してはならない社内インフラは必ず除外する
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

サービスを再起動して反映します。

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## ステップ 3：コンテナ環境でカスタム CA バンドルとプロキシを設定する

Docker または Docker Compose 環境では、結合済み CA バンドルを読み取り専用でマウントし、`SSL_CERT_FILE`、`HTTPS_PROXY`、`NO_PROXY` を環境変数で渡します。

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

コンテナ内でネイティブセッションを実行する場合は、[Docker でデプロイする](/ja/how-to/docker-deployment/) および [ツールごとのネットワーク宛先](/ja/reference/network-destinations/) の手順どおり `/dev/net/tun` デバイスマッピングを維持し、セッション egress プロキシがマウント済み `SSL_CERT_FILE` を継承しつつ名前空間分離を適用できるようにしてください。

## ステップ 4：CLI クライアント・コレクター・インバウンド TLS の設定

- **CLI からエンジンへの信頼**：`olivares login` 実行時に `--ca-cert /path/to/corp-root-ca.pem` を指定するか、`--pin-sha256 <hash>` でリーフ証明書をピン留めします。ローカル開発以外で `--insecure` を使用しないでください。
- **コンソールでの企業証明書配信**：`olivares certificate upload --cert chain.pem --key server-key.pem` で証明書チェーンと秘密鍵をアップロードするか、`/etc/olivares/olivares.env` に `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key` を設定します。詳細は [ポートと証明書の変更](/ja/how-to/change-port-and-certificate/) を参照してください。
- **コレクターの相互 TLS（Olivares AI Business）**：コアに `--grpc-client-ca /path/to/collector-ca.pem` を渡し、エッジコレクターが企業 CA 署名のクライアント証明書で認証するようにします。

## ステップ 5：信頼チェーンとアウトバウンド接続を検証する

ユーザーへ公開する前に、PEM バンドルとプロキシ経由の実際の TLS ハンドシェイクを確認します。

```bash
# 1. 企業 CA が有効な PEM であることを確認し、サブジェクトと有効期限を表示
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. 作成したバンドルと企業プロキシ経由でアウトバウンド HTTPS 接続を確認
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. エンジンのヘルスチェックと診断を実行
olivares readyz
olivares doctor

# 4. TLS やプロキシのエラーがないかサービスログを確認
sudo journalctl -u olivares -n 100 --no-pager
```

## トラブルシューティング

| 症状 | 考えられる原因 | 対処法 |
|---|---|---|
| 社内フォージや IdP 接続時に `x509: certificate signed by unknown authority` | ホストトラストストアまたは `SSL_CERT_FILE` に企業ルート／中間 CA が不足している | 完全な CA チェーン（ルート + 中間）を OS トラストストアに追加し、`update-ca-certificates` / `update-ca-trust extract` を実行して `olivares` を再起動する。 |
| 社内ホストは接続できるが、パブリックモデルプロバイダーで `unknown authority` が発生する | `SSL_CERT_FILE` がプライベート企業 CA のみを指し、パブリックルートを置き換えている | OS の CA バンドルと企業 CA を 1 ファイルへ連結するか、`SSL_CERT_FILE` を外して更新済み OS トラストストアを利用する。 |
| セッション内の `node` や `curl` は成功するが `git` のみ TLS 検証に失敗する | カスタム CA をホストトラストストア / `SSL_CERT_FILE` ではなく `NODE_EXTRA_CA_CERTS` のみに設定している | OS トラストストアまたはエンジンの `SSL_CERT_FILE` に CA を登録し、セッション egress プロキシが `GIT_SSL_CAINFO` も自動エクスポートするようにする。 |
| ローカルヘルスチェック、Postgres、ループバック通信がタイムアウトまたは `502`/`403` を返す | `NO_PROXY` 設定漏れによりループバックや社内サービスが企業プロキシへ転送されている | `localhost,127.0.0.1,::1` と社内ホスト名／CIDR を `NO_PROXY` および `no_proxy` の両方に追加する。 |
| プロキシ認証が失敗する、またはログに資格情報が漏れる | 特殊文字の URL エンコード漏れ、またはスクリプト内でプロキシ URL を出力している | 資格情報は `/etc/olivares/olivares.env`（`0640 root:olivares`）に保管し、予約文字を URL エンコードするか、可能なら IP 許可リスト／Kerberos／mTLS プロキシを使用する。 |
| 企業 IdP の CA ローテーション後に OIDC ログインが失敗する | 新 CA がホストトラストストアへ反映される前に旧 CA を削除した | 移行期間中は新旧両方の CA を登録し、`update-ca-certificates` / `update-ca-trust extract` 実行後にログインを確認してから旧 CA を削除する。 |

## セキュリティとガバナンス上の注意

- **トラストストア乗っ取り対策**：Olivares AI は信頼されないワークスペースプロジェクト設定による `SSL_CERT_FILE`・`NODE_EXTRA_CA_CERTS` の上書きを禁止し、MCP ゲートウェイ（Olivares AI Engineer）は管理対象 MCP サーバー起動時にユーザー指定の `SSL_CERT_FILE`、`SSL_CERT_DIR`、`NODE_EXTRA_CA_CERTS`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE`、`AWS_CA_BUNDLE` およびプロキシ変数を除去します。
- **本番環境で TLS 検証を無効化しない**：CLI の `--insecure` やデプロイエグゼキューターの `insecure_skip_verify` は避け、正しい CA バンドルを配置して中間者攻撃を防いでください。
- **`/etc/olivares/olivares.env` の保護**：特に `HTTPS_PROXY` に資格情報を含む場合は、ファイル権限を厳格に制限してください（`root:olivares`、モード `0640`）。

## よくある質問（FAQ）

### エージェントセッション用に `NODE_EXTRA_CA_CERTS`、`REQUESTS_CA_BUNDLE`、`GIT_SSL_CAINFO` を個別に設定する必要がありますか？
いいえ。企業 CA を Linux ホストのトラストストアにインストール（またはエンジンの `SSL_CERT_FILE` に設定）すれば、Olivares AI のセッション別 egress プロキシがホストバンドルと一時セッションプロキシ CA を統合し、`NODE_EXTRA_CA_CERTS`、`SSL_CERT_FILE`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE`、`GIT_SSL_CAINFO` を各セッションへ自動エクスポートします。

### 大文字（`HTTPS_PROXY`、`NO_PROXY`）と小文字（`https_proxy`、`no_proxy`）の両方を設定すべきですか？
はい。Go の `net/http` は大文字を優先し小文字へフォールバックする一方、一部の子プロセスツールは小文字を優先します。両方を同じ値で設定することでルーティングの不整合を防げます。

### エンジンに `HTTPS_PROXY` を設定すると、Olivares AI のセッションネットワーク分離はバイパスされますか？
いいえ。ネイティブエージェントセッションは引き続きソケットフィルター付きの専用ネットワーク名前空間およびセッション別 egress プロキシの背後に隔離され、サーバーループバック、ホストアドレス、コンテナネットワーク、およびクラウドメタデータ（`169.254.169.254`）へのアクセスは遮断されたままです。

### 各コーディングツールでファイアウォールや企業プロキシが許可すべき宛先はどこで確認できますか？
対応ツールごとのプロバイダー API、ベンダーログインホスト、およびプロファイルパッケージレジストリを一覧化した [ツールごとのネットワーク宛先](/ja/reference/network-destinations/) を参照してください。
