---
title: "systemd サービス分離と構造化 journald ログを設定する"
description: >-
  drop-in オーバーライド、最小権限のファイルパーミッション、seccomp と名前空間分離、
  および UTC logfmt と journald JSON パイプラインを用いて Olivares AI の
  systemd ユニットを強化するためのエンタープライズ手順書。
---

## 概要

パッケージ版 Linux デプロイでは、Olivares AI は専用の `olivares` サービスアカウント配下で `olivares.service` systemd ユニットとして動作します。`NoNewPrivileges=true`、最小限の `CAP_NET_BIND_SERVICE` ケーパビリティ、`ProtectSystem=full`、名前空間制限（`user net mnt pid ipc uts`）、`SystemCallErrorNumber=EPERM` 付きの seccomp フィルタ、および `UMask=0027` が既定で適用されます。エンジンは `OLIVARES_LOG_LEVEL` で制御される統一の UTC logfmt 形式（`time=…Z level=… msg=…`）を stdout/stderr へ出力し、`systemd-journald` が構造化 JSON クエリ（`journalctl -o json`）や SIEM 転送用に収集します。パッケージ更新で独自設定が上書きされないよう、カスタマイズは `/etc/systemd/system/olivares.service.d/` の drop-in と `/etc/olivares/olivares.env` に配置してください。

## アーキテクチャと前提条件

パッケージ版ユニットは、不変の OS ファイル、運用者設定、ランタイムソケット、および永続状態を明確な境界で分離しています。

| パス | 所有者 / モード | 役割 |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | RPM/DEB 更新で管理されるパッケージ標準ユニット（直接編集しないこと） |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | 標準ユニットに重ねて適用するサイト固有の drop-in オーバーライド |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | `EnvironmentFile=-/etc/olivares/olivares.env` で読み込む `config\|noreplace` 環境ファイル |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | ストア、監査署名鍵、TLS 資材を保持する `StateDirectory=olivares` |
| `/run/olivares` | `olivares:olivares` (`0755`) | 非秘密の `console.json` と `tls.crt` を公開する `RuntimeDirectory=olivares`（セッションごとのプロキシソケットは `0700` サブディレクトリに保持） |

**前提条件:**

- systemd で管理されたパッケージ版 Linux の Olivares AI 環境（`systemctl status olivares`）。
- ホスト上の `root` または `sudo` 権限。
- ローカルで `journalctl -o json` をフィルタリングする場合は `jq`。

## ステップ 1: パッケージ版 systemd 分離ポスチャを監査する

標準の `olivares.service` ユニットには、エンジン本体と隔離されたセッション子プロセスの双方に合わせて調整された多層防御ディレクティブが含まれています。

| ディレクティブ | パッケージ既定値 | 運用上の理由 |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | エンジンファイルを他のローカルアカウントから分離 |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | 443 などの 1024 未満ポートへのバインドを許可（セッション子プロセス起動前に剥奪） |
| `NoNewPrivileges=` | `true` | setuid/setgid バイナリやファイルケーパビリティによる権限昇格を防止 |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | OS ディレクトリを読み取り専用に保ちつつ、エンジンがセッションおよび MCP 子プロセスへフォルダ単位の Landlock ルールを適用 |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | ホストデバイスを隠蔽しつつ、`BindPaths=-/dev/net/tun` により `pasta` や `slirp4netns` がユーザーモードのセッションネットワークを接続可能に維持 |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | 時刻、カーネルモジュール、cgroup の改ざんを遮断し、`/proc` を覆わずに `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` で保護 |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | セッション分離と `pasta` に必要な名前空間種別のみを許可 |
| `MemoryDenyWriteExecute=` | `false` | エージェントおよび MCP ランタイムの Node/V8 JIT 実行に必須 |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + Landlock/セッション用 syscall / `EPERM` | 特権 syscall を対話シェルやツールの強制終了ではなく `EPERM` で拒否 |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | リスナーのドレイン、最終監査チェックポイントの書き出し、セッション停止、トレースフラッシュ、ストアクローズに最大 89 秒を確保 |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | 一時障害は再起動（120 秒間に 5 回まで）するが、終了コード 15（運用者による設定・ストア修正が必要な拒否）では再起動を停止 |

:::note[`ProtectKernelTunables` と `ProtectKernelLogs` を省いている理由]
これら 2 つのディレクティブは `/proc` 内のエントリに読み取り専用マウントを重ねるため、Linux カーネルが隔離されたセッション子プロセスへ専用の `/proc` マウントを許可できなくなります。代わりに標準ユニットは `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`、`PrivateDevices=true`（`/dev/kmsg` 隠蔽）、および seccomp による `syslog(2)` フィルタで保護します。
:::

変更前に有効なユニットとすべての drop-in を確認します。

```bash
systemctl cat olivares
```

## ステップ 2: `/etc/olivares/olivares.env` と秘密情報の権限を強化する

環境ファイルに生パスワードを直接記述せず、`sudo olivares setup` または `sudo olivares config generate` で `/etc/olivares/olivares.env` を生成・更新してください。秘密情報は `olivares:olivares` 所有の `0600`（または `root:olivares` の `0640`）の別ファイルに保管し、`file:<path>` または `store:<name>` 参照を使用します。

1. `/etc/olivares/olivares.env` の所有者とパーミッションを制限します。

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. `/etc/olivares/olivares.env` にネットワーク、プロキシ、ログレベルを明示設定します。

   ```ini
   # ローカルのリバースプロキシ配下でループバックに限定する、
   # または独自の TLS 証明書と秘密鍵を指定する。
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # ブラウザが到達するオリジン（scheme://host[:port]、パスやクエリなし）。
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # X-Forwarded-Host / X-Forwarded-Proto を信頼するプロキシ CIDR（カンマ区切り）。
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # エンジンの最小ログレベル: debug, info（既定）, warn, error。
   OLIVARES_LOG_LEVEL=info
   ```

3. 独自の TLS 秘密鍵を指定した場合は権限を確認します。

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## ステップ 3: サイト固有の systemd drop-in オーバーライドを適用する

必ず `systemctl edit olivares` で `/etc/systemd/system/olivares.service.d/override.conf` を作成してください。`/usr/lib/systemd/system/olivares.service` は直接編集しないでください。

```bash
sudo systemctl edit olivares
```

追加のワークスペース書き込みパス、リソース上限、高負荷クラスタ向けの journald レート制限など、環境に必要なディレクティブのみを追加します。

```ini
[Service]
# /var/lib/olivares 以外の追加ワークスペースディレクトリへの書き込みを許可。
ReadWritePaths=/srv/olivares-workspaces

# マルチテナント運用を安定させるためのファイル記述子とタスク上限。
LimitNOFILE=65536
TasksMax=4096

# インシデント急増時に journald が構造化エラーバーストを破棄しないよう調整。
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[`SystemCallErrorNumber=EPERM` を消去しないこと]
カスタムユニットや drop-in で `SystemCallErrorNumber=` を空または `SIGSYS` に変更すると、`setfsuid` などの拒否された syscall により対話セッションのシェルが即座に終了します。必ず `SystemCallErrorNumber=EPERM` を維持してください。
:::

systemd を再読み込みしてサービスを再起動します。

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

設定修正中に `StartLimitBurst=5` に到達していた場合は、先に失敗カウンタをリセットします。

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## ステップ 4: 永続 journald ストレージと構造化 JSON クエリを設定する

Olivares AI はすべてのエンジンログを `OLIVARES_LOG_LEVEL`（`debug`、`info`、`warn`、`error`。単発 CLI 実行の `--quiet` は `error` を強制）で制御される単一の UTC logfmt 形式（`time=2026-11-18T14:10:36.000Z level=INFO msg=…`）で出力します。systemd はユニットメタデータ（`_SYSTEMD_UNIT`、`_PID`、`PRIORITY`、`__REALTIME_TIMESTAMP`）とともに stdout/stderr を `systemd-journald` へ記録し、エンジン側もコンソール表示用に 2,000 行のメモリ内リングバッファを保持します。

1. `/etc/systemd/journald.conf.d/olivares.conf` を作成して上限付きの永続保存を有効化します。

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. エンジンおよび一時セッションスコープの可読な ISO-8601 UTC ログを照会します。

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. SIEM パイプラインやローカルの `jq` トリアージ向けに構造化 JSON を出力します。

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. `WARN` および `ERROR` のみ抽出します。

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## ステップ 5: 分離設定、サービス健全性、ログ出力を検証する

drop-in または journald 設定を適用した後、次の検証を実行します。

```bash
# 1. ユニット構文と drop-in マージの検証
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. 稼働中ユニットの強化プロパティを確認
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. sd_notify 起動ステータスと直近の logfmt 行を確認
systemctl status olivares --no-pager

# 4. 組み込みホスト診断を実行（ユニット、drop-in、権限、syscall errno を検証）
sudo olivares doctor
```

期待される結果:

- `SystemCallErrorNumber=1`（`EPERM`）
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` が終了コード `0` で完了し、`service-unit`、`service-account`、`ownership`、`service-syscall-errno` がすべて `pass` となること。

## トラブルシューティング

| 症状 | 診断 | 修正 |
|---|---|---|
| 設定変更後に `olivares.service` が再起動しなくなった | `systemctl status olivares` に `status=15`（`RestartPreventExitStatus=15`）または `start-limit-hit` が表示される | `journalctl -u olivares -n 50 --no-pager` で原因を確認して設定やストアを修正し、`sudo systemctl reset-failed olivares` の後に `sudo systemctl start olivares` を実行 |
| 対話セッション端末が起動直後に閉じる | `sudo olivares doctor` が `service-syscall-errno` を報告する、または `systemctl show olivares -p SystemCallErrorNumber` が空 | drop-in で `SystemCallErrorNumber=EPERM` を復元するか競合するオーバーライドを削除し、`sudo systemctl daemon-reload && sudo systemctl restart olivares` を実行 |
| 中断されたロールバック後にサービスが起動しない | `ExecCondition` が `/var/lib/olivares-snapshots/rollback-in-progress` を検出し起動をスキップした | ロールバック手順を再実行してデータボリュームの復元を完了し、マーカーファイルを削除させる |
| `olivares doctor` が `service-overrides` で警告を出す | ネイティブ AgentOps レイアウト由来の `/etc/systemd/system/olivares.service.d/agentops.conf` が存在する | `systemctl cat olivares` で `HOME` と `ReadWritePaths` が現行レイアウトと一致しているか確認（手動編集された drop-in はアップグレード時も保持） |
| `OLIVARES_LOG_LEVEL=debug` にしても追加ログが出ない | 値の誤記、または `/etc/olivares/olivares.env` 編集後にサービスを再起動していない | `OLIVARES_LOG_LEVEL=debug`（有効値: `debug`, `info`, `warn`, `error`）を設定し、`sudo systemctl restart olivares` を実行 |

## セキュリティとガバナンス上の注意

- **ジャーナル閲覧範囲と初回起動トークン:** 多くの Linux ディストリビューションでは `adm`、`wheel`、`systemd-journal` グループのメンバーがシステムジャーナルを閲覧できます。このため Olivares AI は初回起動セットアップトークンを journald に出力しません。ホスト上で対話的に `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` を実行して発行してください。
- **環境ファイルへの平文シークレット禁止:** `OLIVARES_EXTRA_ARGS` や `/etc/olivares/olivares.env` にパスワードやトークンを直接記述せず、`file:<path>` または `store:<name>` 参照を使用して `systemctl show` や診断エクスポートでの漏えいを防いでください。
- **安全な監査チェックポイント:** `SIGKILL` 前に最終監査チェックポイントの書き出しとセッション停止状態の記録を完了できるよう、`KillMode=mixed` と `TimeoutStopSec=90s` を維持してください。

## よくある質問（FAQ）

### `olivares serve` に `--log-format=json` フラグはありますか？

いいえ。モード間でタイムスタンプやフィールド名が乖離しないよう、エンジンは `serve` と `quickstart` の双方で単一の UTC logfmt 形式（`time=…Z level=… msg=…`）に統一しています。systemd メタデータ付きの構造化 JSON が必要な場合は `journalctl -u olivares -o json` や journald 対応 SIEM シッパー（Fluent Bit、Vector、rsyslog など）を使用してください。

### `/usr/lib/systemd/system/olivares.service` を直接編集してもよいですか？

いいえ。パッケージ更新で `/usr/lib/systemd/system/` 配下は上書きされます。サイト固有の変更は必ず `sudo systemctl edit olivares` による `/etc/systemd/system/olivares.service.d/override.conf` と `/etc/olivares/olivares.env` に配置してください。

### アクティブなセッションを切断せずに TLS 証明書を再読み込みするにはどうすればよいですか？

`olivares.service` には `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'` が定義されています。`--tls-cert` および `--tls-key` で参照するファイルを更新した後、`sudo systemctl reload olivares` を実行してください。`/etc/olivares/olivares.env` 内の環境変数（`OLIVARES_PUBLIC_URL`、`OLIVARES_LOGIN_TRUSTED_PROXIES`、`OLIVARES_LOG_LEVEL` など）の変更には `sudo systemctl restart olivares` による完全な再起動が必要です。
