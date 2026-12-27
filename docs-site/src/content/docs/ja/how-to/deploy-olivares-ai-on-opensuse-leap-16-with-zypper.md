---
title: Zypper で openSUSE Leap 16.0 に Olivares AI をデプロイする
description: >-
  署名付き Zypper リポジトリから openSUSE Leap 16.0 に Olivares AI を導入し、
  鍵の検証、ファイアウォールの設定、隔離の確認、更新、アンインストールを行う手順です。
draft: false
---

このガイドでは、署名付きパッケージリポジトリ `https://packages.olivares.ai` を使用して、**openSUSE Leap 16.0** 上で Olivares AI を強化済み `systemd` サービスとしてデプロイ・運用する手順を説明します。

:::note[認定ホストシステムとエディション]
各リリースは、公開前に **openSUSE Leap 16.0** 上で `zypper` を使ってインストールし、起動しています。openSUSE Leap 16.1、openSUSE Tumbleweed、SUSE Linux Enterprise Server はこのテストの対象外です。**Olivares AI Community**（無料、AGPL-3.0）はライセンス不要で導入でき、OS 隔離セッション、Ed25519 署名付き監査台帳、バックアップ/復元を含みます。**Olivares AI Engineer** と **Olivares AI Business** は同一ホスト上でライセンスにより有効化できます（[ライセンスをインストールする](/ja/how-to/install-a-license/) を参照）。どのエディションもユーザー数を制限しません。
:::

## 1. リポジトリの OpenPGP 鍵を検証してインポートする

Olivares AI は `https://packages.olivares.ai` で `x86_64` および `aarch64` 向けの署名付き `rpm-md` リポジトリを公開しています。リポジトリを信頼する前に OpenPGP 鍵を取得し、SHA-256 とフィンガープリントを検証して RPM データベースへインポートします。コマンドは POSIX シェル（`bash`、`sh`、または `zsh`、`fish` は不可）で実行してください。

```bash
# curl と gpg2 がインストールされていることを確認
sudo zypper --non-interactive install curl gpg2

# olivares.repo が参照するパスへ署名鍵を保存
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# SHA-256 チェックサムを検証（不一致なら直ちに削除）
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# OpenPGP フィンガープリントを確認: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# 検証済み鍵を RPM データベースへインポート
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

リポジトリ定義は `gpgcheck=1` および `repo_gpgcheck=1` でローカルファイル `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` を参照するため、以降の更新でネットワークから代替鍵を無断取得することはありません。

## 2. Zypper リポジトリを追加して Olivares AI をインストールする

このコマンドは、リポジトリファイルを `/etc/zypp/repos.d/` へ配置し、メタデータを更新して、`olivares` をインストールし起動します。上記の鍵の手順も実行するため、これだけでも動作します。

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

SELinux targeted ポリシーが有効なホスト（openSUSE Leap 16.0 の既定）では `olivares-selinux` も自動的に導入されます。インストールにより非特権システムユーザー・グループ `olivares`（`/usr/sbin/nologin`）、`/var/lib/olivares`（`0750`）、`/etc/olivares/olivares.env`（`config|noreplace`）、`/usr/lib/systemd/system/olivares.service` が作成され、稼働中の `systemd` ホストではサービスが有効化・起動されます。

### フォールバック: 検証済み GitHub Release の RPM ファイルから導入する

Zypper リポジトリを使わず、ダウンロードした GitHub Release のファイルから導入する場合は、まずファイルを検証してください（[ダウンロードしたファイルを検証する](/ja/how-to/verify-a-release/) を参照）。リリースは個別の `.rpm` ではなく `checksums.txt` に署名するため、暗号検証に合格した後にのみ `--allow-unsigned-rpm` を指定します。

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

64 ビット ARM ホストでは `amd64` を `arm64` に置き換えてください。

## 3. ファイアウォールポートを開放し隔離状態を確認する

既定では Olivares AI は `:8443`（HTTPS コンソールと REST API）および `:8444`（コレクターが使う gRPC API）で待機します。パッケージは `/usr/lib/firewalld/services/olivares.xml` を同梱しますが、ポートを自動開放しません。

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

独自のリバースプロキシ背後でループバックのみに制限する場合は、`/etc/olivares/olivares.env` に `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` を設定してサービスを再起動します。

### systemd 強化、Landlock、SELinux、スクラッチマウントを確認する

サービス状態を確認し、システム導入を検査するために root で `olivares doctor` を実行します。

```bash
sudo systemctl status olivares
sudo olivares doctor
```

`/var/lib/olivares` が `noexec` でマウントされていないか確認します（組み込みファーストパーティコネクターは既定で `/var/lib/olivares/tmp` へ展開されます）。

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

`noexec` が付いている場合は、`olivares:olivares` 所有（`0750`）の実行可能ディレクトリを作成し、`/usr/lib/systemd/system/olivares.service` を直接編集せず `sudo systemctl edit olivares` で `Environment=TMPDIR=...` と `ReadWritePaths=...` を設定してください。

openSUSE Leap 16.0 で有効な主な OS 隔離レイヤー:

| レイヤー | 強制される保護 |
| --- | --- |
| `systemd` ユニット | `olivares` ユーザーで実行し、`NoNewPrivileges=true`、`ProtectSystem=full`、`PrivateDevices=true`（`/dev/net/tun` のみ復元）、`RestrictSUIDSGID=true`、`UMask=0027`、`@system-service` システムコールフィルターを適用。 |
| SELinux (`olivares-selinux`) | エンジンを専用のドメイン（`olivares_t`）で、エージェントツール、コマンド、ターミナルを隔離ドメイン（`olivares_tool_t`、`olivares_cmd_t`、`olivares_terminal_t`）で実行。 |
| Landlock | 各エージェントセッションの書き込みをセッションフォルダ、専用ツールホーム、一時ディレクトリに限定し、`/var/lib/olivares` と `/etc/olivares` にあるサーバー自身のファイルを遮断。 |
| ネットワーク名前空間 | 各セッションをソケットフィルター付きセッションプロキシ背後の独自のネットワーク名前空間で実行し、サーバー自身のループバック、自身のアドレス、クラウドメタデータサービス（`169.254.169.254`）を遮断。 |

## 4. 初回起動の管理者セットアップを完了する

`systemd` パッケージでは、ワンタイムセットアップトークンはジャーナルへ出力されません。root で端末上から直接発行してください。

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

コマンドは、トークンが入ったセットアップページのアドレスを表示します。そのアドレスをブラウザーで開き、初期管理者アカウントを作成します。セットアップ後、署名付き監査台帳を検証します。

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

PostgreSQL を使う場合や組織が複数ある場合は、`--tenant <tenant-id>` を追加します。

## 5. 更新とアンインストール

パッケージ管理下のホストでは `/usr/bin/olivares` の所有者は Zypper です。`olivares upgrade` はパッケージ所有ファイルを上書きせず終了コード `2` で停止し、`olivares upgrade --check` はディスクを変更せずに利用可能なバージョンを表示します。

Zypper で更新します。

```bash
# ディスクを変更せず利用可能な更新を確認
sudo olivares upgrade --check

# リポジトリメタデータを更新して Zypper でアップグレード
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` は、新たに推奨されたパッケージをインストールしません。オフラインのドキュメント変換ツールがまだ入っていない場合は、`sudo zypper install olivares-documents` で一度だけ追加してください。

パッケージ更新やエディション切替時のスキーマ移行前に、Olivares AI は `/var/lib/olivares/backups/pre-upgrade/` へ事前スナップショットを取得し（完了済み直近 3 世代を保持）、稼働中だった場合のみサービスを再起動します。SQLite ではなく PostgreSQL を利用している場合は、更新前に `pg_dump` の導入と `/etc/olivares/olivares.env` の `OLIVARES_EXTRA_ARGS` への `--admin-dsn=file:<path>` 設定を完了させてください。

パッケージ削除やホスト移行の前にはバックアップを取得し（[バックアップと復元](/ja/how-to/backup-and-restore/) を参照）、アンインストール計画を確認します。

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# 既定のパッケージ削除ではデータと設定を保持:
sudo zypper remove olivares
```

変更した `/etc/olivares/olivares.env` は `/etc/olivares/olivares.env.rpmsave` として残り、パッケージを再インストールすると元の場所に戻ります。

`olivares-selinux` を削除するとポリシーモジュールとローカル SELinux レコードがきれいに除去され、既定のファイルラベルへ戻ります。更新時はモジュール、レコード、ラベルが維持されます。

## 関連項目

- [パッケージからインストールする](/ja/how-to/install-from-packages/)
- [ダウンロードしたファイルを検証する](/ja/how-to/verify-a-release/)
- [アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/)
- [デプロイを強化する](/ja/how-to/security-hardening/)
- [バックアップと復元](/ja/how-to/backup-and-restore/)
- [エアギャップ環境にインストールする](/ja/how-to/air-gap-install/)
