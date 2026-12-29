---
title: Docker でデプロイする
description: >-
  Docker Hub からイメージをプルして検証し、Olivares AI を Docker で本番運用する ──
  堅牢化したシングルノード SQLite、マルチテナント Postgres、スケジュール済み DR バックアップ、
  リバースプロキシによる TLS 終端、アップグレード、ダイジェスト固定。
---

> デプロイ用パッケージは Olivares AI Business チャネルで提供されます。ここでは公開状況は未検証です。ローカルチャートを使う前に、チャネルの手順でパッケージと発行者を検証してください。マニフェストの例では Olivares AI Business が提供する `business-install.yaml` を使います。エアギャップ環境へのインストールには Olivares AI Enterprise が必要です。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


このガイドは、Olivares AI を Docker で本番運用に投入するエンジニアと SRE 向けです。
製品全体は単一のイメージ ── Web UI を組み込んだエンジン ── なので、
単一ホストで外部依存なしに SQLite トポロジを実行でき、必要なときには Postgres オーバーライドで
マルチテナントトポロジを構成できます。コンテナイメージは Olivares AI Server と同じ AlmaLinux 10（エージェントツール用の Node.js 24 を含む）を
ベースとし、非 root ユーザーとして実行されます。amd64 では x86-64-v2 に対応した CPU が必要です。
2009 年ごろ以降の 64 ビットの Intel・AMD プロセッサーはすべて対応しています。それより古いプロセッサーと、
仮想マシンの CPU モデル qemu64 と kvm64 はサポートされないため、仮想マシンにはホストの CPU モデルか
x86-64-v2 を与えてください。対応していない CPU で起動すると、コンテナは理由を表示して停止します。どの経路でも同じセキュアなデフォルトを維持します:
デフォルト認証情報なし、ワンタイムのセットアップトークン、TLS デフォルト有効、
そして TLS はデフォルトで有効です。ホストポートはすべてのインターフェースに公開されます —
これはサーバーだからです。下記のように意図して制限してください。

:::note[公開コンテナーイメージ]
Olivares AI のコンテナーイメージと署名・チェックサム証明はリリースごとに Docker Hub および GHCR に公開されています。本番利用前に取得したダイジェストを検証してください。
:::

すべてのデプロイ選択肢とそのデフォルトを俯瞰する判断ページについては、
[Olivares AI をセルフホストする](/ja/how-to/self-hosting/) を参照してください。
切り離されたサイトについては
[エアギャップ環境にインストールする](/how-to/air-gap-install/) を、
スケールアウトについては下記の Kubernetes/Helm 経路を参照してください。

## 1. イメージをプルして検証する

主要なコンテナのプル元は **Docker Hub** です:

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

同じ内容は `ghcr.io/olivaresai/olivares` にも公開されています ── ダイジェストで同一であり、
バックアップ兼ビルドレジストリとして使われます。Docker Hub は**匿名**プルにレート制限を課しますが、
ghcr.io は公開イメージの匿名プルにレート制限を課しません。CI ノードや大規模なフリートが上限に達した
場合は `docker login` するか、ghcr.io の座標に切り替えてください。タグには **先頭に `v` が付きません**:
`:<version>` はリリースを固定し、`:latest` は両公開レジストリ上で浮動します
（`linux/amd64`、`linux/arm64`）。堅牢化された FIPS 140-3 および STIG コンテナイメージは、
公開レジストリタグではなく `licenses.olivares.ai` から署名済み `docker load` アーカイブ
（`linux/amd64` 専用）として配布されます。

Olivares AI は自分のホスト上で動くので、実行前に検証してください。署名は **キーレス**
（Sigstore）で、プロジェクトの GitHub Actions アイデンティティに対して行われ、どちらの
レジストリに対しても同一に機能します ── 署名とアテステーションは `cosign copy` で
Docker Hub にコピーされるため、ダイジェストは同じです:

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ crane digest "$IMAGE:$tag" >/dev/null || IMAGE=ghcr.io/olivaresai/olivares; } &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

完全なチェーン ── チェックサム署名、SBOM、OpenVEX、SLSA provenance ── は
[ダウンロードしたものを検証する](/ja/how-to/verify-a-release/) にあります。検証したら、
可変タグではなく、検証した **ダイジェスト** でデプロイしてください
（[§8](#8-本番ではダイジェストで固定する) を参照）。

## 2. シングルノード、SQLite

### `docker run` を使う（堅牢化）

イメージのデフォルトコマンドは **コンテナ内** で `0.0.0.0` にバインドするため、
イングレスで前段に置けます。公開範囲を決めるのはホスト側ポートマッピングです。下記ではすべての
ホストインターフェースに公開します。コンソールをホストだけに留めるには `-p 127.0.0.1:8443:8443` を使います。
非 root、読み取り専用、すべての capability を削除して実行してください:

```bash
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares \
  --hostname olivares \
  --user 65532:65532 \
  --read-only \
  --tmpfs /tmp \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  -p 8443:8443 \
  -p 8444:8444 \
  "$img" \
  serve \
    --listen=0.0.0.0:8443 \
    --grpc-listen=0.0.0.0:8444 \
    --data-dir=/var/lib/olivares \
    --checkpoint-interval=1h
```

ブロックは、いま取得したダイジェストを cosign で検証し、検証に失敗すると停止します（cosign のインストールが必要です）。その後、タグではなくそのダイジェストでイメージを実行します。

| フラグ | 理由 |
|---|---|
| `--user 65532:65532` | イメージに焼き込まれた非 root の `nonroot` UID として実行する |
| `--read-only` | ルートファイルシステムを不変にする。書き込み可能なのはデータボリュームと `/tmp` のみ |
| `--tmpfs /tmp` | 書き込み可能なスクラッチ tmpfs。rootfs が読み取り専用のため必須 |
| `--cap-drop ALL` | エンジンは Linux capability を一切必要としない |
| `--security-opt no-new-privileges` | setuid バイナリ経由の権限昇格をブロックする |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | 最初のコマンドがイメージから読み取るセッション用 seccomp プロファイル: Docker の既定に、セッションがツールを閉じ込めるユーザー・ネットワーク・マウント・PID・IPC 名前空間を加えたもの（Debian や Ubuntu など Docker が AppArmor を使用するホストでは、`$apparmor` がブロックの読み込むセッション用 AppArmor プロファイルも選択する） |
| `--security-opt systempaths=unconfined` | 2 人以上のサーバーでは、セッションは専用の `/proc` をマウントする。Docker がコンテナの `/proc` のエントリを覆っている間、カーネルはこれを拒否する。このオプションがないとそのセッションは起動せず、拒否メッセージにこのオプション名が出る。Docker が覆わなくなったパスは、セッション用 AppArmor プロファイルが拒否する（[測定結果](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)） |
| `--device /dev/net/tun` | セッションから組織ネットワークへの経路に必要な TUN デバイス（イメージ内の pasta が各セッションに独自のネットワークを与えます）。ない場合、セッションはプロキシ経由の HTTP と HTTPS にしか届かず、SSH 経由の Git やネットワーク上のデータベースは応答しません |
| `-v olivares-data:/var/lib/olivares` | データディレクトリを永続化する（[§5](#5-運用上の注記) を参照） |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` は、ほかのマシンから開くアドレスです。コンテナー内のサーバーにはコンテナー自身の名前とアドレスしか見えないため、証明書、表示するアドレス、パスキーはこの設定に従います。`hostname -f` はこのホストの完全な名前を返します。別の名前でサーバーに接続する場合は、その名前を、最初の `-p` が公開するポートとともに指定してください。 |
| `-p 8443:8443` | HTTPS（REST + Web UI）を **すべてのホストインターフェース** に公開する |
| `-p 8444:8444` | gRPC（取り込みと gRPC API）をすべてのホストインターフェースに公開する |

ログからワンタイムのセットアップトークンを読み取り、最初の管理者を作成します:

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` は、エンジンが初回起動時に発行する自己署名証明書を受け入れます。リバースプロキシ
（[§6](#6-リバースプロキシ--tls-終端)）またはあなた自身の TLS マテリアルで
本物の証明書に置き換えてください。トークンは **一度だけ** 表示され、使い切りです。

### Docker Compose を使う

リポジトリには、ボリューム、公開ポート、上記と同じ堅牢化フラグを
配線した Compose スタックが同梱されています:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Where the console answers, and whether first setup is still pending:
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# Read the one-time first-boot setup token:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# What is running, and how to stop it. Every command needs the -f: this file lives in
# deploy/compose/, so a bare `docker compose ps` answers "no configuration file provided".
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down

# Then open https://localhost:8443 (self-signed TLS by default)
```

`printf` の行は、ほかのマシンから開くアドレスを `deploy/compose/.env` に一度だけ記録します。値は `hostname -f` が返すこのホストの完全な名前です。コンテナー内のサーバーにはコンテナー自身の名前しか見えないため、証明書、表示するアドレス、パスキーは `OLIVARES_PUBLIC_URL` に従います。別の名前でサーバーに接続する場合は、`up` の前に `deploy/compose/.env` のその行を編集してください。

ベースファイルはイメージをそのリリースの `docker.io/olivaresai/olivares`（Docker Hub）タグにデフォルト設定します。
検証可能な本番デプロイでは、`deploy/compose/.env` の `OLIVARES_IMAGE` を
ダイジェスト固定の参照に設定してください（[§8](#8-本番ではダイジェストで固定する) を参照）。
データは `olivares-data` ボリュームに永続化されます。

### セットアップトークンを自分で決める

サーバーはワンタイムトークンを作成し、ログに出力します。代わりに自分で決めることもできます。
たとえば、値を生成してフォームに表示するプラットフォームで役立ちます。32 文字以上のランダムな文字列
（`openssl rand -hex 32` は 64 文字を出力します）を、次のどちらかの設定に指定してください:

| 設定 | 用途 |
|---|---|
| `OLIVARES_SETUP_TOKEN` | トークンそのもの。Compose では `deploy/compose/.env` に設定します。Docker を管理する人は `docker inspect` で読み取れます。 |
| `OLIVARES_SETUP_TOKEN_FILE` | トークンを入れたファイルの、コンテナ内のパス。Compose や Kubernetes のシークレットなどです。UID `65532` が読み取れる必要があります。 |

この場合、サーバーはトークンを出力せず、ログに設定の名前を出します。短いトークンや推測できるトークンでは
起動しません。最初のアカウントができると、この設定は読み取られなくなります。

### ターミナルとツールセッションが起動しない場合

セッション用プロファイルのないコンテナでは、コンソールは使えますが、ターミナルとツールセッションは
拒否されます。拒否メッセージ、コンソールの最初の手順、**ユーザー** ページに、足りないオプションの名前が
表示されます。

| 足りないもの | 起きること |
|---|---|
| セッション用 seccomp プロファイル | どのセッションも起動しません: `operation not permitted`。 |
| セッション用 AppArmor プロファイル（Docker が AppArmor を使用するホスト） | ユーザーが 1 人ならセッションは起動しますが、2 人目が加わるとどのセッションも起動しません。Debian 13 で 29.5 より前の Docker を使う場合は、どのセッションも起動しません。 |
| `systempaths=unconfined` | 2 人目のユーザーが加わると、どのセッションも起動しません。 |

上のブロックでコンテナを作り直してください。サーバーのデータはデータボリュームに残ります。テンプレートから
コンテナを作るプラットフォームは AppArmor プロファイルを読み込めません。ブロックのコマンドを使って、ホスト上で
一度読み込んでください。

## 3. マルチテナント Postgres

マルチテナントトポロジでは、ベースファイルの上に Postgres オーバーライドを重ねます。
まず3つの異なるパスワードを設定します。この Compose デモでは
`A-Z a-z 0-9 . _ ~ -` のみを使用し、次にスタックを立ち上げます:

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

オーバーライドは `postgres:16-alpine` を立ち上げ、初回 init 時に **最小権限** の
`olivares_app` ロールと `olivares` データベースをプロビジョニングし
（`initdb/10-app-role.sh` 経由で正規の `deploy/postgres/01-app-role.sql` を実行）、
`--engine=postgres` でエンジンをその非スーパーユーザーロールに向けます。これにより
FORCE-RLS テナントバックストップが実効的になります: エンジンはスーパーユーザー /
`BYPASSRLS` ロールに対しては **起動を拒否** します。

オーバーライドは `olivares_admin` もプロビジョニングします。この独立した
`NOSUPERUSER BYPASSRLS` ロールは、エンジンのテーブルへの読み取り専用アクセスを持ちます。
エンジンは `--admin-dsn` を通じて、初回セットアップを含むテナント横断の読み取りに使用します。

:::caution[`sslmode=disable` はネットワーク内デモ専用]
オーバーライドの DSN は、両コンテナが Docker ネットワークを共有するため `sslmode=disable` を
使います。**本番では `sslmode=verify-full` で TLS を使います。** 堅牢化されたデプロイでは、
DSN Secret とマネージド（またはあなた自身の）Postgres を備えた Helm チャートを優先してください ──
[§8](#8-本番ではダイジェストで固定する) を参照。
:::

## 4. ディザスタリカバリ用バックアップ

バックアッププロファイルは、スケジュールされ、台帳の連続性を損なわない DR バンドルを生成します:
ストアのスナップショットに加え、署名鍵を KEK で暗号化し、テナントごとのチェーンの先端を記した
マニフェストを添えます。

パスフレーズはチェックアウトとイメージの外にある非公開ファイルに保管し、
このホストとは別の安全な場所にもコピーを保管してください。パスフレーズがなければ、
どのバンドルも復元できません。バックアップコンテナにはそのファイルへの読み取り専用アクセスを
与えてください（イメージは UID `65532` で実行されます）：

```bash
sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-dr
sudo install -o 65532 -g 65532 -m 0400 /path/to/private-passphrase /srv/olivares-dr/dr-pass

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

このジョブはエンジンのデータボリュームを共有し、バンドルを `olivares-backups` ボリュームへ
書き込みます。保持期間管理はホストに委ねます:
古いバンドルはホストの cron で間引いてください
（`find <backups> -name '*.drbundle' -mtime +14 -delete`）。スケジュールされた RPO のために
実行をホストの cron でラップし、**`olivares-backups` ボリュームをオフサイトにミラーリング** してください ──
同一ホスト上のバックアップはディザスタリカバリではありません。次のコマンドで復元・検証します:

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

完全な RPO/RTO、鍵の保管、DR ドリルの手順はリポジトリの DR ランブックにあります。
より上位のウォークスルーは [バックアップと復元](/ja/how-to/backup-and-restore/) です。

## 5. 運用上の注記

**ヘルス。** イメージのヘルスチェックは `olivares readyz` を実行します。エンジンの準備ができると、
`docker ps` とプラットフォームに `healthy` と表示されます。エンジンは HTTPS ポートで `/livez` と
`/readyz` にも応答するので、ホストやオーケストレータからプローブできます:

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/readyz` の到達可能性が可用性シグナルです ── 外部監視に組み込んでください
（[Prometheus で監視する](/ja/how-to/monitor-with-prometheus/) を参照）。

**セットアップトークンはログに一度だけ現れる**（自分で決めた場合を除きます。
[§2](#セットアップトークンを自分で決める) を参照）。初回起動時、コンテナ出力に使い切りの
`olst_…` トークンが出力されます。バッファがローテートする前に
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`（または Compose の同等コマンド）で
捕捉してください。最初の管理者を作成すると消費されます。

**データディレクトリをバックアップする。** `/var/lib/olivares`（`olivares-data` ボリューム）には
**SQLite ストア、監査署名鍵、TLS マテリアル** が格納されています。これを失うと台帳の署名
アイデンティティを失い、監査の連続性が壊れるため、ボリュームを保護しバックアップしてください ──
ライブストアの場当たり的なコピーではなく、[§4](#4-ディザスタリカバリ用バックアップ) の DR プロファイルを
使ってください。

### コンソールをポート 443 で提供する

コンソールはコンテナ内で 8443 をリッスンします。人がアクセスするポートを決めるのはホスト側のマッピングです。
443 をそこに公開し、アドレスをポートなしで宣言すると、起動時のバナー、証明書、パスキーの relying party 名が
443 になります。

- `docker run`: `-p 443:8443` を追加し（または `-p 8443:8443` をこれに置き換え）、`-e OLIVARES_PUBLIC_URL=https://olivares.example.com` を付けます。
- Compose: override ファイルの `ports:` の下に `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"` を追加し、
  `.env` に `OLIVARES_PUBLIC_URL` を設定します（`deploy/compose/README.md` の「Serve the console on port 443」）。

ホストのポートを開くのは Docker デーモンなので、`--cap-drop ALL` はそのままで構いません。コンソールのポート設定
（設定 › サーバーのアドレス、`olivares port set`）はコンテナでは適用されません。内側のポートを動かすとマッピングの
先に何もなくなるため、マッピングを変更するよう伝える文とともに `port_set_by_deployment` を返します。以前に保存した
ポート（パッケージインストールから移したデータボリューム）は残りますが、使われません。パッケージは自分で 443 を
開きます（[パッケージからインストール](/ja/how-to/install-from-packages/)）。

## 6. リバースプロキシ / TLS 終端

そのままではエンジンは自身の **自己署名** 証明書を提供します。評価には十分ですが、
信頼を検証するクライアントには適しません。本番では、エンジンをループバックに制限し（`OLIVARES_BIND=127.0.0.1`）、その前段に、
運用者が提供する証明書（あなたの CA または ACME から）で TLS を終端するリバースプロキシを置き、
ネットワークに公開するのはプロキシだけにしてください。

エンジン自身が TLS を話すため、プロキシは制限されたポート上で HTTPS でエンジンに接続します。
最小構成の nginx server ブロック:

```nginx
server {
  listen 443 ssl;
  server_name olivares.example.com;

  ssl_certificate     /etc/ssl/olivares/fullchain.pem;   # operator-provided cert
  ssl_certificate_key /etc/ssl/olivares/privkey.pem;

  location / {
    proxy_pass         https://127.0.0.1:8443;   # engine restricted to loopback, own TLS
    proxy_ssl_verify   off;                       # engine cert is self-signed
    proxy_set_header   Host              $host;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
  }
}
```

公開証明書を自動でプロビジョニングする Caddy での同等構成:

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

エンジンのホストポートを `127.0.0.1`（上記のデフォルト）にバインドしたまま保ち、
到達可能なのがプロキシだけになるようにしてください。gRPC 取り込みポート（`8444`）は
コレクタ向けです。分散トポロジを運用する場合のみ、独自の TLS 経路とともに意図的に公開してください。

### プロキシをコンテナで動かす

専用のコンテナで動く Traefik、nginx、Caddy や、Dokploy、Coolify、Easypanel などのプラットフォームの
プロキシは、エンジンと共有する Docker ネットワーク上で、暗号化していない HTTP でエンジンに接続できます。
`docker-compose.yml` の代わりに `docker-compose.proxy.yml` を使ってください:

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

ドメインを `http://olivares:8443` に転送してください。プラットフォームでは、リポジトリからこのファイルを選び、
ドメインをサービス `olivares` のポート 8443 に HTTP で転送し、`OLIVARES_PUBLIC_URL` にドメインの `https://`
アドレスを設定します。

会社のネットワークや VPN などのプライベートアドレスからコンソールを開く場合は、
`OLIVARES_LOGIN_TRUSTED_PROXIES` にプロキシのネットワークだけを設定してください。このファイルの既定値は
すべてのプライベート範囲を信頼するため、その範囲にあるブラウザーが、失敗したサインインを数えるアドレスを
自分で選べてしまいます。プロキシが `X-Forwarded-For` を置き換えるようにもしてください。nginx では
`proxy_set_header X-Forwarded-For $remote_addr;` です。

`docker run` では、[§2](#docker-run-を使う堅牢化) のブロックを次のように変更します:

- 2 つの `-p` オプションを外します。
- `--network <network>` を追加し、プロキシのネットワークを指定します。
- `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true` を追加します。
- `OLIVARES_PUBLIC_URL` にプロキシの `https://` アドレスを設定します。設定しないとサーバーは起動しません。
- `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>` を追加し、そのネットワークの範囲を指定します。範囲は
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` で表示できます。

:::caution[これらのポートは決して公開しないでください]
ここでは、パスワードとトークンが暗号化されずに 8443 と 8444 を通ります。これらのポートに接続できるのは、
プロキシのネットワーク上のコンテナだけにしてください。
:::

サインイン時に、サーバーがリバースプロキシを信頼していないと表示された場合は、プロキシのアドレスを
`OLIVARES_LOGIN_TRUSTED_PROXIES` に追加し、コンテナを作り直してください。そのアドレスはサーバーのログに出ます。

## 7. アップグレード

データボリュームはコンテナの置き換えをまたいで永続するため、アップグレードは次のとおりです:
バックアップし、新しい固定タグをプルし、コンテナを作り直す。

```bash
# docker run: back up first (see §4), then run the whole §2 block again with this line added right
# before its "docker run -d". The old container is removed only once the new image is verified and
# its session profiles are ready, and the olivares-data volume is reused. If a step fails, correct
# what it names and run the whole block again.
if docker container inspect olivares >/dev/null 2>&1; then docker stop olivares && docker rm olivares; fi &&
```

```bash
# Compose: back up first (see §4), pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>
# then set OLIVARES_IMAGE to the new digest in .env, and:
docker compose -f deploy/compose/docker-compose.yml up -d
```

コンテナの作り直しは名前付きボリュームには触れないため、ストア・署名鍵・TLS マテリアルは
引き継がれます。常に **アップグレード前にバックアップ** し、作り直す前に新しいイメージを
再検証してください。

Olivares AI Engineer または Olivares AI Business として有効化されたコンテナでは、追加の手順は不要です。新しいイメージの初回起動時に、サーバーは処理を開始する前に新しいバージョンのライセンス版ビルドをデータボリュームにダウンロードします。そのビルドが利用できない間は、すでに持っているライセンス版ビルドを実行します（[ライセンスのインストール](/ja/how-to/install-a-license/#docker-と-compose)）。

## 8. 本番ではダイジェストで固定する

可変タグ（`:<version>`、`:latest`）は評価用です。本番では検証した **ダイジェスト** を固定してください ──
ダイジェストは不変であり、まさにあなたが承認したものです:

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

Compose では、`deploy/compose/.env` にダイジェスト参照を設定します:

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

スケールアウトとマルチノードには `./business-chart` の Helm チャートを使い、
公開イメージを digest で固定してください。チャートの OCI 公開は未検証です（`publication-unverified`：このリポジトリから公開されたことはなく、レジストリ側は観測できません）。
ソースからのコマンドについては
[Olivares AI をセルフホストする](/ja/how-to/self-hosting/) を、完全に切り離されたサイトについては
[エアギャップ環境にインストールする](/how-to/air-gap-install/) を参照してください。
