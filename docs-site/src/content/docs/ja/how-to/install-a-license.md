---
title: ライセンスをインストールして Olivares AI Engineer または Olivares AI Business へ移行する
description: >-
  購入したライセンスの保存先、エンジンを再起動せずにインストールする方法、
  インストール済みの内容を確認する方法、Olivares AI Community から Olivares AI Engineer または Olivares AI Business へインプレースで切り替える方法。署名は Ed25519 でローカル検証され、セルフサービスライセンスは 1 台ずつアクティブ化してオンラインリースを更新します。
---

プランを購入し、ライセンスを受け取りました。このページでは、そのファイルをどこに
置くか、稼働中のエンジンへ適用する方法、インストール済みの内容を確認する方法、そして
Olivares AI Engineer または Olivares AI Business プランを購入した場合に Olivares AI Community バイナリを商用バイナリへ
何も再インストールせずに切り替える方法を説明します。

:::note[商用機能を有効にするのはバイナリではなくライセンスです]
**ライセンス版ビルド（Olivares AI Engineer と Olivares AI Business は同じビルド）は、その機能を権利に含む有効なライセンスがインストールされている間だけ
商用機能を実行します。** ライセンス署名はマシン上でローカルに検証され、セルフサービスの Olivares AI Engineer および Olivares AI Business サーバーはさらに 12 時間ごとおよび起動のたびに `licenses.olivares.ai` と 72 時間のオンラインアクティベーションリースを更新します（下記参照）。また、`olivares upgrade`、`apt-refresh`、`dnf-refresh` も実行時にサービスへ通信します。Olivares AI への外向き通信を行わずに有料機能を実行するには、オフラインの Olivares AI Enterprise 契約ライセンスを使用してください。
ライセンスがない場合、または期限切れや失効したライセンスの場合、その機能の新しい処理は
`403 edition_required` を返します。データの読み取り、検証、エクスポートは引き続き動作し、
どのライセンスもユーザーアカウント数を制限しません。セルフホストのユーザー数はどのティアでも
無制限です。Olivares AI Community バイナリは、何かを有効または無効にするためにライセンスを読むことはありません。

**有効なライセンスは商用成果物へのアクセスを許可します。** オフラインインストール（`olivares upgrade --bundle`）には Olivares AI Enterprise バイナリが必要です。Olivares AI Enterprise は署名済み Olivares AI Community バンドルをライセンスなしでインストールできます。商用バンドルには、オフラインで検証される有効なライセンスが必要です。Olivares AI Community、Olivares AI Engineer、Olivares AI Business は、ライセンスの読み取りやインストールを行わずに `--bundle --check` を実行できます。
:::

## 受け取ったもの

| 購入したもの | 届くもの | その扱い |
|---|---|---|
| Olivares AI Community | インストールするものはありません | すでに稼働中です。このページの手順は該当しません |
| Olivares AI Engineer、セルフホスト | メールで届く**ライセンスファイル**（`olivares-license.key`）とポータルアクセス | ライセンスをインストールし、サーバーを接続してからライセンス版ビルドへ切り替えます |
| Olivares AI Business（Olivares AI Enterprise 契約による導入を含む）、セルフホスト | メールで届く**ライセンスファイル**（`olivares-license.key`）とポータルアクセス | ライセンスをインストールし、サーバーを接続してから商用ビルドへ切り替えます |

ライセンスは `olivares-license.key` として添付される単一の署名済み blob です。下記のコマンドを実行するディレクトリに `olivares-license.key` としてサーバーへ保存してください。バイナリまたは Docker の切り替え用ダウンロードトークンは顧客ポータルの
**Downloads** ページに表示され（メールには含まれません）、インストールするのはライセンス
ファイルだけです。

## インストールせずに検証する

認証情報がプロセス引数やシェル履歴に残らないよう、ファイルから読み取ります。

```sh
olivares license verify --file ./olivares-license.key
```

検証はライセンスをインストールしたり変更したりせずに、署名済みのクレームと現在の状態を
報告します。代わりに標準入力から読み取るには、次を実行します。

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · ライセンスをインストールする

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

deb または rpm でインストールした場合、データディレクトリ `/var/lib/olivares` はサービスアカウント `olivares` のもので、ほかのアカウントは読めません。このページのコマンドは `sudo` で実行してください。そこに書き込まれたものは、エンジン自身のファイルと同じく、そのアカウントに引き渡されます。ほかのアカウントで実行すると、何も読む前に拒否し、使える 2 つのコマンドを示します。

このコマンドは、ビルドに埋め込まれた Ed25519 公開鍵に対して、**何かを書き込む前に
blob を検証します**。そのため、途中で切れたコピー＆ペーストは次回起動時ではなく、
ここで失敗します。成功すると、エンジンがデフォルトで読み込む正規の保存ライセンス
`<data-dir>/license.key` をモード `0600` で書き込みます。

パスの代わりに `-` を渡すと、標準入力から blob を読み取ります。

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

既存ライセンスの上にインストールすると、それをアトミックに**置き換え**、置き換えた
ライセンスを表示します。

### 稼働中のエンジンへ適用する — 再起動は不要

稼働中のエンジンは新しいライセンスをインプレースで取り込みます。インストール方式に応じたコマンド（systemd パッケージ、Alpine OpenRC パッケージ、手動起動のバイナリ、または API）を実行してください。

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…または、コンソールの再読み込みコントロールを使用します。再起動でも適用できますが、
必要ではありません。

### エンジンが検索する場所と優先順位

すでに別の方法でライセンスを注入している場合、データディレクトリのファイルは 4 つの
ソースのうち**最も優先順位が低い**ことに注意してください。エンジンは次の順で、上から
解決します。

1. `--license <path>`（または構成ファイル内の `LicenseFile`）
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>` — 環境内に直接指定したライセンス
4. `<data-dir>/license.key` — `license install` が書き込むもの

`license install` は、これから書き込むファイルより override が優先されていることを検出できる場合に
**拒否**します。その override の下にインストールすると、エンジンが決して読まないファイルが残り、
変更がないのに exit 0 と表示されます。検出した override も表示します。`--force` はそれでもファイルを
準備します。これは、これから override を削除する場合に正当です。

:::caution[その拒否で検出できるものと、できないもの]
このコマンドは `OLIVARES_LICENSE_PATH` と `OLIVARES_LICENSE` を**自身のプロセス環境から**読み取ります。
すでに別プロセスとして
稼働しているエンジンに渡された `--license` flag（または構成内の `LicenseFile` エントリ）を検出できません。
`install` と `uninstall` は、そもそも `--license` flag を受け付けません。したがって、サービスが明示的なパスで
起動されたホストでは、どちらのコマンドも成功終了しながら、エンジンが読み取る内容を何も変更しないことがあります。

どちらかを実行した後は、`olivares license status` を実行してください。エンジンと同じ優先順位で解決し、
実際に有効なソースを表示します。これこそが重要な問いです。
:::

## 2 · インストール済みの内容を確認する

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

エンジンのホスト上、または `--data-dir` を付けると、`status` はオフラインで動作し、エンジンと同じ優先順位でライセンスを解決します。そのため
「ファイルがあるか」ではなく、重要な問いである*実際に有効なライセンスはどれか*に答えます。
解決したソース、保持者、プラン、有効期限を表示します。別のホストのエンジンにサインインしている場合は、そのエンジンに問い合わせます。

インストールするたび、また override を削除した後に実行してください。

サーバー上で有効化された Olivares AI Business または Olivares AI Engineer のライセンスは、そのサーバーに 72 時間のリースを与えます。リースはそのマシンとそのデプロイメントに封印されます。サーバーはライセンスサービスに到達できる間、12 時間ごとおよび起動のたびにリースを更新し（今すぐ更新するにはエンジンを再起動してください）、保持しているリースが終了するまでエディションを維持します。ライセンスサービスはリースを即座に終了させることがあります。このサーバーがリースを保持できなくなったために更新を拒否した場合、その更新時点でエディションは終了し、残り時間は数えられません。ライセンスは一度に 1 台のサーバーでのみ有効です。到達可能な旧サーバーから解放するとリースは即座に解放されますが、紛失キーの復旧（`connect recover`）またはポータルでの解放では、旧サーバーに残っている 72 時間リースの終了を待ってから新サーバーのリース更新が自動的に開始されます。

リースに問題がある場合、`status` と **設定 › エディション** には次のいずれかの文が表示されます。`status` は `renewal` フィールドにもその状態を示します。

- `license renewal failed: N hours left; connect this server to renew`（状態 `failing`）。更新に失敗しました。表示された時間だけリースは継続します。
- `license renewal refused by the license service: <reason>; N hours left`（状態 `refused`）。ライセンスサービスが応答し、更新を拒否しました。理由は `this server is no longer the one this license is activated on`、`the license no longer covers this server`、`another server holds the lease of this license` のいずれかです。`; N hours left` はリースが継続している間だけ末尾に付きます。リースを終了させた拒否では時間は表示されません。この一覧にない理由による拒否では理由は表示されず、`license renewal refused by the license service`（リース継続中は `; N hours left` 付き）になります。`another server holds the lease of this license` による拒否は実行中のリースを終了させません。それ以外の拒否は即座に終了させることがあります。
- `license not renewed: connect this server to renew`（状態 `not_renewed`）。更新されないままリースが終了しました。

リースが動作していない間、有料ページとルートはリクエストを拒否します。ライセンスサービスが更新を拒否した場合は `license_renewal_refused`、それ以外は `license_not_renewed` を返し、更新が成功するまで拒否し続けます。

`status` はまた、次の有料期間がこのサーバーにどう届くかを `renewed_by` フィールドと `renewal_note` の文で示します。**設定 › エディション** にも **Renewal** として同じ内容が表示されます。

- `service`: このサーバー自身がライセンスサービスでライセンスを更新します。更新されたサブスクリプションは新しいファイルも再インストールも再起動もなしに反映されるため、作業は不要です。
- `file`: このサーバー上では何もライセンスを更新しません。ライセンスサービスに接続していないか、データディレクトリ外の override からライセンスが渡されています。インストール済みファイルは **Expires** の日付で終了し、新しい期間ごとに更新メールで届く新しいライセンスファイルが必要です。その日付より前にインストールしてください。30 日前からはすべての管理者に通知が表示されます。

## 3 · Community → Business、インプレース

Olivares AI Community ビルドに有効な Olivares AI Engineer、Olivares AI Business、Olivares AI Enterprise のいずれかのライセンスをインストールしても、そのビルドは
そのまま動作し続けます。セッションコックピットとその他の商用ページは、このインストールを
ライセンス版ビルドに切り替えて初めて表示されます。コックピットには Olivares AI Engineer、Olivares AI Business のページには Olivares AI Business が必要です。コンソールの **設定 › エディション** ビューには、
インストール済みのライセンスがビルドとは別に表示されます。**Expires** は有料の期間で、
**Lease until** は、表示される場合、それとは別の暫定的なインスタンスリースです。
Docker で実行している場合は、下の [Docker と Compose](#docker-と-compose) に進んでください。

:::note[Olivares AI Business と商用アーティファクトチャネル]
`--edition engineer`、`--edition business`、`--enterprise` は商用アーティファクトチャネルを選択します。ライセンス版ビルドで利用できる機能は、インストールしたライセンスによって決まります。
エディションは Olivares AI Community、Olivares AI Engineer、Olivares AI Business の3つです。 Olivares AI Enterprise では、Olivares AI Business に追加する機能とサービスを企業ごとの契約で定めます。
Olivares AI Business は Regulated Operations、
AI Runtime Security、Compliance Packs、Identity & Scale を 1 つのサブスクリプションに含みます。
各ファミリーは有効または無効にできます。個別販売はなく、Olivares AI Engineer ライセンスではこれらは有効になりません。
:::

ライセンスファイルは、ライセンス版ビルドでのみ商用機能を有効にします。インストールをそのビルドへ移すものではありません。すべての Engineer または Business サーバーは購入に接続します（下記参照）。バイナリまたはコンテナのインストールでは、その後顧客ポータルの **Downloads** ページのダウンロードトークン（または接続経由でトークンなし）で切り替えます。deb または rpm パッケージインストールでは、この接続を使って権利付きパッケージチャネルからライセンス版パッケージを取得します。

### このサーバーを購入に接続する

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

3 つの識別子は、顧客ポータルがその購入について表示するものです。このコマンドはサーバー自身の鍵を作成し、ライセンスサービスにその紐づけを依頼し、承認用 URL と鍵のフィンガープリントを表示します。購入の所有者が、顧客ポータルにサインインしている任意のブラウザーでその URL を開き、同じフィンガープリントが表示されていることを確認して承認します。その後、同じコマンドをもう一度実行すると、紐づけが完了します。`olivares license connect status` で紐づけを確認できます。アクティベーションにはサーバーからライセンスサービス（`https://licenses.olivares.ai`。初回実行時に `--endpoint` で別のオリジンを指定でき、データディレクトリがそれを保持します）への経路が必要です。アクティベーション後、セルフサービスの Engineer または Business サーバーは到達可能な間 12 時間ごとおよび起動のたびに 72 時間のリースを更新し、`olivares upgrade`、`apt-refresh`、`dnf-refresh` も実行時にサービスへ通信します。Olivares AI への外向き通信を行わずに運用できるのは、Olivares AI Community またはオフラインの Olivares AI Enterprise 契約ライセンスです。

ライセンスをインストールすると、商用バイナリをダウンロードできます。
再インストールは不要で、データも移動しません。

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

エンジンが `/usr/bin/olivares` にインストールされている場合（シングルノードガイドの配置先）、ファイルを明示してトークンを保持したまま実行し、サービスを再起動します。

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Olivares AI Business ライセンスの場合は `--edition business` を使用してください。

`olivares license install` と `olivares license status` は、このインストールの導入方法に合わせた正確なコマンドを表示します。バイナリまたは Docker インストールでは、コンソールの **設定 › エディション** ビューが同じ手順をお使いのライセンス名に沿った 1 つのボタン（**Olivares AI Engineer に切り替える** または **Olivares AI Business に切り替える**、両エディションは同じライセンス版ビルドです）として表示します。エンジンがビルドをダウンロードして検証し、その場で置き換えて、そのビルドで再起動します。deb または rpm パッケージインストールでは、下のコマンドでパッケージチャネルから切り替えます。ダウンロードトークンは顧客ポータルの **Downloads** ページ ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)) に表示されます（ライセンスのメールには含まれません）。上のように名前で渡すと、プロセス一覧に出ません。接続済みのインストール (`olivares license connect start`) にはトークンは不要です。`--enterprise` は同じルートの旧来の書き方です。コンソールのボタンには、エンジン自身の環境にあるトークンかこの接続のどちらかが必要です。どちらもない場合、ビューにはボタンの代わりにコマンドが表示されます。以降のリリースも同じ方法で `olivares upgrade` またはコンソールの **運用 → 更新**（`/updates`）から適用できます。

:::caution[パッケージインストール]
deb、rpm、Alpine (apk)、Arch Linux パッケージでインストールした場合、またはエンジンが `/usr/bin/olivares` にあるインストールでは、このコマンドは拒否され、何かをダウンロードする前に終了コード 2 で終わります。deb または rpm のインストールでは、上記の接続が完了した後、権利付きパッケージチャネルからライセンス版パッケージを取得します。

1. チャネルのリポジトリファイルが指す場所に、パッケージリポジトリの公開鍵を置きます。packages.olivares.ai の鍵で、フィンガープリントは `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` です（ファイルに `gpg --show-keys` を実行すると表示されます）。Debian と Ubuntu では:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   AlmaLinux 10 では、packages.olivares.ai のリポジトリから設定したホストにはこのファイルがすでにあります。ない場合は:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. root で、ライセンスサービスにチャネルのダウンロード資格情報を要求し、リポジトリを書き込みます。Debian と Ubuntu では `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares`、AlmaLinux 10 では `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` を使います。資格情報の有効期間は 24 時間です。後のパッケージ更新の前にもう一度実行してください。接続していない場合は `not_bound` で終わります。
3. ライセンス版パッケージをインストールします。`sudo apt-get update && sudo apt-get install olivares-business`（`olivares` を置き換えます）または `sudo dnf swap olivares olivares-business && sudo systemctl enable --now olivares`（入れ替え後にサービスを起動し、再起動後も有効に保ちます）です。1 つのビルドが Engineer と Business の両方のライセンスに対応します。データディレクトリと設定は保持されます。パッケージ切り替え後の初回起動はストアの移行のため数分かかることがあります。サービスを再起動せず、起動完了までお待ちください。
4. 切り替え後に通常の OS 更新を正常に保ちます。`apt-refresh` または `dnf-refresh` が書き込む資格情報は 24 時間で期限切れになるため、チャネル設定ファイルを残すと翌日以降 `apt-get update`、`unattended-upgrades`、`dnf upgrade` が HTTP `401` を返します。`olivares-business` のインストール後に削除してください。

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   AlmaLinux 10 の場合:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   後から有料パッケージを更新する場合は、再度 `apt-refresh` または `dnf-refresh` を実行し、更新をインストールしてから再び削除してください。

Windows WSL 2 では、まず Windows PowerShell からアクティベーションを行い（`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`、`wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`、続いて `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`）、その後同じ PowerShell からパッケージを切り替えてください。1 つ目のコマンドは Windows の `curl.exe` で鍵を取得するため Linux 環境に何も必要とせず、Linux 環境内で SHA-256 を検証してから配置します。2 つ目は `apt-refresh` を実行して `olivares-business` をインストールし、3 つ目は 24時間チャネルファイルを削除します。`--exec` は各コマンドをそのまま Linux 環境に渡すため、失敗した手順は 0 以外の `$LASTEXITCODE` を残します。

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && apt-get install -y olivares-business'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

`zypper` は 1.0.0<!-- release-fixed --> の有料切り替えには対応していません。下の `--target /usr/bin/olivares` コマンドを使用してください。

Alpine (apk)、Arch Linux、または `zypper` の場合（Engineer ライセンスでは `business` を `engineer` に変更）:
`sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares`、
その後再起動してください（`sudo systemctl restart olivares`、Alpine OpenRC では `sudo rc-service olivares restart`）。
以後、パッケージデータベースはそのファイルと一致しなくなり、後のパッケージ更新で Community ビルドに戻るため、更新後に再度実行してください。`--check` は引き続き計画を表示します。

Olivares AI Server 1.0.0<!-- release-fixed --> のエディション切り替えは当社が対応します。上記のサーバー接続後、注文番号を添えて `enterprise@olivares.ai` までご連絡ください。
:::

:::danger[パッケージ更新により代替バイナリが Community に上書きされます]
パッケージ管理されたホストで `--target /usr/bin/olivares` を使うと、パッケージデータベースには Community パッケージ `olivares` がインストールされたままになります。次回のパッケージ更新（自動の `unattended-upgrades`、`apt-get upgrade`、`dnf upgrade` を含む）により、`/usr/bin/olivares` が警告なしに Olivares AI Community バイナリへ戻され、再度置き換えるか `olivares-business` パッケージへ切り替えるまで Engineer および Business の機能が停止します。Debian および Ubuntu では `sudo apt-mark hold olivares` で保留（`olivares-business` のインストール前に `sudo apt-mark unhold olivares` で解除）、AlmaLinux 10 では versionlock プラグインを導入したうえで `sudo dnf install -y 'dnf-command(versionlock)' && sudo dnf versionlock add olivares` でロックし、`olivares-business` への切り替え前に `sudo dnf versionlock delete olivares` で解除してください。
:::

プラットフォーム用の署名済み商用ビルドを取得し、**署名をオフラインで
検証します**。改ざんされたアーティファクトはアップグレードを中止させ、稼働中の
バイナリは変更されないままです。その後アトミックに置き換え、以前のバイナリの
バックアップを保持します。ライセンス版ビルドは Olivares AI Community と同じバージョン番号なので、すでにそのバージョンを
実行している場合にも使えます。適用せずに計画を確認するには、先に `--check` を実行します。この変更は
`edition: community -> enterprise` と表示されます。

```sh
olivares upgrade --edition business --check
```

サービスを再起動します。Olivares AI Business ライセンスの場合は、続けてモジュールを有効にします（`starter`、`regulated`、または `full`）。

```sh
olivares enterprise enable <preset>
```

コマンドとプリセット名は、商用バイナリが受け付けるものです。プリセットはエディションではなく、Olivares AI Business の 4 つの機能ファミリーとは 1 対 1 では対応しません。
有効化は管理され、監査されます。最初に diff を表示し、シークレットやレビューが必要な
モジュールは半端に有効化せず、準備状態に置きます。`olivares enterprise status` は有効な
ものを報告します。これらのコマンドは**商用バイナリにのみ存在します**。
`olivares enterprise` がコマンドとして存在しない場合、まだ Olivares AI Community ビルドが稼働して
おり、上記の切り替えは完了していません。

コンソールでもファミリーごとに同じことができます。**設定 › エディション** ビューには、
各ファミリーとオンになっているモジュール数が表示されます。**オンにする** は適用前に同じ diff を
表示し、**オフにする** は停止するモジュールを示します。ライセンスに含まれないファミリーでは
**オンにする** が無効のままで、*このライセンスには* そのファミリーが *含まれていません* と表示
されます。エンジンはコンソールでも CLI でも、オンにするたびにライセンスを再確認するため、
期限切れまたは存在しないライセンスでファミリーをオンにすることはできません。

:::caution[切り替え前にバックアップする]
切り替えで置き換えるのはバイナリであり、データではありません。それでも
[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/)で求めているものと同じ
バックアップを作成してください。そのページでは以前のバイナリへ戻す方法も説明します。
:::

### Docker と Compose

公開されている `docker.io/olivaresai/olivares` イメージは Olivares AI Community です。

切り替え前に、コンテナ内でライセンスをインストールしてサーバーを接続してください。Docker Compose では、`olivares.ai/download` の手順で作成した `olivaresai/olivares` クローンのルートから実行します。

```sh
cat olivares-license.key | docker compose -f deploy/compose/docker-compose.yml exec -T olivares olivares license install --data-dir /var/lib/olivares -
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker compose -f deploy/compose/docker-compose.yml kill -s HUP olivares
```

単体の `docker run --name olivares` の場合（コンテナ名が異なる場合は、その名前または `docker ps` の ID を使用してください）:

```sh
cat olivares-license.key | docker exec -i olivares olivares license install --data-dir /var/lib/olivares -
docker exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker kill -s HUP olivares
```

顧客ポータルでフィンガープリントを承認し、`connect start` をもう一度実行して紐づけを完了し、再度 `HUP` を送ります（セクション 1 および上記と同様）。

コンテナ内では、`olivares upgrade` はリリースをイメージではなくデータボリュームにインストールするため、
コンテナを再作成すると再びそのリリースが起動します。これは、ライセンス版リリースがイメージより
新しい場合、または同じバージョンの場合にそれを適用します（`--check` は変更を `edition: community -> enterprise` と表示します）。
以下の説明に従って自分でイメージをビルドすることもできます。
ライセンスをインストールし（セクション 1）、コンテナを接続したら、稼働中のコンテナ内でアップグレードを実行して再起動します（Engineer ライセンスは `--edition engineer`、Business ライセンスは `--edition business`）。トークンは顧客ポータルの **Downloads** ページに表示されます。プロセス一覧に表示されないよう、名前で渡します。

Docker Compose（`olivares.ai/download` の手順で作成した `olivaresai/olivares` クローンのルートから実行）：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose -f deploy/compose/docker-compose.yml exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose -f deploy/compose/docker-compose.yml restart olivares
```

単体の Docker（`docker run --name olivares`）：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker restart olivares
```

リリースは、データディレクトリ配下の `ota/`（同梱イメージでは `/var/lib/olivares/ota`）に、
検証に使った署名付きマニフェストおよびアーティファクトとともに保存されます。イメージのバイナリは、
そのリリースがイメージより新しい場合、または同じバージョンで異なるビルドの場合（Olivares AI Business として
適用したバージョンの Olivares AI Community イメージ）に、それを起動します。ボリューム内のものはそれだけでは
信頼されません。起動のたびに、マニフェストの署名をイメージに埋め込まれた OTA 鍵で、
アーティファクトをマニフェストが署名したダイジェストで検証します。検証の証明はボリュームではなく
コンテナの一時ディレクトリ（同梱の Compose ファイルは `tmpfs` をマウントします）に保持され、
再作成すると空になります。イメージが適用済みのリリースより新しい場合はイメージが動作し、
起動ログにその旨が出ます。もう一度アップグレードを実行してください。検証できない証拠は
メッセージを出して無視され、イメージが動作します。`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares ...` と `docker exec olivares olivares ...` でも適用済みリリースが実行されます。ボリュームには以前のバイナリの
バックアップは残りません。イメージのバイナリに戻すには `ota/` を削除します。ファイルの実行を
許可するボリュームが必要です（名前付きボリュームは許可します。`noexec` マウントでは
`olivares serve` が停止して理由を示し、イメージのバイナリを黙って実行することはありません）。

自分でイメージをビルドすることもできます。ライセンス版バイナリの**同じバージョンと同じ Linux アーキテクチャ**を[ライセンス付きダウンロードポータル](https://licenses.olivares.ai/portal)から
ダウンロードし、ダウンロードに付属する手順に従って署名とチェックサムを検証します。
そのうえで、検証済みのバイナリを、一致する Olivares AI Community ランタイムイメージの上に自分のホストで
重ねることができます。検証済みのバイナリを `olivares` という名前で置いたディレクトリで、
次の `Dockerfile` を使用します。

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY olivares /usr/local/bin/olivares
```

そのバージョンの Olivares AI Community イメージのダイジェストを指定してビルドします。ダイジェストは
[リリースを検証する](/ja/how-to/verify-a-release/)の手順で検証したものを使います。
出来上がるイメージは、元のイメージの非 root ユーザー、エントリポイント、ポートを引き継ぐため、
`Dockerfile` に `USER` 行は不要です。

```sh
chmod 0755 olivares
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

このイメージは非公開のまま保管し、ダウンロードに付属する商用ライセンスと通知を保管してください。
ライセンスファイルやダウンロードトークンをビルドコンテキストに入れないでください。
Compose サービスの `image` を `olivares-business-local:X.Y` に設定してから、
`docker compose -f deploy/compose/docker-compose.yml up -d --no-deps --force-recreate olivares` でそのサービスを再作成します。
単体の Docker では、このイメージと同じボリューム、同じ引数でコンテナを再作成します。
データボリュームは保持してください。`down --volumes` は使わないでください。

再起動後に **設定 › エディション** を確認します。ライセンス版エディション（**Olivares AI Engineer** または **Olivares AI Business**）と **Active on this server** が表示され、
インストール済みのライセンスはデータボリューム内に残っているはずです。Olivares AI Enterprise の契約も
この商用ビルドを使用します。契約固有のアーティファクトは、そのダウンロードの手順に従います。

## ライセンスを削除する

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

このコマンドは `<data-dir>/license.key` を削除し、削除した内容を報告します。`install` と同様に、
`OLIVARES_LICENSE*` override を検出できる間は**拒否**します。そのファイルは実際に有効なものではなく、
削除しても何も変わらないためです。また、同じ盲点があります。別プロセスで稼働するエンジンに渡された
`--license` flag は、このコマンドからは見えません。これはコンソール自身の
`DELETE /v1/console/license` のオフライン側です。

ライセンスを削除しても、実行していたものは**何も無効になりません**。証明を取り下げる
だけであり、元に戻すまで商用バイナリは商用バイナリとして
動作し続けます。

## このページに*含まれない*内容

- **ライセンスの発行**（`license keygen` / `sign`）は、同じコマンドのベンダー側の
  操作です。顧客には必要ありません。
- **各プランの内容**は料金ページにあり、ここでは扱いません。
- **このモデルの仕組み** — サブスクリプションがスイッチではなくアーティファクトへの
  アクセスである理由 — は[オープンコアとライセンス](/ja/explanation/open-core-and-licensing/)で
  説明しています。
