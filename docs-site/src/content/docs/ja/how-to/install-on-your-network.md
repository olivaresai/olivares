---
title: "ネットワーク上に Olivares AI をインストールする"
description: >-
  ネットワーク内の 1 台のマシンに Olivares AI をインストールし、2 台目のマシンから
  https://<name>:8443 でブラウザーの警告なしに開き、サーバー自身の認証局を信頼して、
  最初の管理者を作成します。
---

このページは、サーバーをインストールする IT 担当者向けです。すべてのエディションに当てはまります。
手順が終わると、ネットワーク内の人々が自分のコンピューターからサーバーを開け、最初の管理者が存在する状態になります。

必要なものは、常時稼働する 1 台のマシン（サーバー）、ブラウザーのある 2 台目のマシン、2 台目のマシンが
サーバーに到達するための名前、そして 2 台目のマシンに証明書をインストールする権限です。サーバーの TCP
ポート 8443 に、2 台目のマシンから接続できる必要があります。パッケージはホストのファイアウォールに何も開けません（ステップ 2）。

## 1. 利用者が入力する名前を決める

ブラウザーは、証明書に含まれている名前に対してのみ、サーバーの証明書を受け入れます。アドレスを宣言していない場合、
証明書にはマシンの `localhost`、ホスト名、ホスト名にドットがないときの `<ホスト名>.local`、
およびマシンのすべての LAN アドレスが含まれます。アドレスを宣言した場合は、`localhost`、ループバックアドレス、
そしてその 1 つの名前または IP アドレスだけが含まれます。

利用者がホスト名または IP アドレスを入力するなら、何も設定しなくてかまいませんが、1 つ例外があります。**設定**の**証明書**で会社の証明書をアップロードする（ステップ 3）には、先にサーバーのアドレスを宣言しておく必要があり、宣言するまでコンソールは「The certificate has no server address to name yet」と表示してアップロードを拒否します。以下のようにアドレスを宣言するか、アップロードの前に**設定**の**サーバーのアドレス**で保存してください。別の名前、たとえば `ai.example.lan`
を入力するなら、最初の起動の前に `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` で宣言します。パッケージの場合は、
この行を `/etc/olivares/olivares.env` に書きます。コンテナの場合は `-e` で渡します。コンテナでは公開されたアドレスを持つ
インターフェースがないため、証明書はこの設定からのみ名前を取得します。この名前は、2 台目のマシンからサーバーに名前解決できなければ
なりません。パスキーには、IP アドレスではなく、ドットを含む名前が必要です。

サーバーの名前は、後から**設定**の**サーバーのアドレス**でも付けられます。コンソールはまず「Save and restart?」と確認します。保存すると、開いているセッションが切れ、サーバーが再起動します。サーバーの認証局が新しい名前を
カバーしていない場合、サーバーは新しい認証局を作成し、すべてのデバイスがあらためてそれを信頼する必要があります。そのため、名前は今決めてください。

## 2. サーバーにインストールする

署名付きパッケージリポジトリ（`https://packages.olivares.ai`、OpenPGP フィンガープリント
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）からインストールします。

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。

その他のシステムについては、[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md)を参照してください。稼働中の systemd ホストへの新規の `.deb` または `.rpm` のインストールは、サービスを自分で起動し、開くアドレス、サーバーの認証局の SHA-256、そして次のコマンドを表示します。それ以外のパッケージは何も起動せず、起動コマンドを表示します。サービスはすべてのインターフェースで待ち受けます。コンソールと API はポート 8443、コレクターが使う gRPC リスナーはポート 8444 です。ブラウザーに必要なのは 8443 だけです。

パッケージを入れたホストで、サービスが動いていることを確認し（`systemctl status olivares`。パッケージが起動していなければ `sudo systemctl enable --now olivares`）、1 回限りのセットアップトークンを端末で root として発行します（root 以外のアカウントも読めるジャーナルには、決して表示されません）。

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) のコンテナでは、同じパネルを
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` で読みます。

パネルには、コンソールのアドレス、1 回限りのセットアップトークン、サーバー自身の認証局の SHA-256 と SHA-1
フィンガープリントが表示されます。ステップ 3 のためにパネルを保管してください。トークンは 1 回だけ表示され、
サーバーにはそのハッシュだけが保存されます。

サーバーで firewalld または ufw が動いている場合は、ほかのマシン向けにポートを開けます。firewalld では、`.deb` と `.rpm` が `olivares` というサービスを同梱します: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`。ufw では、`.deb` がプロファイルを同梱します: `sudo ufw allow 'Olivares AI'`。ファイアウォールがどちらのポートも許可していない場合、インストールメッセージが対応するコマンドを表示し、`sudo olivares doctor` も警告します（チェック `host-firewall`）。

## 3. 2 台目のマシンからサーバーの認証局を信頼する

サーバーは最初の起動時に、`Olivares AI local CA` という名前の自身の認証局を作成し、それで自身の証明書に署名します。
2 台目のマシンはこの認証局を知らないため、ブラウザーが警告を表示します。警告を無視して進まないでください。代わりに、
認証局のファイルをダウンロードします。このファイルは公開されており、サインインは不要です。

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

`--insecure` が許容されるのは、次のコマンドでファイルを確認するからです。

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

結果は、パネルの SHA-256 の行と一致しなければなりません。Windows はファイルを開くと SHA-1 フィンガープリントのみを表示するため、
パネルの SHA-1 の行と比べてください。値が異なる場合は、そこで中止します。その後、ファイルを信頼する認証局としてインストールします。

| システム | コマンド |
| --- | --- |
| Windows（管理者ターミナル） | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian、Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora、AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Linux の Chrome、Chromium（各ユーザーとして。パッケージ libnss3-tools または nss-tools） | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox は独自の認証局の一覧を持っています。**設定**、「プライバシーとセキュリティ」の「接続とソフトウェアのセキュリティ」で
「詳細設定」を開き、「証明書を管理」、「認証局」、「インポート」の順に選んでファイルを読み込みます。インポートのダイアログには
フィンガープリントが表示されないため、「表示」を押して証明書の SHA-256 フィンガープリントを確認・照合し、そのページを閉じてから
「この認証局を信頼してウェブサイトを識別する」にチェックを入れます。コンソールの `/trust`
ページには、Android と iPhone を含む各システムの手順が載っています。企業は、グループポリシーやデバイス管理プロファイルを使って、
同じファイルをすべてのコンピューターにインストールできます。ブラウザーをいったん閉じて、開き直してください。

提供した証明書（`--tls-cert` と `--tls-key`、または**設定**の**証明書**でのアップロード）の認証局を、すでにデバイスが信頼している場合、
サーバー自身の認証局はなく、`/trust` にはインストールするものがないと表示されます。このステップは省略してください。アップロードには、先にサーバーのアドレスを保存しておく（ステップ 1）ことと、管理操作の追加チェックを有効にしておくことが必要です。チェーンは認証局に到達しなければならないため、中間証明書を追加し、会社のルート証明書が公開のものでなければそれも追加してください。

## 4. 最初の管理者を作成する

2 台目のマシンから `https://<name>:8443` を開きます。ブラウザーの警告は表示されません。セットアップトークン、
メールアドレス、8 文字以上のパスワードを入力します。最初の管理者が最初の組織のオーナーになります。コンソールは管理者をサインインさせます。
続いて「アドレスを安全にする」というステップで、証明書のダウンロードが再び提示され、単純な名前または IP アドレスの場合は、サーバーに名前を付けるためのリンクも表示されます。
「続行」を選ぶと**セッション**が開きます。

トークンをなくし、まだ管理者がいない場合は、データディレクトリ（パッケージでは `/var/lib/olivares`）の `setup.token`
を削除してサーバーを再起動します。サーバーは新しいトークンを表示します。トークンで開けるのは最初のセットアップだけです。

## 5. 名前またはトンネルでパスキーを使う

パスキーには名前と有効で信頼された証明書が必要です。IP アドレスでは使えません。
手順 1 の名前でコンソールを開き、手順 3 に従って認証局を信頼してください。
管理者の追加認証でパスキーを要求する場合があります。その場合と、アカウントに
パスキーがある場合は、Business の管理シェルもパスキーを要求します。それ以外の場合は、
パスワードと認証アプリのコードで管理シェルを開けます。IP アドレスでも使えます。
どちらの場合も、代わりに PIV カードを使えます。

SSH トンネルが使えるのは、コンソールのアドレスが宣言されておらず、
`OLIVARES_WEBAUTHN_RPID` と `OLIVARES_WEBAUTHN_ORIGINS` も未設定の場合だけです。
自分のコンピューターで次を実行し続けます。最後のポートはサーバーのポートに、
コンテナーの場合はホストの公開ポートに置き換えてください。

```sh
ssh -L 8443:127.0.0.1:8443 <you>@<server>
```

`https://localhost:8443` を開きます。サーバーの証明書には常に `localhost` が含まれます。
トンネル経由で認証局を取得します。
`curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`。
手順 3 と同様に検証してインストールし、証明書の警告なしでコンソールを開きます。
サインイン設定でパスキーを登録してください。`localhost` で登録したものはそこで、
サーバー名で登録したものはその名前でのみ使えます。

明示的な WebAuthn 設定が優先されます。`OLIVARES_WEBAUTHN_ORIGINS` のオリジンを
有効で信頼された証明書で使ってください。トンネルを使うには両設定を解除して再起動します。
これらの設定がなければ、宣言したアドレス（`OLIVARES_PUBLIC_URL`、`--public-url`、
設定のサーバーアドレス）にパスキーが固定されます。トンネルではなくその名前を使います。
IP を宣言するとパスキーはどこでも使えません。名前を宣言するか、アドレスを解除して
トンネルを使ってください。

`sslip.io` や `nip.io` は使わないでください。こうした公開 DNS サービスはサーバーの
アドレスを公開リゾルバーに送ります。自分のネットワークの名前かトンネルを使ってください。

## 6. ACME で公開証明書を取得させる

サーバーの名前が公開 DNS ゾーンにある場合、サーバーは ACME 認証局（別の認証局を
指定しない限り Let's Encrypt）から証明書を取得し、有効期限の 30 日前に更新できます。
名前の証明には DNS プロバイダーが公開する TXT レコードを使うため、サーバーに公開
ポートは不要です。**設定**、**サーバーのアドレス**、**証明書** で DNS プロバイダーを選び、
求められる項目を入力します。ターミナルでは `olivares certificate acme show` が
プロバイダーとその項目を一覧し、`olivares certificate acme set` が保存します。
認証情報は封印されたストアに保管され、二度と表示されません。変更には管理者向けの
追加確認が必要です。

各ノードはプロバイダーの認証情報を個別に持つため、同じデータベースを共有する二台の
サーバーが互いの認証情報を読んだり消したりすることはありません。デプロイ全体で一つの
Cloudflare トークンを保存していた場合、そのトークンは残ります。自分の認証情報を持たない
ノードは引き続きそれを読み、あるノードの設定を削除してもトークンは消えません。
`olivares certificate acme show` はそのトークンの名前、保存日時、それを読むと
分かっているノードを示します。`olivares certificate acme set` で各ノードに個別の
認証情報を設定してください。個別の認証情報を保存したノードは、共有トークンを二度と
読みません。その後 `olivares certificate acme retire-legacy-token` がまだ読んでいる
ノードを一覧し、同じコマンドに `--yes` を付けると全ノードから削除します。この廃止は
監査ログに記録されます。オフラインだったノードは一覧に出ないことがあるため、先に
すべてのノードを移行してください。

## 次に読むもの

- [最初の 1 時間](/ja/how-to/first-hour/)：ツールにサインインし、フォルダーでセッションを始め、操作を承認し、停止して再開します。
- [サーバー（システム管理者向け）](/ja/explanation/the-server-for-the-sysadmin/)：サーバーが保持するもの、サーバーに到達できる人、バックアップと更新。
- [バックアップと復元](/ja/how-to/backup-and-restore/)。
