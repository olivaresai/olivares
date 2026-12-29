---
title: "Развёртывание и обновление устройства Olivares AI Server"
description: >-
  Подготовка защищённого устройства Olivares AI Server на базе AlmaLinux и
  SELinux, настройка носителей файлов ответов для автоматической установки,
  проверка режима SELinux Enforcing и сертификатов TLS/ACME, а также безопасное
  обновление на месте со снимками DR.
---

**Olivares AI Server**: это устанавливаемый системный образ на базе AlmaLinux, который разворачивает хост с редакцией **Olivares AI Community** (бесплатная, AGPL-3.0). Активация коммерческой лицензии на устройстве обновляет его на месте до **Olivares AI Engineer** (кокпит сессий, карта доступа, правила, навыки, база знаний, MCP-серверы, общие провайдеры, секреты сессий, локальная наблюдаемость) или **Olivares AI Business** (организационный SSO, доступы для отделов, управление рабочими станциями парка, пакеты соответствия, экспорт и хранение аудита). Автономные (air-gapped) установки и офлайн-пакеты обновлений требуют **Olivares AI Enterprise** (контракт).

## 1. Проверка образа устройства

Скачайте образ устройства (`olivares-appliance-server-amd64.iso`, `olivares-appliance-server-gnome-amd64.iso`, QCOW2 или OVA) и файл `SHA256SUMS-server` того же релиза, затем проверьте контрольную сумму перед загрузкой или импортом:

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Продолжайте только если `sha256sum` вывел `OK`. Таблицы для desktop ISO, QCOW2 и OVA приведены в [Проверка релиза](/ru/how-to/verify-a-release/#проверка-образа-server).

## 2. Установка в интерактивном режиме или с носителем файла ответов

Вы можете развернуть устройство интерактивно или передать носитель автоматической настройки:

- **Интерактивный запуск ISO / гипервизора:** Загрузите `olivares-appliance-server-amd64.iso` на физическом сервере, в Hyper-V (поколение 2, UEFI, не менее 2 vCPU, 2 ГиБ ОЗУ, диск 12 ГиБ) или VMware Workstation (UEFI, сетевой мост). Задайте пароль root или оставьте root заблокированным и используйте учётную запись администратора; пустое имя хоста принимает значение `olivares`.
- **Автоматическая установка ISO (носитель Kickstart):** Подключите том с меткой `OEMDRV`, содержащий файл Kickstart (`ks.cfg`), или передайте `inst.ks=<url-или-устройство>` в строке загрузки ядра для настройки имени хоста, сети, разметки дисков и начальных параметров `/etc/olivares/olivares.env`.
- **Образы виртуальных машин (носитель cloud-init):** Подключите seed-ISO `cidata` NoCloud (`user-data` и `meta-data`) при запуске образов QCOW2 или OVA, чтобы задать имя хоста, SSH-ключи и переменные `/etc/olivares/olivares.env` до первого запуска.

До первого запуска укажите публичный URL сервера в `/etc/olivares/olivares.env`, если пользователи будут открывать консоль по DNS-имени:

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

Откройте необходимые порты брандмауэра (`8443/tcp` для консоли и API, `8444/tcp` для gRPC-приёмника коллекторов; в образе Olivares AI Server правила брандмауэра также перенаправляют `443/tcp` на `8443/tcp`):

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Выпустите одноразовый токен первоначальной настройки в root-оболочке на устройстве и используйте его в браузере на другой машине по адресу `https://<address>:8443`:

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. Проверка режима SELinux Enforcing и изоляции на хосте

Olivares AI Server работает на AlmaLinux с SELinux в режиме `Enforcing`, политикой `targeted` и пакетом политики `olivares-selinux`. Убедитесь, что SELinux принудительно включён и пакет установлен:

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

Команда `getenforce` должна вернуть `Enforcing`. На хостах с принудительным SELinux:

- Зарегистрированные папки сессий и монтирования NFS (`olivares netfolder add`, Olivares AI Engineer) получают метку `olivares_workspace_t` (`system_u:object_r:olivares_workspace_t:s0`).
- Локальные среды запуска моделей на loopback разрешены на портах `11434` (Ollama), `1234` (LM Studio), `8000` (vLLM) и `8080` (`llama-server`). Если используется другой порт, разметьте его один раз от имени root:

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  Если команда выводит строку, у порта уже есть метка, и ничего не меняется. Если эта метка принадлежит другой службе, используйте другой порт: из-за смены метки та служба может лишиться своего порта.

Выполните `olivares doctor` от имени root, чтобы проверить SELinux, изоляцию сессий Landlock, ключ хранилища секретов и правила брандмауэра:

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. Настройка TLS и ACME DNS-01

При первом запуске сервер создаёт собственный центр сертификации (`Olivares AI local CA`) в `/var/lib/olivares` и отдаёт `/v1/server/ca.crt` и `/trust`, чтобы браузеры в сети могли ему доверять.

Чтобы заменить локальный УЦ корпоративным сертификатом или автоматическим продлением ACME DNS-01:

1. Включите **Настройки › Вход › Дополнительная проверка для административных действий** с кодом аутентификатора (`totp`) или `passkey` (обязательно перед изменением TLS или ACME).
2. Сохраните `https://`-адрес сервера в **Настройки › Адрес сервера** и войдите в CLI (`olivares login`).
3. Загрузите готовую цепочку PEM и ключ или настройте ACME DNS-01 (продлевается за 30 дней до истечения без открытия входящего публичного порта):

   ```sh
   # Вариант A: загрузить корпоративный или внешне обновлённый сертификат
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # Вариант B: автоматический ACME DNS-01 (пример Cloudflare; токен из файла)
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

Чтобы в любой момент вернуться к собственному УЦ сервера, выполните `olivares certificate acme remove --yes` (если ACME был включён) и `olivares certificate revert --yes`. Подробнее см. в [Смена порта и сертификата](/ru/how-to/change-port-and-certificate/).

## 5. Активация редакции (необязательно)

На Olivares AI Server активация лицензии обновляет устройство с **Olivares AI Community** до **Olivares AI Engineer** или **Olivares AI Business**, сохраняя `/var/lib/olivares` и `/etc/olivares/olivares.env`:

```sh
sudo olivares activate
```

Код завершения `0` означает, что лицензия на этом сервере установлена. Пока канал пакетов не отдаёт лицензированный пакет, сервер продолжает работать на **Olivares AI Community**: вывод сообщает об этом, указывает причину и следующую команду, а `olivares-edition.service` повторяет попытку каждые шесть часов. Неудавшийся переход завершается с другим кодом и указывает причину; лицензия остаётся установленной.

Чтобы позже вернуться к **Olivares AI Community**, освободите лицензию (`sudo olivares deactivate`) и запустите службу смены редакции устройства:

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

О файлах лицензий (`olivares license install`) и требованиях к снимкам PostgreSQL см. [Установка лицензии](/ru/how-to/install-a-license/).

## 6. Безопасное обновление на месте со снимками DR

:::caution[Создавайте резервную копию перед каждым обновлением]
`olivares dr backup` создаёт зашифрованный пакет аварийного восстановления с проверкой непрерывности журнала аудита. Всегда создавайте и проверяйте DR-копию **до** обновления, так как старый бинарный файл откажется работать с более новой версией схемы базы данных.
:::

1. Войдите как суперадминистратор (`sudo olivares login`) и создайте DR-копию в `/var/backups/olivares`:

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. Запустите службу обновления устройства. Обычная команда `olivares upgrade` на пакетных и appliance-установках завершается с кодом `2`, чтобы главным оставался менеджер пакетов:

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   На RPM-хостах с systemd обновление также сохраняет локальный снимок перед миграцией в `/var/lib/olivares/backups/pre-upgrade/` (хранятся 3 последних снимка).

3. После перезапуска службы проверьте версию, состояние хоста и готовность:

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. Если обновление не удалось и на Olivares AI Server требуется откат, выполните `olivares upgrade rollback` (licensed route; uses the snapshot taken by `olivares-appliance-update.service`), чтобы вернуть пакеты и данные к состоянию до обновления, либо восстановите пред-обновлённый пакет DR бинарным файлом предыдущего релиза по инструкциям [Обновление и откат](/ru/how-to/upgrade-and-rollback/#откат) и [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).
