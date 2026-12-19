---
title: "Развёртывание Olivares AI за корпоративными VPN IPsec, strongSwan, OpenVPN и GlobalProtect"
description: >-
  Опубликуйте самостоятельно развёрнутый Olivares AI исключительно через
  корпоративные VPN с маршрутизацией split-tunnel, ограничением MTU/MSS для
  стабильности SSE и WebSocket, внутренним split-DNS, согласованными SAN TLS и
  источниками passkey, а также проверкой нулевой внешней доступности.
---

Многие регулируемые организации запрещают публикацию административных консолей
в публичном интернете, даже за прокси с проверкой идентичности, и требуют,
чтобы удалённые сотрудники обращались к внутренним инструментам исключительно
через корпоративный VPN.

Это руководство показывает, как опубликовать самостоятельно развёрнутый сервер
Olivares AI за **strongSwan IKEv2/IPsec**, **OpenVPN Access Server**, **Palo
Alto GlobalProtect** и **Cisco Secure Client (AnyConnect)**, сохранив
стабильность потоков Server-Sent Events (SSE), единую работу passkey в офисе и
удалённо, а также нулевую внешнюю доступность.

## Сравнение корпоративных VPN-платформ

| VPN-платформа | Транспорт туннеля | Управление split-tunnel | Механизм split-DNS | Настройка стабильности MTU / MSS |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | Узкий селектор трафика `local_ts` (`10.24.10.20/32`) | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | Ограничение TCP MSS через `nftables` (`1360` байт) + DPD |
| **OpenVPN Access Server** | UDP 1194 (предпочтительно) / TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) с резервом SSL | Gateway → Client Settings → Split Tunnel Include Route | Network Services → суффикс DNS и внутренний DNS | MTU туннельного интерфейса (`1400`) + коррекция MSS зоны |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) с резервом TLS | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. Привяжите Olivares AI к приватному адресу и каноническому FQDN

Никогда не публикуйте Olivares AI на публичном сетевом интерфейсе. Задайте
единое каноническое корпоративное доменное имя FQDN, которое будут открывать
пользователи и в офисе, и через VPN (например, `https://ai.corp.example`),
загрузите сертификат внутренней PKI и при необходимости перенесите консоль на
порт `443` (см. [изменение порта и сертификата](/ru/how-to/change-port-and-certificate/)).

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

После включения дополнительной административной проверки (код аутентификатора
или passkey) в разделе **Настройки → Вход и безопасность** перенесите порт при
необходимости и загрузите корпоративную цепочку сертификатов, в Subject
Alternative Name (SAN) которой указан `DNS:ai.corp.example`:

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### Согласованность источника passkey и TLS SAN

Passkey WebAuthn криптографически привязаны к имени хоста проверяющей стороны
(`ai.corp.example`). Строго соблюдайте три правила:

1. **Один канонический FQDN везде:** и офисный LAN DNS, и VPN split-DNS должны
   разрешать `ai.corp.example` в `10.24.10.20`. Не создавайте отдельный
   VPN-псевдоним вроде `ai-vpn.corp.example` и не используйте «голый» IP-адрес -
   браузеры не допускают passkey по IP и не сопоставят учётные данные другого
   источника.
2. **Доверие к корпоративному корневому CA на всех управляемых устройствах:**
   разверните внутренний выпускающий CA в хранилищах доверия Windows, macOS и
   Linux через MDM, чтобы браузеры не показывали предупреждений (см.
   [установка Olivares AI в вашей сети](/ru/how-to/install-on-your-network/)).
3. **Согласованность `OLIVARES_PUBLIC_URL`:** объявленный адрес должен точно
   совпадать со схемой, именем хоста и портом, открываемыми по VPN.

## 2. Настройте маршрутизацию split-tunnel и внутренний split-DNS

### strongSwan IKEv2/IPsec (`swanctl.conf`)

Передавайте аутентифицированным удалённым клиентам только подсеть Olivares AI
(или маршрут `/32`) и внутренние DNS-резолверы:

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

Используйте маршрутизируемый режим TUN уровня L3 поверх UDP с явной передачей
маршрутов, внутреннего DNS и ограничением MSS, чтобы потоки SSE не зависали на
домашних каналах PPPoE:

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

### Palo Alto GlobalProtect и Cisco Secure Client

- **GlobalProtect:** в разделе **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel** добавьте `10.24.10.20/32` в **Access Route (Include)**, укажите внутренний DNS (`10.24.0.53`) и суффикс `corp.example` в **Network Services**, а также задайте MTU туннельного интерфейса `1400` и включите коррекцию TCP MSS в зоне VPN.
- **Cisco Secure Client (AnyConnect):** назначьте групповую политику с `split-tunnel-policy tunnelspecified` и ACL, разрешающим `10.24.10.20/32` и внутренний DNS, задайте `split-dns value corp.example`, оставьте DTLS включённым и настройте `sysopt connection tcpmss 1360` на головном узле.

## 3. Исключите зависания SSE и WebSocket с помощью ограничения MTU/MSS

Olivares AI использует долгоживущие HTTPS-соединения Server-Sent Events (SSE) и
WebSocket для потоковой передачи активности сессии. Поверх IPsec ESP + UDP
NAT-T + домашнего PPPoE (`1492` байта) крупные TLS-записи вызывают «чёрную
дыру» Path MTU, когда промежуточные межсетевые экраны отбрасывают пакеты ICMP
Fragmentation Needed.

Ограничьте TCP MSS на VPN-шлюзе (или на интерфейсе хоста Olivares AI со стороны
VPN), чтобы обе стороны согласовывали безопасный размер сегмента:

```bash
# nftables: ограничить TCP MSS до 1360 байт для трафика от/к клиентским пулам VPN.
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

Если между VPN-шлюзом и Olivares AI стоит внутренний обратный прокси (например,
nginx), отключите буферизацию для маршрутов SSE и установите таймаут чтения выше
интервала DPD (`proxy_buffering off;`, `proxy_read_timeout 3600s;`, HTTP/1.1
keep-alive).

## 4. Ограничьте межсетевой экран хоста и проверьте нулевую внешнюю доступность

Разрешите доступ к TCP `443` (или `8443`) на сервере Olivares AI только из
офисной сети LAN и пулов VPN-клиентов, а порт gRPC `8444`: только из подсетей
коллекторов:

```bash
# Пример для firewalld: допустить только пул VPN и административную подсеть LAN
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

Проверьте слушающие сокеты, политику доступности и недоступность из внешней сети:

```bash
# 1. Убедиться, что Olivares AI слушает только приватный адрес RFC 1918.
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Проверить диагностику доступности и межсетевого экрана Olivares AI.
sudo olivares doctor

# 3. С внешнего хоста без VPN убедиться, что DNS не разрешается, а TCP завершается по таймауту.
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## Операционный чек-лист проверки

- [ ] `ss -ltn` подтверждает, что HTTP/HTTPS и gRPC слушатели Olivares AI привязаны только к внутренним приватным адресам.
- [ ] Публичный рекурсивный DNS не возвращает записей A/AAAA для `ai.corp.example`; внутренний split-DNS разрешает имя только при подключённом VPN.
- [ ] SAN загруженного TLS-сертификата совпадает с `ai.corp.example` и корректно выстраивает цепочку к корпоративному корневому CA без предупреждений браузера.
- [ ] Passkey, зарегистрированный в офисной LAN, без ошибок выполняет вход через корпоративный VPN (и наоборот).
- [ ] Потоковая передача активной сессии (SSE/WebSocket) работает без обрывов не менее 15 минут через VPN при активном `mssfix` / ограничении TCP MSS (`1360`).
- [ ] `olivares doctor` проходит проверки `console-exposure` и `host-firewall`, а дополнительная административная проверка включена.
- [ ] Внешние проверки без VPN подтверждают нулевую публичную доступность.

## См. также

- [Установка Olivares AI в вашей сети](/ru/how-to/install-on-your-network/)
- [Изменение порта и сертификата](/ru/how-to/change-port-and-certificate/)
- [Доступ к консоли за пределами LAN](/ru/how-to/remote-console/)
- [Укрепление развёртывания](/ru/how-to/security-hardening/)
- [Самостоятельный хостинг](/ru/how-to/self-hosting/)
- [Модель безопасности](/ru/explanation/security/security-model/)
