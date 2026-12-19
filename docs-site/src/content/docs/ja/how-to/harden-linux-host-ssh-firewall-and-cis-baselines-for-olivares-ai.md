---
title: "SSH・ファイアウォール・CISベースラインによるLinuxホスト強化"
description: >-
  Olivares AI 本番Linuxホスト向け強化チェックリスト: SSHバスティオン接続、nftables/ufw/firewalldのデフォルト拒否、安全なsysctl設定、CIS/DISA STIG ベースライン向け準備（正式な適合宣言ではありません）。
---

Olivares AIは強化されたsystemdユニット、デフォルトで有効なTLS、および各セッションのOS隔離を備えています。これらのアプリケーション制御は、基盤となるLinuxホストが適切に強化されていることを前提としています。本ガイドでは、セッション隔離を壊さずにOlivares AI の本番Ubuntu、Debian、Rocky Linux、AlmaLinux、またはRHELサーバーに適用すべきホスト層の設定を解説します。

:::note[エディション適用範囲]
ホスト強化、OSセッション隔離、AppArmorプロファイル、`olivares doctor`、および強化済みsystemdユニットは**すべてのエディション**（Community、Engineer、Business）に適用されます。強化済み**FIPSおよびDISA STIGコンテナイメージ**、ポート`8444`でのmTLSエッジコレクター、およびネットワーク許可リストは**Olivares AI Business**の機能です。エアギャップ導入とオフライン更新バンドルには**Olivares AI Enterprise**契約が必要です。詳細は[オープンコアとライセンス](/ja/explanation/open-core-and-licensing/)を参照してください。
:::

## 1. バスティオン経由の証明書または鍵認証でSSHを制限する

`/var/lib/olivares`（監査署名鍵、封印シークレットストア、TLS資材を保管するデータディレクトリ）を保持するホストでは、ポート`22/tcp`をインターネットに公開せず、パスワード認証を禁止してください。

`/etc/ssh/sshd_config.d/90-olivares-hardening.conf`にドロップイン設定を作成します:

```text
# 鍵またはSSH証明書認証のみを許可
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# 転送機能とアイドルセッションを制限
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# 専用の運用グループのみを許可
AllowGroups ops-admins
```

組織で内部SSH認証局（CA）を運用している場合は、`TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub`を追加し、静的鍵の代わりにバスティオン経由で発行された短命の署名済みSSH証明書で認証してください。

設定を検証してからリロードします:

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. ホストファイアウォールのデフォルト拒否ルールを設定する

`.deb`および`.rpm`パッケージのインストールでは、ファイアウォールポートは自動的に開放されません。デフォルトでは、Olivares AIは`8443/tcp`（コンソールおよびHTTP API）と`8444/tcp`（Businessエッジコレクター向けgRPCリスナー）で待ち受けます。ブラウザに必要なのは`8443/tcp`のみです。同一ホスト上でリバースプロキシを運用する場合は、Olivares AIをループバック（`--listen 127.0.0.1:8443`）にバインドし、外部には`443/tcp`のみを許可してください。

| ポート | プロトコル | 用途 | 推奨送信元範囲 |
|---|---|---|---|
| `22` | TCP | SSH管理 | バスティオンまたは管理サブネットのみ |
| `8443` | TCP | コンソールおよびHTTP API（TLS） | リバースプロキシ、VPN、または社内LAN |
| `8444` | TCP | エッジコレクターgRPC（mTLS、Business） | コレクターサブネットのみ（未使用時は閉鎖） |

### 選択肢A: `nftables`（受信デフォルト拒否）

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # バスティオンサブネットからのSSHのみ許可
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # LANまたはVPNからのOlivares AIコンソール/API
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # 任意: Businessエッジコレクター向けmTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    icmp type { echo-request, destination-unreachable, time-exceeded } limit rate 10/second accept
    icmpv6 type { echo-request, nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert } limit rate 10/second accept
  }

  chain forward {
    type filter hook forward priority 0; policy drop;
  }

  chain output {
    type filter hook output priority 0; policy accept;
  }
}
```

### 選択肢B: `firewalld`（RHEL、AlmaLinux、Rocky Linux）

`.deb`および`.rpm`パッケージには`/usr/lib/firewalld/services/olivares.xml`（`8443/tcp`および`8444/tcp`）が含まれます。送信元制限付きのデフォルト拒否を適用するには、全体開放ではなくリッチルールを使用します:

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### 選択肢C: `ufw`（UbuntuおよびDebian）

`.deb`パッケージには`/etc/ufw/applications.d/olivares`（`Olivares AI`）プロファイルが含まれます。受信デフォルト拒否を設定し、サブネット単位で許可します:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

適用後、`sudo olivares doctor`を実行して検証します。`host-firewall`チェックは、シークレットを出力せずにファイアウォールがリスナーを許可しているかを確認します。

## 3. 基本カーネル `sysctl` 強化を安全に適用する

多くのCIS Linux BenchmarkおよびDISA STIGプロファイルには`sysctl`ルールが含まれます。`/etc/sysctl.d/90-olivares-hardening.conf`にネットワークおよびカーネル強化設定を記述します:

```ini
# ネットワークスタック強化
net.ipv4.conf.all.rp_filter = 1
net.ipv4.conf.default.rp_filter = 1
net.ipv4.tcp_syncookies = 1
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.default.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv4.conf.default.accept_source_route = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0

# カーネルポインタ、dmesg、ptrace、ファイルシステムリンク強化
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

設定を反映します:

```bash
sudo sysctl --system
```

:::caution[Linux名前空間による隔離を維持する]
Olivares AIは各セッションをLinuxの`user`、`net`、`mnt`名前空間（マルチユーザーホストではさらに`pid`、`ipc`、`uts`およびセッションルーティング用`/dev/net/tun`）で隔離します。`kernel.unprivileged_userns_clone=0`や`user.max_user_namespaces=0`を設定**しないでください**。また、`olivares` systemdユニットのオーバーライドに`ProtectKernelTunables=true`や`ProtectKernelLogs=true`を追加**しないでください**。`/proc`エントリをマスクすると、マルチユーザーサーバー上でセッションが独自の`/proc`をマウントできなくなります。詳細は[パッケージからのインストール](/ja/how-to/install-from-packages/)を参照してください。
:::

## 4. 自動セキュリティ更新の有効化とデータディレクトリの保護

稼働中のセッションを予期せず中断するメジャーアップグレードを避けつつ、OSを最新に保ちます:

- **Debian / Ubuntu**: `unattended-upgrades`を導入し、`/etc/apt/apt.conf.d/50unattended-upgrades`でセキュリティソースのみを有効化し、メンテナンスウィンドウでの計画再起動を設定します。
- **RHEL / AlmaLinux / Rocky Linux**: `dnf-automatic`を導入し、`/etc/dnf/automatic.conf`で`upgrade_type = security`および`apply_updates = yes`を設定して`dnf-automatic.timer`を有効化します。

`/var/lib/olivares`の所有者と権限を確認し、`olivares`サービスユーザーのみが鍵と封印シークレットを読み取れる状態を維持します:

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

ディレクトリは`olivares:olivares`所有・モード`0700`または`0750`とし、秘密鍵ファイル（`audit-signing.key`、`secret-store.key`、`tls.key`）は`0600`を維持してください。

## 5. CIS/DISA STIG ベースラインに対する責任分界

| 管理領域 | ホスト側の責務（全エディション） | Olivares AI層 |
|---|---|---|
| アクセス制御とMFA | バスティオン経由SSH鍵/証明書、`AllowGroups` | パスキー、TOTP、ステップアップポリシー（全エディション）；SSO、PIV/CACスマートカード、ネットワーク許可リスト（Business） |
| ホストファイアウォールとTLS | `nftables`/`firewalld`/`ufw`デフォルト拒否、TLS終端 | デフォルトTLS有効、ループバックバインド、ポート`8444` mTLS（Business） |
| 強制アクセス制御 | SELinux EnforcingまたはAppArmorプロファイル適用 | 同梱AppArmorセッションプロファイル（全エディション）；強化済みsystemdユニット |
| 暗号およびSTIGベースライン | OS FIPS暗号ポリシー、CIS Level 1/2 `sysctl` | FIPSおよびDISA STIGコンテナイメージ（Business）；Ed25519署名監査台帳（全エディション） |
| 完全性と監査証跡 | 外部へのsyslog/journal転送、`auditd`ルール | `olivares audit verify`（全エディション）；SIEM転送およびWORMアーカイブ（Business） |

規制対象のKubernetesまたはコンテナ環境では、**Olivares AI Business**のFIPS/STIGコンテナイメージをダイジェスト指定でデプロイし、展開前にリリース署名を検証してください。[リリースの検証](/ja/how-to/verify-a-release/)および[エアギャップ導入](/ja/how-to/air-gap-install/)（Olivares AI Enterprise）を参照してください。

## 6. 強化後の検証チェックリスト

ホスト変更後に以下を実行します:

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

`olivares doctor`の必須チェックがすべて`pass`となり、`olivares audit verify`が署名済み監査台帳を検証し、`/readyz`がHTTP `200`かつ`"status":"ok"`を返すことを確認してください。

## 関連ドキュメント

- [デプロイメントの強化](/ja/how-to/security-hardening/): アプリケーション既定値、承認ゲート、mTLS。
- [パッケージからのインストール](/ja/how-to/install-from-packages/): 同梱ファイアウォールプロファイルと強化済みsystemdユニット。
- [セキュリティモデル](/ja/explanation/security/security-model/): 信頼境界と監査保証。
- [セルフホスティング](/ja/how-to/self-hosting/): リバースプロキシおよびTLS構成。
