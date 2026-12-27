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

Используйте этот вариант на хосте, где не работает ни `firewalld`, ни `ufw`. Если на вашем хосте работает один из них, используйте вариант B или C.

Правила составляют одну таблицу, `inet olivares`, для соединений, входящих на сам хост. Правила Docker, fail2ban и других программ остаются без изменений, и соединение должно пройти их все.

#### Запишите файл со своими значениями

Посмотрите, откуда приходит ваша сессия SSH и какой порт у сервера SSH:

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

Первая команда выводит ваш адрес, ваш порт, адрес хоста и его порт SSH. Сохраните файл ниже как `/etc/nftables.d/olivares.nft` (папку создаёт `sudo mkdir -p /etc/nftables.d`) и замените пять значений в его начале. Ваш адрес должен входить в `admin4` или `admin6`: для всех остальных адресов таблица закрывает SSH. Если в вашей сети нет IPv6, оставьте два значения IPv6: это адреса для примеров, которых ни у кого нет.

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

Таблица отбрасывает каждое соединение, которое в ней не названо. Для контейнеров и виртуальных машин хоста это в том числе порты, которые публикует Docker, если клиент приходит по IPv6, а также DNS и DHCP, которые хост даёт сетям Podman и гостям libvirt. Уберите `#` в строках, которые нужны вашему хосту. Порты, которые публикуют по IPv4 контейнеры, запущенные от root, она не ограничивает: такие соединения пересылаются и не приходят на сам хост. Публикуйте такой порт на `127.0.0.1` или на одном адресе хоста либо ограничьте его в цепочке Docker `DOCKER-USER`.

#### Загрузите его с возможностью отката

Первая команда проверяет файл, вторая удаляет таблицу через пять минут, а третья загружает её. Каждая команда выполняется, только если предыдущая завершилась успешно:

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

Не закрывайте эту сессию. Со своего компьютера откройте вторую сессию SSH (и по IPv6, если вы его используете) и консоль. Если всё работает, оставьте таблицу:

```bash
sudo systemctl stop olivares-nft-undo.timer
```

Если не работает, подождите. Примерно через пять минут таблица будет удалена, и вы сможете исправить файл и загрузить его снова. Повторяйте эти шаги при каждом изменении файла. Если описанный ниже юнит уже включён, после удаления таблицы он по-прежнему показывает `active`. Загружена ли таблица, показывает `sudo nft list table inet olivares`.

#### Загружайте его при каждом запуске

Сохраните этот юнит как `/etc/systemd/system/olivares-nft@.service`. Он загружает и удаляет только ту таблицу, имя которой стоит после `@`:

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

Включите его для этой таблицы:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

Не включайте `nftables.service` для этой таблицы. Когда эта служба останавливается или перезапускается, например при обновлении её пакета, она удаляет все правила хоста, включая правила Docker. Если она уже загружает ваши собственные правила, юнит загружает эту таблицу снова после каждого перезапуска службы. Чтобы убрать таблицу, выполните `sudo systemctl disable --now olivares-nft@olivares`. Если в файле есть ошибка, перечитывание, перезапуск или остановка юнита оставляют загруженную таблицу без изменений. При запуске хоста таблица ещё не загружена, поэтому с ошибкой в файле он запустится без неё. Перед перезагрузкой хоста проверьте файл командой `sudo nft -c -f /etc/nftables.d/olivares.nft`.

#### Замените файл из более ранней версии

До версии 1.0.5<!-- release-fixed --> включительно файл в этом руководстве начинался с `flush ruleset`. Эта строка при каждой загрузке удаляет правила других программ, например Docker и fail2ban. Кроме того, файл разрешал SSH только из сети для примеров и поэтому мог закрыть вам доступ по SSH. Чтобы перейти на новый файл:

1. Загрузите новую таблицу и включите её юнит, как описано выше. Старая таблица продолжает фильтровать до шага 3. Если на хосте работает `firewalld` или `ufw`, выполните вместо этого шага вариант B или C.
2. Удалите `flush ruleset` и старую таблицу из старого файла: обычно это `/etc/nftables.conf` или `/etc/sysconfig/nftables.conf`. Если в файле больше ничего нет, выполните `sudo systemctl disable nftables` без `--now`, потому что остановка этой службы удаляет все правила хоста.
3. Удалите старую таблицу по имени: `inet filter` в этом руководстве, `inet olivares_host`, `inet olivares_sovereign`, `inet olivares_filter` или `inet olivares_mesh` в других. Она закрывала и порты, которые ваши контейнеры публикуют по IPv4, а новая таблица этого не делает: сначала ограничьте их, как описано выше. Сначала посмотрите на неё, потому что имя `inet filter` используют и другие программы:

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. Перезагрузите хост. Если сейчас это невозможно, перезапустите программы, правила которых удалил старый файл. Перезапуск Docker перезапускает и его контейнеры. Пропустите программы, которых нет на вашем хосте:

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   Если Docker перезапускается без хоста, его значение по умолчанию для пересылаемых соединений остаётся `accept`. Перезагрузка хоста возвращает `drop`, если только файл в `/etc/sysctl.d` не включает `net.ipv4.ip_forward`. Перезагрузите хост как можно скорее.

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

Эти настройки берут обновления безопасности операционной системы и ни одного релиза
Olivares AI: см. [Автоматические обновления](/ru/how-to/install-from-packages/#автоматические-обновления).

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
