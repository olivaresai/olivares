---
title: "Olivares AI Server アプライアンスの配備とアップグレード"
description: >-
  AlmaLinux と SELinux で強化された Olivares AI Server アプライアンスを
  プロビジョニングし、無人応答ファイルメディアの設定、SELinux Enforcing モードと
  TLS/ACME 証明書の検証、DR スナップショットを用いた安全なインプレースアップグレードを
  実施します。
---

**Olivares AI Server** は、ホストに **Olivares AI Community**（無償、AGPL-3.0）をプロビジョニングする AlmaLinux ベースのインストール可能システムイメージです。アプライアンス上で商用ライセンスを有効化すると、そのまま **Olivares AI Engineer**（セッションコックピット、アクセスマップ、ルール、スキル、ナレッジ、MCP サーバー、共有プロバイダー、セッションシークレット、ローカル可観測性）または **Olivares AI Business**（組織 SSO、部門単位の付与、フリートワークステーションガバナンス、コンプライアンスパック、監査エクスポートと保持）へアップグレードできます。エアギャップ環境でのインストールおよびオフライン更新バンドルには **Olivares AI Enterprise**（契約）が必要です。

## 1. アプライアンスイメージを検証する

同じリリースのアプライアンスイメージ（`olivares-appliance-server-amd64.iso`、`olivares-appliance-server-gnome-amd64.iso`、QCOW2、または OVA）と `SHA256SUMS-server` をダウンロードし、起動やインポートの前にチェックサムを検証します。

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

`sha256sum` が `OK` を返した場合のみ続行してください。デスクトップ版 ISO、QCOW2、OVA については[リリースの検証](/ja/how-to/verify-a-release/#server-イメージを検証する)を参照してください。

## 2. 対話式または応答ファイルメディアでプロビジョニングする

アプライアンスは対話式でも、無人設定メディアを渡す方法でもプロビジョニングできます。

- **対話式 ISO / ハイパーバイザー起動:** ベアメタル、Hyper-V（第 2 世代、UEFI、2 vCPU 以上、2 GiB RAM、12 GiB ディスク）、または VMware Workstation（UEFI、ブリッジアダプター）で `olivares-appliance-server-amd64.iso` を起動します。root パスワードを設定するか root をロックしたまま管理者アカウントを使用します。ホスト名を空にすると `olivares` になります。
- **無人 ISO（Kickstart メディア）:** Kickstart ファイル（`ks.cfg`）を収めた `OEMDRV` ボリュームを接続するか、カーネル起動行に `inst.ks=<url-or-device>` を渡して、ホスト名、ネットワーク、パーティション、初期の `/etc/olivares/olivares.env` 設定を行います。
- **仮想マシンイメージ（cloud-init シードメディア）:** QCOW2 または OVA イメージの起動時に `cidata` NoCloud シード ISO（`user-data` と `meta-data`）を接続し、初回起動前にホスト名、SSH 鍵、`/etc/olivares/olivares.env` 変数を設定します。

初回起動前に、ユーザーがホスト名ではなく DNS 名でコンソールへアクセスする場合は `/etc/olivares/olivares.env` に公開 URL を宣言します。

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

必要なファイアウォールポート（コンソールおよび API 用の `8443/tcp`、gRPC コレクターリスナー用の `8444/tcp`。Olivares AI Server イメージではファイアウォール規則により `443/tcp` も `8443/tcp` へ転送されます）を開放します。

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

アプライアンス上の root シェルからワンタイムの初回セットアップトークンを発行し、別マシンのブラウザーで `https://<address>:8443` を開いて登録します。

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. SELinux Enforcing モードとホスト閉じ込めを確認する

Olivares AI Server は `targeted` ポリシーおよび `olivares-selinux` パッケージを用いた `Enforcing` モードの AlmaLinux 上で動作します。SELinux が強制モードであり、ポリシーパッケージが導入されていることを確認します。

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` は `Enforcing` を返す必要があります。SELinux Enforcing ホストでは次の点が適用されます。

- 登録済みセッションフォルダーと NFS マウント（`olivares netfolder add`、Olivares AI Engineer）には `olivares_workspace_t` ラベル（`system_u:object_r:olivares_workspace_t:s0`）が付与されます。
- ループバック上のローカルモデルランタイムはポート `11434`（Ollama）、`1234`（LM Studio）、`8000`（vLLM）、`8080`（`llama-server`）が許可されています。別ポートを使用する場合は root で一度ラベルを付与します。

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  コマンドが行を表示した場合、そのポートにはすでにラベルがあり、何も変更されません。そのラベルが別のサービスのものなら、別のポートを使ってください。ラベルを変えると、そのサービスがポートを使えなくなるおそれがあります。

root で `olivares doctor` を実行し、SELinux、Landlock セッション閉じ込め、シークレットストア鍵、ファイアウォール設定を確認します。

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. TLS と ACME DNS-01 を設定する

初回起動時、サーバーは `/var/lib/olivares` 内に独自の認証局（`Olivares AI local CA`）を生成し、ネットワーク上のブラウザーが信頼できるよう `/v1/server/ca.crt` と `/trust` を提供します。

ローカル CA を企業証明書または自動 ACME DNS-01 更新へ置き換えるには:

1. **設定 › サインイン › 管理操作の追加確認** で認証コード（`totp`）または `passkey` を有効にします（TLS や ACME の変更前に必須です）。
2. **設定 › サーバーのアドレス** に `https://` アドレスを保存し、CLI からサインインします（`olivares login`）。
3. 既存の PEM チェーンと秘密鍵をアップロードするか、ACME DNS-01（公開インバウンドポートを開かずに期限 30 日前に自動更新）を設定します。

   ```sh
   # 方法 A: 企業証明書または外部更新済み証明書をアップロード
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # 方法 B: 自動 ACME DNS-01（Cloudflare の例。トークンはファイルから読み込み）
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

いつでもサーバー独自の CA に戻すには、`olivares certificate acme remove --yes`（ACME を有効化していた場合）と `olivares certificate revert --yes` を実行します。詳細は[ポートと証明書の変更](/ja/how-to/change-port-and-certificate/)を参照してください。

## 5. エディションを有効化する（任意）

Olivares AI Server では、ライセンスを有効化すると `/var/lib/olivares` と `/etc/olivares/olivares.env` を保持したまま **Olivares AI Community** から **Olivares AI Engineer** または **Olivares AI Business** へアップグレードされます。

```sh
sudo olivares activate
```

終了コード `0` は、このサーバーにライセンスが入ったことを意味します。パッケージチャネルがライセンス版パッケージを提供するまで、サーバーは **Olivares AI Community** のまま動作します。出力がそのこと、理由、次のコマンドを示し、`olivares-edition.service` が 6 時間ごとに再試行します。切り替えに失敗すると、別の終了コードで終わり、理由を表示します。ライセンスは入ったままです。

後から **Olivares AI Community** に戻すには、ライセンスを解除（`sudo olivares deactivate`）してアプライアンスのエディションサービスを実行します。

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

ライセンスファイル（`olivares license install`）や PostgreSQL の事前スナップショット要件については[ライセンスのインストール](/ja/how-to/install-a-license/)を参照してください。

## 6. DR スナップショットを用いた安全なインプレースアップグレード

:::caution[アップグレード前に必ずバックアップを取得する]
`olivares dr backup` は監査台帳の連続性を保つ暗号化済み災害復旧バンドルを取得します。古いバイナリは自身が対応するより新しいコアスキーマを拒否するため、アップグレード**前**に必ず DR バックアップを取得・検証してください。
:::

1. スーパーアドミンとしてサインインし（`sudo olivares login`）、`/var/backups/olivares` に DR バックアップを作成します。

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. アプライアンスのアップデーターを実行します。パッケージおよびアプライアンス環境では、パッケージマネージャーを正とするため通常の `olivares upgrade` は終了コード `2` で停止します。

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   systemd RPM ホストでは、アップグレード時に `/var/lib/olivares/backups/pre-upgrade/` へローカルの移行前スナップショットも保存されます（直近 3 件を保持）。

3. サービス再起動後に稼働バージョン、ホストの健全性、レディネスを確認します。

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. アップグレードが失敗し Olivares AI Server 上でロールバックが必要な場合は、`olivares upgrade rollback`（Olivares AI Engineer/Business ライセンス版のスナップショットを使用） でパッケージとデータを更新前へ戻すか、[アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/#ロールバック)および[バックアップとリストア](/ja/how-to/backup-and-restore/)に従って以前のリリースのバイナリで事前 DR バンドルを復元します。
