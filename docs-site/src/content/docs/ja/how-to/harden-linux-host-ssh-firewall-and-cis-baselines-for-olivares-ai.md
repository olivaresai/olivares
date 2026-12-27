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

`firewalld` も `ufw` も動いていないホストではこの選択肢を使います。どちらかが動いている場合は、選択肢 B または C を使ってください。

ルールは、ホスト自体に入ってくる接続のための 1 つのテーブル `inet olivares` です。Docker、fail2ban などのプログラムのルールはそのまま残り、接続はそのすべてを通過する必要があります。

#### 自分の値でファイルを書く

SSH セッションの接続元と、SSH サーバーのポートを確認します。

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

最初のコマンドは、あなたのアドレス、ポート、ホストのアドレス、ホストの SSH ポートを表示します。次のファイルを `/etc/nftables.d/olivares.nft` として保存し（フォルダーは `sudo mkdir -p /etc/nftables.d` で作成します）、先頭の 5 つの値を置き換えてください。あなたのアドレスは `admin4` か `admin6` に含まれている必要があります。それ以外のアドレスからの SSH は閉じられます。ネットワークに IPv6 がない場合は、2 つの IPv6 の値をそのままにしてください。誰も使っていない例示用アドレスです。

```nft
#!/usr/sbin/nft -f

# Replace these five values before you load the file.
define ssh_port = 22
define admin4 = { 198.51.100.0/24 }
define admin6 = { 2001:db8:100::/64 }
define users4 = { 203.0.113.0/24 }
define users6 = { 2001:db8:200::/64 }

# Replace this table and no other.
add table inet olivares
delete table inet olivares

table inet olivares {
  chain input {
    type filter hook input priority filter + 10; policy drop;

    iifname "lo" accept
    ct state established,related accept

    # IPv6 does not work without these messages: never limit them.
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert, mld-listener-query } accept
    ct state invalid drop

    # Answers to a host that gets its address from DHCP
    udp sport 67 udp dport 68 accept
    ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept

    # SSH
    ip saddr $admin4 tcp dport $ssh_port accept
    ip6 saddr $admin6 tcp dport $ssh_port accept

    # Olivares AI console and API
    ip saddr $users4 tcp dport 8443 accept
    ip6 saddr $users6 tcp dport 8443 accept

    # Olivares AI Business: collectors over mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    # A port that Docker publishes, for clients that come over IPv6
    # tcp dport 8080 accept

    # DNS for Podman networks, DNS and DHCP for libvirt guests
    # iifname "podman*" meta l4proto { tcp, udp } th dport 53 accept
    # iifname "virbr*" meta l4proto { tcp, udp } th dport { 53, 67 } accept

    # Errors and ping
    icmp type { destination-unreachable, time-exceeded, parameter-problem } accept
    icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem } accept
    icmp type echo-request limit rate 10/second accept
    icmpv6 type echo-request limit rate 10/second accept
  }
}
```

このテーブルは、名前を挙げていない接続をすべて破棄します。ホスト上のコンテナーや仮想マシンについては、クライアントが IPv6 で接続するときに Docker が公開するポートと、ホストが Podman ネットワークや libvirt ゲストに提供する DNS と DHCP も含まれます。ホストに必要な行の `#` を外してください。root が起動したコンテナーが IPv4 で公開するポートは、このテーブルでは制限されません。その接続は転送されるもので、ホスト自体には届かないためです。そのようなポートは `127.0.0.1` またはホストの 1 つのアドレスで公開するか、Docker の `DOCKER-USER` チェーンで制限してください。

#### 元に戻る手段を用意して読み込む

1 つ目のコマンドはファイルを検査し、2 つ目は 5 分後にテーブルを削除し、3 つ目はテーブルを読み込みます。各コマンドは、直前のコマンドが成功した場合だけ実行されます。

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

このセッションは開いたままにします。自分のコンピューターから 2 つ目の SSH セッションを開始し（IPv6 を使っている場合は IPv6 でも）、コンソールを開きます。両方とも動けば、テーブルを残します。

```bash
sudo systemctl stop olivares-nft-undo.timer
```

動かない場合は待ってください。約 5 分後にテーブルが削除されるので、ファイルを直して読み込み直せます。ファイルを変更するたびに同じ手順を行ってください。後述のユニットをすでに有効にしている場合、テーブルが削除された後もユニットは `active` と表示されます。テーブルが読み込まれているかどうかは `sudo nft list table inet olivares` で確認できます。

#### 起動のたびに読み込む

次のユニットを `/etc/systemd/system/olivares-nft@.service` として保存します。`@` の後に名前を書いたテーブルだけを読み込み、削除します。

```ini
[Unit]
Description=Firewall table inet %i
DefaultDependencies=no
After=local-fs.target nftables.service ufw.service
Wants=network-pre.target
Before=network-pre.target
PartOf=nftables.service
ReloadPropagatedFrom=nftables.service
# A restart that systemd refuses as one too many would leave the host without the table.
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/nftables.d/%i.nft
ExecReload=/usr/sbin/nft -f /etc/nftables.d/%i.nft
# A file with an error keeps the table that is loaded, also on a restart.
ExecStop=/bin/sh -c '/usr/sbin/nft -c -f /etc/nftables.d/%i.nft && /usr/sbin/nft delete table inet %i'

[Install]
WantedBy=sysinit.target
```

このテーブルに対して有効にします。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

このテーブルのために `nftables.service` を有効にしないでください。このサービスは、パッケージの更新時などに停止または再起動すると、Docker のものも含めてホスト上のすべてのルールを削除します。すでに自分のルールをこのサービスで読み込んでいる場合は、サービスが再起動するたびに、このユニットがテーブルを読み込み直します。テーブルを取り除くには `sudo systemctl disable --now olivares-nft@olivares` を実行します。ファイルに誤りがある場合、ユニットの再読み込み、再起動、停止を行っても、読み込み済みのテーブルはそのまま残ります。ホストの起動時にはまだテーブルが読み込まれていないため、ファイルに誤りがあると、このテーブルなしで起動します。ホストを再起動する前に、`sudo nft -c -f /etc/nftables.d/olivares.nft` でファイルを検査してください。

#### 以前のバージョンのファイルを置き換える

バージョン 1.0.5<!-- release-fixed --> まで、このガイドのファイルは `flush ruleset` で始まっていました。これは読み込むたびに Docker や fail2ban など、ほかのプログラムのルールを削除します。また、SSH を例示用ネットワークからしか許可しなかったため、SSH に接続できなくなるおそれがありました。新しいファイルに移るには、次の手順を行います。

1. 上記のとおり新しいテーブルを読み込み、ユニットを有効にします。古いテーブルは手順 3 までフィルターを続けます。ホストで `firewalld` または `ufw` が動いている場合は、この手順の代わりに選択肢 B または C を行います。
2. 古いファイル（通常は `/etc/nftables.conf` または `/etc/sysconfig/nftables.conf`）から `flush ruleset` と古いテーブルを取り除きます。ファイルにほかに何もなければ、`sudo systemctl disable nftables` を `--now` なしで実行します。このサービスを停止すると、ホスト上のすべてのルールが削除されるためです。
3. 古いテーブルを名前で削除します。このガイドでは `inet filter`、ほかのガイドでは `inet olivares_host`、`inet olivares_sovereign`、`inet olivares_filter`、`inet olivares_mesh` です。古いテーブルは、コンテナーが IPv4 で公開するポートも閉じていましたが、新しいテーブルは閉じません。上記の方法で先に制限してください。`inet filter` という名前はほかのプログラムも使うため、先に内容を確認してください。

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. ホストを再起動します。今は再起動できない場合は、古いファイルがルールを削除したプログラムを再起動します。Docker を再起動すると、そのコンテナーも再起動します。ホストにないプログラムは省いてください。

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   ホストを再起動せずに Docker だけを再起動すると、転送される接続の既定値は `accept` のままです。ホストを再起動すると `drop` に戻りますが、`/etc/sysctl.d` のファイルが `net.ipv4.ip_forward` を有効にしている場合は戻りません。できるだけ早くホストを再起動してください。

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

これらの設定が対象とするのはオペレーティングシステムのセキュリティ更新で、Olivares AI のリリースは含まれません。[自動更新](/ja/how-to/install-from-packages/#自動更新)を参照してください。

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
