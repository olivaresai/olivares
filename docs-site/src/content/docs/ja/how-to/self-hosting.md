---
title: Olivares AI をセルフホストする
description: >-
  Olivares AI を自分で運用する（単一バイナリ、Docker Compose、Kubernetes）。
  デフォルト認証情報なし、一度だけ使えるセットアップトークン、TLS 有効、
  必須のテレメトリなしが初期設定です。
---

> デプロイ用パッケージは Olivares AI Business チャネルで提供されます。ここでは公開状況は未検証です。ローカルチャートを使う前に、チャネルの手順でパッケージと発行者を検証してください。マニフェストの例では Olivares AI Business が提供する `business-install.yaml` を使います。エアギャップ環境へのインストールには Olivares AI Enterprise が必要です。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Olivares AI <!-- release -->`1.0.7`<!-- /release --> の公開成果物は cosign / Sigstore で署名されており、SBOM および SLSA 来歴証明が付属します。実行前に必ず各成果物を検証してください。

Olivares AI は**セルフホストを第一に**設計されています。製品全体が Web UI を含む 1 つの静的
バイナリなので、最も簡単なデプロイは 1 つのファイルです。複数ノードや本番環境には Compose と
Kubernetes を使えます。どの方法でも初期設定は同じように安全です。デフォルト認証情報はなく、
セットアップトークンは一度だけ使え、TLS は有効です。

必須のテレメトリはありません。Olivares AI Community が Olivares AI に接続することはありません。オンラインで購入した Olivares AI Engineer と Olivares AI Business は、ライセンスの有効化と 72 時間のリースの更新のために `licenses.olivares.ai` に接続します。Olivares AI Enterprise の契約には、この接続なしにサーバー自身が検証するライセンスを含めることができます。それ以外にネットワークの外へ出るのは、あなたが設定または実行したものだけです。モデル API への呼び出し、SIEM と Webhook の出力、外部の埋め込みプロバイダー、`olivares upgrade` です。

このガイドはデプロイの **意思決定ページ** です — 選択肢とそのセキュアなデフォルト設定を
一目で把握できます。各シナリオの手順を追ったインストールについては、getting-started
チュートリアルがすべての経路をエンドツーエンドで解説しています:
[単一ノード (systemd)](/ja/tutorials/getting-started/single-node/) ·
[Docker Compose](/ja/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/ja/tutorials/getting-started/kubernetes/) ·
[air-gapped (エアギャップ)](/ja/tutorials/getting-started/air-gapped/)。まず成果物を暗号的に
検証するには [ダウンロードしたものを検証する](/ja/how-to/verify-a-release/) を、
ネットワーク非接続のサイトについては
[エアギャップ環境でインストールする](/how-to/air-gap-install/) を参照してください。

**NATS イベント配信:** Core NATS ブリッジと NATS JetStream には Olivares AI Business Identity & Scale が必要です。Olivares AI Community はプロセス内でイベントを配信します。

## セキュアなデフォルト設定 (すべての経路)

| デフォルト | 動作 |
|---|---|
| **認証情報** | なし。初回起動時に **ワンタイムかつ単一利用のセットアップトークン** (`olst_…`) を表示する。これを使って最初の管理者を作成する。 |
| **TLS** | デフォルトで有効。`--insecure` (平文) は localhost での開発専用。 |
| **バインド** | デフォルトで**すべてのインターフェース**（`:8443`、`:8444`）。これはサーバーです。このホストだけに制限するには `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` を渡します。 |
| **ライセンス** | オープン（AGPL）バイナリでは、ライセンスは **オフライン** で検証され（Ed25519）、証明（attestation）にのみ用いられる。オープン製品をゲートしたり劣化させたりすることは決してなく、この点は変わらない。Olivares AI Business は、Regulated Operations、AI Runtime Security、Compliance Packs、Identity & Scale を 1 つのサブスクリプションに含みます。お客様は各ファミリーを有効または無効にできます。Olivares AI Engineer と Olivares AI Business は同じライセンス付きバイナリを使用します。残りの商用コードは非公開です。 |
| **テレメトリ送信** | オフ。オンラインで購入した Olivares AI Engineer または Olivares AI Business では、サーバーが起動のたびに約 1 分以内に `licenses.olivares.ai` でライセンスを更新する。 |

## パッケージリポジトリ（推奨）

Linux サーバーでは、署名付きパッケージリポジトリ（`https://packages.olivares.ai`、
OpenPGP フィンガープリント `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）から Olivares AI
をインストールします。Alpine、直接のパッケージダウンロード、ファイアウォール設定については
[パッケージからインストールする](/ja/how-to/install-from-packages/)を参照してください。

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。

## 選択肢 1 — 単一バイナリ

1 つの静的成果物 (純 Go の SQLite ストア、つまり C ツールチェーン不要) をビルドして実行します:

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

初回起動時、エンジンはセットアップバナーを表示します:

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

最初の管理者を作成し、ログインします:

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

データディレクトリには SQLite データベース、監査署名鍵、TLS マテリアルが格納されます。
バックアップを取り、保護してください。

### 会社の証明書を使う

ブラウザーがサーバーを信頼するのは、`https://<名前>:8443/trust` からサーバー独自の認証局をインストールした後か、サーバーが会社の証明書を提供しているときです。会社の証明書を提供するには:

1. **設定 › サーバーのアドレス** でサーバーのアドレスを保存します。証明書にはそのアドレスが必要です。
2. **証明書** で、証明書チェーン (まずサーバーの証明書、次に中間証明書、PEM) を貼り付けるかファイルを選択し、その秘密鍵 (PEM、パスフレーズなし) のファイルを選択します。このページは鍵を表示しません。ファイル名、サイズ、鍵のアルゴリズム (例:「RSA 鍵、2048 ビット」) だけを示します。チェーンと鍵を一緒に含むファイルはチェーンの欄に入れると、ページが鍵を取り出します。
3. **アップロードして使用** を選択します。動作中のサーバーがすぐに証明書を提供します。再起動はしません。

ターミナルでは `olivares certificate upload --cert chain.pem --key server-key.pem` で同じことができ、`olivares certificate show` で使用中の証明書を確認できます。

変更には管理操作の追加確認 (totp またはパスキー) が必要で、監査台帳に記録されます。サーバーは、証明書と対応しない鍵、RSA 2048 や ECDSA P-256 より弱い鍵、期限切れの証明書やサーバーのアドレスを含まない証明書、認証局に届かないチェーンを拒否します。拒否されたアップロードは何も変更しません。`.pfx` または `.p12` ファイルは先に PEM に変換してください: `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` と `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`。

サーバーは鍵を自身の TLS 鍵と同じ場所、データディレクトリの `tls.key` に書き込みます。読み取れるのはサーバーのアカウントだけです。鍵を返すルートはありません。会社の証明書を使っている間、サーバーは自身のペアを `tls.crt.local` と `tls.key.local` として保持します。**サーバー独自の認証局を使用** (または `olivares certificate revert --yes`) でそのペアに戻せます。アップロードで置き換えた証明書や、元に戻すときに外した証明書は、`tls.crt.operator-<UTC>` と `tls.key.operator-<UTC>` として残ります。サーバーはそのうち新しい 3 組を残し、古いものを削除します。不要になったら手動で削除してください。

### カスタムデータディレクトリ (`layout: custom`)

既定のネイティブレイアウトは `/var/lib/olivares` です。署名済みサービスアダプタ
（`install.sh --data-dir`、`scripts/install-service.sh`）は **形状** により
**カスタム** データディレクトリを認めます。許可リストではありません。所有
マニフェストは `"layout": "custom"` を記録します（`INSTALL.md`）。

SDD 04 §6: 設定可能な各フィールドは owner、schema、accepted sources、validator を
宣言します。ここでの専用ディレクトリの owner はアダプタ、親の owner はオペレータです。
次はアダプタ自身の拒否文字列です（`scripts/install-service.sh`）:

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` は `OLIVARES_DATA_DIR` に同じ 2 階層規則を使います:
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`。`OLIVARES_DATA_DIR` と明示選択された
`OLIVARES_WORKSPACE_DIR` を尊重します。

ユニットはディレクトリを `ReadWritePaths=<data-dir>` として描画します。`ProtectHome=false` と
`PrivateTmp=false` を設定しているので、`/home`、`/root`、`/run/user`、`/tmp`、`/var/tmp`
配下のディレクトリにも追加のマウントは要りません。インストーラーは、`/tmp` と `/var/tmp` が
起動時やタイマーで消去されうることを警告します。

`olivares uninstall` は、索引付きパスのユニットがそのディレクトリでエンジンを実行する
とき、または preserve が既にサービス設定の横にアンインストール証人を残しているときに
限り、そのカスタムディレクトリを認めます。記録された AgentOps レイアウトは
`olivares doctor` で診断します —
[トラブルシューティング](/ja/how-to/troubleshooting/#agentops-layout-check)。

パッケージインストールの既定は `/var/lib/olivares` のままです。
[パッケージからインストール](/ja/how-to/install-from-packages/)。macOS は
[Homebrew でインストール](/ja/how-to/install-from-homebrew/)。

## 選択肢 2 — Docker Compose (単一ノード、SQLite)

リポジトリには Compose スタックが同梱されています:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

`printf` の行は、ほかのマシンから開くアドレスを `deploy/compose/.env` に一度だけ記録します。値は `hostname -f` が返すこのホストの完全な名前です。コンテナー内のサーバーにはコンテナー自身の名前しか見えないため、証明書、表示するアドレス、パスキーは `OLIVARES_PUBLIC_URL` に従います。別の名前でサーバーに接続する場合は、`up` の前に `deploy/compose/.env` のその行を編集してください。

マルチテナントの Postgres バックエンドを使う場合は、パスワードを設定して Postgres
オーバーライドを重ねます:

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[ポートが待ち受けるホストのインターフェース]
コンテナのデフォルトコマンドは *コンテナ内で* `0.0.0.0` にバインドします。誰が
到達できるかはホスト側のポートマッピングで決まります。Compose スタックは既定で
ポート 8443 と 8444 をホストのすべてのインターフェースに公開します。ホスト自身に
限定するには `deploy/compose/.env` に `OLIVARES_BIND=127.0.0.1` を設定してください。
Compose を使わずにコンテナを 1 つ動かす場合は、[Docker でデプロイする](/ja/how-to/docker-deployment/)
の堅牢化した `docker run` の手順に従ってください。コンテナで動くリバースプロキシが TLS を
終端する場合は、ポートを公開しない `docker-compose.proxy.yml` を使ってください:
[プロキシをコンテナで動かす](/ja/how-to/docker-deployment/#プロキシをコンテナで動かす)。
:::

## 選択肢 3 — Kubernetes (Helm)

デプロイ用パッケージは Olivares AI Business チャネルで提供されます。ここでは公開状況は未検証です。ローカルチャートを使う前に、チャネルの手順でパッケージと発行者を検証してください。マニフェストの例では Olivares AI Business が提供する `business-install.yaml` を使います。エアギャップ環境へのインストールには Olivares AI Enterprise が必要です。

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## トポロジーを選ぶ

| トポロジー | 用途 | ストア | イベントバス |
|---|---|---|---|
| **単一バイナリ** | 単一ノード、ラボ、小規模 estate、エアギャップ | SQLite (埋め込み) | インプロセス |
| **分散** | マルチホスト、スケール、マルチテナント | Postgres + RLS | インプロセス + **NATS ブリッジ** (`OLIVARES_BUS_CONFIG`。ノード間配信は正直なところ最大 1 回 (at-most-once)) |
| **エアギャップ** | egress が許可されない | SQLite または Postgres | インプロセス (境界内であれば NATS ブリッジは任意) |

**data-plane (コレクター) は常に自分のインフラ上で動作します** — サーバーだけが
ホスト先を選べる対象です。トレードオフについては
[アーキテクチャ概要](/ja/explanation/architecture/overview/) が説明しています。

## 実際のソースを接続する

新規インストールの estate は空です。実際のソース (Postgres pgAudit、CloudTrail、
エージェントからの OpenTelemetry、eBPF) を結線して access map を埋めましょう —
[ソースを接続する](/ja/how-to/connect-a-source/) と
[Claude Code を接続する](/ja/how-to/connect-claude-code/) を参照してください。設定の全体像は
[設定リファレンス](/ja/reference/configuration/) を参照してください。
