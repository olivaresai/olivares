---
title: "SELinux・AppArmor・systemd による隔離を検証する"
description: >-
  Linux パッケージ版 Olivares AI において、SELinux の Enforcing モードと targeted
  ポリシードメイン、Ubuntu AppArmor のユーザー名前空間プロファイル、systemd
  ハードニング設定、および非 root ファイルシステム境界を検証する手順を解説します。
---

**エディション:** パッケージ同梱の非 root サービスアカウント `olivares`、ハードニング済み systemd ユニット `olivares.service`、SELinux targeted ポリシーパッケージ `olivares-selinux`（`olivares` モジュール）、Ubuntu AppArmor の `olivares-engine` ユーザー名前空間プロファイル、セッション単位の Landlock および Linux 名前空間隔離、ならびに `olivares doctor` の隔離チェックは、**Olivares AI Community** およびすべての上位エディションに含まれます。**Olivares AI Engineer** と **Olivares AI Business** は同一の Linux ホスト隔離モデルを維持しつつ、マネージドランタイム、ガバナンス、コンプライアンス機能を追加します（Business には FIPS/STIG コンテナアーティファクト、SIEM/WORM 監査エクスポート、ポスチャエクスポートが含まれます）。**Olivares AI Enterprise**（契約）はエアギャップ向けオフラインミラー、複数法人、複数アクティブインスタンスを対象とします。Olivares AI Server アプライアンスでは、`olivares-selinux` に加えて `olivares-appliance-selinux`（`olivares_appliance` モジュール）がアプライアンス固有のサービスとポート定義を隔離します。

## 隔離状態の観測と deny-closed 強制の分離

Linux ホストの隔離を検証する際は、管理者が帯域外で*観測*する情報と、境界違反時にカーネルおよびエンジンが*強制*する動作を区別することが重要です。

- **帯域外の観測:** `sudo olivares doctor`、`systemctl show olivares`、`ps -eZ`、`semodule -lfull`、`getsebool`、`aa-status`、`stat`、`ausearch -m AVC` を実行すると、エージェントやコンソールの通信を変更せずに、ホスト隔離状態、SELinux コンテキスト、AppArmor プロファイル、systemd プロパティ、カーネル拒否ログを確認できます。
- **deny-closed の強制:** SELinux が `Enforcing` モードの場合、エンジン（`olivares_t`）および子ドメイン（`olivares_tool_t`、`olivares_cmd_t`、`olivares_terminal_t`、`olivares_container_hook_t`、`olivares_container_relay_t`）はカーネルの強制アクセス制御（`olivares_tool_t` と `olivares_cmd_t` は MCS 分離付き）で制限されます。エージェントツールや stdio MCP サーバーの起動前には、エンジンが `CAP_NET_BIND_SERVICE` を破棄し、セッションごとに Landlock と Linux 名前空間を適用します。Landlock（または必要な名前空間）を持たないカーネルでは、未隔離で実行する代わりにセッション起動を **deny-closed** で拒否します。同様に、Claude Code フックなどエンジン連携フックも、エンジンへ到達できない場合は deny-closed で遮断します。

## エディション別の範囲

| 機能 | Community | Engineer | Business | Enterprise（契約） |
|---|---|---|---|---|
| パッケージ版非 root `olivares` ユーザー、ハードニング済み `olivares.service`、`olivares-selinux` targeted ポリシー、Ubuntu AppArmor `olivares-engine` プロファイル、セッション単位の Landlock + 名前空間、`sudo olivares doctor` チェック | 対応 | 対応 | 対応 | 対応 |
| ローカルトレース／メトリクス表示、マネージド MCP シークレット紐付け、個人単位のセッションシークレット付与 | 非対応 | 対応 | 対応 | 対応 |
| FIPS/STIG コンテナアーティファクト、OpenSCAP ハーネス、SIEM/WORM 監査エクスポート、ポスチャエクスポート | 非対応 | 非対応 | 対応 | 対応 |
| エアギャップ向けオフラインミラー、複数法人、複数アクティブインスタンス | 非対応 | 非対応 | 非対応 | 対応 |

## Linux 隔離レイヤーの概要

| レイヤー | パッケージ同梱物／ユニット | 強制される境界 | 対象ディストリビューション |
|---|---|---|---|
| **SELinux targeted ポリシー** | `olivares-selinux`（`olivares` CIL モジュール、優先度 200） | `/usr/bin/olivares`（`olivares_exec_t` → `olivares_t`）、エージェントツール（`olivares_tool_t`）、コマンド（`olivares_cmd_t`）、ターミナル（`olivares_terminal_t`）、およびデータパス（`/var/lib/olivares`、`/etc/olivares`、`/run/olivares`）を隔離 | RHEL 系、Fedora、AlmaLinux、openSUSE Leap |
| **AppArmor プロファイル** | `/etc/apparmor.d/usr.bin.olivares`（`packaging/apparmor/olivares-engine.conf`） | 非特権ユーザー名前空間が制限されたホストで、ホスト権限を付与せずに `/usr/bin/olivares` へ `userns` を許可 | AppArmor `userns` 制限が有効な Ubuntu／Debian |
| **文書変換ツールのプロファイル** | `/etc/apparmor.d/olivares-documents`（`olivares-documents` パッケージ）、SELinux ポリシーでは `olivares_documents_t` | 文書変換ツールを、専用の Python、システムライブラリ、フォントの読み取りだけに制限（書き込み、ネットワーク、他のプログラム、ホームディレクトリ、サーバーデータは不可） | AppArmor を使う Ubuntu／Debian、SELinux ホスト |
| **systemd ユニットハードニング** | `/usr/lib/systemd/system/olivares.service` | 非 root `olivares:olivares`、`NoNewPrivileges=true`、`CAP_NET_BIND_SERVICE` のみ（子プロセスには継承しない）、`ProtectSystem=full`、`PrivateDevices=true` + `/dev/net/tun`、`RestrictNamespaces`、`SystemCallErrorNumber=EPERM` 付き `@system-service` フィルタ、`UMask=0027` | systemd を使用する `.deb`／`.rpm` ホスト |
| **セッション単位の Landlock と名前空間** | ツール／MCP の `exec` 前にプロセス内で適用 | 各セッションの書き込みをワークスペース、ツールホーム、一時ディレクトリに限定。user/net/mnt/pid/ipc 名前空間を分離し、`/var/lib/olivares` のコアファイルや `/etc/olivares` へのアクセスを拒否 | Landlock 対応カーネルの全 Linux ホスト |
| **非 root ファイルシステム管理** | インストール後スクリプト（`postinstall.sh`） | `/var/lib/olivares` は `olivares:olivares`（`0750`）、`/etc/olivares/olivares.env` は `root:olivares`（`0640`）、`/var/lib/olivares-package` は `root` 所有 | `.deb`、`.rpm`、`.apk`（OpenRC）パッケージ |

:::note[Alpine Linux と OpenRC]
`.apk` パッケージは OpenRC 上で非特権アカウント `olivares` として動作し、ファイルシステム所有権（`/var/lib/olivares`、`/etc/olivares/olivares.env`、`/var/log/olivares.log`）を維持しますが、systemd のサンドボックス設定は OpenRC には適用されません。
:::

## 前提条件

- 公式の `.rpm`、`.deb`、または `.apk` パッケージから Olivares AI をインストール済みの Linux ホスト（[Linux パッケージからのインストール](/ja/how-to/install-from-packages/)を参照）。
- システムユニット、SELinux ポリシーストア、AppArmor 状態、および `/var/lib/olivares` の所有権を確認するための root または `sudo` 権限。
- SELinux targeted ポリシー環境では、`policycoreutils`、`policycoreutils-python-utils`、`container-selinux`、`passt-selinux`、`olivares-selinux` が導入済みであること。

## ステップ 1: root 権限で `olivares doctor` を実行する

パッケージインストール環境では、個人ディレクトリではなくシステム全体の状態（`/var/lib/olivares`、`/usr/lib/systemd/system/olivares.service`、SELinux、ホストファイアウォール）を検査するため、必ず `sudo` 付きで実行します。

```bash
sudo olivares doctor
```

出力に含まれる以下の隔離チェックを確認します。

| doctor チェック項目 | 検証内容 |
|---|---|
| `selinux-confinement` | SELinux ホスト上で実行中のエンジンプロセスが `olivares_t` に隔離されているか |
| `selinux-policy` | インストール済みの `olivares-selinux` ポリシーモジュールがロードされ最新であるか |
| `selinux-tool-home-check` | ツールホームディレクトリに `olivares_tool_home_t` / `olivares_tool_homes_t` が付与されているか |
| `selinux-named-homes` | `/var/lib/olivares` 配下の個人別ホームディレクトリに SELinux ラベルが付与されているか |
| `session-confinement` | セッション起動に必要な Landlock と Linux 名前空間が利用可能か |
| `document-converter-confinement` | 文書変換ツールが AppArmor プロファイルまたは SELinux ドメインで動作しているか。いずれもない場合は警告となり、変換はそのまま動作します |
| `service-unit` / `service-overrides` | `olivares.service` が稼働中で、ドロップイン上書きが隔離を損なっていないか |
| `service-syscall-errno` | フィルタ対象システムコールがシェル終了ではなく `EPERM` を返す `SystemCallErrorNumber=EPERM` が維持されているか |
| `service-account` / `ownership` / `data-directory` | `olivares:olivares` が存在し、`/var/lib/olivares` を適切な権限で所有しているか |

## ステップ 2: SELinux の Enforcing モード、ドメイン、ブール値、ラベルを確認する

SELinux targeted ポリシーを使用する RHEL、AlmaLinux、Fedora、または openSUSE Leap ホストで以下を確認します。

1. **SELinux が Enforcing であり `olivares` モジュールがロードされていることを確認する:**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` が `Enforcing` を返し、`semodule -lfull` に `olivares`（優先度 `200`、`/usr/share/selinux/packages/targeted/olivares.cil.bz2` から CIL として導入）が表示されることを確認します。Olivares AI Server アプライアンスでは `olivares_appliance` も表示されます。

2. **実行中エンジンのドメインとファイルコンテキストを確認する:**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   期待されるコンテキスト:
   - 実行中エンジンプロセス: `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`: `olivares_exec_t`
   - `/etc/olivares`: `olivares_etc_t`（`/etc/olivares/trust` は `olivares_trust_t`、`/etc/olivares/netfolders` は `olivares_netfolder_cred_t`）
   - `/var/lib/olivares`: `olivares_var_lib_t`（`/var/lib/olivares/workspaces` と `session-workspaces` は `olivares_workspace_t`、`/var/lib/olivares/tools` は `olivares_tool_exec_t`、`/var/lib/olivares/backups` は `olivares_backups_t`）
   - `/run/olivares`: `olivares_engine_tmp_t`

3. **Olivares の SELinux ブール値を確認する:**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   通常の RPM インストールでは、`olivares_engine_bind_http` と `olivares_engine_connect_local_models` が既定で `on`（ベースポリシーのポート定義を変更せずに `8443` バインドおよび `1234`/`8000`/`8080` のローカルモデル接続を許可）、`olivares_operate_runtime` が `off` です。Olivares AI Server アプライアンスでは、`olivares-appliance-selinux` が専用ポート型を割り当て、前 2 つのブール値を `off` にします。

4. **直近の AVC 拒否ログを監査する:**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## ステップ 3: Ubuntu／Debian の AppArmor ユーザー名前空間プロファイルを確認する

Ubuntu 24.04 以降やハードニング済み Debian カーネルでは、非特権ユーザー名前空間が制限されます（`kernel.apparmor_restrict_unprivileged_userns=1`）。`.deb` パッケージには `/usr/bin/olivares` 用の AppArmor プロファイル `olivares-engine`（`abi <abi/4.0>`）が同梱されており、ホスト特権を付与せずグローバル sysctl も緩和せずにセッションサンドボックス用の `userns` を許可します。

1. **sysctl とロード済み AppArmor プロファイルを確認する:**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **`/usr/bin/olivares` が `olivares-engine` に紐付いていることを確認する:**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   出力が `olivares-engine (unconfined)` であることを確認します（`flags=(unconfined)` は `userns` 許可のみを目的とし、実隔離は systemd・Landlock・名前空間が担います）。サイト固有の追加設定はパッケージ更新で上書きされない `/etc/apparmor.d/local/usr.bin.olivares` に記述してください。

## ステップ 4: systemd ハードニング設定を検証する

`olivares.service` の有効な実行時プロパティを確認します。

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

主要な隔離設定がパッケージ定義と一致していることを確認します。

- `User=olivares`、`Group=olivares`、`NoNewPrivileges=yes`、`UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` および `AmbientCapabilities=cap_net_bind_service`（`olivares port set 443` など 1024 未満ポートのバインド用。子プロセス起動前にエンジンが破棄します）
- `ProtectSystem=full`、`PrivateDevices=yes` および `DeviceAllow=/dev/net/tun rw`（セッションのネットワーク名前空間で `pasta`/`slirp4netns` が使用）
- `ProtectClock=yes`、`ProtectKernelModules=yes`、`ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`、`RestrictRealtime=yes`、`LockPersonality=yes`、`SystemCallArchitectures=native`、`SystemCallErrorNumber=EPERM`

:::caution[ドロップインで `ProtectKernelTunables=true` や `ProtectKernelLogs=true` を追加しないこと]
これら 2 つの設定は `/proc` 配下にバインドマウントを重ねます。エンジンの `/proc` の一部が覆われると、Linux カーネルがマルチユーザーサーバー上のセッション名前空間に専用 `/proc` をマウントできなくなり、セッション起動に失敗します。パッケージのユニットはすでに `ReadOnlyPaths=` で `/sys/fs/bpf`・`/sys/kernel/debug`・`/sys/kernel/tracing` を読み取り専用化し、`PrivateDevices=true` で `/dev/kmsg` を隠し、`SystemCallFilter=` で `syslog` を遮断しています。また `ProtectHome=false`、`PrivateTmp=false`、`MemoryDenyWriteExecute=false` は、選択したセッションフォルダと Node/V8 JIT ランタイムを動作させつつセッション単位の Landlock で境界を強制するための意図的な設定です。
:::

ユニット全体の露出スコアを確認する場合は以下を実行します。

```bash
systemd-analyze security olivares
```

## ステップ 5: 非 root ファイルシステム境界と所有権を検証する

パッケージ化されたディレクトリと設定ファイルの所有権およびパーミッションを確認します。

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

期待される状態:

| パス | 期待されるモード | 所有者:グループ | 役割 |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | エンジンデータディレクトリ（DB・鍵・ワークスペース）。root のパッケージスクリプトが内部へ再帰的 `chown`/`chmod` を行うことはありません |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | 環境変数上書き（`OLIVARES_EXTRA_ARGS`、TLS パス）。エンジンのみ読み取り可能、書き込みは `root` のみ |
| `/run/olivares` | `755` | `olivares:olivares` | systemd が作成する実行時ディレクトリ。`olivares login` 用の非機密 `console.json` と `tls.crt` を配置し、各セッションプロキシは `0700` サブディレクトリを使用 |
| `/var/lib/olivares-package` | `755` または `700` | `root:root` | サービスアカウント管理領域と分離された root 所有のパッケージ状態 |

サービスアカウントに対話的ログインシェルがないことも確認します。

```bash
getent passwd olivares
```

## 運用トラブルシューティング

| 症状 | 原因 | 対処 |
|---|---|---|
| `olivares doctor` で `selinux-confinement` が失敗する、または `ps -eZ` が `unconfined_service_t` を示す | `olivares-selinux` が未導入、または `/usr/bin/olivares` の `olivares_exec_t` ラベルが失われている | `olivares-selinux` を導入し、`sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` 実行後に `olivares` を再起動します。 |
| Ubuntu 24.04 以降でユーザー名前空間作成時に `EPERM` でセッション起動に失敗する | `kernel.apparmor_restrict_unprivileged_userns=1` が有効で、`olivares-engine` プロファイルが未ロード | `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` で再読み込みし、`olivares` を再起動します。 |
| systemd ドロップイン追加後にセッションが起動しなくなる | `ProtectKernelTunables=true`、`ProtectKernelLogs=true`、または `ReadWritePaths=` なしの `ProtectSystem=strict` が有効化された | `systemctl cat olivares` で確認し、`/proc` を覆う非互換設定を削除して `sudo systemctl daemon-reload` と再起動を行います。 |
| 対話ターミナルやツールが `SIGSYS` で即座に終了する | ドロップインが `SystemCallErrorNumber=EPERM` を削除したか、`SystemCallFilter=` を過度に狭めた | `SystemCallErrorNumber=EPERM` を復元し、`sudo olivares doctor` で `service-syscall-errno` が通ることを確認します。 |
| `olivares doctor` が Landlock により `session-confinement` 失敗を報告する | ホストカーネルが Landlock 非対応、または起動パラメータで無効化されている | カーネル LSM リストに `landlock`（`lsm=...,landlock`）を有効化するか Landlock 対応カーネルへ移行します。Olivares AI は未隔離のまま実行せず deny-closed で拒否します。 |
| `/etc/olivares/olivares.env` の手動編集後にサービスが起動しない | パーミッションまたはグループ所有権により `olivares` が読み取れない | `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` および `sudo restorecon /etc/olivares/olivares.env` を実行します。 |

## 関連ページ

- [Linux パッケージからのインストール](/ja/how-to/install-from-packages/)
- [ポートと TLS 証明書の変更](/ja/how-to/change-port-and-certificate/)
- [セルフホスティングガイド](/ja/how-to/self-hosting/)
- [セキュリティモデル](/ja/explanation/security/security-model/)
- [脅威モデル](/ja/explanation/security/threat-model/)
- [設定リファレンス](/ja/reference/configuration/)
- [CLI リファレンス](/ja/reference/cli/)
