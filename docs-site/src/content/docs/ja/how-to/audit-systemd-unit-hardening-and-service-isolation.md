---
title: "systemd ユニット強化とサービス隔離の監査"
description: >-
  Olivares AI の systemd ユニットのセキュリティ構成、ケーパビリティ制限、
  システムコールフィルタ、セッション単位の Linux 封じ込めを検査・検証します。
---

:::note[エディション]
サービスレベルの `systemd` 強化とセッション単位の Linux カーネル封じ込め（Landlock、seccomp、user/net/mnt/pid/ipc 名前空間、SELinux または AppArmor 連携）は、**すべてのエディション**（Olivares AI Community、Engineer、Business）におけるセキュリティ基盤です。
:::

`.deb`、`.rpm`、Arch パッケージ、または `install-service.sh --system` で Olivares AI をインストールすると、サーバーは強化済みの `olivares.service` ユニット配下で稼働します。セキュリティ担当や Linux 運用チームは、社内ベースライン（`systemd-analyze security`）に対してこのユニットを監査し、各ディレクティブの設計理由を確認した上で、セッション単位のカーネル封じ込めが有効であることを検証する必要があります。本ガイドでは具体的な検査コマンド、ディレクティブ別の検証表、安全なドロップイン上書き手順を示します。

## 1. Linux 隔離の 2 層構造

Olivares AI は単一のユニット全体サンドボックスに依存せず、明確に分かれた 2 層でワークロードを隔離します。

1. **サービス層（`olivares.service`）:** 常駐エンジンプロセスを専用の非特権 `olivares` ユーザー・グループ、厳格な umask、最小限のケーパビリティ、読み取り専用 OS パス、名前空間制限、ネイティブシステムコールフィルタの下で実行します。
2. **セッション層（カーネル封じ込め）:** エージェントツール、フォルダターミナル、Git コマンド、stdio MCP サーバーを起動する前に、エンジンは子プロセスを専用の Linux ユーザー・ネットワーク名前空間およびセッションプロキシ背後に配置し、セッションフォルダとツールホームに限定した Landlock ファイルシステムポリシーと、ホストの Unix ソケットおよび名前空間脱出を遮断する seccomp フィルタを適用します。2 人以上が利用するサーバーでは、各セッションに専用の PID および IPC 名前空間も付与されます。

名前空間・seccomp・Landlock のいずれかの初期化に失敗した場合、ツール実行前にセッション起動が拒否されます。Alpine Linux の `.apk` パッケージは `systemd` ではなく OpenRC で動作するため `systemd` ディレクティブは適用されませんが、セッション単位のカーネル封じ込めは同様に強制されます。

## 2. 稼働中ユニットとホスト状態の検査

Olivares AI ホスト上で次の読み取り専用コマンドを実行し、有効なユニット定義、`systemd` 露出スコア、実効プロパティ、封じ込め診断を取得します。

```bash
# 1. 有効なユニットファイルとドロップイン上書きを表示
systemctl cat olivares.service

# 2. systemd の露出スコアと項目別評価を確認
systemd-analyze security olivares.service

# 3. 主要な強化ディレクティブの実効値を確認
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Olivares AI 組み込みのホスト・封じ込め健全性診断を実行
olivares doctor
```

監査の基準には `systemctl show` を使用してください。パッケージ標準ユニットと `/etc/systemd/system/olivares.service.d/*.conf` のローカル上書きの両方を反映した結果が表示されます。

## 3. 標準 `systemd` 強化ディレクティブの検証

`systemctl show olivares.service` の出力を標準 `olivares.service` ベースラインと照合します。

| ディレクティブ | 標準値 | セキュリティ上の目的 |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | 専用の非特権サービスアカウントでエンジンを実行 |
| `UMask` | `0027` | サービスが作成するファイルの全員読み取りを防止 |
| `NoNewPrivileges` | `true` | SUID/SGID バイナリやファイルケーパビリティによる権限昇格を遮断 |
| `RestrictSUIDSGID` | `true` | SUID/SGID ファイルおよびディレクトリの作成を禁止 |
| `RestrictRealtime` | `true` | リアルタイムスケジューリングクラスを禁止 |
| `LockPersonality` | `true` | Linux 実行ドメインの変更を禁止 |
| `ProtectSystem` | `full` | オペレーター選択フォルダへのアクセスを維持しつつ `/usr`、`/boot`、`/efi`、`/etc` を読み取り専用化 |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | `/var/lib/olivares` を制限付き権限で作成（`ReadWritePaths=/var/lib/olivares`） |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755`（パッケージ）または `0700`（インストーラー） | セッションプロキシソケット（プロキシごとに `0700`）と非秘密の `console.json` / `tls.crt` 用の一時 `/run/olivares` |
| `PrivateDevices` | `true` | `/dev` を隔離し、物理デバイスおよび `/dev/kmsg` へのアクセスを遮断 |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | `pasta` または `slirp4netns` のユーザーモード経路用に TUN の読み書き（`mknod` なし）のみ許可 |
| `ProtectClock` | `true` | システムクロックおよびハードウェアクロックの変更を禁止 |
| `ProtectKernelModules` | `true` | カーネルモジュールのロード・アンロードを禁止 |
| `ProtectControlGroups` | `true` | `/sys/fs/cgroup` を読み取り専用化 |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | BPF、debug、tracing カーネルファイルシステムを読み取り専用に維持 |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | セッション、マウントヘルパー、`pasta` に必要な名前空間のみ許可し他を拒否 |
| `SystemCallArchitectures` | `native` | 異種アーキテクチャのシステムコールを拒否 |
| `SystemCallFilter` | `@system-service` + Landlock + 明示ヘルパー; `~@privileged @resources` | Landlock 設定と名前空間内ヘルパーを許可しつつ特権・リソース系システムコールを拒否 |
| `SystemCallErrorNumber` | `EPERM` | 通常のシェルやツールを `SIGSYS` で強制終了せず `EPERM` を返却 |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | 1024 未満ポート（`443` など）のバインドを許可し、セッションツールやシェル起動前に破棄 |

`CapabilityBoundingSet` が `CAP_NET_BIND_SERVICE` のみ（ユーザーサービスでは空）であることを確認してください。エンジンは自身のリスナー用にのみ `CAP_NET_BIND_SERVICE` を保持し、子プロセス起動前に破棄します。`NoNewPrivileges=true` と組み合わせることで、エージェントツール、ターミナル、Git コマンドにホストケーパビリティは一切渡りません。

## 4. 一部の制御が意図的に緩和されている理由

`systemd-analyze security` などの自動スキャナーは、Olivares AI が意図的に緩和している項目を指摘することがあります。監査記録には以下の補償制御と併せて記載してください。

- **`ProtectHome=false` および `PrivateTmp=false`:** オペレーターは `/home` 配下のワークスペースや共有一時パスを登録することが多いため、ユニット全体でマスクすると対象フォルダが見えなくなります。代わりに Olivares AI は各ツールおよび stdio MCP サーバー起動前にセッション単位の **Landlock** ポリシーを適用し、書き込みをセッションフォルダ・ツールホーム・セッション一時領域のみに限定して `/var/lib/olivares`、`/etc/olivares`、エンジン認証情報を遮断します。
- **`MemoryDenyWriteExecute=false`:** Node.js / V8 ベースのエージェントツールおよび MCP サーバーは実行可能な JIT メモリを必要とします。`MemoryDenyWriteExecute=true` を有効化すると JIT ランタイムが動作しなくなります。
- **`ProtectKernelTunables=` と `ProtectKernelLogs=` を設定しない理由:** いずれも `/proc` 配下のエントリにマウントを重ねます。親プロセスの `/proc` の一部が覆われていると、Linux カーネルはセッションが独自の `/proc` をマウントすることを拒否し、複数人サーバーでセッションが起動できなくなります。`/proc` 以外の保護は明示的に維持されています。`/sys/fs/bpf`、`/sys/kernel/debug`、`/sys/kernel/tracing` は `ReadOnlyPaths=` で読み取り専用のまま、`/dev/kmsg` は `PrivateDevices=true` で存在せず、`syslog` は `SystemCallFilter` から除外されています。
- **`BindPaths=-/dev/net/tun` と `DeviceAllow=/dev/net/tun rw`:** `pasta` または `slirp4netns` が各セッションのネットワーク名前空間内でユーザーモードのネットワークスタック（Git over SSH などの非 HTTP 通信）を提供するために必要です。エンジンはホスト上の `CAP_NET_ADMIN` を持たないため、ホストネットワーク権限は付与されません。
- **セッション向けのユニット全体 `RestrictAddressFamilies=` を使わない理由:** エンジンの正当なローカル/IPv4/IPv6 リスナーを妨げないため、セッションのソケット制限はセッションごとの seccomp フィルタで実施します。無名 `socketpair` IPC は許可しつつ、`AF_UNIX` `socket` 作成（`ssh-agent`、`gpg-agent`、Docker ソケット）と非 IP ソケットファミリーを遮断します。

## 5. セッション単位の Landlock、seccomp、SELinux、AppArmor の検証

`systemd` ユニット監査後、稼働セッションを守るカーネル封じ込め層を確認します。

### Landlock と seccomp

1. 読み取り専用ワークスペースプリセットでファイル切り詰め保護が機能するよう、カーネルが Landlock ABI 3 以上（Linux 6.2 以降）をサポートしていることを確認します。

```bash
uname -r
olivares doctor
```

2. セッションの seccomp とネットワーク境界が有効であることを確認します。
   - すべてのネイティブセッションとフォルダターミナルはセッションプロキシ背後で動作し、ホストループバック（`127.0.0.0/8`、`::1`）、リンクローカル（`169.254.0.0/16`、`fe80::/10`）、クラウドメタデータ（`169.254.169.254`、`fd00:ec2::254`、`fd00:ec2::23`、`fd20:ce::254`、`fd00:c1::a9fe:a9fe`、`fd00:a9fe:a9fe::1`、`fd00:42::42`、`100.100.100.200`、`168.63.129.16`、`192.0.0.192`）、サーバーインターフェースアドレス、接続コンテナブリッジを遮断します。
   - セッション seccomp フィルタは `AF_UNIX` `socket` 作成、`setns`、`unshare`、名前空間 `clone`/`clone3`、`ptrace`、`process_vm_readv`/`process_vm_writev`、`pidfd_getfd`、`io_uring` を遮断します。

### SELinux（RHEL、Fedora、Rocky、AlmaLinux、openSUSE Leap）

`olivares-selinux` パッケージを導入した SELinux enforcing ホストでは、ポリシーモジュールと実行ドメインを確認します。

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

`getenforce` が `Enforcing` を返し、`olivares` モジュールが読み込まれており、メインエンジンプロセスが `unconfined_service_t` ではなく制限ドメインで動作していることを確認します。

### AppArmor（Debian 13、Ubuntu 24.04 以降）

AppArmor 有効ホストでは状態を確認し、非特権ユーザー名前空間が既定で制限される環境でのコンテナ運用時に必要なプロファイルが読み込まれていることを確かめます。

```bash
sudo aa-status | head -n 30
```

AppArmor ホストでの Docker / Compose 運用については [Docker デプロイ](/ja/how-to/docker-deployment/) の seccomp および AppArmor プロファイル手順に従ってください。

## 6. ドロップイン上書きによる追加強化

すべてのワークスペースを `/home` と `/tmp` 以外の専用ディレクトリ配下に集約しており、JIT ベースの Node/V8 ツールを使用しない場合は、`systemd` ドロップイン（`sudo systemctl edit olivares.service`）でさらに制限できます。

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

再起動前に上書きを検証・反映します。

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

複数ユーザー環境では `ProtectKernelTunables=true` や `ProtectKernelLogs=true` を追加しないでください。また、Claude Code や Codex など Node/V8 ベースのツール・MCP サーバーを利用する場合は `MemoryDenyWriteExecute=true` を設定しないでください。

## 関連ドキュメント

- [デプロイを強化する](/ja/how-to/security-hardening/): 安全なデフォルト設定、管理者ステップアップ認証、リモートコレクター向け mTLS、オフボックス監査エクスポート。
- [パッケージからインストールする](/ja/how-to/install-from-packages/): `.deb`、`.rpm`、Arch、Alpine パッケージ詳細と SELinux ポリシー動作。
- [Docker デプロイ](/ja/how-to/docker-deployment/): コンテナ向け seccomp および AppArmor プロファイル。
- [プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/): Landlock ABI 要件と読み取り専用ワークスペースプリセット。
- [セキュリティモデル](/ja/explanation/security/security-model/): 信頼境界、権限分離、暗号学的監査台帳の保証。
