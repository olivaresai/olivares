<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: あらゆる AI ツールを、1 台のサーバーで、どのブラウザーからでも。" width="720">
</picture></a>

### あらゆる AI ツールを、1 台のサーバーで、どのブラウザーからでも。

公式の AI コーディングエージェントとローカルモデルを、自分が所有する Linux サーバーで実行します。1 人の開発者にも、エンジニアリングチームにも、すべての部署にも対応し、誰のデスクトップにも何もインストールしません。

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: あらゆる AI ツールを、1 台のサーバーで、どのブラウザーからでも。Olivares AI コンソールで動作する Claude Code のセッション。Antigravity、OpenCode、Kimi Code、Codex、Ollama のタブがあり、自分のネットワーク上のサーバーで実行されています" width="840">
</picture></a>

**言語:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · **日本語** · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Olivares AI を選ぶ理由](#olivares-ai-を選ぶ理由) · [できること](#olivares-ai-community-でできること) · [ツール](#olivares-ai-が実行するツール) · [アーキテクチャ](#アーキテクチャ) · [エディション](#エディション) · [インストール](#linux-にインストールする) · [最初の1時間](#最初の1時間) · [ドキュメント](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Olivares AI を選ぶ理由

多くのチームは、AI ツールをノートパソコン 1 台ずつ導入しています。マシンごとに違う CLI があり、API キーはドットファイルにコピーされ、ふたを閉じるとセッションは終わってしまい、IT 部門や技術職以外の部署が安全に参加する方法はありません。

Olivares AI は組織の AI サーバーです。IT 担当者がネットワーク内のマシンに一度インストールし、そこで管理します。ほかの全員はどのブラウザーからでも `https://<host>:8443` を開くだけで、各自のデスクトップには何もインストールしません。1 人でも、10 人のチームでも、数百人の会社でも使えます。

公式の AI ツールを、各ベンダーが提供するそのままの形で実行します。最初は Claude Code です。ツールを作り直すことはしません。Olivares AI は各ツールを起動し、人、フォルダー、アカウント、ローカルモデルに接続し、必要なシークレットを保管し、Linux カーネルで隔離して、実行された内容を署名付きの台帳に記録します。

| 原則 | 実際の意味 |
|---|---|
| **公式ツールを改変せずに** | 各ベンダー自身のプログラムを提供されたままの形で、あなたが運用するローカルモデルのランタイムと並べて実行します。 |
| **セッションはサーバー上に** | 作業は、リポジトリ、GPU、ホスト、データベースがある場所で実行されます。ノートパソコンを閉じてもセッションは動き続け、どのブラウザーからでも再び開けます。 |
| **カーネルによるプライバシー** | 各人のセッション、トランスクリプト、アカウントは管理者を含め本人のものです。各セッションは Linux 上で隔離されて動作します。 |
| **エージェントが使い、誰も読めないキー** | 保存したプロバイダーのキーはサーバーに残ります。各セッションが受け取るのはそのセッション専用のトークンで、キー自体は渡されません。 |
| **すべてのエディションで人数無制限** | Olivares AI Community（AGPL-3.0）なら、1 人でも会社全体でも無料で始められます。席数を数えるエディションはありません。 |

このリポジトリは **Olivares AI Community** です。オープンソースのサーバー、エンジン、組み込みの Web コンソールです。公式の AI ツールを自分のサーバーで実行し、ブラウザーから操作できます。セッション、チャット、独自のプロバイダー、ターミナル、ファイル、変更、Git を使えます。

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Larkspur Freight 組織の Olivares AI Community コンソールの概要画面: 今日のセッションと承認、あなたの対応が必要なリクエスト、公式の AI ツールで作業中のセッション">
</picture>
<br><sub><b>概要</b>: ルールに照らして一致した、あなたの対応が必要なもの。そして、ツール、モデル、コスト付きで作業中のすべてのセッション。</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Olivares AI Community コンソールの Claude Code セッション: 会話、チェックアウトコンポーネントに加えた編集の diff、変更したファイルを示す変更ペイン">
</picture>
<br><sub><b>セッション</b>: 会話、各編集の diff、セッションが変更したファイル。そのまま Git とプルリクエストに進めます。</sub>
</div>

## Olivares AI Community でできること

- **セッション、チャット、サブエージェント。** 公式ツールのセッションをブラウザーから開始、追跡、誘導、停止、再開し、すべてのツール呼び出しとサブエージェントを実行中にそのまま追えます。このビルドで実行できるツールは[ツール](#olivares-ai-が実行するツール)に一覧があります。
- **独自のプロバイダーとローカルモデル。** ベンダーのサインイン、API キー、エンドポイント、ローカルモデル（Ollama、vLLM、llama.cpp）を使えます。保存したキーはサーバーに残り、ツールが受け取るのはそのセッション用のトークンで、キー自体は渡されません。
- **本物のターミナル**を各セッションに用意します。エージェントと同じ Linux ホスト上で動作し、複数のターミナル、タブ、分割表示に対応します。
- **ファイル、変更、Git。** ファイルの閲覧、アップロード、ダウンロードができ、セッションが変更した内容を diff で確認し、Git でプルリクエストまで進められます。
- **ローカルユーザー、バックアップ、アップデート。** 人数の上限はありません。すべてのインストールは毎日自動でバックアップし、毎週リストアをテストします。
- **OS によって隔離されたセッション。** Linux では各セッションが隔離されて動作し、各人のセッション、トランスクリプト、アカウントは管理者を含め本人のものです。隔離はツールと接続方式によって異なります。[対応ツール](https://docs.olivares.ai/ja/reference/supported-tools/#隔離は接続によって決まる)を参照してください。ネットワークは組織のものです。セッションがどのアドレスに到達するかは、Olivares AI ではなく組織のルーター、ファイアウォール、DNS、Linux が決めます（[ツールごとのネットワーク接続先](https://docs.olivares.ai/reference/network-destinations/)）。
- **自分自身の承認、緊急停止、署名付き記録。** エージェントが求める確認や質問には自分で答え、スイッチ 1 つで全セッションを停止できます。実行内容をハッシュチェーンでつなぎ Ed25519 で署名した記録は、`olivares audit verify` で検証できます。
- **Deny-closed のチェック。** Olivares AI には、実行前に動作を確認する 4つの deny-closed エンフォースメントポイントがあります。Olivares AI Community に含まれるのは、Claude Code のフックと MCP のツール呼び出しゲートの 2 つです。モデルプロキシは Olivares AI Engineer に、エージェント間の委任は Olivares AI Business に含まれます。

## Olivares AI が実行するツール

Olivares AI は各ツールを改変せずに、つまりベンダー自身のプログラムのまま実行し、あなたが選んだモデルとともに、1 つのワークスペースと 1 組のルールのもとで動かします:

| 種類 | このビルドで | 接続方法 |
|---|---|---|
| **公式の AI ツール** | まず **Claude Code**。さらに **Codex**、**Antigravity**（Google のツール）、**Grok Build**、**OpenCode**、**Cursor CLI** | ベンダー自身のサインイン、API キー、または Olivares AI に追加したプロバイダー。 |
| **ACP Registry から** | **Muse Code**、**Qwen Code**、**Mistral Vibe**、**Kimi Code**、**GLM Agent**、**GitHub Copilot** | Qwen Code、Mistral Vibe、Kimi Code、GLM Agent は Olivares AI に追加したプロバイダーでも実行でき、GitHub Copilot はデバイスコードで Olivares AI を通じてサインインします。Muse Code は、プロファイルのホームにすでにあるログインで実行されます。Olivares AI を通じた Muse Code のサインインは、このビルドにはまだありません。 |
| **プロバイダーとローカルモデル** | Anthropic、OpenAI、Google、xAI、DeepSeek、Mistral、Kimi、Z.ai のキー、OpenAI 互換のエンドポイント、**Ollama**、**vLLM**、**llama.cpp** | サーバーに一度追加するだけで、クラウドのアカウントと自社の GPU 上のモデルが 1 つのモデル選択リストに並びます。 |

すべてのセッションはオペレーティングシステムによって隔離されて実行されます。隔離がどこまで及ぶかは、ツールと、そのサインインや接続の方法によって決まります。各ツールがセッションでできること、サインインの種類ごとの隔離の範囲: [対応ツール](https://docs.olivares.ai/ja/reference/supported-tools/)。

## アーキテクチャ

Olivares AI は、Web コンソールを組み込んだ Linux 向けのセルフホスト型 Go バイナリ 1 つです。REST API、用途を絞った gRPC のサブセット、CLI、Terraform プロバイダーの背後に **33 のモジュール**と **136 件の統合**があります。データは標準では SQLite に保存し、行レベルセキュリティを強制した PostgreSQL にも保存できます。

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Olivares AI のアーキテクチャ: 公式の AI ツール、ローカルモデル、MCP サーバー、スキルとメモリ、136 件の統合が、1 台のセルフホスト型 Linux サーバーに接続します。その内部には、Web コンソールを組み込んだ Go バイナリ、隔離された 33 のモジュール、4つの deny-closed エンフォースメントポイントで適用されるポリシー、SQLite または PostgreSQL 上の署名付き監査台帳があります。サーバーは Web コンソール、REST と gRPC の API、ホストのターミナルと Git、CLI を提供します">
</picture>
</div>

全体の構成、信頼境界、パッケージマップ: [`ARCHITECTURE.md`](ARCHITECTURE.md)。

## エディション

どのエディションでも人数に上限はありません。ライセンスは同時に 1 台のサーバーでのみ有効です。

| エディション | 価格 | 内容 |
|---|---|---|
| **Olivares AI Community** | 無料、AGPL-3.0 | 公式の AI ツールを自分のサーバーで実行し、ブラウザーから操作できます。上に挙げたすべての内容です。 |
| **Olivares AI Engineer** | 月額 US$19 または年額 US$190 | Olivares AI Community のすべてに加えて、上級者や小規模チームが管理する機能: 多数のセッションを扱う**コックピット**、**アクセスマップ**、**ルール**、**スキル**、**ナレッジ**、エージェントの**メモリ**、**MCP サーバー**、モデルプロキシのエンフォースメントポイント、使用量と上限（自分の分、管理者には各人の分と合計）、個人に付与されたフォルダー、共有プロバイダー、エージェントが使うシークレット。 |
| **Olivares AI Business** | 月額 US$99 または年額 US$990 | Olivares AI Engineer のすべてに加えて、企業に必要な機能: 各人が組織の ID（内部ユーザー、LDAP/AD、Keycloak、任意の SSO）でサインインし、**グループと部署**、個人・グループ・部署に付与されたフォルダー、プロバイダー、接続、シークレット、ターミナルを開くことのない人のための**メンバーポータル**、部署別の使用量、個人別・部署別のコスト、監督、記録のエクスポートと保持、フリートを利用できます。その Compliance Packs は証拠を **26 フレームワークカタログ**に対応付け、セキュリティチームや監査担当者向けのレポートを生成します。 |
| **Olivares AI Enterprise** | 契約による | 1 つのデプロイで複数の組織を扱う場合と、エアギャップ環境のサイト。 |
| **Olivares AI Server** | Olivares AI Community。ライセンスで Olivares AI Engineer または Olivares AI Business を追加 | 上記のエディションで起動する、SELinux を enforcing にした AlmaLinux 10 上のインストール可能なシステム（ISO、qcow2 ディスク、OVA）。 |

サーバーにライセンスを入れると、ライセンス版ビルドで Olivares AI Engineer または Olivares AI Business が有効になります（[ライセンスのインストール](https://docs.olivares.ai/ja/how-to/install-a-license/)）。[エディションの比較と購入](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [オープンな部分と商用の部分](LICENSING.md)

## Linux にインストールする

Linux はサーバーのプラットフォームです。セッションには Linux ホストが必要で、ほかの全員はどのシステムのブラウザーからでも接続します。方法を 1 つ選び、そのブロックをコピーしてください。すべてのリリースは署名されています。パッケージのブロックはインストールの前にダウンロードした内容を検証し、Docker イメージには専用の検証手順があります（[ダウンロードを自分で検証する](INSTALL.md#verifying-a-release)）。リリースのインストール検査は、AlmaLinux 10 の `.rpm` パッケージ、Debian 12 と 13、Ubuntu 24.04 と 26.04 LTS の `.deb` パッケージ、そしてコンテナイメージを対象にしています。[認定されている範囲](INSTALL.md#installation-qualification)を参照してください。

**パッケージのブロックをコピーする前に：** ブロックはリリースの署名を `cosign`（Sigstore）で確認しますが、新しく入れた AlmaLinux、Debian、Ubuntu には入っていません。先に cosign をインストールしてください（[リリースの検証](INSTALL.md#verifying-a-release)）。

<!-- install-blocks -->
**AlmaLinux 10。** パッケージはログインできない `olivares` ユーザーと、堅牢化されたサービスを追加し、`git` もインストールします。稼働中の systemd ホストではサービスを自動で起動します。

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12、Debian 13、Ubuntu 24.04 LTS、Ubuntu 26.04 LTS。** パッケージはログインできない `olivares` ユーザーと、堅牢化されたサービスを追加し、稼働中の systemd ホストではサービスを自動で起動します。 ブロックは先に `apt-get update` を実行します。パッケージは `git` に依存しており、新しいマシンのパッケージリストにはまだ含まれていないことがあります。Ubuntu 24.04 以降では、セッションが独自のユーザー名前空間を作成できるようにする AppArmor プロファイルもパッケージが読み込みます。ほかに必要な作業はありません。

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

firewalld が動いているホスト（AlmaLinux の Server インストールの既定）では、ポートを開けるまで、ほかのマシンからコンソールに届きません: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`。ufw を使う Ubuntu では: `sudo ufw allow 'Olivares AI'`。パッケージのインストールメッセージが対応するコマンドを表示します。

リリースのすべてのファイル: <!-- release -->[リリースページ](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->。

**Docker。** マルチアーキテクチャ。イメージは Olivares AI Server と同じ AlmaLinux 10（エージェントツール用の Node.js 24 を含む）をベースにし、非 root ユーザーで動作します。amd64 では x86-64-v2 に対応した CPU が必要です。2009 年ごろ以降の 64 ビットの Intel・AMD プロセッサーはすべて対応しています。それより古いプロセッサーと、仮想マシンの CPU モデル qemu64 と kvm64 はサポートされないため、仮想マシンにはホストの CPU モデルか x86-64-v2 を与えてください。ホストのすべてのインターフェースで待ち受けます。ローカルのみにするには、各 `-p` の前に `127.0.0.1:` を付けてください。まずイメージを取得します:

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` は、ほかのマシンから開くアドレスです。コンテナー内のサーバーにはコンテナー自身の名前とアドレスしか見えないため、証明書、表示するアドレス、パスキーはこの設定に従います。`hostname -f` はこのホストの完全な名前、つまりパッケージが表示するものと同じ名前を返します。別の名前でサーバーに接続する場合は、その名前を、最初の `-p` が公開するポートとともに指定してください。

すべてのイメージは Sigstore でキーレス署名されています。ブロックは cosign（インストールが必要です）で、いま取得したダイジェストの署名を検証し、検証に失敗すると停止します。コンテナを実行する前に、ブロックはイメージからプロファイルを取り出します。セッションにはイメージが同梱する seccomp のプロファイルが必要で、AppArmor がユーザー名前空間を制限するホスト（Debian 13、Ubuntu 24.04 以降）では AppArmor のプロファイルも必要で、ブロックはこれを `sudo` で読み込みます。`--security-opt systempaths=unconfined` により、複数人サーバーの隔離セッションが独自の `/proc` をマウントできるようになり、Docker が隠さなくなるパスはセッション用 AppArmor プロファイルが遮断します。ブロックはタグではなく、検証したダイジェストでイメージを実行します。Docker Compose（`deploy/compose/docker-compose.yml`）については [Docker](INSTALL.md#docker) を、`OlivaresAI-Setup-<version>-x64.exe`（`checksums.txt` と `cosign` で検証）、`install.ps1`（WSL 2）、Docker Desktop、および Server ISO については [Windows](https://docs.olivares.ai/how-to/install-on-windows/) を参照してください。
<!-- /install-blocks -->

## 最初の1時間

1. **1 回限りのセットアップトークンを読み取ります。** 表示されるのは 1 回だけで、保存されるのはハッシュのみです。インストール方法に合った行を使ってください:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   1 行目はパッケージ用です。root 以外のアカウントも読めるジャーナルにはトークンは表示されないため、このコマンドがトークンを発行し、ターミナルに 1 回だけ表示します。2 行目は Docker 用です。
2. **別のマシンからコンソールを開きます:** `https://<name>:8443`。`<name>` はサーバーのホスト名またはアドレスです。ブラウザーは、証明書に含まれる名前に対してのみ証明書を受け入れます。ほかの名前で開く場合は、初回起動の前に `OLIVARES_PUBLIC_URL` で宣言するか、後から **設定** の **サーバーのアドレス** で設定します: [ネットワークへのインストール](https://docs.olivares.ai/ja/how-to/install-on-your-network/)。
3. **サーバーの認証局を信頼します。** サーバーは独自の認証局を作り、それで証明書に署名したため、ブラウザーが警告を表示します。`https://<name>:8443/v1/server/ca.crt` から認証局をダウンロードするか、`https://<name>:8443/trust` を開き、フィンガープリントをセットアップパネルのものと照合して、各マシンのブラウザーまたはシステムに一度だけ追加します。会社にすでに認証局がある場合は、代わりに **設定** の **証明書** で会社の証明書をアップロードします。
4. **最初の管理者を作成します。** セットアップトークン、メールアドレス、パスワードを使います。
5. **ツールにサインインするか、モデルを追加します。** **AI ツール**を開き、使いたいツールをインストールしてそのツール自身のサインインを完了するか、**AI ツール**で API キーまたはローカルモデルを追加します。
6. **セッションを開始します。** **セッション**を開き、**新しいセッション**、準備のできたツール、フォルダーを選んで、**開始**を押します。
7. **使う人を追加します。** **ユーザー**を開き、各人を招待して初期パスワードを設定します。各人は初回サインインで自分のパスワードを選び、その人のセッション、アカウント、保管庫は本人のものとして保たれます。

同じ手順を画面ごとに説明しています: [Quickstart](https://docs.olivares.ai/ja/start/quickstart/) · [最初の1時間](https://docs.olivares.ai/ja/how-to/first-hour/)。

## ドキュメント

すべて [docs.olivares.ai](https://docs.olivares.ai) にあります:

- **はじめに:** [Olivares AI とは](https://docs.olivares.ai/ja/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/ja/start/quickstart/) · [最初の1時間](https://docs.olivares.ai/ja/how-to/first-hour/)
- **運用:** [ネットワークへのインストール](https://docs.olivares.ai/ja/how-to/install-on-your-network/) · [バックアップとリストア](https://docs.olivares.ai/ja/how-to/backup-and-restore/) · [アップグレードとロールバック](https://docs.olivares.ai/ja/how-to/upgrade-and-rollback/) · [インストールの堅牢化](https://docs.olivares.ai/ja/how-to/security-hardening/)
- **リファレンス:** [対応ツール](https://docs.olivares.ai/ja/reference/supported-tools/) · [ネットワーク接続先](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI には 33 のモジュールと 136 件の統合があります: [すべてのモジュール](https://docs.olivares.ai/ja/reference/modules/overview/) · [すべてのコネクター](connectors/README.md) · 全体の構成: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **リリース:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## セキュリティ

脆弱性を見つけた場合は、[`SECURITY.md`](SECURITY.md) の手順で非公開で報告してください。Olivares AI に必須のテレメトリーはありません。Olivares AI Community が Olivares AI に通信することはありません。Olivares AI Engineer または Olivares AI Business のライセンスでアクティベートしたサーバーは、ライセンスサービスでリースを更新します。ファイルでライセンスを適用したサーバーは通信を行いません。4つの deny-closed エンフォースメントポイントのいずれかでチェックが判断できないときは、その動作は実行されません。[セキュリティモデル](https://docs.olivares.ai/ja/explanation/security/security-model/) · [インストールの堅牢化](https://docs.olivares.ai/ja/how-to/security-hardening/)。

## コントリビュート

貢献を歓迎します。[`CONTRIBUTING.md`](CONTRIBUTING.md) で、環境の準備、サインオフ、コネクターの構成を説明しています。[行動規範](CODE_OF_CONDUCT.md) · [ガバナンス](GOVERNANCE.md)。

## サポート

バグと質問は GitHub の issue とディスカッションへ。どちらを使うかは [`SUPPORT.md`](SUPPORT.md) に書いてあります。Olivares AI は公開で開発しています。役に立ったら、GitHub Sponsors で開発を支援するか、Ko-fi でチップを送ってください。名前の掲載を希望するスポンサーは [`SUPPORTERS.md`](SUPPORTERS.md) に記載します。スポンサーシップはサポート契約ではありません。

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## ライセンス

エンジン、モジュール、コンソールは **AGPL-3.0-only**、SDK、コネクター、クライアントは **Apache-2.0** です。商用コードは別途ビルドされ、このリポジトリには含まれません。商用ライセンスの問い合わせ先: `enterprise@olivares.ai`。コントリビューションには DCO の sign-off（`git commit -s`）と [CLA](CLA.md) が必要です。

> **現状のまま**提供され、いかなる保証もなく、データ損失、業務中断、逸失利益について責任を負いません。[`DISCLAIMER.md`](DISCLAIMER.md) を参照してください。

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>あらゆる AI ツールを、1 台のサーバーで、どのブラウザーからでも。</strong> · エンタープライズ AI のグラウンドトゥルース · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
