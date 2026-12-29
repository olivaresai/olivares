---
title: パッケージからインストール
description: >-
  硬化した Linux ホストで .deb、.rpm、.apk から Olivares AI をインストールする。信頼する前に
  リリースを検証し、同梱の systemd ユニット、または Alpine では OpenRC
  の下で動かし、最初のソースを接続して、オンライン・固定版・完全エアギャップで
  アップグレードする。
draft: false
---

Olivares AI は `linux/amd64` と `linux/arm64` 向けの `.deb`・`.rpm`・`.apk` パッケージを公開しています。インストール前に署名付き `checksums.txt` で各パッケージを検証してください。

:::note[公開されているパッケージ名]
GitHub の Olivares AI の各リリースは `amd64` と `arm64` 向けの `.deb`、`.rpm`、`.apk` を公開し、
あわせて `checksums.txt`、`checksums.txt.sig`、`checksums.txt.pem` を置く。以下のコマンドは
`amd64` のファイル名を使う。64 ビット ARM ホストでは `amd64` を `arm64` に
置き換える。

**インストーラーの認定。** リリースが公開されると、CI は検証済みのシェルインストーラー
（`install.sh`）でそれをインストールし、Debian stable、Ubuntu 24.04 LTS、Fedora、openSUSE Leap、
Alpine のコンテナユーザーランドと macOS 14 でサービスと doctor の確認を実行する。この認定は
ネイティブのパッケージマネージャーによるインストールを保証しない。このガイドのように
`apt`、`dnf`、`pacman`、`apk` でパッケージファイルをインストールすることは、その対象外である。

**パッケージリポジトリ。** 署名付きの APT（`deb822`）、DNF（`rpm-md`）、および APK
パッケージリポジトリが `https://packages.olivares.ai` で稼働中（OpenPGP フィンガープリント
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`、APK 鍵 `olivares-packages-apk.rsa.pub`）で、
ホストへの追加方法は第 6 節にある。以下の検証済み GitHub Release 成果物も引き続き直接取得できる。

**認定対象ホストシステム。** リリースのインストールゲートが認定しているのは
`packaging/supported-systems.json` に記載されたホストシステム（AlmaLinux 10、Rocky Linux 10、
Red Hat Enterprise Linux 10（UBI）、Fedora 44・45、openSUSE Leap 16.0、Debian 12・13、
Ubuntu 24.04・26.04）のみである。以下の `.apk`（Alpine）および `.pkg.tar.zst`（Arch）は
認定一覧外の公開リリースパッケージである。
:::

これは、エンジンをコンテナではなくサービスとして動かしたい通常の Linux ホスト向けの経路である。
Debian、Ubuntu、AlmaLinux 10 のデフォルトは **systemd** である。Alpine のデフォルト init
は systemd ではなく **OpenRC** である。コンテナは
[Docker でデプロイする](/ja/how-to/docker-deployment/) を、出口経路のないホストは
[エアギャップ環境にインストールする](/ja/how-to/air-gap-install/) を参照。このページは
アップグレード手順で後者に戻る。

## 1. 信頼する前にリリースを検証する

Olivares AI は自分のホスト上で動くので、ビルドパイプラインは信頼モデルの一部であり、ここではダウンロードを
鵜呑みにするよう求めない。パッケージ、`checksums.txt`、署名を同じディレクトリに置き、
検証器を **そのディレクトリから** 実行する。

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

リリースはキーレスで署名され、cosign の公開鍵は公開されない。したがって、リリースから
ダウンロードしたパッケージにはキーレスのコマンドを使う。これには Sigstore の信頼ルート材料が
必要で、キャッシュ済みでなければ cosign が取得する。`--offline` は Rekor 照会を除くだけで、
検証がネットワーク不要になるわけではない。`--key` は自分が管理する秘密鍵で署名されたファイル専用で
あり、その公開鍵は検証対象のファイルとは別に入手しなければならない。

各ステップが何を検査するか、部分リリースでの振る舞い、コンテナ画像の検証方法は
[ダウンロードしたものを検証する](/ja/how-to/verify-a-release/) にある。

## 2. パッケージをインストールする

3 つの形式はバイナリ `/usr/bin/olivares`、環境ファイル `/etc/olivares/olivares.env`
（`config|noreplace`）、データディレクトリ `/var/lib/olivares`、ライセンス文書を運ぶ。
`.deb`/`.rpm` は硬化した **systemd** ユニットを同梱する。
`.apk` は実行可能な **OpenRC** ユニットを `/etc/init.d/olivares` に置き、フックがホストの
`systemctl` の有無から推測しないよう明示的な `package-init` スタンプを添える。Linux アーカイブは
同じサービスアダプタ `scripts/install-service.sh` と `packaging/service/` を運ぶ。

署名付きパッケージリポジトリ（`https://packages.olivares.ai`、OpenPGP フィンガープリント
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）からインストールします。

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。

あるいは、手順 1 で検証したパッケージファイルから直接インストールします。別のリリースのパッケージファイルがないディレクトリで実行します。

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# SELinux の targeted ポリシーを持つホストで rpm が必要とする SELinux ポリシーパッケージと一緒に
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux（amd64 のみ。サービスは下記のとおり起動する）
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (root で実行)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

Alpine では、ファイルからインストールしたパッケージはそのバージョンのままになる。`apk upgrade olivares` は `OK` と表示するだけで、
何も変更しない。署名付きリポジトリから更新するには、下記のとおりリポジトリを追加し、root で一度だけ `apk add olivares` を
実行する。インストール済みのバージョンはそのまま残り、以後は `apk upgrade olivares` で更新できる。

Arch Linux パッケージは `amd64` 向けにのみ公開され、Arch のリポジトリにも AUR にもない。同じバイナリと
`/usr/lib/systemd/system/olivares.service` の systemd ユニットを含み、`/etc/olivares/olivares.env` がなければ
同梱の例から作成し、`git` と `passt` に依存し、サービスを起動することはない。

`.rpm` は RHEL 以外のすべてのシステムで、Grok Build 自身のサンドボックスが実行する `bubblewrap` を必須とし、RHEL では
推奨にとどめる。RHEL 10 UBI イメージのリポジトリには含まれていないためである。dnf は有効なリポジトリに含まれる
推奨パッケージをインストールする。どのリポジトリにもない場合、製品はそれなしでインストールされて起動し、
`bubblewrap` をインストールするまで Grok Build のセッションはパッケージ名を示して拒否される。

インストールは **システムユーザーとグループ `olivares` を作成する**（シェルは
`/usr/sbin/nologin`、ホームは `/var/lib/olivares`）。`/var/lib/olivares` をそのユーザー所有の
モード `0750` で作成し、`/etc/olivares` を作成する。systemd パッケージは `systemctl` が
あるとき systemd を再読み込みする。稼働中の systemd ホストへの新規の `.deb` または `.rpm` のインストールは、サービスを有効化して起動もするため、すぐに応答し、別のマシンから開くアドレス、サーバーの認証局の SHA-256、そして 1 回限りのセットアップトークンを発行するコマンドを表示する。chroot、コンテナビルド、インストーラー、ユニットがマスクされている場合、そして OpenRC の `.apk`（サービスを有効化も起動もしない）では、何も起動しない。アップグレードは、稼働していたサービスをマイグレーション前のスナップショットの後に再起動し、停止していたものは停止のままにする。参照: [パッケージがしないこと](#8-パッケージがしないこと).

### エンジンを起動

Debian、Ubuntu、AlmaLinux、Rocky Linux、Fedora、openSUSE Leap では、systemd が稼働しているホストへの新規インストールで
サービスはすでに起動している。`systemctl status olivares` で確認できる。パッケージが起動しなかった場合（上記のケース）と、
パッケージがサービスを有効化も起動もしない Arch Linux では:

```bash
sudo systemctl enable --now olivares
```

**OpenRC**（このソースの `.apk`）:

```bash
rc-update add olivares default && rc-service olivares start
```

systemd パッケージでは、1 回限りのセットアップトークンはどのログにも journal にもない。自分の端末で root として `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` を実行して発行する。管理者がまだいない間は、同じコマンドで新しいトークンを発行できる。OpenRC では、初回起動がトークンを `/var/log/olivares.log`（root と `olivares` アカウントだけが読める 0640）に書く。root で読む: `sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`。`OLIVARES_EXTRA_ARGS` の追加フラグはグロブを無効にして空白で分割して付加される。入れ子の
引用は解釈されず、env ファイルはシェルとして評価されない。

### ホストのファイアウォールでポートを開ける

サービスはすべてのインターフェースで待ち受けます。コンソールと API はポート 8443、コレクターが使う gRPC リスナーはポート 8444 です。パッケージはホストのファイアウォールに何も開けません。firewalld が動いているホスト（AlmaLinux 10 の Server インストールの既定）では、ポートを開けるまで、別のマシンからコンソールに届きません。`.deb` と `.rpm` は `olivares` という名前の firewalld サービスを同梱します（`/usr/lib/firewalld/services/olivares.xml`、8443/tcp と 8444/tcp）。

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

ufw が動いているホストでは、`.deb` が「Olivares AI」というアプリケーションプロファイルを同梱します（`/etc/ufw/applications.d/olivares`、8443,8444/tcp）。

```bash
sudo ufw allow 'Olivares AI'
```

新規インストールのインストールメッセージは、firewalld または ufw が動いていて、どちらのポートも許可していない場合に、対応するコマンドを表示します。パッケージインストールでは、個人のユーザーディレクトリではなくシステムインストールを検査するため `sudo olivares doctor` を実行してください。`host-firewall` チェック（必須ではありません）は、ホストのファイアウォールがポートを閉じたままにしていれば警告してコマンドを示し、root なしでファイアウォールを読めない場合は `unknown`、リスナーがループバックだけの場合は `not_applicable` を報告します。ブラウザーに必要なのは 8443 だけです。

## 3. 硬化した systemd ユニット

同梱の systemd ユニットは、コンソールが 443 のような 1024 未満のポートで待ち受けられるようにする
1 つの capability（`olivares port set 443`）だけを持つ非特権ユーザー `olivares` としてエンジンを
動かす（`CapabilityBoundingSet=CAP_NET_BIND_SERVICE` と
`AmbientCapabilities=CAP_NET_BIND_SERVICE`）。エンジンは自身のリスナー用にそれを保持しつつ、起動時に
引き継ぐ環境からは外すため、利用者のシェル、エージェントツール、`git` は capability を一切持たず、
`NoNewPrivileges=true` により起動されたプロセスが新たに権限を得ることもない。その上に
`ProtectSystem=full`（`/usr`、`/boot`、`/efi`、`/etc` は読み取り専用）、`PrivateDevices=true`（ただしセッションから組織ネットワークへの経路に必要な TUN デバイスだけを `BindPaths=-/dev/net/tun` と `DeviceAllow=/dev/net/tun rw` で戻す。読み書きのみで、他のデバイスはない）、
`ProtectClock=true`、`ProtectKernelModules=true`、
`ProtectControlGroups=true`、`ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`、`RestrictNamespaces=user net mnt pid ipc uts`
（セッションは専用のユーザー名前空間とネットワーク名前空間を持ち、フォルダーの Git フックと設定を読み取り専用に保つヘルパーは専用のマウント名前空間を持つ。その中では syscall フィルタが `mount` を許可する。2 人以上のサーバーでは、各セッションはさらに専用の PID 名前空間と IPC 名前空間を持ち、自分のプロセスだけが見える。セッションの経路である pasta は自身のデーモンを UTS 名前空間に置く。それ以外の種類は拒否される）、
`RestrictSUIDSGID=true`、`RestrictRealtime=true`、`LockPersonality=true`、
`SystemCallArchitectures=native`、`@privileged` と `@resources` を落としたうえで、セッションのヘルパーと本人のツールが必要とする呼び出しを名前で許可する
`@system-service` syscall フィルタ（`capset`、`mount`、`setpriority`、pasta が自身のマウント名前空間で使う `pivot_root` と `umount2`、`chown` 系と `setuid` 系、`setgroups`、`setrlimit`、`sched_setaffinity`、`ioprio_set`。capability を要する使い方はカーネルが引き続き拒否し、ユニットはその capability を決して付与しない）、`UMask=0027` を載せる。


ユニットは `ProtectKernelTunables=` も `ProtectKernelLogs=` も設定しない。どちらも `/proc`
のエントリを覆い、その場合カーネルはセッション専用の `/proc` を拒否するため、2 人以上の
サーバーではセッションが起動しない。この 2 行が `/proc` の外で与えていたものは残る。`/sys/fs/bpf`、`/sys/kernel/debug`、`/sys/kernel/tracing`
は読み取り専用のままで、ユニットには `/dev/kmsg` がなく、syscall フィルタに `syslog` はない。測定は
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md) にある。

ユニットはホームディレクトリも一時ディレクトリも**隠さず**、実行可能メモリを許可する。
`ProtectHome=false`、`PrivateTmp=false`、`MemoryDenyWriteExecute=false` を設定している。
エンジンは通常のファイル権限が `olivares` アカウントに許す範囲すべてに届き、`/home`、`/tmp`、
`/var/tmp` も含まれる。そのため、セッション用に選んだフォルダーに到達できる。閉じ込めは代わりに
セッションごとに行う。各エージェントツールや stdio MCP サーバーが動く前に、エンジンは Landlock
ポリシーを適用し、そのセッションフォルダー、ツールのホーム、一時ディレクトリへの書き込みを許し、
エンジンのデータディレクトリ、`/etc/olivares`、エンジンアカウント自身の認証情報には決して
届かせない。Node/V8 のエージェントや MCP ランタイムは実行可能な JIT メモリを必要とするため、
`MemoryDenyWriteExecute=false` である。Landlock のないカーネルでは、エンジンはセッションの
起動を拒否し、`olivares doctor` がその原因を示す。

ドロップイン（`systemctl edit olivares`）でユニットをより厳しくできる。

```ini
[Service]
# ProtectSystem=strict: データディレクトリ以外のファイルシステム全体を読み取り専用にする
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

その場合ホームや `/tmp` 配下のセッションフォルダーと JIT を使うツールは動かなくなり、
ファイルシステムを読み取り専用にすると、データディレクトリ外の各セッションフォルダーに
専用の `ReadWritePaths=` 行が必要になる。

Alpine ではこれらの systemd 指令は適用されない。`.apk` は OpenRC の下で動く。`olivares` アカウントを使い、
初回起動トークンを `/var/log/olivares.log` に書き、systemd のサンドボックス指令は実装しない。

**リスナーはデフォルトでネットワークからの接続を受け付ける** — HTTP（REST と埋め込み
コンソール）は `--listen=:8443`、gRPC は `--grpc-listen=:8444`、デュアルスタックの
ワイルドカードである。これはサーバーであり、守っているのは TLS 有効、デフォルト認証情報
なし、単回使用のセットアップトークンである。制限するときは
`/etc/olivares/olivares.env` の
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` で意図的に
行う（これらはユニット自身のフラグの後ろに追加され、後のフラグが勝つ）。手前に自分の
TLS 終端を置く。IPv6 ループバックは `--listen=[::1]:8443` を使う。

### 実行可能なスクラッチマウント

systemd ホストであらかじめ知っておくべき失敗である。症状が原因を名乗らないからだ。

プロセス外のファーストパーティコネクタは **バイナリに埋め込まれて** 出荷される。起動時、
エンジンは必要なものを私有スクラッチに展開し、サブプロセスとして実行する。`TMPDIR` が
未設定ならスクラッチは `<data-dir>/tmp` の下に作られる。データディレクトリが書けないときだけ
システム一時ディレクトリに落ちる。明示的な `TMPDIR` は常に勝つ。

そのため同梱の systemd サービスはデフォルトで `/tmp` ではなく `/var/lib/olivares/tmp`
を使う。実行可能なスクラッチを実際に載せるマウントを確認する:

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

`noexec` と出たら、`olivares` ユーザーが書け、**かつ** 実行可能なマウント上にある
ディレクトリへ `TMPDIR` を向ける:

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

その後再起動する。exec が `EACCES` または `ENOEXEC` で拒否された場合、エンジンのエラーは
展開マウントと 2 つの再配置制御（`TMPDIR` と data-dir）を名指しする。noexec マウントを
欠落コネクタとしては報告しない。

`/usr/lib/systemd/system/olivares.service` を直接編集せず、`systemctl edit` を使う。
そのファイルはパッケージのものであり、アップグレードで置き換わる。

## 4. 初回起動: `olivares quickstart`

`quickstart` は親しみやすい既定値と案内バナー付きの `serve` である。既定の資格情報は
決して作らない。埋め込みコンソールへ案内し、**ワンタイムトークン** で最初の管理者を
作らせる。

同梱の systemd ユニットですでにサーブしているなら `quickstart` は実行しない —
**ジャーナルにはセットアップトークンは表示されない**（root 以外のアカウントも読めるため）。root としてターミナルで発行すると、1 回だけ表示される:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

フォアグラウンドで `serve` を起動した場合（デフォルトの Alpine）、同じバナーは stdout に出る。

コンソールを `https://127.0.0.1:8443` で開く（初回起動時に自己署名証明書が生成される）。
そのトークンを提示して管理者を作成する。トークンは単回使用である。

ワークステーションでサービスを入れずに見るなら、`olivares quickstart` がフォアグラウンドで
同じことをする。既定からずらすなら `--listen`/`--grpc-listen`/`--data-dir` を使う。

### サーバー上の CLI

サービス自身のアカウントは `/var/lib/olivares` を所有しており、サインインは不要です。その
コマンドはローカルオペレーターとしてエンジンに届き、`--server` でサーバー自身のアドレスを
指定した場合も同じです。root やほかの管理者は一度サインインします。フラグなしの
`olivares login` はパッケージのエンジンを見つけます。サーバーに名前とその証明書（サーバー
自身の認証局または会社のもの。設定 › サーバーアドレス）が設定された後も、CLI はこのホスト上
のエンジンに接続し、その名前で証明書を確認します。2 要素目を持つアカウントには認証アプリの
コードが尋ねられます。スクリプトはそのコード、またはアカウントのリカバリーコードを
`--totp-code-file`（`-` は標準入力を読みます）で渡します。

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` は、コンテンツ分類なしでフォルダーを登録します。この分類は Olivares AI Community には含まれません。Olivares AI Engineer 以上ではこのオプションを省略でき、読み取られる内容にラベルが付きます。

## 5. 最初のソース: pgAudit

ソースはエンジンが観測を取り込む場所である。動詞はそれぞれのコストで分かれており、その順で
使う価値がある。`plan` は何が変わるかを述べて何も書かない。`validate` は設定がそれ自体で
整合していると述べ、**ネットワークには触れない**。`test` はソースを本当に開いて応答を証明し、
`set` が適用する。設定は秘密の **参照**（`store:<name>`）を運び、値は運ばない。

pgAudit は PostgreSQL の監査ログを読むので、必須フィールドは `log_path` だけである:

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# 設定を使ってソースを開く（ソースに接続したかどうかは結果に示される）
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

上のコマンドラインで詰め物ではない点が 3 つある。

- **`--tenant` は必須である。** ソースは観測が属するビジネステナントを名指ししなければならない。
  なければコマンドは監査データの所有者を推測せず拒否する。
- **`--actor` と `--reason` は `set` だけが要求する。** 特権的なオフライン操作は誰が何のために
  行ったかを記録する必要がある。`validate` はどちらも不要である。何も書かないからだ。
  この非対称こそが要点である。
- **`format` の既定は `csvlog`、`follow` の既定は `true`** なので、標準的な pgAudit
  配備ではどちらも不要である。

適用するとフィールドごとに何が変わったかが印字され、**稼働中** のエンジンが再起動なしで
取り込む方法が示される — `POST /v1/console/runtime/reload`、または `SIGHUP`。同梱の
systemd ユニットでは `sudo systemctl reload olivares` である。フォアグラウンドで
`serve` を起動した場合は、そのプロセスに `SIGHUP` を送る。

サービスユーザーはそのログファイルへの読み取りが必要である。多くのディストリビューションでは
`olivares` を `adm` または `postgres` グループに入れることを意味する。パッケージが代わりに
行うことではなく、あなたが意図して与える権限である。

## 6. アップグレード

### パッケージリポジトリから（apt、dnf、apk）

署名付きの APT（`deb822`）、DNF（`rpm-md`）、および APK リポジトリが `https://packages.olivares.ai`
で稼働している。リポジトリを追加したホストは、OS 自身の更新と同じコマンドを実行したときに、
Olivares AI の各リリースを受け取る。`apt` はすべてのパッケージのハッシュを含む署名付きリポジトリメタデータを検証し、`dnf`
はそのメタデータと各パッケージの署名を検証し、`apk` は RSA 署名付き `APKINDEX.tar.gz` を検証する。
リポジトリは apt 向けに `amd64` と `arm64`、dnf と apk 向けに `x86_64` と `aarch64` を提供する。
apt ではダウンロードする `.sources` ファイルがリポジトリを指定し OpenPGP 署名鍵も含む。dnf
では先に OpenPGP 鍵を保存してから、それを参照する `.repo` ファイルをダウンロードする。Alpine apk
では `olivares-packages-apk.rsa.pub` を保存し、`stable/apk` リポジトリ URL を追加する。

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。SHA-256 検証に失敗すると、コマンドは停止してそのパスのファイルを削除します（既存のインストールでは `dnf` はすでに鍵をインポート済みのため無害ですが、`apt` では次回検証に成功するまで `/etc/apt/sources.list.d/olivares.sources` が削除されます）。

**何を信頼するか。** 鍵はリポジトリファイルと同じアドレスから取得するため、初回利用時にはホストが
`https://packages.olivares.ai` を信頼することになる。下の OpenPGP フィンガープリントと APK 鍵の
SHA-256 は、そのアドレスに依存しない確認手段である。インストール前に照合すること（`gpg` は
4 文字ずつの区切りで表示する）。

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

Alpine では、Alpine のブロックの `curl` 行が APK 鍵を保存したあと、root で次を実行する。

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

dnf では初回インストールで保存した鍵をインポートする際に `dnf` がそのフィンガープリントを
表示する。上の値と照合し、その初回インストールには `-y` を
付けないこと。dnf はインポートした鍵を rpm データベース（署名を検査するホスト上の全リポジトリに適用
される）と `/var/cache/dnf` 配下に保持し、`dnf clean all` では消えない。インストールしたリポジトリ
設定ファイルは保存済みの鍵ファイルを指しアドレスを含まないため、以降の `dnf upgrade`（`-y` の有無を
問わず）や `dnf-automatic` がリポジトリに鍵を問い合わせることはなく、別の鍵で署名されたメタデータは
拒否される。新しい鍵へ移行するときは、そのフィンガープリントを照合して自分でファイルを置き換える。
その後は `sudo apt-get update && sudo apt-get install --only-upgrade olivares`、`sudo dnf upgrade`、
および root で `apk upgrade olivares`
で最新リリースへ更新できる。`apt-get upgrade` ではなく上の
apt コマンドを使うこと。リリースが依存関係（1.0 以降の git など）を追加した際、`apt-get upgrade` は
パッケージを保留して古い版のままにするためである。

`.apk` ファイルからインストールした Alpine ホストでは、先に一度だけ `apk add olivares` を実行する。実行しないと、
`apk upgrade olivares` は `OK` と表示するだけで何も変更しない。

更新手段はホストごとに 1 つにする。パッケージまたはリポジトリからインストールしたホストは、
そのパッケージマネージャ（`apt`、`dnf`、`apk`、または新しいパッケージ）で更新する。次の節のとおり、
`olivares upgrade` はパッケージが所有するバイナリの置き換えを拒否する。

systemd を使う deb と rpm のホストでは、パッケージのアップグレードとエディションの切り替えは、スキーマの移行の前に `/var/lib/olivares/backups/pre-upgrade/` に移行前スナップショットを取得し、完了したスナップショットを直近 3 つまで保持します（データボリュームが満杯の場合、起動は移行前に拒否し、そのディレクトリを示します）。PostgreSQL では、アップグレードや `olivares-business` への切り替えの前に `pg_dump` をインストールし、`/etc/olivares/olivares.env` の `OLIVARES_EXTRA_ARGS` に `--admin-dsn=file:<path>` を設定してください。どちらかが欠けている場合、通常のアップグレードは展開前に明確に拒否し、コンソールや CLI によるエディション切り替えはパッケージマネージャを呼び出す前に拒否して Community を稼働させたままにし、パッケージマネージャによる手動の切り替えは `olivares-business` をインストールしたまま PostgreSQL に手を付けず、欠けているものを追加して `sudo systemctl start olivares` を実行するまで `olivares` を停止したままにします。同じバージョンとエディションの再インストール（`apt install --reinstall`、`apt remove && apt install`、`dnf remove && dnf install`）は移行を実行せず、スナップショットを必要とせず、拒否されません。

### 自動更新

**出荷時のままのシステムでは、セキュリティリリースも含め、Olivares AI のリリースが自動でインストールされる
ことはない。** パッケージは何も有効にしない。サービスが自動で再起動するのは、管理者がそう設定したホスト
だけである。有効にするまでは、リリースのたびに上の更新コマンドを実行する。

このサーバーがリリースを自動で取り込むかどうかは、`sudo olivares doctor` が「はい」「いいえ」「不明」のいずれかで
示す。理由、次回の実行、このシステムで「いいえ」を変えるコマンドも表示する。「いいえ」は不具合ではないため、
終了コードは変わらない。

以下の手順には、ホストに Olivares AI のパッケージリポジトリが必要である。ダウンロードしたファイルから
インストールした場合は、先に追加する（[apt、dnf、zypper、apk](#パッケージリポジトリからaptdnfapk)）。Olivares AI Engineer または Business の
ライセンスがある場合は、代わりに `olivares activate` が[ライセンス版パッケージチャネル](/ja/how-to/install-a-license/)を追加する。

有効にするには、パッケージマネージャ自身のツールを使う。以後、リリースはそのツールの時刻（ホストの時計）に
インストールされ、稼働中のサービスはその直後に再起動する。

| システム | 有効にする方法 | インストールと再起動 |
|---|---|---|
| Debian、Ubuntu | `sudo apt-get install -y unattended-upgrades` と、下の 1 つ目のファイル | 06:00 から 07:00 の間 |
| AlmaLinux、Rocky Linux、RHEL | 下の鍵のコマンドと `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | 06:00 から 07:00 の間 |
| Fedora | 下の鍵のコマンド、`sudo dnf install -y dnf5-plugin-automatic`、下の 2 つ目のファイル、`sudo systemctl enable --now dnf5-automatic.timer` | 06:00 から 07:00 の間 |
| openSUSE Leap | 下の鍵のコマンドと `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | 00:00 から 02:00 の間 |
| Alpine Linux | root で `apk add apk-cron && rc-update add crond default && rc-service crond start` | 02:00 から 04:00 の間 |
| Arch Linux | `pacman` は自動では何もインストールしない | サービスを自分で再起動したとき |
| Olivares AI Server | 夜間の AlmaLinux 更新は `olivares*` を除外する。[自分で更新する](/ja/explanation/the-server-for-the-sysadmin/) | 更新を実行したとき |

AlmaLinux、Rocky Linux、RHEL、Fedora、openSUSE では、次のコマンドも一度実行する。定期実行のツールは、
リポジトリの署名鍵をあなたの代わりに受け入れることができない。ダウンロードしたファイルから
インストールした場合のように rpm がこの鍵を持っていないと、Olivares AI のリリースはインストール
されず、Fedora ではそれでもツールが正常終了することがある。

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Debian と Ubuntu では、`unattended-upgrades` は指定されたオリジンだけを対象にする。2 行目は
Olivares AI Engineer または Business のライセンスのチャネルである。

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

Fedora では、出荷時のツールは更新をダウンロードするだけで、インストールはしない。

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- Debian と Ubuntu では、一覧にないオリジンのシステムパッケージを必要とするリリースは保留される。
  どのパッケージかは `/var/log/unattended-upgrades/` に記録される。
- ほかのツールは、Olivares AI だけでなく、有効なリポジトリの更新をすべてインストールする。AlmaLinux、
  Rocky Linux、RHEL、Fedora では、`upgrade_type = security` は Olivares AI のリリースを対象にしない。
  `os-update` は、更新が必要とする場合にホストも再起動する。`/etc/os-update.conf` に `REBOOT_CMD=none` と
  書けば再起動しない。
- その時刻に停止していたホストは、Debian、Ubuntu、AlmaLinux、Rocky Linux、RHEL、Fedora では次の起動後に、
  openSUSE と Alpine では翌日の夜に更新される。
- 再起動は実行中のセッションを停止する。セッションは後で再開できる。PostgreSQL では、[上記](#パッケージリポジトリからaptdnfapk)の
  2 つの前提条件がそろうまで、アップグレードは拒否される。

systemd のホストで時刻を選ぶには、タイマーの名前（`apt-daily-upgrade.timer`、`dnf-automatic-install.timer`、
`dnf5-automatic.timer`、`os-update.timer`）を指定して `sudo systemctl edit` を実行する。次の行は日曜日の 03:00 に
設定する。次回の実行は `systemctl list-timers` で確認できる。

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

Alpine では、時刻は `/etc/crontabs/root` の `daily` の行にあり、`apk-cron` はその時刻から 2 時間以内に開始する。

### パッケージインストールでの `olivares upgrade`

どのパッケージインストールでも `/usr/bin/olivares` はパッケージマネージャが所有する
（deb、rpm、apk、Arch）。そのファイルをその場で置き換えると、パッケージデータベースは
もう存在しない状態のファイルを記述したままになるため、`olivares upgrade` は拒否する。
何かをダウンロードする前に終了コード 2 で終わり、パッケージ経由の手順を示す。更新は
パッケージマネージャで行う。`olivares upgrade --check` は引き続き使え、計画を表示するだけで
何も変更しない。

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

パッケージマネージャがバイナリを所有していない場合（`install.sh` や手作業で置いたもの）、
`olivares upgrade` はそれをその場で置き換える。そこで使う理由は安全特性にある。
**ダウンロードした候補の exec 探査が成功するまでバイナリを置き換えず**、
タイムスタンプ付きバックアップを残し、**入れ替え後の探査が失敗すればそのバックアップへ戻す**。
`--target <パス>` は運用者による上書きで、指定したファイル（`/usr/bin/olivares` も含む）を
置き換える。以後、パッケージデータベースはそのファイルと一致しなくなる。

`--check` と `--target` 付きの実行で効くフラグが 3 つある。

- **`--endpoint`** — 既定ではなく、自分が制御する GitHub リポジトリから更新を取る。
  ミラーやフォークの逃げ道である。
- **`--bundle`** — オフラインのインストールには Olivares AI Enterprise が必要です。Olivares AI Community は `--bundle --check` でバンドルを検証し、ライセンスの読み取りやインストールは行いません。
- **`--install-timer`** — 予定に従って更新を確認する **任意の systemd** タイマーとサービスを
  出力する。何も代わりに入れてくれない。
  [パッケージがしないこと](#8-パッケージがしないこと) を参照。systemd の生成器である。
  パッケージインストールでは拒否される。`/usr/bin/olivares` はパッケージマネージャーの管理下に
  あるため、`--install-timer` は終了コード 2 で終わり、unit を書き込まない。パッケージ
  マネージャーで更新する（Olivares AI アプライアンスのライセンス版では `systemctl start olivares-appliance-update.service`。ライセンスがない場合は更新せずに終了します。Community は `sudo dnf upgrade` で更新します）。

ステージングと exec 探査は **インストールディレクトリ内、対象の隣 — `/tmp` ではない**
で行われるので、[上で](#実行可能なスクラッチマウント) 述べた `noexec` マウントは
アップグレードを壊さない。**インストール** ディレクトリ上の `noexec` マウントは別問題で、
インストール済みバージョンを測定不能にする。その場合、リリースチャネル、段階的ロールアウト、
ロールバックは
[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/) にある。

## 7. パスを推測せずにアンインストールまたは移行する

パッケージは `/var/lib/olivares/install-manifest.json` を書く。アンインストーラはサービスや
ファイルシステムに触れる前に、署名済み配布インデックスに対して完全なマニフェストを検証する。
想定外のパスは 2 を返す。まず検査し、保持方針を明示的に選ぶ:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve はパッケージ削除の方針である。設定、データ、ログ、鍵とそのサービス識別を残す。
systemd パッケージでは削除フックが `--preserve` を実行する。このソースから構築した OpenRC の
`.apk` パッケージでは、フックはサービスが稼働中なら止め、一度も有効化されていなくても失敗せずに
デフォルト runlevel の項目を外し、完全なマニフェストを `--plan` で検証し、apk にパッケージ所有
ファイルの削除を任せる。消去が意図であるときだけ、パッケージを外す前に `--purge` を実行する。
確認が必要で、索引されたパスだけを削除する。

SELinux の targeted ポリシーを使うホストでは、`olivares-selinux` を消去すると、そのポリシーモジュールと、
その型またはブール値を名指すローカルの SELinux レコードがすべて削除される。対象はポートのレコード、Olivares AI
用にラベル付けしたフォルダーのレコード、設定したブール値である。それらのフォルダーのファイルには、パスが既定で
持つラベルが付く。SELinux がモジュールの削除を拒んだ場合、消去は SELinux の応答を表示し、それを再表示する
コマンドを示す。更新ではモジュール、レコード、ラベルはそのまま残る。

拠点の移動では、先に `olivares dr backup` を作り、先方をインストールしてそこで
`olivares dr restore` を実行する。現行バンドルは `hmac-sha256-kek-v1` でマニフェストと
KEK 下の各ペイロードを認証する。より新しいエンジンからのエクスポートは書き込み前に拒否される。
別に認証された、鍵付きマニフェスト署名のないバンドルは明示的に `--allow-legacy-unsigned` が必要である。
[バックアップと復元のガイド](/ja/how-to/backup-and-restore/) が KEK の保管とインポート後の
継続性証明を扱う。

## 8. パッケージがしないこと

ソフトウェアがここで曖昧ならインストールに値しないので、はっきり書く。

- **リポジトリを追加しない。** `/etc/apt/sources.list.d`、`/etc/yum.repos.d`、
  `/etc/apk/repositories` には何も書かない。インストールしたのは 1 ファイルであり、
  入ったのもそのファイルだけである。アップグレードはあなたが起動する — 新しいパッケージで。
  `olivares upgrade` はパッケージが所有するバイナリの置き換えを拒否する。
- **サービスを起動するのは、稼働中の systemd ホストへの新規の `.deb` または `.rpm` のインストールだけである。** そこでは有効化して起動する。systemd が動いていない場所（chroot、コンテナビルド、インストーラー）、ユニットがマスクされている場合、そしてそれ以外のすべてのパッケージでは、何も起動せず `systemctl enable --now olivares` を印字する（OpenRC では `rc-service olivares start`。`rc-update add` はしない。Arch Linux のパッケージはサービスを有効化も起動もしない）。アップグレードは稼働していたサービスを再起動する。停止中のサービスは停止中のままである。
- **Olivares AI Community は Olivares AI に一切通信しない。セルフサービスの有料ライセンスは 1 回アクティベーションし、リースを更新する。**
  ライセンスの署名検証はローカルの Ed25519 であり、ライセンス鍵が AGPL の
  Olivares AI Community ビルドを制限したり劣化させたりしない。セルフサービスの
  Olivares AI Engineer または Olivares AI Business ライセンスは `licenses.olivares.ai` への
  1 回のオンラインアクティベーション（アクティベーションキーでは `olivares activate`、ライセンスファイルでは `olivares license connect start`）を必要とし、到達可能な間は
  約 12 時間ごと、およびエンジンの起動時に 72 時間のリースを更新する。また、`apt-refresh`、`dnf-refresh`、
  `olivares upgrade` も実行時にサービスへ通信する。Olivares AI への外向き通信を行わずに運用するには、
  Olivares AI Community またはオフラインの Olivares AI Enterprise 契約ライセンスを使う。
  **必須テレメトリはない**。セルフサービスの有料インストールでの上記のライセンス通信を除き、
  境界を越えるのは、越えるよう設定したものだけである — モデル API への呼び出し、配線した
  SIEM/webhook 出力、プロビジョニングした外部埋め込みプロバイダ、コネクタがポーリングするソース
  （その `addr`、`base_url`、`endpoint`）を、設定した間隔で。
- **`olivares upgrade` は実行したときにネットワーク呼び出しをする** —
  それが更新確認の意味であり、`--check` は何か動く前に計画を見せる。更新経路もネットワーク呼び出しを
  したくなければ `--bundle`（Olivares AI Enterprise）を使う。
- **ネットワークへポートを開く。** ユニットは、自分で制限するまですべてのインターフェースに
  バインドする。

## 関連

- [ダウンロードしたものを検証する](/ja/how-to/verify-a-release/) — 完全な検証経路
- [アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/) — チャネル、段階的
  ロールアウト、ロールバック
- [デプロイを硬化する](/ja/how-to/security-hardening/) — ユニットが既にしていること以上
- [エアギャップ環境にインストールする](/ja/how-to/air-gap-install/)
- [Docker でデプロイする](/ja/how-to/docker-deployment/)
- [ソースを接続する](/ja/how-to/connect-a-source/)
- [バックアップと復元](/ja/how-to/backup-and-restore/)
