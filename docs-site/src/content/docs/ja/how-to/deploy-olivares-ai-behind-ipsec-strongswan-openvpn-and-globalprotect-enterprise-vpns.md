---
title: "IPsec、strongSwan、OpenVPN、GlobalProtect 企業 VPN 配下に Olivares AI を展開する"
description: >-
  スプリットトンネルルーティング、SSE と WebSocket の安定性を保つ MTU/MSS
  クランピング、内部スプリット DNS、TLS SAN とパスキーオリジンの一貫性、
  および公開露出ゼロ検証を備え、企業 VPN 経由のみでセルフホスト Olivares AI を公開します。
---

規制対象企業の多くは、ID 認識型プロキシ配下であっても管理コンソールのパブリックインターネット公開を禁止しており、リモート従業員が社内ツールへ接続する経路を企業 VPN のみに限定しています。

本プレイブックでは、**strongSwan IKEv2/IPsec**、**OpenVPN Access Server**、**Palo Alto GlobalProtect**、および **Cisco Secure Client (AnyConnect)** の配下にセルフホスト型 Olivares AI を展開し、Server-Sent Events (SSE) ストリームの安定性、社内 LAN とリモート環境間でのパスキーの一貫性、および外部公開ゼロを維持する手順を解説します。

## 企業 VPN プラットフォーム比較

| VPN プラットフォーム | トンネル転送 | スプリットトンネル制御 | スプリット DNS 方式 | MTU / MSS 安定化設定 |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | 限定的な `local_ts` トラフィックセレクター（`10.24.10.20/32`） | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | `nftables` TCP MSS クランピング（`1360` バイト）+ DPD |
| **OpenVPN Access Server** | UDP 1194（推奨）/ TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) + SSL フォールバック | Gateway → Client Settings → Split Tunnel Include Route | Network Services → DNS サフィックスと内部 DNS | トンネルインターフェース MTU（`1400`）+ ゾーン MSS 調整 |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) + TLS フォールバック | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. プライベートアドレスと正規 FQDN に Olivares AI をバインドする

パブリックインターフェース上で Olivares AI を公開しないでください。社内 LAN と VPN の両方から同じ正規企業 FQDN（例: `https://ai.corp.example`）で開けるよう宣言し、内部 PKI 発行の証明書を登録したうえで、必要に応じてコンソールをポート `443` へ変更します（[ポートと証明書の変更](/ja/how-to/change-port-and-certificate/) を参照）。

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

**設定 → サインインとセキュリティ** で管理者向け追加確認（認証アプリコードまたはパスキー）を有効にした後、必要に応じてポートを変更し、Subject Alternative Name (SAN) に `DNS:ai.corp.example` を含む企業証明書チェーンをアップロードします。

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### パスキーと TLS SAN のオリジン一貫性

WebAuthn パスキーは依存当事者ホスト名（例: `ai.corp.example`）へ暗号的に紐づきます。次の 3 原則を厳守してください。

1. **全経路で単一の正規 FQDN を使用する:** 社内 LAN DNS と VPN スプリット DNS の双方が `ai.corp.example` を `10.24.10.20` へ解決するようにします。`ai-vpn.corp.example` のような VPN 専用エイリアスや生 IP アドレスは使わないでください。ブラウザーは IP アドレスでパスキーを拒否し、別オリジンの認証情報も一致しません。
2. **すべての管理端末で企業ルート CA を信頼する:** Windows、macOS、Linux の信頼ストアへ MDM 経由で内部発行 CA を配布し、証明書警告をなくします（[ネットワークへのインストール](/ja/how-to/install-on-your-network/) を参照）。
3. **`OLIVARES_PUBLIC_URL` を一致させる:** 宣言した URL のスキーム、ホスト名、ポートが VPN 経由で開くアドレスと完全に一致することを確認します。

## 2. スプリットトンネルルーティングと内部スプリット DNS を構成する

### strongSwan IKEv2/IPsec (`swanctl.conf`)

認証済みリモートクライアントへ Olivares AI のサブネット（または `/32` ホストルート）と内部 DNS リゾルバーのみを配布します。

```ini
connections {
  corp-remote-access {
    version = 2
    pools = vpn-pool-v4
    dpd_delay = 30s
    dpd_timeout = 120s
    local {
      auth = pubkey
      certs = vpn-gw.corp.example.crt
      id = vpn.corp.example
    }
    remote {
      auth = eap-radius
      eap_id = %any
    }
    children {
      olivares-split {
        local_ts = 10.24.10.20/32, 10.24.0.53/32
        esp_proposals = aes256gcm16-prfsha384-ecp384
        rekey_time = 1h
      }
    }
  }
}

pools {
  vpn-pool-v4 {
    addrs = 10.99.0.0/22
    dns = 10.24.0.53
    25 = corp.example
  }
}
```

### OpenVPN Access Server

家庭向け PPPoE 回線などでも SSE ストリームが途切れないよう、UDP 上のルーティング TUN モードで明示的なルート配布、内部 DNS、および MSS クランピングを設定します。

```text
dev tun
proto udp
port 1194
topology subnet
server 10.99.4.0 255.255.252.0
push "route 10.24.10.20 255.255.255.255"
push "route 10.24.0.53 255.255.255.255"
push "dhcp-option DNS 10.24.0.53"
push "dhcp-option DOMAIN corp.example"
tun-mtu 1500
mssfix 1360
keepalive 10 60
```

### Palo Alto GlobalProtect および Cisco Secure Client

- **GlobalProtect:** **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel** で **Access Route (Include)** に `10.24.10.20/32` を追加し、**Network Services** で内部 DNS（`10.24.0.53`）とサフィックス `corp.example` を設定します。トンネルインターフェース MTU は `1400` とし、VPN ゾーンで TCP MSS 調整を有効化します。
- **Cisco Secure Client (AnyConnect):** `split-tunnel-policy tunnelspecified` を設定したグループポリシーに `10.24.10.20/32` および内部 DNS を許可する ACL を紐づけ、`split-dns value corp.example` を指定します。DTLS を有効のままにし、ヘッドエンドで `sysopt connection tcpmss 1360` を構成します。

## 3. MTU/MSS クランピングで SSE・WebSocket の停止を防ぐ

Olivares AI はライブセッションのストリーミングに長寿命の HTTPS Server-Sent Events (SSE) と WebSocket を使用します。IPsec ESP + UDP NAT-T + PPPoE（`1492` バイト）環境では、経路上のファイアウォールが ICMP Fragmentation Needed を破棄すると、大きな TLS レコードで Path MTU ブラックホールが発生します。

VPN ゲートウェイ（または VPN 側の Olivares AI ホストインターフェース）で TCP MSS を制限し、双方向で安全なセグメントサイズをネゴシエートします。

```bash
# nftables: VPN クライアントプール発着トラフィックの TCP MSS を 1360 バイトへ固定する。
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

VPN ゲートウェイと Olivares AI の間に内部リバースプロキシ（nginx など）を配置する場合は、SSE ルートのバッファリングを無効化し、読み取りタイムアウトを DPD 間隔より十分長く設定してください（`proxy_buffering off;`、`proxy_read_timeout 3600s;`、HTTP/1.1 keep-alive）。

## 4. ホストファイアウォールを制限し公開露出ゼロを検証する

Olivares AI サーバーの TCP `443`（または `8443`）を社内 LAN と VPN クライアントプールのみへ制限し、gRPC ポート `8444` はコレクターサブネットのみに限定します。

```bash
# firewalld の例: VPN プールと LAN 管理サブネットのみ許可
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

リスナー、公開ポリシー、および外部からの到達不能性をサーバー側と外部ネットワーク双方から検証します。

```bash
# 1. Olivares AI が RFC 1918 プライベートアドレスのみにバインドされていることを確認する。
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Olivares AI の公開状態とファイアウォール診断を確認する。
sudo olivares doctor

# 3. VPN 未接続の外部ホストから DNS が引けず TCP がタイムアウトすることを確認する。
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## 運用検証チェックリスト

- [ ] `ss -ltn` で Olivares AI の HTTP/HTTPS および gRPC リスナーが内部プライベートアドレスのみにバインドされている。
- [ ] 公開リゾルバーで `ai.corp.example` の A/AAAA レコードが返らず、VPN 接続時のみ内部スプリット DNS で解決される。
- [ ] アップロード済み TLS 証明書の SAN が `ai.corp.example` と一致し、ブラウザー警告なしで企業ルート CA へ検証される。
- [ ] 社内 LAN で登録したパスキーが企業 VPN 経由でも問題なくサインインできる（逆も同様）。
- [ ] `mssfix` / TCP MSS クランピング（`1360`）有効下で、VPN 経由のライブセッションストリーム（SSE/WebSocket）が 15 分以上中断なく継続する。
- [ ] `olivares doctor` の `console-exposure` および `host-firewall` が合格し、管理者向け追加確認が有効である。
- [ ] VPN 外からの外部プローブで公開露出ゼロが確認されている。

## 関連ページ

- [ネットワークへのインストール](/ja/how-to/install-on-your-network/)
- [ポートと証明書の変更](/ja/how-to/change-port-and-certificate/)
- [LAN 外からコンソールへアクセスする](/ja/how-to/remote-console/)
- [デプロイメントの強化](/ja/how-to/security-hardening/)
- [セルフホスティング](/ja/how-to/self-hosting/)
- [セキュリティモデル](/ja/explanation/security/security-model/)
