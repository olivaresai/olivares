---
title: "Linux 名前空間でコーディングエージェントを封じ込める"
description: >-
  Olivares AI が Linux の user、mount、network 名前空間、Landlock、
  seccomp-BPF、pasta/slirp4netns、SELinux、AppArmor を使って各コーディング
  エージェントセッションを分離する方法。
---

共有 Linux ホスト上で自律型コーディングツールを実行するには、セッション、ユーザー、
およびホストエンジン間に強固な OS レベルの境界が必要です。**Olivares AI Community**
には、デフォルトですべてのセッションに対する完全な OS 封じ込めが含まれています。
各ユーザーはプライベートなホームを保持し、セッションはホストおよび他のユーザーから
分離されます。

## セッションごとの封じ込めレイヤー

Olivares AI が起動するすべての Linux セッションは、複数のカーネル分離プリミティブを
重ねる専用の封じ込めヘルパーを経由します。

| レイヤー | メカニズム | ブロック対象 |
|---|---|---|
| **user / mount 名前空間** | セッションごとの新規 user / mount 名前空間 | ファイルシステムの可視性と UID/GID マッピングをホストおよび他セッションから分離します。 |
| **Landlock LSM** | カーネル Landlock ルールセット（Linux 5.13+） | ファイルシステムアクセスを明示的な `ReadOnly`、`ReadWrite`、`Protect`、`Sealed`、`NoDelete` グラントに制限します（`.git` ロックファイルのリネーム等の `KeepWritable` 例外を含む）。 |
| **ケーパビリティと `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` とケーパビリティセットの削除 | setuid バイナリや残存 Linux ケーパビリティによる権限昇格を防止します。 |
| **Seccomp-BPF** | `amd64` および `arm64` 向けシステムコールフィルター | `setns`、`unshare`、`ptrace`、`process_vm_readv`、`process_vm_writev`、`pidfd_getfd`、`io_uring_*`、`clone3`、x32 ABI 呼び出し、および未接続の `AF_UNIX` データグラムソケットペアをブロックします。 |
| **network 名前空間** | `169.254.1.0/24` リンクローカルアドレスを持つ分離 netns | セッションのソケットをホストのループバック（`127.0.0.1`）、クラウドメタデータ（`169.254.169.254`）、および `10.0.2.0/24` から分離します。 |

## `pasta`（`passt`）と `slirp4netns` によるネットワークルーティング

ネットワークアクセスを持つセッションでは、エンジンがセッションの network 名前空間内の
`/dev/net/tun` 上にユーザーモードのネットワークスタックを接続します。

- **`pasta`（`passt` パッケージ）** がインストールされている場合は優先的に使用され、
  `--no-map-gw` かつインバウンドポート転送（`-T`/`-U`）なしで起動されます。
- **`slirp4netns`** は `pasta` が利用できない場合のフォールバックとして使用され、
  `--disable-host-loopback` 付きで起動されます。

ホストのループバックはセッション名前空間に決してマップされないため、エージェントが
ローカルデータベースやエンジンの内部リスナーに直接到達することはできません。
`169.254.1.3` への DNS クエリはホストのリゾルバーへ中継され、HTTP(S) トラフィックは
セッション egress プロキシを通過するため、プロバイダーキーはサーバー上に留まります。
オフラインモードでは、セッションは外部ルートのない空の network 名前空間を維持します。

## EL 10、Fedora、openSUSE での SELinux

SELinux を `targeted` enforcing モードで実行する RPM ベースディストリビューションでは、
`olivares-selinux` パッケージが `container-selinux` および `passt-selinux` とともに
`olivares` ポリシーモジュール（優先度 200）をインストールします。

- 他のホストサービスのラベルを変更することなく、Olivares AI エンジン、セッション
  ヘルパー、ターミナル、AI ツール、データディレクトリを専用ドメインに封じ込めます。
- `passt-selinux`（`pasta_t`）を使用し、enforcing モード下でも `pasta` がセッション
  名前空間にユーザーモードネットワークを接続できるようにします。
- `olivares_engine_bind_http`（ポート `8443`）や
  `olivares_engine_connect_local_models`（ポート `1234`、`8000`、`8080`）などの
  ブール値を提供し、どちらもデフォルトで有効です。

ホスト上の SELinux ステータスを確認します。

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## Ubuntu 24.04+ および Debian 13+ での AppArmor

Ubuntu 24.04+ および新しい Debian カーネルは、デフォルトで非特権 user 名前空間を
制限しています。Olivares AI は AppArmor プロファイル（`/usr/bin/olivares` 用の
`olivares-engine`）を同梱しており、ホスト全体の非特権 user 名前空間制限をそのまま
維持したまま、エンジンのセッションサンドボックスにのみ `userns` を許可します。

プロファイルが読み込まれていることを確認します。

```bash
sudo aa-status | grep olivares-engine
```

## ホストの前提条件を確認する

1. **カーネル Landlock:** Linux カーネル 5.13 以降で、カーネル LSM リストに
   `landlock` が有効になっていること。
2. **TUN デバイス:** `/dev/net/tun` が存在すること（コンテナ内でエンジンを実行する
   場合は `--device /dev/net/tun` で渡すこと）。
3. **ユーザーモードネットワークスタック:** `passt`（`pasta` を提供）または
   `slirp4netns` をインストールすること。
4. **強制アクセス制御:** EL 10 / Fedora / openSUSE では SELinux を `Enforcing` に
   保ち、Ubuntu 24.04+ / Debian 13+ では `olivares-engine` AppArmor プロファイルを
   有効に保つこと。

## 関連項目

- [デプロイメントをハードニングする](/ja/how-to/security-hardening/):
  セキュアなデフォルトと承認ゲート。
- [脅威モデル](/ja/explanation/security/threat-model/): 資産、信頼境界、
  カバレッジティア。
