---
title: "Усиление Linux-хоста: SSH, межсетевой экран и CIS"
description: >-
  Чек-лист усиления Linux-сервера для Olivares AI: SSH через бастион,
  правила default-deny nftables/ufw/firewalld, безопасный sysctl и подготовка к базовым профилям
  CIS/DISA STIG (не является формальным заявлением о соответствии).
---

Olivares AI поставляется с усиленным systemd-юнитом, включенным по умолчанию TLS
и изоляцией каждой сессии средствами операционной системы. Эти прикладные меры
опираются на защищенный Linux-хост. В этом руководстве описаны настройки уровня
хоста для серверов Ubuntu, Debian, Rocky Linux, AlmaLinux и RHEL с Olivares AI, которые не нарушают изоляцию сессий.

:::note[Область действия по редакциям]
Усиление хоста, изоляция сессий на уровне ОС, профили AppArmor,
`olivares doctor` и усиленный systemd-юнит применяются во **всех редакциях**
(Community, Engineer и Business). Усиленные **контейнерные образы FIPS и DISA
STIG**, пограничный коллектор по mTLS на порту `8444` и списки разрешенных сетей
доступны в **Olivares AI Business**. Установка в изолированном контуре (air-gap)
и офлайн-пакеты обновлений требуют контракта **Olivares AI Enterprise**. См.
[open core и лицензирование](/ru/explanation/open-core-and-licensing/).
:::

## 1. Ограничьте SSH через бастион с сертификатами или ключами

Никогда не открывайте порт `22/tcp` в публичный интернет и не разрешайте вход по
паролю на хосте, где хранится `/var/lib/olivares` (ключ подписи аудита,
запечатанное хранилище секретов и материалы TLS).

Создайте файл `/etc/ssh/sshd_config.d/90-olivares-hardening.conf`:

```text
# Только аутентификация по ключам или SSH-сертификатам
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# Ограничение проброса портов и неактивных сессий
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# Разрешить только выделенную группу администраторов
AllowGroups ops-admins
```

Если в организации работает внутренний удостоверяющий центр (CA) SSH, добавьте
`TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub`, чтобы операторы использовали
краткоживущие подписанные SSH-сертификаты через бастион вместо статических
ключей.

Проверьте конфигурацию перед перезагрузкой службы:

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. Настройте межсетевой экран с политикой запрета по умолчанию

Пакеты `.deb` и `.rpm` **не** открывают порты в межсетевом экране автоматически.
По умолчанию Olivares AI слушает `8443/tcp` (консоль и HTTP API) и `8444/tcp`
(gRPC-порт для коллекторов Business). Браузерам требуется только `8443/tcp`.
Если на том же хосте работает обратный прокси, привяжите Olivares AI к loopback
(`--listen 127.0.0.1:8443`) и откройте снаружи только `443/tcp`.

| Порт | Протокол | Назначение | Рекомендуемый источник |
|---|---|---|---|
| `22` | TCP | Администрирование SSH | Только подсеть бастиона или управления |
| `8443` | TCP | Консоль и HTTP API (TLS) | Обратный прокси, VPN или корпоративная LAN |
| `8444` | TCP | Пограничный коллектор gRPC (mTLS, Business) | Только подсети коллекторов (закрыт, если не используется) |

### Вариант A: `nftables` (запрет входящего трафика по умолчанию)

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # SSH только из подсети бастиона
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # Консоль/API Olivares AI из LAN или VPN
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # Опционально: пограничные коллекторы Business по mTLS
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

### Вариант B: `firewalld` (RHEL, AlmaLinux, Rocky Linux)

Пакеты `.deb` и `.rpm` содержат `/usr/lib/firewalld/services/olivares.xml`
(`8443/tcp` и `8444/tcp`). Для ограничения по подсетям используйте rich-правила
вместо глобального открытия портов:

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### Вариант C: `ufw` (Ubuntu и Debian)

Пакет `.deb` содержит профиль `/etc/ufw/applications.d/olivares` (`Olivares AI`).
Включите запрет входящих соединений по умолчанию и ограничьте доступ по подсетям:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

После настройки выполните `sudo olivares doctor`. Проверка `host-firewall`
подтвердит доступность настроенных портов без вывода секретов.

## 3. Безопасно примените базовые параметры ядра `sysctl`

Многие профили CIS Linux Benchmark и DISA STIG включают параметры `sysctl`.
Создайте `/etc/sysctl.d/90-olivares-hardening.conf`:

```ini
# Усиление сетевого стека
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

# Защита указателей ядра, dmesg, ptrace и ссылок ФС
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

Примените параметры:

```bash
sudo sysctl --system
```

:::caution[Сохраните изоляцию пространств имен Linux]
Olivares AI изолирует каждую сессию с помощью пространств имен Linux `user`,
`net` и `mnt` (плюс `pid`, `ipc`, `uts` на многопользовательских хостах и
`/dev/net/tun` для маршрутизации). **Не** устанавливайте
`kernel.unprivileged_userns_clone=0` или `user.max_user_namespaces=0` и **не**
добавляйте `ProtectKernelTunables=true` или `ProtectKernelLogs=true` в override
юнита `olivares`. Маскирование записей `/proc` не дает сессиям монтировать
собственный `/proc` на многопользовательских серверах. См.
[установка из пакетов](/ru/how-to/install-from-packages/).
:::

## 4. Включите автоматические обновления безопасности и защитите каталог данных

Поддерживайте ОС в актуальном состоянии без неконтролируемых крупных обновлений:

- **Debian / Ubuntu**: Установите `unattended-upgrades`, включите только
  источники безопасности в `/etc/apt/apt.conf.d/50unattended-upgrades` и
  запланируйте контролируемые перезагрузки.
- **RHEL / AlmaLinux / Rocky Linux**: Установите `dnf-automatic`, задайте
  `upgrade_type = security` и `apply_updates = yes` в `/etc/dnf/automatic.conf`,
  затем включите `dnf-automatic.timer`.

Проверьте владельца и права на `/var/lib/olivares`, чтобы только системная
учетная запись `olivares` могла читать ключи и секреты:

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

Каталог должен принадлежать `olivares:olivares` с правами `0700` или `0750`, а
файлы закрытых ключей (`audit-signing.key`, `secret-store.key`, `tls.key`)
должны иметь права `0600`.

## 5. Распределение ответственности для профилей CIS/DISA STIG

| Область контроля | Ответственность хоста (все редакции) | Уровень Olivares AI |
|---|---|---|
| Контроль доступа и MFA | SSH по ключам/сертификатам через бастион, `AllowGroups` | Passkeys, TOTP, политика step-up (все редакции); SSO, смарт-карты PIV/CAC, списки разрешенных сетей (Business) |
| Межсетевой экран и TLS | Default-deny `nftables`/`firewalld`/`ufw`, терминация TLS | TLS по умолчанию, привязка к loopback, mTLS на порту `8444` (Business) |
| Мандатный контроль доступа | SELinux enforcing или загруженные профили AppArmor | Поставляемые профили AppArmor для сессий (все редакции); усиленный systemd-юнит |
| Криптография и STIG | Криптополитики FIPS в ОС и `sysctl` CIS Level 1/2 | Контейнерные образы FIPS и DISA STIG (Business); журнал аудита с подписью Ed25519 (все редакции) |
| Целостность и аудит | Внешняя пересылка syslog/journal, правила `auditd` | `olivares audit verify` (все редакции); отправка в SIEM и WORM-архив (Business) |

Для регулируемых сред Kubernetes и контейнеров развертывайте контейнерные образы
FIPS/STIG **Olivares AI Business** по digest и проверяйте подписи релиза перед
внедрением. См. [проверка релиза](/ru/how-to/verify-a-release/) и
[установка в air-gap](/ru/how-to/air-gap-install/) (Olivares AI Enterprise).

## 6. Проверка после усиления

Выполните команды после внесения изменений на хосте:

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

Убедитесь, что `olivares doctor` возвращает `pass` для обязательных проверок,
`olivares audit verify` подтверждает целостность журнала, а `/readyz` отвечает
HTTP `200` с `"status":"ok"`.

## См. также

- [Усиление развертывания](/ru/how-to/security-hardening/): безопасные настройки приложения, утверждения и mTLS.
- [Установка из пакетов](/ru/how-to/install-from-packages/): профили межсетевого экрана и усиленный systemd-юнит.
- [Модель безопасности](/ru/explanation/security/security-model/): границы доверия и гарантии аудита.
- [Самостоятельный хостинг](/ru/how-to/self-hosting/): топологии обратного прокси и TLS.
