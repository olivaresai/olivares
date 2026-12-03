---
title: LAN の外からコンソールにアクセスする
description: コンソールのローカル公開状況を確認し、プライベートな tailnet または名前付きトンネルでリモートアクセスを行います。
---

システム管理者として、**設定 → サインインとセキュリティ → コンソールへのアクセス**を開きます。
カードには、HTTP/HTTPS と gRPC のリスナー、ローカルアドレス、トランスポート、公開 URL、管理操作の
追加認証のポリシーが表示されます。`olivares doctor` は、保存された起動レコードから
`console-exposure` チェックを追加します。このローカルエンジン向けに CLI のログイン情報が保存されて
いれば、現在のポリシーも読み取ります。保存されていない場合、ポリシーは `not read` と報告されます。
認証付きの API は `GET /v1/console/exposure` です。

**外部からの到達性は検証されません。** リスナーや宣言された URL があっても、ネットワークの外にある
スマートフォンからサービスに届くとは限りません。報告されたリスナーアドレスを、ホストの現在の
ソケットと比較してください。

```sh
ss -ltn
```

管理された公開 URL を保存する前に、**管理操作の追加認証**で
認証コードまたはパスキーを有効にしてください。ポリシー `none` は拒否されます。管理された公開
アクセスが記録されている間は、追加認証を `none` に下げることはできません。最初の起動と、保護された
セットアップの流れは、引き続き動作します。

パスキーを登録する前に、最終的な HTTPS ホスト名を決めてください。パスキーは Relying Party のホスト名に
紐づくため、そのホスト名が変わると使えなくなることがあります。新しいアドレスを設定している間は、
管理操作の追加認証に認証コードを使い、最終的なアドレスからパスキーを登録してください。

## tailnet によるプライベートアクセス

1. サーバーとスマートフォンに Tailscale クライアントをインストールし、ご自身の tailnet アカウントで
   サインインします。
2. [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve) を設定して、エンジンの
   ローカルリスナーにプロキシします。信頼できる HTTPS オリジンを使い、その証明書を検証してください。
   Serve の HTTPS ホスト名が、スマートフォンで開くアドレスです。Serve は tailnet 内に限定され、
   Funnel はサービスを公開します。
3. `tailscale serve status` でルートを確認します。Olivares AI にそのアドレスを通知させたい場合は、
   HTTPS アドレスを**コンソールへのアクセス → 公開 URL**に保存します。保存するとアドレスが記録されます。
   反映するにはエンジンを再起動してください。保存しても Tailscale は設定されません。明示的な
   `--public-url` または `OLIVARES_PUBLIC_URL` は、保存されたアドレスより優先されます。
4. スマートフォンで Wi-Fi をオフにし、Tailscale を接続したままにして、そのアドレスを開きます。
   サインインしてセッションを開始し、ライブのアクティビティがストリーミングされ続けることを確認します。

ブラウザーが HTTPS 証明書を信頼している必要があります。対応するモバイルブラウザーでは、
**アプリをインストール**または**ホーム画面に追加**で、コンソールの PWA をインストールします。

## 名前付き Cloudflare Tunnel による公開アクセス

Cloudflare アカウントで、リモート管理の名前付きトンネルを作成し、エンジンの実際のローカルリスナーへ
ルーティングされる、固定の HTTPS ホスト名を設定します。そのリスナーに対するオリジン証明書の信頼は、
Cloudflare 側で設定してください。名前付きトンネルを使ってください。コンソールがライブアクティビティに
使う Server-Sent Events を、Cloudflare の
[Quick Tunnels はサポートしていません](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)。

Olivares AI Server では、コネクターを Docker Compose で実行します。サーバーのイメージには Docker と
その Compose プラグインが含まれています。Olivares AI はコンテナーのインストール、開始、監視を行いません。
次の Compose ファイルは、Olivares AI のソースにある `docs/compose/cloudflared/compose.yaml` です。

1. 保護されたホストセッションで、root 所有、モード `0700` のディレクトリ
   `/var/lib/olivares-apps/cloudflared` を作成し、次の Compose ファイルを `compose.yaml` として保存します。
2. そのセッションまたはシークレットマネージャーを通じて、トンネルトークンを
   `/var/lib/olivares-apps/cloudflared/tunnel-token` に配置します。空でない通常ファイルで、root 所有、
   モード `0600` にしてください。トークンをコマンド、環境変数、スクリーンショット、ログに含めないで
   ください。
3. 同じ保護されたホストセッションで、`/var/lib/olivares-apps/cloudflared/origin-ca.pem` を配置します。
   エンジンの既定の自己署名証明書には、エンジンの公開 `tls.crt` を使い、CA 署名の証明書には、
   発行元 CA のバンドルを使います。これも空でない通常ファイルで、root 所有、モード `0600` とし、
   シンボリックリンクにはしないでください。`tls.key` は決してコピーも公開もしないでください。
   コンテナーは、この公開の信頼バンドルを `/run/certs/origin-ca.pem` に読み取り専用でマウントします。
   トンネルルートの **Additional application settings → TLS** で、**CA Pool** をそのマウント先のパスに、
   **Origin Server Name** をエンジンの証明書にある DNS 名または IP アドレスに設定します。
   **Disable TLS certificate verification** はオフのままにします（`noTLSVerify=false`）。Cloudflare の
   [オリジン TLS のパラメーター](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/)
   を参照してください。
4. 管理操作の追加認証を有効にし、`cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`
   でコネクターを開始します。コンテナーは読み取り専用のファイル `/run/secrets/tunnel-token` から
   トークンを読みます。トークンを引数で渡すことはありません。
5. トンネルの HTTPS ホスト名を**コンソールへのアクセス → 公開 URL**に保存します。保存のレスポンスが
   求める場合は、エンジンを再起動してください。
6. スマートフォンでモバイルデータ通信からそのホスト名を開き、サインインして、PWA をインストールする前に
   ライブのセッションアクティビティを確認します。

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel は[アウトバウンド接続を確立します](https://developers.cloudflare.com/tunnel/concepts/)。
コネクターはホストのネットワークを使い、ポートを公開しません。ホストのファイアウォールは firewalld です。
開始する前と後に、そのゾーンを確認してください。

```sh
sudo firewall-cmd --list-all
```

トンネルにインバウンドルールは不要です。`sudo docker compose down` はコンテナーを停止して削除し、
トークンと公開の信頼バンドルは残します。トンネルを廃止するときは、それらを自分で削除してください。
コンテナーの状態も保存された URL も、外部のルートが動作している証拠にはなりません。

管理された公開 URL を削除するには、そのフィールドを空にして保存し、再起動します。起動時に明示した
公開 URL は、その起動オプションを変更するまで有効です。保存したアドレスを削除しても、個別に設定した
tailnet、トンネル、リバースプロキシは停止しません。そのルートも、それ自身のライフサイクルで無効化して
ください。

公開 URL を一度保存すると、そのアドレスを空にしたり置き換えたりした後も、管理操作の追加認証は必須の
ままです。稼働中のノードは、再起動まで以前のアドレスを使い続けることがあります。また、フィールドを
空にしただけでは、外部のルートが停止したことの証明にはなりません。
