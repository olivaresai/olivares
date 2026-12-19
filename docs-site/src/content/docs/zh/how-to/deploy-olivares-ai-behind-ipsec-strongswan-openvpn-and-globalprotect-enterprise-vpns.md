---
title: "在 IPsec、strongSwan、OpenVPN 与 GlobalProtect 企业 VPN 后部署 Olivares AI"
description: >-
  仅通过企业 VPN 发布自托管 Olivares AI，涵盖分流隧道路由、保障 SSE 与
  WebSocket 稳定性的 MTU/MSS 钳制、内部 Split-DNS、一致的 TLS SAN 与通行密钥来源，
  以及零公网暴露验证。
---

许多受监管企业禁止将管理控制台暴露在公共互联网上: 即使置于身份感知代理之后: 并要求远程员工仅通过企业 VPN 访问内部工具。

本指南演示如何在 **strongSwan IKEv2/IPsec**、**OpenVPN Access Server**、**Palo Alto GlobalProtect** 与 **Cisco Secure Client (AnyConnect)** 之后发布自托管 Olivares AI 服务器，同时保持 Server-Sent Events (SSE) 实时流稳定、办公网与远程 VPN 通行密钥来源一致，并确保零公网暴露。

## 企业 VPN 平台对比

| VPN 平台 | 隧道传输 | 分流隧道控制 | Split-DNS 机制 | MTU / MSS 稳定性控制 |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | 精细 `local_ts` 流量选择器（`10.24.10.20/32`） | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | `nftables` TCP MSS 钳制（`1360` 字节）+ DPD |
| **OpenVPN Access Server** | UDP 1194（推荐）/ TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) + SSL 回退 | Gateway → Client Settings → Split Tunnel Include Route | Network Services → DNS 后缀与内部 DNS | 隧道接口 MTU（`1400`）+ 区域 MSS 调整 |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) + TLS 回退 | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. 将 Olivares AI 绑定到私有地址与规范 FQDN

切勿在公网接口上暴露 Olivares AI。声明办公网与 VPN 用户共同访问的唯一规范企业 FQDN（例如 `https://ai.corp.example`），上传内部 PKI 签发的证书，并按需将控制台切换至 `443` 端口（参阅[更改端口和证书](/zh/how-to/change-port-and-certificate/)）。

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

在**设置 → 登录与安全**中启用管理员额外验证（身份验证器代码或通行密钥）后，按需更改端口并上传 Subject Alternative Name (SAN) 包含 `DNS:ai.corp.example` 的企业证书链：

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### 通行密钥与 TLS SAN 来源一致性

WebAuthn 通行密钥在密码学上绑定至依赖方主机名（如 `ai.corp.example`）。请严格遵守以下三条规则：

1. **全网唯一规范 FQDN：** 办公网 LAN DNS 与 VPN Split-DNS 必须均将 `ai.corp.example` 解析为 `10.24.10.20`。切勿为 VPN 单独分配 `ai-vpn.corp.example` 别名或直接使用 IP 地址: 浏览器拒绝在裸 IP 上使用通行密钥，也不会匹配不同来源下注册的凭据。
2. **所有受管终端信任企业根 CA：** 通过 MDM 将内部签发 CA 推送至 Windows、macOS 与 Linux 信任库，消除浏览器证书警告（参阅[在您的网络上安装 Olivares AI](/zh/how-to/install-on-your-network/)）。
3. **保持 `OLIVARES_PUBLIC_URL` 一致：** 确保声明的 URL 与通过 VPN 访问的协议、主机名和端口完全一致。

## 2. 配置分流隧道路由与内部 Split-DNS

### strongSwan IKEv2/IPsec (`swanctl.conf`)

仅向已认证的远程客户端推送 Olivares AI 子网（或 `/32` 主机路由）以及内部 DNS 解析器：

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

在 UDP 上采用路由式三层 TUN 模式，显式推送路由、内部 DNS 与 MSS 钳制，防止 SSE 流在家庭宽带 PPPoE 链路上卡死：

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

### Palo Alto GlobalProtect 与 Cisco Secure Client

- **GlobalProtect：** 在 **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel** 中将 `10.24.10.20/32` 添加至 **Access Route (Include)**，在 **Network Services** 中配置内部 DNS（`10.24.0.53`）与后缀 `corp.example`，将隧道接口 MTU 设为 `1400` 并在 VPN 安全区启用 TCP MSS 调整。
- **Cisco Secure Client (AnyConnect)：** 分配包含 `split-tunnel-policy tunnelspecified` 的组策略并关联放行 `10.24.10.20/32` 及内部 DNS 的 ACL，设置 `split-dns value corp.example`，保持 DTLS 启用，并在网关端配置 `sysopt connection tcpmss 1360`。

## 3. 通过 MTU/MSS 钳制防止 SSE 与 WebSocket 中断

Olivares AI 使用长连接 HTTPS Server-Sent Events (SSE) 和 WebSocket 传输实时会话活动。在 IPsec ESP + UDP NAT-T + 家庭 PPPoE（`1492` 字节）路径下，若中间防火墙丢弃 ICMP Fragmentation Needed 报文，过大的 TLS 记录会触发 Path MTU 黑洞。

在 VPN 网关（或面向 VPN 的 Olivares AI 主机接口）上钳制 TCP MSS，使双向连接协商安全报文段大小：

```bash
# nftables：将往返 VPN 客户端地址池的 TCP MSS 钳制为 1360 字节。
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

若 VPN 网关与 Olivares AI 之间存在内部反向代理（如 nginx），请针对 SSE 路由关闭缓冲并将读取超时设为高于 DPD 周期（`proxy_buffering off;`、`proxy_read_timeout 3600s;`、HTTP/1.1 keep-alive）。

## 4. 限制主机防火墙并验证零公网暴露

在 Olivares AI 服务器上仅向办公网 LAN 与 VPN 客户端地址池开放 TCP `443`（或 `8443`），并仅向采集器子网开放 gRPC 端口 `8444`：

```bash
# firewalld 示例：仅放行 VPN 地址池与 LAN 管理子网
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

从服务器本机与外部未连接 VPN 的网络验证监听端口、暴露策略及外部不可达性：

```bash
# 1. 确认 Olivares AI 仅监听 RFC 1918 私有地址，而非 0.0.0.0 或公网 IP。
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. 检查 Olivares AI 暴露与防火墙诊断状态。
sudo olivares doctor

# 3. 从未连 VPN 的外部主机确认 DNS 无解析且 TCP 超时。
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## 运维验证清单

- [ ] `ss -ltn` 确认 Olivares AI 的 HTTP/HTTPS 与 gRPC 监听仅绑定至内部私有地址。
- [ ] 公共递归 DNS 不返回 `ai.corp.example` 的任何 A/AAAA 记录；仅在连接 VPN 后由内部 Split-DNS 解析。
- [ ] 已上传的 TLS 证书 SAN 匹配 `ai.corp.example` 并可正常链至企业根 CA，无浏览器警告。
- [ ] 在办公网 LAN 注册的通行密钥可通过企业 VPN 正常登录（反之亦然）。
- [ ] 启用 `mssfix` / TCP MSS 钳制（`1360`）后，经 VPN 的实时会话流（SSE/WebSocket）持续稳定运行至少 15 分钟无中断。
- [ ] `olivares doctor` 通过 `console-exposure` 与 `host-firewall` 检查，且管理员额外验证已启用。
- [ ] VPN 外的公网边界探测确认零公网暴露。

## 另请参阅

- [在您的网络上安装 Olivares AI](/zh/how-to/install-on-your-network/)
- [更改端口和证书](/zh/how-to/change-port-and-certificate/)
- [在局域网外访问控制台](/zh/how-to/remote-console/)
- [加固部署](/zh/how-to/security-hardening/)
- [自托管](/zh/how-to/self-hosting/)
- [安全模型](/zh/explanation/security/security-model/)
