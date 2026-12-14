---
title: クイックスタート
description: >-
  Olivares AI Community をインストールし、別のマシンからコンソールを開き、
  最初の管理者を作成し、プロバイダーを追加し、フォルダーで作業して、署名付き
  記録を確認します。
---

このページでは、Olivares AI Community での最初の 1 時間を順に進めます。すべての
手順は、無料エディションに含まれるものだけを使います。Olivares AI Engineer が必要な
手順は、末尾の[専用セクション](#olivares-ai-engineer-のアクセスマップ)にまとめています。

このページは、1 台のサーバーでの学習用の流れです。インストールの選択肢全体は
[セルフホスティング](/ja/how-to/self-hosting/)を、Docker Compose の手順の詳細は
[最初の 1 時間](/ja/how-to/first-hour/)を参照してください。

:::note[セッションには Linux ホストまたは Docker Desktop が必要です]
セッション（手順 5 と 6）には OS レベルの隔離のため Linux ホストが必要です。macOS のネイティブサーバーはセッションの開始を拒否し、HTTP 502 と `this server cannot confine sessions` を返します。Mac（または Windows）では以下のネイティブインストールを飛ばし、代わりに Docker Desktop でサーバーを実行してください。[Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop) を参照してください。
:::

## 1. インストールする

Linux サーバーでは、署名付きパッケージリポジトリ（`https://packages.olivares.ai`、
OpenPGP フィンガープリント `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）から
インストールします。

**AlmaLinux 10（dnf）:**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12・13、Ubuntu 24.04・26.04（apt）:**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。

パッケージインストールでは、サーバーのターミナルで root としてワンタイムのセットアップトークンを
発行します: `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
（[パッケージからインストールする](/ja/how-to/install-from-packages/)を参照）。パッケージによってサーバーはすでに起動しています（`systemctl status olivares`）。このサーバーの名前またはアドレスを使って手順 2 に進んでください。

Linux で root 権限なしに 1 つのターミナルから試す場合（macOS では上記の Docker Desktop を使ってください）は、インストーラーをダウンロードし、
内容を読んでから実行します。Alpine では、先に root で `apk add curl` を実行します。

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

インストーラーは `olivares` を `~/.local/bin` に置きます（`/usr/local/bin` に書き込める場合はそこに置きます）。`~/.local/bin` が `PATH` に含まれない環境（Debian、Arch、Alpine など）では、2 つ目のターミナルでも `export` の行を実行します。カーネルが AppArmor で非特権ユーザー名前空間を制限しているホスト（Ubuntu 24.04 と 26.04 ホストの既定）では、インストーラーは何もインストールせずその理由を表示します。[APT リポジトリ](/ja/how-to/install-from-packages/)からインストールしてください。

インストーラーの実行後、サーバーを起動してそのまま動かしておきます。次の手順のコマンドは、2 つ目のターミナルで
実行します。

```bash
olivares quickstart
```

`olivares quickstart` は、安全な既定値でサーバーを起動します。サーバー自身が作る証明書を
使う TLS、既定の資格情報なし、SQLite ストアです。すべてのインターフェースで待ち受け、
コンソールはポート 8443、gRPC はポート 8444 を使います。コンソールのアドレスと、
一度だけ使えるセットアップトークンを表示します。

コンソールをこのマシンだけに限定するには、ループバックアドレスを追加します。

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

そのほかのインストール方法は [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md)
にあります。リリースの最初の 1 時間のチェックは、Docker Compose の手順で実行します。

## 2. 別のマシンからコンソールを開く

同じネットワークの 2 台目のマシンで、ブラウザーから `https://<host>:8443` を開きます。
`<host>` は、`olivares quickstart` が `Console (LAN)` として表示した名前またはアドレス、あるいはパッケージインストール後はこのサーバーの名前またはアドレスです。

サーバーが自分で証明書を作ったため、ブラウザーは証明書について警告します。一度だけ
信頼するには、サーバー自身の認証局をダウンロードし、ブラウザーまたはシステムに追加します。

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

このダウンロードにサインインは不要です。まだ信頼していない経路を通るため、追加する前に、
開いているのが自分のサーバーであることを確認してください。

コンソールを使う人はそれぞれ、自分のコンピューターで、コマンドラインを使わずに一度だけ
サーバーを信頼します。ページ `https://<host>:8443/trust` は、同じファイルと、Windows、
macOS、Linux、Firefox、Android、iPhone での手順を提供します。会社が独自の証明書を
持っている場合は、IT 部門が **設定**、**サーバーのアドレス**、**証明書** でアップロード
するため、誰も何もインストールしません。[ネットワークにインストールする](/ja/how-to/install-on-your-network/)
を参照してください。

## 3. 最初の管理者を作成する

コンソールで、手順 1 のワンタイムトークン、メールアドレス、パスワードを入力します。
コンソールはサインインさせ、**セッション** を開きます。トークンとパスワードは秘密に
してください。

ローカルユーザーは無料で、人数の上限はありません。準備ができたら、コンソールからほかの
メンバーを招待してください。

## 4. プロバイダーを追加する

**AI ツール**（`/agent-tools`）を開きます。公式の各ツールに、インストール済みか、
サインイン済みかが表示されます。使いたいツールをインストールし、そのツール自身の
サインインを完了します。

代わりに API キーまたはローカルモデルを使うには、**ツール** を開き、**プロバイダー** を
選んで **APIキーを追加** を押します。[プロバイダーを追加する](/ja/how-to/add-a-provider/)
を参照してください。

## 5. フォルダーでセッションを開始する

1. **セッション** を開き、**新規セッション** を選びます。
2. 準備ができたツールと、サーバー上のフォルダーを選びます。
3. **開始** を押し、会話で最初のメッセージを送ります。

Linux では、セッションはオペレーティングシステムの隔離の中で実行されます。各メンバーの
セッションとアカウントは本人のものです。管理者も同じです。

## 6. ターミナル、diff、Git を使う

各セッションには、そのフォルダーに実際のターミナルがあります。セッションで
**ターミナルを開く** を選びます。**新しいターミナル** で別のターミナルが開きます。

**変更** タブには、セッションがフォルダー内で変更した内容が diff として表示されます。
**ファイル** タブでは、セッションのファイルを参照、表示、アップロード、ダウンロードできます。
**Git** セクションでは、ステージ、コミット、ブランチの切り替えができます。push やプルリクエストは、
公開全体について 1 回の承認を求めます。

ターミナルの Git は、設定がプログラムを実行したり認証情報を別の場所へ送ったりできないリポジトリか、あなたが現在の状態のまま承認したリポジトリでのみ実行されます。それ以外のリポジトリは、承認するコマンド `olivares git trust <path>` またはターミナルのメニューの **Git リポジトリを承認…** とともに拒否されます。承認後に設定が変わると承認は終わり、エージェントが承認することはできません。[人のターミナルでの Git](/ja/reference/session-runtime-api/) を参照してください。

## 7. 署名付き記録を確認する

Olivares AI は、実行された内容の署名付き記録を書き込みます。コンソールで **監査台帳**
を開くと読めます。記録が改ざんされていないことを確認するには、コマンドラインから検証します。

コマンドラインには、`curl`、`python3`、手順 2 で保存した `olivares-ca.crt` ファイルが必要です。
まず、サーバーからテナント ID を読み取ります。ご自身のメールアドレスを入力し、続いて
プロンプトでパスワードを入力します。コマンドは bash と zsh のどちらでも動きます。

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

次に、サーバー上で、サーバーを実行しているユーザーとして実行します。

```bash
olivares audit verify --tenant "$TENANT"
```

2 つの監査コマンドは、どちらも `olivares quickstart` が使うデータディレクトリを読みます。
パッケージ版の systemd ユニットから起動したサーバーは、データを `/var/lib/olivares` に
保存します。これを読めるのは `olivares` ユーザーだけです。そのユーザーとして実行し、
`--data-dir /var/lib/olivares` を追加してください。たとえば
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"` です。

レポートは JSON です。`chain` と `event_sigs` はすべてのイベントを対象にします。署名付き
チェックポイントがチェーンを対象にしているとき、`status` は `ok` になり、`latest_attested_at`
はそのチェックポイントが署名された時刻を示します。サーバーは初期セットアップの完了時、起動
するたび、そしてスケジュールに従ってチェックポイントに署名するため、新しいサーバーでもすでに
`ok` と表示されます。`unattested` は署名付きチェックポイントがまだ存在しないことを意味します。
これは改ざんではありません。最新のチェックポイントより後に書き込まれたエントリは次のチェック
ポイントが対象にします。今すぐ対象にするには、チェックポイントを 1 つ書き込み、もう一度検証
します。`--strict` を付けると、status が `ok` のときだけコマンドが終了ステータス 0 で終わり
ます。

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer のアクセスマップ

アクセスマップには Olivares AI Engineer が必要です。上の手順では、どれも使いません。

Olivares AI Community のサーバーは、読み取りを含め、アクセスマップへのすべての
リクエストを拒否します。コード `edition_required` とともに `403` を返し、Olivares AI Engineer
を示します。

Olivares AI Engineer のライセンスがあるサーバー（[ライセンスをインストールする](/ja/how-to/install-a-license/)）
では、新しいサーバーのアクセスマップはオフです。管理者が **設定 > モジュール** で
**アクセスマップ** をオンにして、**適用** を選びます。変更はすぐに反映され、実行中のセッションは
停止しません。続いて、2 つのリクエストでグラフと、その Permitted-vs-Observed ドリフトを読み取ります。

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

Olivares AI Community のサーバーでは、このチェックと同じく、2 つのリクエストは `403` を
表示します。

`$BASE`、`$TOKEN`、`$TENANT` は、手順 7 のものです。グラフは、接続したソースの範囲までしか
完全になりません。[ソースを接続する](/ja/how-to/connect-a-source/)と、
アクセスマップのリファレンス (Olivares AI Engineer)を参照してください。
このページのチェックは、Olivares AI Community での拒否を証明します。Olivares AI Engineer の
サーバーの応答は測定しません。

`/v1/m/accessmap/*` ルートは、{{core-paths}} パスの安定したコア契約には含まれません。
別のベータ文書、[モジュールルートのリファレンス](/reference/api-beta/)として公開しています。

## このページを自分で確認する

このページのコマンドがテストです。リポジトリのチェックアウトから、
`scripts/check-docs-commands.py` がこのページと 2 つのチュートリアルのすべての `bash`
ブロックを読み、ツリーからビルドしたバイナリの新規インストールに対して、その文字列をそのまま
順番に実行します。実行してはならないブロックには、ページのソースに理由が記されています。
最初の管理者を作成するブラウザー手順は、チェックがセットアップリクエストで代行します。
セッションは開始しないため、手順 4 から 6 はチェックの対象外です。2 つ目のテスト
`TestFirstHourPagesMatchThePlacement` は、これらのページのエディションマーカーと API コマンド
ブロックをサーバーの配置と照合し、名前を挙げた有償エディションを、その段落のマーカーと
照合します。

```bash
task smoke:quickstart
```

## 次のステップ

- [最初の 1 時間](/ja/how-to/first-hour/)：Docker Compose でのインストールを、手順を追って説明します。
- [シングルノード（systemd）](/ja/tutorials/getting-started/single-node/)：1 台の Linux マシンでのサービス。
- [バックアップとリストア](/ja/how-to/backup-and-restore/)：サーバーをバックアップし、2 台目のマシンでリストアします。
- [セキュリティ堅牢化](/ja/how-to/security-hardening/)：安全な既定値と、リリースの検証。
- [限界](/ja/start/honesty-and-limits/)：現時点で動くものと動かないもの。
