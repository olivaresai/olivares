---
title: ライセンスをインストールして Olivares AI Engineer または Olivares AI Business へ移行する
description: >-
  購入した Olivares AI Engineer または Olivares AI Business のライセンスをアクティベーションキーで有効化する方法、
  ライセンスを更新するもの、更新・ライセンスの移動や解放・Olivares AI Community への復帰の方法、そして
  Olivares AI Enterprise 契約と olivares activate のない以前のサーバー向けのライセンスファイルによる方法。署名は Ed25519 でローカル検証され、セルフサービスライセンスは 1 台ずつアクティブ化してオンラインリースを更新します。
---

プランを購入し、アクティベーションキーを受け取りました。このページでは、それを使ってサーバーを有効化する方法、
その後サーバーが実行するビルド、ライセンスを更新するものと、そのために決して行う必要がないこと、後のバージョンの
入れ方、ライセンスを別のサーバーへ移す方法や解放する方法、Olivares AI Community に戻る方法を説明します。続いて、
Olivares AI Enterprise 契約や 1.0.1<!-- release-fixed --> 以下のバージョンで導入したサーバー向けのライセンスファイルによる方法を説明します。

:::note[商用機能を有効にするのはバイナリではなくライセンスです]
**ライセンス版ビルド（Olivares AI Engineer と Olivares AI Business は同じビルド）は、その機能を権利に含む有効なライセンスがインストールされている間だけ
商用機能を実行します。** ライセンス署名はマシン上でローカルに検証され、セルフサービスの Olivares AI Engineer および Olivares AI Business サーバーはさらに約 12 時間ごと、およびエンジンの起動時に `licenses.olivares.ai` と 72 時間のオンラインアクティベーションリースを更新します（[ライセンスを更新するもの](#ライセンスを更新するもの)）。また、`olivares activate`、`olivares deactivate`、`olivares upgrade`、`apt-refresh`、`dnf-refresh` も実行時にサービスへ通信します。Olivares AI への外向き通信を行わずに有料機能を実行するには、オフラインの Olivares AI Enterprise 契約ライセンスを使用してください。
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
| Olivares AI Engineer または Olivares AI Business、セルフホスト | 単独のメールで届く**アクティベーションキー**（`OAI-…`）と、ライセンスファイル `olivares-license.key` と顧客ポータルへのリンクを含む 2 通目のメール | [キーで有効化します](#キーで有効化する)。ライセンスファイルは[ライセンスファイルによる方法](#ライセンスファイルによる方法)で使います |
| Olivares AI Enterprise 契約による Olivares AI Business | 契約の条件に基づく**ライセンスファイル**（`olivares-license.key`） | [ライセンスファイルによる方法](#ライセンスファイルによる方法) |

アクティベーションキーは一度だけ表示されます。紛失した場合は、顧客ポータルで **Licenses** を開き、**Rotate
activation key** を選びます。ポータルは新しいキーを一度だけ表示し、古いキーは使えなくなります。ライセンスが有効な
サーバーは、**Also release active server** も選ばない限りライセンスを保持します。キーをコマンドラインで渡したり、
不要なファイルに保存したりしないでください。下記のコマンドはエコーなしでキーを尋ねます。

## キーで有効化する

`olivares activate` は Olivares AI Community 1.0.2<!-- release-fixed --> から使えます。それより古いサーバーでは、先に Olivares AI
Community を更新する（[パッケージからインストール](/ja/how-to/install-from-packages/#6-アップグレード)）か、
[ライセンスファイルによる方法](#ライセンスファイルによる方法)を使ってください。サーバーには `licenses.olivares.ai` への外向き
HTTPS が必要です。ライセンス版パッケージチャネルもここから提供されます。

サーバー上で:

```sh
sudo olivares activate
```

このコマンドはエコーなしでアクティベーションキーを尋ね（`--key-file <path>` でファイルから、`-` で標準入力から
読み取ります）、このマシンのホスト名、バージョン、フィンガープリントをライセンスサービスへ送り、受け取った署名済み
ライセンスとパッケージチャネルの資格情報を何かを書き込む前に検証してから、このインストールをライセンス版ビルドへ
切り替えます。

- **deb と rpm パッケージ**（Debian、Ubuntu、AlmaLinux、Rocky Linux、RHEL、Fedora、`zypper` を使う openSUSE
  Leap）: ライセンス版パッケージチャネルを書き込み、実行中のエンジンと同じかそれより新しいバージョンの
  `olivares-business` をインストールし（古いバージョンは決してインストールしません）、それでサービスを起動します。
  最後に `Olivares AI Business is active on this server.`（または Engineer）と表示します。切り替え後の最初の起動は、
  サーバーがストアを準備する間、数分かかることがあります。サービスを再起動せずに待ってください。チャネルにまだ
  お使いのバージョンの `olivares-business` がない場合は何も変わらず、Olivares AI Community が動き続けます。その
  リリースが公開されたら `sudo olivares edition-switch`（キー不要）を実行するか、ライセンス更新時のサーバーによる
  再試行を待ってください。
- **Alpine (apk) と Arch Linux のパッケージ**: ライセンスをインストールし、
  `No supported package manager (apt, dnf, zypper) detected.` で止まります。
  [パッケージインストール](#3--community--businessインプレース)の `--target` コマンドでバイナリを切り替えてください。
- **自分でインストールしたバイナリ**（`install.sh`）: ライセンス版ビルドをダウンロードし、署名を検証してその場で
  置き換えます。その後サービスを再起動してください（`sudo systemctl restart olivares`）。
- **Docker と Compose**: コンテナ内で実行し
  （`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate` または
  `docker exec -it olivares olivares activate`）、その後コンテナを再起動します。リリースは [Docker と
  Compose](#docker-と-compose) のとおりデータボリュームに保持されます。

コンソールからも行えます。システム管理者としてサインインし、**設定 › エディション** を開き、**ライセンスキーで
有効化** にキーを貼り付けて **有効化して切り替え** を選びます（組織が求める場合はステップアップ確認を伴います）。
deb または rpm のインストールでは `olivares-edition-switch` サービスがパッケージを切り替え、ページはサーバーが
戻るまで切り替えを追跡します。そのサービスが有効でない場合、ページは実行するコマンド
`sudo olivares edition-switch` を表示します。

その後、確認します:

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

ライセンスとそのエディション、`renewed_by: service`、そして `key_activation` の下に現在のリースの終了時刻と次回の
更新が表示されます。**設定 › エディション** にも同じ内容が **このサーバーでアクティブ** とともに表示されます。
Olivares AI Business ライセンスでは、モジュールを有効にします（`starter`、`regulated`、または `full`。
[Business モジュールを有効にする](#business-モジュールを有効にする)を参照）。

ライセンスがすでに別のサーバーで有効な場合、`activate` は何も変更せず、その旨を表示します。そのサーバーで解放するか、
`--transfer` でこのサーバーへ移してください（[ライセンスを別のサーバーへ移す](#ライセンスを別のサーバーへ移す)）。

## ライセンスを更新するもの

キーで有効化したサーバーは、そのマシンとそのデプロイメントに封印された 72 時間のリースを保持します。サーバーは
約 12 時間ごと、およびエンジンの起動時に、ライセンスサービスでリースを自ら更新します（起動時の問い合わせは
15 分に 1 回までです）。更新のたびにパッケージチャネルの資格情報も更新され、`/etc/apt`、`/etc/yum.repos.d`
または `/etc/zypp` の下のチャネルファイルが書き直されます。更新されたサブスクリプションはこうしてサーバーに届きます。

行うことは何もありません。新しいライセンスファイルのインストール、再インストール、ライセンスのためのエンジンの
再起動、`license connect apt-refresh` や `dnf-refresh` の実行、`olivares activate` が書き込んだチャネルファイルの
削除は、どれも決して必要ありません。これらのファイルには `olivares deactivate` が削除すると書かれており、
パッケージマネージャーは有料のアップデートにこれらを必要とします。

ライセンスサービスに到達できない間、サーバーは保持しているリースが終わるまでエディションを維持し、再試行を続けます。
このサーバーがもうライセンスを保持できないためにサービスが更新を拒否した場合、エディションはその更新時点で終了し、
残り時間は数えられません。保存されたデータは引き続き読み取れます。そのとき `status` と **設定 › エディション** に
表示される内容は [インストール済みの内容を確認する](#2--インストール済みの内容を確認する) にあります。

## 新しいバージョンへアップデートする

deb または rpm のインストールは、OS 自体のアップデートと同じように、`olivares activate` が設定しサーバーが更新し続ける
ライセンス版チャネルから、パッケージマネージャーで有料のアップデートを受け取ります:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

1 行目は Debian と Ubuntu、2 行目は AlmaLinux、Rocky Linux、RHEL、Fedora、3 行目は openSUSE Leap 用です。
2 行目のパターンは `olivares-business` と、SELinux の targeted ポリシーがあるサーバーでは `olivares-selinux` も対象にします。
アップグレードは、稼働していたサービスを移行前スナップショットの後に新しいバージョンで再起動し、停止していた
サービスは停止したままにします。再起動は `systemctl status olivares` で確認できます。`olivares upgrade` は
パッケージインストールでは拒否されます（終了コード 2）。`/usr/bin/olivares` はパッケージマネージャーのものだから
です。バイナリまたはコンテナのインストールでは、`olivares upgrade --edition business` がアクティベーション自身の
資格情報で、ダウンロードトークンなしにアップデートを取得します。

## ライセンスを別のサーバーへ移す

ライセンスは一度に 1 台のサーバーでのみ有効です。

1. ライセンスを保持しているサーバーで解放します。コマンドはアクティベーションキーを尋ねます:

   ```sh
   sudo olivares deactivate
   ```

   ライセンスサービスでライセンスを解放します。これは移行の回数に数えられません。サービスが解放を確認したときに
   のみ、このサーバーのライセンス、パッケージチャネルの資格情報、アクティベーションの状態、チャネルファイルを
   削除します。`olivares-business` パッケージはインストールされたままで、サーバーは Olivares AI Community の機能で
   動き続けます。保存されたすべての記録は引き続き読み取り、エクスポート、削除ができます。
2. 新しいサーバーで、[キーで有効化します](#キーで有効化する)。

旧サーバーがもう存在しない場合、またはライセンスサービスに到達できない場合は、新しいサーバーからライセンスを
移します:

```sh
sudo olivares activate --transfer
```

この方法でライセンスを移せるのは 30 日間に最大 3 回です。旧サーバーは、ライセンスサービスに届く次回の起動または
更新の時点で有料エディションの使用をやめ、遅くとも最後の更新から 72 時間後にリースが終わる時点でやめます。
コンソールでは、同じ拒否に **このサーバーへ移行** が表示されます。上限に達した場合は、ライセンスを保持している
サーバーで `sudo olivares deactivate` を実行して解放するか、サポートに連絡してください。

ライセンスファイルによる方法（`license connect start`）で接続した、もう存在しないサーバーは、顧客ポータルで解放します。
**Licenses** にはライセンスが紐づいているすべてのサーバーが表示され、解放できます。

## Olivares AI Community に戻る

上記の `sudo olivares deactivate`（ライセンスファイルによる方法では
`sudo olivares license uninstall --data-dir /var/lib/olivares --yes`）が戻る方法です。サーバーは Olivares AI Community の
機能で動き続け、有料のページとルートは `403 edition_required` を返します。データはそのまま残ります。どちらのコマンドも、
ライセンスが有効にしたアドオン（`licensed-defaults`）を自動で無効にし、次回起動時に解放を監査台帳へ記録します。
`/etc/olivares/olivares.env` に `OLIVARES_LICENSE` または `OLIVARES_LICENSE_PATH` が設定されている場合、
`olivares license uninstall` はその行を削除するまで実行を拒否します。

運用者が手動で有効化、昇格、または設定したアドオンはそのまま有効に残り、そのどれかが設定されている間は Olivares AI
Community のパッケージが起動を拒否します。効いていない保護を効いていると誰も思い込まないためです。拒否メッセージは各アドオン
と設定箇所（環境変数、`/etc/olivares/olivares.env`、または有効化マニフェスト）、そして無効化するための正確なコマンド
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` を示します（5 つのセルフサービスパック全体、
つまり手動で有効にしたセルフサービスアドオンを含めて無効にするには
`sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes` を使います。Enterprise パックのアドオンは対象外
です）。このコマンドにライセンスは不要で、用意済みの設定を保持したまま、サービスを停止したりエンジンを起動したりせずに数秒で
完了します。書き込み途中で中断されても、マニフェストはサービスから読める状態を保ちます。

Olivares AI Server では、ライセンスを外した後に `sudo systemctl start olivares-edition.service` が戻す切り替えを行います。
`/etc/olivares/olivares.env` にライセンス変数が残っている場合、手動で有効にしたアドオンが残っている場合、または公開リポジトリ
に古い Community 版しかない場合は、`olivares-business` を置き換える前に拒否します。

パッケージインストールでは、サーバーをインストールした公開パッケージリポジトリから Olivares AI Community のパッケージを同じ
バージョンへ戻します:

```sh
sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
```

1 行目は Debian と Ubuntu、2 行目は AlmaLinux、Rocky Linux、RHEL、Fedora 用です。公開の `zypper` リポジトリではなく検証済み
のリリース `.rpm` ファイルから Olivares AI Community をインストールする openSUSE Leap では、
`sudo zypper remove olivares-business` で有料パッケージを削除してから、同じバージョンの検証済み `olivares` リリース `.rpm` を
インストールします（[パッケージからインストールする](/ja/how-to/install-from-packages/)）。データディレクトリと設定は残りま
す（openSUSE Leap では変更した `/etc/olivares/olivares.env` が `/etc/olivares/olivares.env.rpmsave` として保存されます）。
後で再び有効化するには `sudo olivares activate` を実行すると、ライセンスの既定アドオンも再び有効になります。

## アンインストールする

まずライセンスを解放します（`sudo olivares deactivate`、ライセンスファイルによる方法では
`sudo olivares license uninstall --data-dir /var/lib/olivares --yes`。`/etc/olivares/olivares.env` に `OLIVARES_LICENSE`
または `OLIVARES_LICENSE_PATH` がある場合は先に削除します）。これで別のサーバーが移行なしにライセンスを使え、ライセンスが有
効にしたアドオンも自動で無効になります。手動で有効にしたアドオンがある場合は、後で Olivares AI Community のパッケージをイン
ストールしたときに残したデータで起動できるよう、
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes`（数秒で完了）で無効にします。その後パッケージ
を削除します。Debian と Ubuntu では `sudo apt-get remove olivares-business`、AlmaLinux、Rocky Linux、RHEL、Fedora では
`sudo dnf remove olivares-business`、openSUSE Leap では `sudo zypper remove olivares-business` です。Olivares AI Community
と同じく、パッケージを削除しても `/var/lib/olivares`、その設定、監査台帳、鍵は残り、サービスは停止して無効化されます。それら
も消す場合は [パスを推測せずにアンインストールまたは移行する](/ja/how-to/install-from-packages/#7-パスを推測せずにアンインストールまたは移行する)
を参照してください。rpm 系のシステム（openSUSE Leap を含む）では、変更した設定ファイルが `/etc/olivares/olivares.env.rpmsave`
として残るので、そこから設定を書き戻します。後で Debian と Ubuntu でパッケージを再インストールすると、サービスは停止したまま
で、`sudo systemctl enable --now olivares` で残したデータのまま起動します。rpm 系のシステム（openSUSE Leap を含む）では、初
回インストールと同じく、パッケージがそのデータのままサービスを有効にして起動します。

## ライセンスファイルによる方法

この方法は、Olivares AI Enterprise 契約ライセンスと、`olivares activate` のない 1.0.1<!-- release-fixed --> 以下のバージョンで導入したサーバーで
使います。ライセンスファイルをインストールし、顧客ポータルの 3 つの識別子と購入の所有者の承認でサーバーを購入に
接続してから、ビルドを切り替えます。ライセンスは、ライセンスメールに `olivares-license.key` として添付される単一の
署名済み blob です。下記のコマンドを実行するディレクトリに `olivares-license.key` としてサーバーへ保存してください。
バイナリまたは Docker の切り替え用ダウンロードトークンは顧客ポータルの **Downloads** ページに表示され（メールには
含まれません）、インストールするのはライセンスファイルだけです。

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

サーバー上で有効化された Olivares AI Business または Olivares AI Engineer のライセンスは、そのサーバーに 72 時間のリースを与えます。リースはそのマシンとそのデプロイメントに封印されます。サーバーはライセンスサービスに到達できる間、約 12 時間ごと、およびエンジンの起動時にリースを更新し（[ライセンスを更新するもの](#ライセンスを更新するもの)）、保持しているリースが終了するまでエディションを維持します。ライセンスサービスはリースを即座に終了させることがあります。このサーバーがリースを保持できなくなったために更新を拒否した場合、その更新時点でエディションは終了し、残り時間は数えられません。ライセンスは一度に 1 台のサーバーでのみ有効です。到達可能な旧サーバーから解放するとリースは即座に解放されますが、紛失キーの復旧（`connect recover`）またはポータルでの解放では、旧サーバーに残っている 72 時間リースの終了を待ってから新サーバーのリース更新が自動的に開始されます。

リースに問題がある場合、`status` と **設定 › エディション** には次のいずれかの文が表示されます。`status` は `renewal` フィールドにもその状態を示します。

- `license renewal failed: N hours left; connect this server to renew`（状態 `failing`）。更新に失敗しました。表示された時間だけリースは継続します。
- `license renewal refused by the license service: <reason>; N hours left`（状態 `refused`）。ライセンスサービスが応答し、更新を拒否しました。理由は `this server is no longer the one this license is activated on`、`the license no longer covers this server`、`another server holds the lease of this license` のいずれかです。`; N hours left` はリースが継続している間だけ末尾に付きます。リースを終了させた拒否では時間は表示されません。この一覧にない理由による拒否では理由は表示されず、`license renewal refused by the license service`（リース継続中は `; N hours left` 付き）になります。`another server holds the lease of this license` による拒否は実行中のリースを終了させません。それ以外の拒否は即座に終了させることがあります。
- `license not renewed: connect this server to renew`（状態 `not_renewed`）。更新されないままリースが終了しました。

リースが動作していない間、有料ページとルートはリクエストを拒否します。ライセンスサービスが更新を拒否した場合は `license_renewal_refused`、それ以外は `license_not_renewed` を返し、更新が成功するまで拒否し続けます。

`status` はまた、次の有料期間がこのサーバーにどう届くかを `renewed_by` フィールドと `renewal_note` の文で示します。**設定 › エディション** にも **Renewal** として同じ内容が表示されます。

- `service`: このサーバー自身がライセンスサービスでライセンスを更新します。更新されたサブスクリプションは新しいファイルも再インストールも再起動もなしに反映されるため、作業は不要です。
- `file`: このサーバー上では何もライセンスを更新しません。ライセンスサービスに接続していないか、データディレクトリ外の override からライセンスが渡されています。インストール済みファイルは **Expires** の日付で終了し、新しい期間ごとに更新メールで届く新しいライセンスファイルが必要です。その日付より前にインストールしてください。30 日前からはすべての管理者に通知が表示されます。

## 3 · Community → Business、インプレース

アクティベーションキーがある場合は、[キーで有効化します](#キーで有効化する)。`olivares activate` と **設定 › エディション**
がこのセクションのすべての手順を行います。以下はライセンスファイルによる方法です。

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

ライセンスファイルは、ライセンス版ビルドでのみ商用機能を有効にします。インストールをそのビルドへ移すものではありません。すべての Engineer または Business サーバーは購入に接続します（下記参照）。コンテナでは `olivares activate` が両方を行います（[Docker と Compose](#docker-と-compose) を参照）。バイナリのインストールでは、その後顧客ポータルの **Downloads** ページのダウンロードトークン（または接続経由でトークンなし）で切り替えます。deb または rpm パッケージインストールでは、この接続を使って権利付きパッケージチャネルからライセンス版パッケージを取得します。

### このサーバーを購入に接続する

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

3 つの識別子は、顧客ポータルがその購入について表示するものです。このコマンドはサーバー自身の鍵を作成し、ライセンスサービスにその紐づけを依頼し、承認用 URL と鍵のフィンガープリントを表示します。購入の所有者が、顧客ポータルにサインインしている任意のブラウザーでその URL を開き、同じフィンガープリントが表示されていることを確認して承認します。その後、同じコマンドをもう一度実行すると、紐づけが完了します。`olivares license connect status` で紐づけを確認できます。アクティベーションにはサーバーからライセンスサービス（`https://licenses.olivares.ai`。初回実行時に `--endpoint` で別のオリジンを指定でき、データディレクトリがそれを保持します）への経路が必要です。アクティベーション後、セルフサービスの Engineer または Business サーバーは到達可能な間、約 12 時間ごと、およびエンジンの起動時に 72 時間のリースを更新し、`olivares upgrade`、`apt-refresh`、`dnf-refresh` も実行時にサービスへ通信します。Olivares AI への外向き通信を行わずに運用できるのは、Olivares AI Community またはオフラインの Olivares AI Enterprise 契約ライセンスです。

ライセンスをインストールすると、商用バイナリをダウンロードできます。
再インストールは不要で、データも移動しません。

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

エンジンがアーカイブから `/usr/bin/olivares` にインストールされていて（シングルノードガイドの配置先）、そのファイルを所有するパッケージがない場合、ファイルを明示してトークンを保持したまま実行し、サービスを再起動します。

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Olivares AI Business ライセンスの場合は `--edition business` を使用してください。

`olivares license install` と `olivares license status` は、このインストールの導入方法に合わせた正確なコマンドを表示します。バイナリまたは Docker インストールでは、コンソールの **設定 › エディション** ビューが同じ手順をお使いのライセンス名に沿った 1 つのボタン（**Olivares AI Engineer に切り替える** または **Olivares AI Business に切り替える**、両エディションは同じライセンス版ビルドです）として表示します。エンジンがビルドをダウンロードして検証し、その場で置き換えて、そのビルドで再起動します。deb または rpm パッケージインストールでは、下のコマンドでパッケージチャネルから切り替えます。ダウンロードトークンは顧客ポータルの **Downloads** ページ ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)) に表示されます（ライセンスのメールには含まれません）。上のように名前で渡すと、プロセス一覧に出ません。接続済みのインストール (`olivares license connect start`) にはトークンは不要です。`--enterprise` は同じルートの旧来の書き方です。コンソールのボタンには、エンジン自身の環境にあるトークンかこの接続のどちらかが必要です。どちらもない場合、ビューにはボタンの代わりにコマンドが表示されます。以降のリリースも同じ方法で `olivares upgrade` またはコンソールの **運用 → 更新**（`/updates`）から適用できます。

:::caution[パッケージインストール]
deb、rpm、openSUSE、Alpine (apk)、Arch Linux パッケージでインストールした場合、このコマンドは `--target` の有無にかかわらず拒否され、何かをダウンロードする前に終了コード 2 で終わります。次のパッケージ更新で、置き換えたファイルの上に Community ビルドが戻されるためです。パッケージインストールでは、エディションの切り替えはパッケージの切り替えです。Debian、Ubuntu、AlmaLinux 10、openSUSE Leap 16 で推奨する方法は 1 つのコマンド `sudo olivares activate` です。アクティベーションキーを尋ね、このサーバーを紐付け、実行中のエンジンと同じかそれより新しいバージョンの `olivares-business` をインストールします。古いバージョンは決してインストールしません。チャネルにそのバージョンがまだない場合は何も変更せず、その旨を表示します。リリースが公開されたら `sudo olivares activate` をもう一度実行するか（保存済みのアクティベーションから切り替えを完了し、キーは不要です）、ライセンス更新時のサーバーによる再試行を待ってください。リポジトリに到達できない、パッケージマネージャーが使用中など、ほかの理由で止まった切り替えも同じコマンドで完了します。

ライセンスファイルで手動で切り替える場合、deb または rpm のインストールでは、上記の接続が完了した後、権利付きパッケージチャネルからライセンス版パッケージを取得します。

1. チャネルのリポジトリファイルが指す場所に、パッケージリポジトリの公開鍵を置きます。packages.olivares.ai の鍵で、フィンガープリントは `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` です（ファイルに `gpg --show-keys` を実行すると表示されます）。Debian と Ubuntu では:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   AlmaLinux、Rocky Linux、RHEL、Fedora では、packages.olivares.ai のリポジトリから設定したホストにはこのファイルがすでにあります。ない場合は:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. root で、ライセンスサービスにチャネルのダウンロード資格情報を要求し、リポジトリを書き込みます。Debian と Ubuntu では `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares`、AlmaLinux、Rocky Linux、RHEL、Fedora では `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` を使います。資格情報の有効期間は 24 時間です。後のパッケージ更新の前にもう一度実行してください。接続していない場合は `not_bound` で終わります。
3. **このホストが PostgreSQL にデータを保存している場合**は、切り替えの前に `pg_dump` がインストールされ、`/etc/olivares/olivares.env` の `OLIVARES_EXTRA_ARGS` に `--admin-dsn=file:<path>` が設定されていることを確認してください。`olivares-business` の初回起動が移行前のスナップショットを取得できるようにするためです（[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/) を参照）。コンソールまたは `sudo olivares edition-switch` による切り替えは、パッケージマネージャを呼び出す前にこれを確認し、どちらかが欠けていれば明確に拒否します。`olivares`（Community）はインストール、設定、稼働したままです。これらがないままパッケージマネージャを手動で実行すると、`olivares-business` はインストールされ、PostgreSQL は変更も移行もされず、`olivares` は停止したままになり、`sudo systemctl start olivares` の前に追加すべきものを示すメッセージが表示されます。
4. 実行中のエンジンと同じかそれより新しいバージョンのライセンス版パッケージをインストールします。古いバージョンは決してインストールしません（`olivares` を置き換えます）。Debian と Ubuntu では:

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   AlmaLinux、Rocky Linux、RHEL、Fedora では（2 つ目のコマンドは入れ替え後にサービスを起動し、再起動後も有効に保ちます）:

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   実行中の `olivares` と同じバージョンの `olivares-business` がチャネルにまだない場合、何も変更されません。apt は上の行を表示し、dnf は `No match for argument: olivares-business >=` とそのバージョンを表示して停止します。そのリリースが公開されてから手順をやり直してください。1 つのビルドが Engineer と Business の両方のライセンスに対応します。データディレクトリと設定は保持されます。パッケージ切り替え後の初回起動はストアの移行のため数分かかることがあります。サービスを再起動せず、起動完了までお待ちください。
5. 切り替え後に通常の OS 更新を正常に保ちます。`apt-refresh` または `dnf-refresh` が書き込む資格情報は 24 時間で期限切れになるため、チャネル設定ファイルを残すと翌日以降 `apt-get update`、`unattended-upgrades`、`dnf upgrade` が HTTP `401` を返します。`olivares-business` のインストール後に削除してください。この手順はこの方法でのみ行います。`olivares activate` または **設定 › エディション** の後は、サーバーがライセンスとともに更新するチャネルファイルを残してください。

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   AlmaLinux、Rocky Linux、RHEL、Fedora の場合:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   この方法で後から有料パッケージを更新するには、チャネルを再度書き込み、更新をインストールしてから、チャネル
   ファイルを再び削除します。Debian と Ubuntu の場合:

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   AlmaLinux、Rocky Linux、RHEL、Fedora の場合:

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   アップグレードは、稼働していたサービスを移行前スナップショットの後に新しいバージョンで再起動します。

Windows WSL 2 では、まず Windows PowerShell からアクティベーションを行い（`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`、`wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`、続いて `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`）、その後同じ PowerShell からパッケージを切り替えてください。1 つ目のコマンドは Windows の `curl.exe` で鍵を取得するため Linux 環境に何も必要とせず、Linux 環境内で SHA-256 を検証してから配置します。2 つ目は `apt-refresh` を実行してエンジンと同じかそれより新しいバージョンの `olivares-business` をインストールし（チャネルに古いバージョンしかない場合は何も変更せず、その旨を表示します）、3 つ目は 24時間チャネルファイルを削除します。`--exec` は各コマンドをそのまま Linux 環境に渡すため、失敗した手順は 0 以外の `$LASTEXITCODE` を残します。

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

openSUSE Leap 16 では `sudo olivares activate` が切り替えです。zypper で `olivares-business` をインストールします。

Alpine (apk) と Arch Linux にはライセンス版のパッケージがありません。そこではライセンス版ビルドを、どのパッケージも所有しないパスにバイナリアーカイブから置いて実行します。`olivares` パッケージを削除し、上のバイナリインストールの説明どおりにアーカイブをインストールしてください。

Olivares AI Server 1.0.0<!-- release-fixed --> のエディション切り替えは当社が対応します。上記のサーバー接続後、注文番号を添えて `enterprise@olivares.ai` までご連絡ください。
:::

:::caution[1.0.2<!-- release-fixed --> より前に `--target` で切り替えたパッケージインストール]
1.0.2<!-- release-fixed --> より前、このガイドはパッケージインストールを `olivares upgrade --edition … --target /usr/bin/olivares` で切り替えていました。この方法ではライセンス版ビルドが Community パッケージ `olivares` のファイル上に置かれ、次のパッケージ更新（`unattended-upgrades`、`apt-get upgrade`、`dnf upgrade`、`zypper update`）で Community ビルドに戻ります。root で次の 1 つのコマンドを実行すると、その状態から抜け出せます。

```sh
sudo olivares activate
```

パッケージマネージャーで `olivares-business` をインストールし、`olivares` を置き換えます。以後、パッケージ更新でもライセンス版ビルドが保たれます。このサーバーがまだキーでアクティベートされていなければ、アクティベーションキーを尋ねます。このページの以前の版に従って `olivares` パッケージを保留またはロックしている場合は、先に解除してください。Debian と Ubuntu では `sudo apt-mark unhold olivares`、AlmaLinux 10 では `sudo dnf versionlock delete olivares` です。

`olivares activate` は 1.0.2<!-- release-fixed --> から使えます。このサーバーが `unknown command "activate"` と答える場合は、まだ以前のライセンス版ビルドが動いています。先にシステムの通常の更新で `olivares` パッケージを更新し（Debian と Ubuntu では `sudo apt-get update && sudo apt-get install olivares`、AlmaLinux 10 と Fedora では `sudo dnf upgrade olivares`、openSUSE では `sudo zypper update olivares`）、そのあと `sudo olivares activate` を実行してください。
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

サービスを再起動します。

### Business モジュールを有効にする

Olivares AI Business ライセンスで初めて起動したとき、エンジンは、ライセンスに含まれ入力なしで安全に動くモジュールを
すべて有効にします。`olivares enterprise status` はそれらを `active`、プリセット `licensed-defaults` として表示します。
さらに有効にするには（`starter`、`regulated`、または `full`）、先に CLI でサーバーにサインインしてください
（`olivares login`）。コマンドはエンジンに問い合わせます。

```sh
olivares enterprise enable <preset>
```

コマンドとプリセット名は、商用バイナリが受け付けるものです。プリセットはエディションではなく、Olivares AI Business の 4 つの機能ファミリーとは 1 対 1 では対応しません。
有効化は管理され、監査されます。最初に diff を表示し、シークレットやレビューが必要な
モジュールは半端に有効化せず、準備状態に置きます。`olivares enterprise status` は有効な
ものを報告します。サインインせずにエンジンのホストで実行する場合は、ライセンスのコマンドと同じくサービスの
データディレクトリを指定します。deb または rpm のインストールでは
`sudo olivares enterprise status --data-dir /var/lib/olivares` です。これらのコマンドは**商用バイナリにのみ存在します**。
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

公開イメージ `docker.io/olivaresai/olivares` は Olivares AI Community です。このイメージはそのまま使います。実行中のコンテナで 1 つのコマンドを実行するとライセンスが有効になり、以後コンテナは同じバージョンのライセンス版ビルドを実行します。

```sh
docker exec -it olivares olivares activate
```

`olivares` は、インストールガイドの `docker run` ブロックとリポジトリの Compose ファイルがコンテナに付ける名前です。コンテナ名が異なる場合は、その名前または `docker ps` が表示する ID を使用してください。コンテナ内で `olivares license status` を実行すると、このコマンドがコンテナ自身の ID 付きで表示されます。コマンドは Compose と `docker run` で同じで、どのフォルダーからでも実行できます。求められたら、ライセンスメールのアクティベーションキーを貼り付けてください。キーは表示されず、保存もされません。

このコマンドは次の手順を実行します。

1. ライセンスサービスでキーを有効化し、ライセンスをデータボリュームに書き込みます。
2. イメージと同じバージョンのライセンス版ビルドをダウンロードし、イメージが持つ鍵で署名を検証して、データボリュームの `ota/` に保存します。
3. コンテナ内のサーバーをライセンス版ビルドで再起動します。コンテナの ID、データ、設定はそのまま残ります。

その後、**Settings › Edition** にエディションと **Active on this server** が表示されます。サーバーは実行中、12 時間ごとにライセンスサービスでライセンスを更新します（リースの有効期間は 72 時間です）。

ライセンス版ビルドは、再起動、再作成、新しいイメージ（Compose の `pull` と `up -d`、または同じボリュームでの新しい `docker run`）の後も維持されます。起動のたびに、イメージはボリューム内のライセンス版ビルドを再検証して起動します。イメージの方が新しい場合、サーバーはまず新しいバージョンのライセンス版ビルドをダウンロードします。ダウンロードできない場合（ネットワークがない、またはそのライセンス版ビルドがまだ公開されていない場合）は、すでに持っている旧バージョンのライセンス版ビルドを起動し、ログと **Settings › Edition** にその旨が表示されます。新しいバージョンが利用可能になると、サーバーは自動でそれに切り替えます。有効なライセンスを持つコンテナが Olivares AI Community として起動することはありません。

プロンプトなしで有効化するには（新しいデプロイの初回起動時など）、`OLIVARES_ACTIVATION_KEY_FILE` に、アクティベーションキーを含むコンテナ内のファイル（Compose のシークレットなど）を設定します。データボリュームにアクティベーションがない状態で起動すると、サーバーはそのキーで有効化してから処理を開始します。以後の起動ではこのファイルは使用されません。

有効化が拒否された場合は何も変更されません。データボリュームと実行中のサーバーはそのまま残り、コマンドが理由を表示します。

- **キーが認識されませんでした。** ライセンスメールまたはカスタマーポータルでキーを確認してください。
- **ライセンスは別のサーバーで有効です。** 別のサーバーで `olivares deactivate` を実行するか、ここで `olivares activate --transfer` を実行してください（30 日間で最大 3 回）。
- **ライセンスサービスに接続できませんでした。** コンテナには `https://licenses.olivares.ai` への経路が必要です。経路ができたらコマンドを再実行してください。
- **このバージョンのライセンス版ビルドは利用できません。** ライセンスサービスには、イメージのバージョンのライセンス版ビルドがまだありません。後でコマンドを再実行するか、最新リリースのイメージを使用してください。
- **データボリュームでファイルを実行できません。** ボリュームが `noexec` でマウントされています。名前付きボリュームでは実行できます。`noexec` なしでボリュームをマウントし直してください。

このサーバーのライセンスを解放するには、`docker exec -it olivares olivares deactivate` を実行します。サーバーは Olivares AI Community の機能を提供し、データは引き続き読み取れます。イメージ自身のビルドを再び実行するには、データボリュームから `ota/` を削除してコンテナを再起動してください。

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

### 組織が保存した制限は維持されます

組織がライセンスの下で保存した制限は、そのライセンスが削除された場合、期限切れになった場合、
またはライセンスのないサーバーにバックアップを復元した場合にも維持されます。

- **Olivares AI Engineer で付与したフォルダー**には、その権限を通じてのみアクセスできます。
  権限のない人は一覧表示も閲覧も書き込みもできません。
- **Olivares AI Business で割り当てたプロバイダー**には、割り当てられた人だけがアクセスできます。
  それ以外の人はセッションを開始することも閲覧することもできません。

管理者は保存済みの権限を削除できますが、これは元に戻せません。ライセンスを再インストールするまで、その権限を再び付与することはできません。
ライセンスなしでは権限や割り当てを追加・変更できないため、組織の管理者には 2 つの方法があります。
ライセンスを再インストールするか、制限を解除します。コンソールはフォルダーとプロバイダーの一覧で
これを案内します。コマンドラインでは次のとおりです。

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` は解除によって何が誰に開かれるかを正確に一覧表示します。`--yes` なしの `lift` は同じ一覧を
表示し、何も変更しません。解除できるのは組織の管理者またはオーナーだけで、監査ログに誰が行ったかが
記録されます。解除後、各フォルダーには再びロールに応じてアクセスでき、組織のプロバイダーには
Olivares AI Business がない場合と同じくアクセスできます。エディションのライセンスをインストールすると
制限が元に戻ります。そのライセンスが有効な間は解除は拒否され、制限は権限ごとに変更します。

## このページに*含まれない*内容

- **ライセンスの発行**（`license keygen` / `sign`）は、同じコマンドのベンダー側の
  操作です。顧客には必要ありません。
- **各プランの内容**は料金ページにあり、ここでは扱いません。
- **このモデルの仕組み** — サブスクリプションがスイッチではなくアーティファクトへの
  アクセスである理由 — は[オープンコアとライセンス](/ja/explanation/open-core-and-licensing/)で
  説明しています。
