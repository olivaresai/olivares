<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI。すべての AI ツールを、1 台のサーバーで、どのブラウザーからでも。コンソールの概要画面に、承認が必要なリクエスト、Claude Code、Antigravity、OpenCode、Kimi Code、Codex、ローカルモデルで実行中の 6 つのセッション、準備のできたツール、検証済みの署名付き記録が表示されています。">
</picture></a><br><sub>サンプルデータを使って描いた画像です。</sub>

**自分専用の AI サーバー。** Linux に一度インストールすれば、公式の AI ツールとローカルモデルを全員がブラウザーから使えます。1 人でも、チームでも、会社全体でも。

[**インストール**](#インストール) · [最初のセッション](#最初のセッション) · [できること](#できること) · [エディション](#エディション) · [ライブデモ](https://demo.olivares.ai) · [ドキュメント](https://docs.olivares.ai/ja/)

[![最新リリース](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · **日本語** · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## インストール

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**Linux サーバーではコマンド 1 つです。** システムを判別し、署名済みパッケージをインストールしてサービスを起動します。

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

パッケージは AlmaLinux、Rocky Linux、RHEL 10、Fedora 44 と 45、Debian 12 と 13、Ubuntu 24.04 と 26.04、openSUSE Leap 16 で動作を確認しています。 コマンドは `bash`、`sh`、`zsh` 用です。`fish` では、先に `bash` を実行してください。

次に、任意のコンピューターで `https://<server>:8443` を開き、[最初のセッション](#最初のセッション)に進みます。システム標準のパッケージマネージャーや別のプラットフォームを使う場合は、該当する項目を開いてください。

<details>
<summary><a id="rpm"></a><b>AlmaLinux、Rocky Linux、RHEL、Fedora</b></summary>

AlmaLinux 10、Rocky Linux 10、RHEL 10、Fedora 44、Fedora 45。SELinux ポリシーを含みます。

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian と Ubuntu</b></summary>

Debian 12 と 13、Ubuntu 24.04 と 26.04。AppArmor プロファイルを含みます。

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

root で実行します。

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

Docker Engine のある任意のホストで使えます。最新リリースを取得し、セッションのセキュリティプロファイルをイメージから読み取り、サーバーを起動します。

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

セットアップトークンはコンテナーのログにあります。

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

同じイメージは `ghcr.io/olivaresai/olivares:$tag` にもあり、amd64 と arm64 に対応します。Git で管理できるファイル、PostgreSQL、バックアップを使う場合は [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose) を参照してください。

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

管理者として PowerShell で実行します。専用の WSL 2 環境に Linux 版をインストールし、Windows と一緒に起動して、コンソールを開きます。

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

[最新リリース](https://github.com/olivaresai/olivares/releases/latest)にはセットアッププログラム `OlivaresAI-Setup-<version>-x64.exe` もあります。Windows 11 22H2 以降が対象です。詳しくは[すべての手順](https://docs.olivares.ai/ja/how-to/install-on-windows/)をご覧ください。

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

コマンドラインとコンソールを Homebrew でインストールします。

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Mac でセッションを実行するには [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop) を使います。

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server：ISO、qcow2、OVA</b></summary>

オペレーティングシステムと Olivares AI を 1 つにしたイメージです。何も入っていないマシンに使えます。初回起動ですぐに使える状態になります。[Server の最新リリース](https://github.com/olivaresai/olivares-server/releases/latest)からダウンロードしてください。

| 導入先 | イメージ |
|---|---|
| 物理サーバー、または任意の仮想マシン | `olivares-appliance-server-amd64.iso` |
| 同上、GNOME デスクトップ付き | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox、KVM、libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware と VirtualBox | `olivares-appliance-server-amd64.ova` |

2 vCPU（x86-64-v3）、メモリ 4 GB、ディスク 12 GB から動作します。[Proxmox と vSphere の手順](https://docs.olivares.ai/ja/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/)をご覧ください。

</details>

パッケージでインストールすると、新しいリリースはシステムの更新と一緒に届きます。リポジトリの鍵のフィンガープリントは `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8` です。

その他の方法とそのコマンド：[Arch Linux、ダウンロードした `.rpm`、`.deb`、`.apk`、バイナリ単体、ソースから](../INSTALL-OTHER-WAYS.md)。ダウンロードしたものの確認：[リリースの検証](../../INSTALL.md#verifying-a-release)。

## 最初のセッション

1. サーバーで**セットアップトークンを表示**します。

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. 任意のコンピューターやスマートフォンのブラウザーで **`https://<server>:8443` を開きます**。サーバーは自分で証明書に署名しています。`https://<server>:8443/trust` で一度だけ信頼してください。

   <details>
   <summary>ファイアウォールが動いている場合は、ポートを開きます</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. トークンを使って**管理者を作成**します。
4. **AI ツール** でツールをインストールし、サインインします。API キーやローカルモデルは **プロバイダー** で追加します。
5. **セッション** でフォルダーを選び、開始します。

画面ごとの説明：[最初の 1 時間](https://docs.olivares.ai/ja/how-to/first-hour/)。

## できること

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="コンソールの Claude Code セッション。承認待ちの push がある会話、メインエージェントと 3 つのサブエージェント、Go ファイルの diff と Commit、Create PR のボタン、go test と git diff を実行する 2 つのターミナルが表示されています。">
</picture><br><sub>1 つのセッション：会話、サブエージェント、diff、プルリクエスト、ターミナル。サンプルデータを使って描いた画像です。</sub>
</p>

- **公式ツールをすべて並べて使えます。** どのツールも変更を加えずにインストールされ、各自が自分のアカウントを使います。GLM Agent はコミュニティのプロジェクトで、Z.ai の製品ではありません。
- **自分の鍵、自分のモデル。** API キーはサーバーに残り、セッションごとに専用のトークンが渡されます。ローカルモデルは Ollama、vLLM、llama.cpp、LM Studio で動きます。
- **止まらない作業。** ノートパソコンを閉じても、セッションはサーバーで続きます。続きはスマートフォンから。
- **ターミナル、ファイル、Git。** 複数のターミナル、変更ごとの diff、プルリクエストまでの Git。
- **Linux が隔離するセッション。** 各セッションを namespaces、seccomp、Landlock で囲みます。セッションとアカウントは各自のものです。
- **決めるのはあなたです。** 重要な操作をブラウザーで承認し、スイッチ 1 つで全セッションを停止し、署名付き記録を `olivares audit verify` で確認できます。
- **人数の制限はありません。** どのエディションでも同じです。

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

各ツールがセッションでできること：[対応ツール](https://docs.olivares.ai/ja/reference/supported-tools/)。

## エディション

価格はサーバー単位で、人数の制限はありません。各エディションは前のエディションの内容をすべて含み、ライセンスを入れると今のサーバーで有効になります。

| | 対象 | 追加される機能 |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>無料、AGPL-3.0 | 個人、家族、最初のチーム | セッション、チャット、独自のプロバイダー、ターミナル、ファイル、Git、承認、署名付き記録 |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>月額&nbsp;19&nbsp;米ドル | 上級ユーザーや小さなチーム | 1 画面での多数のセッション、アクセスマップ、ルール、スキル、ナレッジ、メモリ、MCP サーバー、使用量と上限、共有プロバイダー、個人に許可するフォルダー、エージェントは使えて誰も読めないシークレット |
| **Olivares&nbsp;AI&nbsp;Business**<br>月額&nbsp;99&nbsp;米ドル | 会社 | 社内ディレクトリでのサインイン（LDAP、SAML、OIDC、SCIM）、グループと部門、サーバー、データベース、API への接続、コードを書かない人のためのポータル、個人別と部門別のコスト、監査のための証跡 |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>契約による | 複数の組織、またはインターネットのない拠点 | 1 つの環境で多数の組織を運用、ネットワークから切り離したインストール |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer。Claude Code、Antigravity、Kimi Code、Codex、OpenCode、Grok Build の 6 つのセッションが 1 画面で動き、テスト、diff、承認待ちの push、ローカルモデルが見えます。下には作業項目、エージェント間の引き継ぎ、各セッションが読み、書き、呼び出したもののマップがあります。">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business。開発、財務、運用、法務が 1 台のサーバーを使い、メンバーは社内ディレクトリから来ます。デプロイは 2 人目の承認を待ち、財務はターミナルなしで請求書と注文を照合し、署名付きイベントがエージェントを起動し、ワークフローが契約書を比較します。サーバーは GitHub、SSH サーバー、PostgreSQL、HTTP API、MCP サーバーの鍵を保管し、署名付き記録を残します。">
</picture>
</p>

### Olivares AI Server

システム、エンジン、ツールを 1 つにしたイメージです。何も入っていないマシンに使えます。[インストール](#server)。

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Olivares AI Server の構成図。人、プログラム、SSH、管理者は firewalld が開くポートから入ります。エンジンには、サインイン、ロール、承認、緊急停止、保存された鍵、セッションごとのプロキシ、署名付き記録、証明書があります。各ツールは namespaces、seccomp、Landlock の内側で動き、土台は SELinux、firewalld、Cockpit を備えた AlmaLinux 10 です。">
</picture>
</p>

[エディションを比較](https://olivares.ai/pricing) · [ライセンスを有効にする](https://docs.olivares.ai/ja/how-to/install-a-license/) · [デモを試す](https://demo.olivares.ai)

## ドキュメント

[クイックスタート](https://docs.olivares.ai/ja/start/quickstart/) · [最初の 1 時間](https://docs.olivares.ai/ja/how-to/first-hour/) · [自分のネットワークで](https://docs.olivares.ai/ja/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/ja/how-to/docker-deployment/) · [バックアップと復元](https://docs.olivares.ai/ja/how-to/backup-and-restore/) · [アップグレード](https://docs.olivares.ai/ja/how-to/upgrade-and-rollback/) · [セキュリティ強化](https://docs.olivares.ai/ja/how-to/security-hardening/) · [セキュリティモデル](https://docs.olivares.ai/ja/explanation/security/security-model/) · [アーキテクチャ](../ARCHITECTURE.md) · [ロードマップ](../ROADMAP.md) · [変更履歴](../../CHANGELOG.md)

Olivares AI Community はライセンスキーが不要で、テレメトリを送信せず、当社に接続することもありません。

## コミュニティ

- 質問や、インストールで困ったとき：[Discussions](https://github.com/olivaresai/olivares/discussions)。
- バグ：[issue を作成](https://github.com/olivaresai/olivares/issues/new/choose)。脆弱性：[`SECURITY.md`](../../SECURITY.md) に従って非公開で報告してください。
- 変更の提案：準備と署名の方法は [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) にあります。

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>すべての AI ツールを、1 台のサーバーで、どのブラウザーからでも。</strong><br>
サーバーとコンソール：AGPL-3.0。SDK、コネクター、クライアント：Apache-2.0。 <a href="../../LICENSING.md">ライセンス</a> · <a href="../../DISCLAIMER.md">免責事項</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
