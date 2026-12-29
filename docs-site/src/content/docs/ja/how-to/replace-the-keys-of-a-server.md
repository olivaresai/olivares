---
title: "サーバーの鍵を交換する"
description: >-
  誰かに読まれた、または変更された可能性のあるデータディレクトリの鍵を交換します。各鍵の役割、交換方法、利用者・デバイス・バックアップへの影響を説明します。
---

サーバーのデータディレクトリにある鍵を誰かが読んだ、または変更したと思われるときに、このページを使います。パッケージでインストールした場合、データディレクトリは `/var/lib/olivares` です。表でファイルを探し、該当する節の手順に従ってください。

新しい鍵にしても、すでに読まれた内容は取り消せません。その人がデータディレクトリ全体を読めた場合は、表のうち、このページに手順がある鍵をすべて交換してください。その後、サーバーが保存しているプロバイダーキーとシークレットを、発行元のサービスで変更してください。

## 始める前に

1. 侵入経路を閉じます。読まれたアカウント、ディスクのコピー、またはバックアップです。
2. [バックアップを取り](/ja/how-to/backup-and-restore/)、サーバーの外に保管します。
3. サーバーを停止します: `sudo systemctl stop olivares`。稼働中のサーバーが必要なのは `olivares certificate replace-authority` だけです。
4. 複数のサーバーが 1 つのデータベースを使っている場合は、すべて停止します。

`olivares keys` の各コマンドは、実行者（`--actor`）と理由（`--reason`）を尋ねます。監査記録には両方が残ります。

## 鍵の一覧

| ファイル | 役割 | 交換方法 | 変わること |
|---|---|---|---|
| `totp-seed.key` | 認証アプリの登録を保護する | [`olivares keys rotate-totp`](#認証アプリtotp-seedkey) | 再登録は不要 |
| `secret-store.key` | プロバイダーキーなどの保存済みシークレットを保護する | [`olivares keys rotate-store`](#保存済みシークレットsecret-storekey) | 再入力は不要 |
| `erasure-tombstone.key` | 消去した人の記録を保護する。バックアップの復元後、この記録が再び適用される | [`olivares keys rotate-erasure`](#消去の記録erasure-tombstonekey) | なし。記録は保持される |
| `sso-secret.key` | シングルサインオンのシークレットを保護する | [`olivares keys reset-sealer --key sso`](#シングルサインオンとイベント) | Community: なし。Business: 各クライアントシークレットを再入力する |
| `eventing-secret.key` | イベント購読のシークレットを保護する | [`olivares keys reset-sealer --key eventing`](#シングルサインオンとイベント) | Community: なし。Engineer と Business: 各購読に新しいシークレットを設定する |
| `tls.key` と `tls.key.ca` | サーバーの鍵と、サーバー自身の認証局の鍵 | [`olivares certificate replace-authority`](#サーバーの証明書tlskey-と-tlskeyca) | すべてのデバイスでサーバーを信頼し直す |
| `audit-signing.key` | 監査記録に署名する | [手順はまだありません](#監査記録audit-signingkey) | 不明 |
| `dr-recovery.key` | スケジュールされたバックアップを保護する | [手作業](#スケジュールされたバックアップdr-recoverykey) | 以前のスケジュールバックアップは古い鍵でのみ開ける |
| `sftp-host-key` | SFTP クライアントに対してサーバーを証明する | [手作業](#その他の鍵) | SFTP クライアントがホスト鍵の変更を警告する |
| `policy-signing.key` | 他のコンピューターが取得するポリシーファイルに署名する | [手作業](#その他の鍵) | 各コンピューターで新しい鍵をピン留めするまで、新しいポリシーファイルが拒否される |
| `catalog-signing.key`、`memory-portability.key` | カタログ項目とエクスポートしたメモリに署名する | [手作業](#その他の鍵) | Community: なし。Engineer と Business: 不明 |
| `communication-content-keyring.json` と `communication-cursor-keyring.json` | メッセージを保護する（Engineer と Business） | [ここには手順がありません](#その他の鍵) | 古い鍵がないと、サーバーは以前のメッセージを開けない |
| `acme-account.key` | 証明書サービス（ACME）でのサーバーのアカウント | 不明 | 不明 |

### 認証アプリ（`totp-seed.key`）

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <あなた> --reason "鍵が読まれた可能性"
sudo systemctl start olivares
```

全員が、今使っている認証アプリと回復コードでそのままサインインできます。その後、新しいバックアップを取ってください。以前のバックアップを復元すると古い鍵も戻ります。復元した後は、このコマンドをもう一度実行してください。

鍵を `OLIVARES_TOTP_SEED_KEY` で渡している場合は、`--next-key-file <パス>` を付けて実行し、表示される手順に従ってください。

### 保存済みシークレット（`secret-store.key`）

このコマンドには、サーバーを停止した状態で直前に取ったバックアップが必要です。

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <パスフレーズのファイル>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <パスフレーズのファイル> \
  --actor <あなた> --reason "鍵が読まれた可能性"
sudo systemctl start olivares
```

この例は SQLite 用です。その後、新しいバックアップを取ってください。新しい鍵が入る最初のバックアップです。

### 消去の記録（`erasure-tombstone.key`）

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <あなた> --reason "鍵が読まれた可能性"
sudo systemctl start olivares
```

人を消去したことのないサーバーにはこのファイルがなく、コマンドはその旨を表示します。この記録とその鍵は、どのバックアップにも入りません。別のホストで復元するために `erasure-tombstones.jsonl` と `erasure-tombstone.key` のコピーを保管している場合は、両方をコピーし直してください。

### シングルサインオンとイベント

これらのシークレットを古い鍵で開いて移すコマンドはありません。Olivares AI Community はこれらを保存しないため、新しい鍵が作られるだけです。Olivares AI Engineer と Business ではサーバーがシークレットを削除するので、入力し直してください。

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <あなた> --reason "鍵が読まれた可能性"
sudo systemctl start olivares
```

その後、シングルサインオンの設定ごとにクライアントシークレットを入力し直します。イベントの場合は `eventing-secret.key` を移動し、`--key eventing` を使います。その後、購読ごとに新しい署名シークレットと配信用の認証情報を設定し、イベントを受け取るプログラムにも新しいシークレットを設定してください。この手順は Engineer と Business では実行しておらず、ブラウザー通知への影響も不明です。

### サーバーの証明書（`tls.key` と `tls.key.ca`）

サーバーの稼働中に、管理者としてサインインした状態で実行します。

```sh
olivares certificate replace-authority --reason "鍵が読まれた可能性" --yes
```

サーバーは新しい認証局と新しい鍵で再起動します。各デバイスは、そのデバイスで `/trust` を開いて新しい認証局を信頼するまで、サーバーを拒否します。古い認証局の鍵は今もサーバーの名前に署名できるため、古い認証局を各デバイスから削除してください。

サーバーが会社の証明書を使っている場合は、会社の認証局に新しい鍵で新しい証明書を発行してもらい、古い証明書を失効させてください。その後 `olivares certificate upload` を実行します。[ポートと証明書を変更する](/ja/how-to/change-port-and-certificate/)を参照してください。

### 監査記録（`audit-signing.key`）

このファイルを手作業で移動したり置き換えたりしないでください。以前の記録を新しい鍵で検証できなくなり、サーバーがバックアップの作成を拒否する可能性があります。この鍵を誰かに読まれたと思われる場合は、サーバーをそのままにしてください。

鍵が封印されたファイルまたは KMS にある場合（Olivares AI Business）は、代わりに[鍵のローテーションのランブック](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md)（英語）に従ってください。

### スケジュールされたバックアップ（`dr-recovery.key`）

サーバーはこの鍵を作り直しません。新しい鍵を同じ場所に置いてください。

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

新しい鍵のコピーをサーバーの外に保管してください。古い鍵は以前のバックアップと一緒に保管します。以前のバックアップは古い鍵でしか開けません。古い鍵を読んだ人もそれらを開けるため、その人の手が届かない場所に保管してください。

### その他の鍵

`sftp-host-key`、`catalog-signing.key`、`policy-signing.key`、`memory-portability.key` は、サーバーを停止し、ファイルをサーバーの外に移して、起動し直します。サーバーが新しいファイルを作ります。SFTP クライアントは、それぞれで新しいホスト鍵を受け入れるまで変更を警告します。

`policy-signing.key` を交換すると、このサーバーからポリシーを取得する（`olivares claude-policy pull`）各コンピューターは新しいファイルを拒否します。各コンピューターで `--pin-key-fingerprint` に新しい鍵のフィンガープリントを指定してください。フィンガープリントは `olivares claude-policy publish` が表示します。

Olivares AI Engineer と Business には、メッセージ用のキーリングが 2 つあります。`communication-content-keyring.json` と `communication-cursor-keyring.json` です。このページにはその手順がありません。ファイルを移動したり、中の鍵を削除したりしないでください。サーバーは、メッセージを封印した鍵がないと、そのメッセージを開けません。2 つのファイルについては[設定リファレンス](/ja/reference/configuration/)を参照してください。
