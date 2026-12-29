---
title: クイックスタート
description: >-
  2 つのコマンドで Olivares AI を Linux サーバーにインストールし、手元のコンピューターから開いて、Claude Code などの AI ツールで最初のセッションを始めます。
---

`sudo` を使える Linux サーバーと、ブラウザーのあるコンピューターが必要です。

## 1. サーバーにインストールする

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

1 つ目のコマンドは署名付きパッケージをインストールし、サービスを起動します。2 つ目は 1 回限りのセットアップトークンを表示します。

Docker、Windows、macOS、構築済みのサーバーイメージについては、[その他のインストール方法](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md)を参照してください。会社全体で使う場合は、[自分のネットワークにインストールする](/ja/how-to/install-on-your-network/)を参照してください。

**root なしで試すには**、代わりに次のコマンドを実行し、ターミナルを開いたままにします。

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` がアドレスとトークンを表示します。Ubuntu 24.04 以降では、インストーラーが代わりに署名済みパッケージを提案し、`sudo` を実行する前に確認します。

## 2. 手元のコンピューターから開く

1. `https://<server>:8443` を開きます。サーバーが自分で証明書に署名しているため、ブラウザーが警告を表示します。`https://<server>:8443/trust` のページに、一度だけ信頼する手順があります。
2. トークンを貼り付け、メールアドレスとパスワードを入力します。これであなたが管理者です。
<!-- olv-act: first-admin -->

## 3. ツールにサインインする

**AI ツール** を開き、使いたいツールをインストールして、自分のアカウントでサインインします。API キーやローカルモデルを使うには **プロバイダー** を選びます。[プロバイダーを追加する](/ja/how-to/add-a-provider/)を参照してください。

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="Claude Code にサインインするダイアログ：ボタンでサインインページを開き、そのページに表示されたコードを欄に入力します。">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="Claude Code にサインインするダイアログ：ボタンでサインインページを開き、そのページに表示されたコードを欄に入力します。">

## 4. セッションを始める

1. **セッション** を開き、**新規セッション** を選びます。
2. ツールと、サーバー上のフォルダーを選びます。
3. **開始** を押し、してほしいことを書きます。

エージェントはサーバーで動くので、ブラウザーを閉じて後で戻ることができます。セッションの **ターミナルを開く** で同じフォルダーのターミナルが開き、**変更** に差分が表示されます。

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="セッション：会話、実行したコマンドと変更、変更されたファイル。">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="セッション：会話、実行したコマンドと変更、変更されたファイル。">

## うまくいかないとき

- **ページが開かない:** サーバーのファイアウォールで TCP ポート 8443 を開きます。
- **`this server cannot confine sessions`:** サーバーが Mac であるか、その Linux が隔離を許可していません。Mac や Windows では [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop) で動かします。
- **それ以外:** サーバーで `olivares doctor` を実行し、どこで止まったかを [Discussions](https://github.com/olivaresai/olivares/discussions) で知らせてください。

## 次に読む

- [チームのためにインストールする](/ja/how-to/install-on-your-network/): 名前、証明書、最初のメンバー。
- 実行内容の[署名付き記録を確認する](/ja/tutorials/zero-to-graph/)。
- [バックアップとリストア](/ja/how-to/backup-and-restore/)。
- [各ツールでできること](/ja/reference/supported-tools/)と[制限](/ja/start/honesty-and-limits/)。
