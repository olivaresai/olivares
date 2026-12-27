---
title: Развертывание Olivares AI на openSUSE Leap 16.0 с помощью Zypper
description: >-
  Установка Olivares AI на openSUSE Leap 16.0 из подписанного репозитория Zypper: проверка
  ключа, настройка межсетевого экрана, проверка изоляции, обновление и удаление.
draft: false
---

В этом руководстве описаны развертывание и эксплуатация Olivares AI в виде защищенной службы `systemd` на **openSUSE Leap 16.0** из подписанного репозитория `https://packages.olivares.ai`.

:::note[Подтвержденная ОС и редакции]
Перед публикацией каждый релиз устанавливают через `zypper` и запускают на **openSUSE Leap 16.0**. openSUSE Leap 16.1, openSUSE Tumbleweed и SUSE Linux Enterprise Server в эту проверку не входят. **Olivares AI Community** (бесплатно, AGPL-3.0) устанавливается без лицензии и включает изоляцию сессий средствами ОС, журнал аудита с подписью Ed25519 и резервное копирование/восстановление. **Olivares AI Engineer** и **Olivares AI Business** активируются лицензией на том же хосте: см. [Установка лицензии](/ru/how-to/install-a-license/). Ни одна редакция не ограничивает число пользователей.
:::

## 1. Проверка и импорт OpenPGP-ключа репозитория

Olivares AI публикует подписанный репозиторий `rpm-md` по адресу `https://packages.olivares.ai` для `x86_64` и `aarch64`. Перед подключением репозитория скачайте OpenPGP-ключ, проверьте его SHA-256 и отпечаток и импортируйте в базу RPM. Выполняйте команды в POSIX-совместимой оболочке (`bash`, `sh` или `zsh`, но не `fish`):

```bash
# Убедиться, что curl и gpg2 установлены
sudo zypper --non-interactive install curl gpg2

# Скачать ключ по пути, указанному в olivares.repo
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Проверить контрольную сумму SHA-256; при несовпадении удалить файл
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# Подтвердить отпечаток OpenPGP: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Импортировать проверенный ключ в базу RPM
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Поскольку файл репозитория указывает на локальный файл `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` с параметрами `gpgcheck=1` и `repo_gpgcheck=1`, последующие обновления никогда не загружают новый ключ из сети без вашего участия.

## 2. Добавление репозитория Zypper и установка Olivares AI

Эта команда сохраняет файл репозитория в `/etc/zypp/repos.d/`, обновляет метаданные, устанавливает и запускает `olivares`. Она повторяет описанные выше шаги с ключом, поэтому работает и сама по себе:

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

На хостах с политикой SELinux targeted (по умолчанию в openSUSE Leap 16.0) пакет `olivares` автоматически подтягивает `olivares-selinux`. Установка создает непривилегированного системного пользователя и группу `olivares` (`/usr/sbin/nologin`), каталог `/var/lib/olivares` (`0750`), `/etc/olivares/olivares.env` (`config|noreplace`) и `/usr/lib/systemd/system/olivares.service`, а на работающем хосте `systemd` включает и запускает службу.

### Резервный вариант: установка проверенных RPM-файлов из GitHub Release

Если вместо репозитория Zypper вы устанавливаете скачанные файлы GitHub Release, сначала проверьте их: см. [Проверка загруженного релиза](/ru/how-to/verify-a-release/). Поскольку релиз подписывает `checksums.txt`, а не каждый отдельный `.rpm`, указывайте `--allow-unsigned-rpm` только после успешной криптографической проверки:

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

На 64-битных хостах ARM замените `amd64` на `arm64`.

## 3. Открытие портов межсетевого экрана и проверка изоляции

По умолчанию Olivares AI слушает `:8443` (HTTPS-консоль и REST API) и `:8444` (gRPC API, которым пользуются сборщики). Пакет поставляет описание службы `firewalld` в `/usr/lib/firewalld/services/olivares.xml`, но не открывает порты автоматически:

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Чтобы ограничить прослушивание loopback за собственным обратным прокси, задайте `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` в `/etc/olivares/olivares.env` и перезапустите службу.

### Проверка усиления systemd, Landlock, SELinux и точки монтирования scratch

Проверьте состояние службы и запустите `olivares doctor` от имени root для проверки системной установки:

```bash
sudo systemctl status olivares
sudo olivares doctor
```

Убедитесь, что `/var/lib/olivares` не смонтирован с опцией `noexec` (встроенные коннекторы по умолчанию распаковываются в `/var/lib/olivares/tmp`):

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

Если присутствует `noexec`, создайте каталог на разделе без `noexec` с владельцем `olivares:olivares` (`0750`) и задайте `Environment=TMPDIR=...` и `ReadWritePaths=...` через `sudo systemctl edit olivares`, не редактируя напрямую `/usr/lib/systemd/system/olivares.service`.

Ключевые уровни изоляции ОС на openSUSE Leap 16.0:

| Уровень | Обеспечиваемая защита |
| --- | --- |
| Юнит `systemd` | Работает от `olivares` с `NoNewPrivileges=true`, `ProtectSystem=full`, `PrivateDevices=true` (возвращен только `/dev/net/tun`), `RestrictSUIDSGID=true`, `UMask=0027` и фильтрацией системных вызовов `@system-service`. |
| SELinux (`olivares-selinux`) | Запускает движок в собственном домене (`olivares_t`), а инструменты агентов, команды и терминалы — в изолированных доменах (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`). |
| Landlock | Ограничивает запись каждой сессии каталогом сессии, приватным каталогом инструмента и временным каталогом; блокирует собственные файлы сервера в `/var/lib/olivares` и `/etc/olivares`. |
| Сетевые пространства имен | Запускает каждую сессию в собственном сетевом пространстве имен за сессионным прокси с фильтром сокетов; блокирует собственный loopback сервера, его собственные адреса и службу метаданных облака (`169.254.169.254`). |

## 4. Первичная настройка администратора

В пакетах `systemd` одноразовый токен первичной настройки никогда не записывается в журнал. Сгенерируйте его от имени root в терминале:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Команда выводит адрес страницы настройки, в котором уже есть токен. Откройте этот адрес в браузере и создайте первую учетную запись администратора. После настройки проверьте подписанный журнал аудита:

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

При использовании PostgreSQL или нескольких организаций добавьте `--tenant <tenant-id>`.

## 5. Обновление и удаление

На хосте с пакетной установкой файлом `/usr/bin/olivares` управляет Zypper. Команда `olivares upgrade` завершается с кодом `2` вместо перезаписи пакетного файла, тогда как `olivares upgrade --check` безопасно показывает доступные версии без изменений на диске.

Обновление через Zypper:

```bash
# Проверить доступные обновления без изменений на диске
sudo olivares upgrade --check

# Обновить метаданные репозитория и пакет через Zypper
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` не устанавливает новые рекомендуемые пакеты. Если автономный конвертер документов еще не установлен, добавьте его один раз командой `sudo zypper install olivares-documents`.

Перед миграцией схемы при обновлении пакета или смене редакции Olivares AI создает снимок в `/var/lib/olivares/backups/pre-upgrade/` (хранит 3 последних завершенных снимка) и перезапускает службу, только если она уже была запущена. При использовании PostgreSQL вместо SQLite перед обновлением установите `pg_dump` и укажите `--admin-dsn=file:<path>` в `OLIVARES_EXTRA_ARGS` файла `/etc/olivares/olivares.env`.

Перед удалением пакетов или переносом хоста создайте резервную копию ([Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)) и просмотрите план удаления:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# Удаление пакета по умолчанию сохраняет данные и конфигурацию:
sudo zypper remove olivares
```

Если вы изменили `/etc/olivares/olivares.env`, файл сохраняется как `/etc/olivares/olivares.env.rpmsave`; при повторной установке пакет возвращает его на место.

Удаление `olivares-selinux` корректно удаляет модуль политики и локальные записи SELinux, восстанавливая стандартные метки файлов. При обновлении модуль, записи и метки сохраняются.

## См. также

- [Установка из пакета](/ru/how-to/install-from-packages/)
- [Проверка загруженного релиза](/ru/how-to/verify-a-release/)
- [Обновление и откат](/ru/how-to/upgrade-and-rollback/)
- [Усиление защиты развертывания](/ru/how-to/security-hardening/)
- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)
- [Установка в изолированной среде (air-gap)](/ru/how-to/air-gap-install/)
