---
title: "Проверка изоляции SELinux, AppArmor и systemd"
description: >-
  Проверка принудительного режима SELinux и доменов targeted-политики,
  профилей AppArmor для пользовательских пространств имён в Ubuntu, директив
  усиления systemd и non-root границ файловой системы для пакетных установок
  Olivares AI на Linux.
---

**Редакция:** Пакетная непривилегированная учётная запись `olivares`, усиленный юнит systemd `olivares.service`, пакет targeted-политики SELinux `olivares-selinux` (модуль `olivares`), профиль AppArmor `olivares-engine` для пользовательских пространств имён в Ubuntu, посессионная изоляция Landlock и пространств имён Linux, а также проверки `olivares doctor` включены в **Olivares AI Community** и каждую более старшую редакцию. **Olivares AI Engineer** и **Olivares AI Business** сохраняют ту же модель изоляции хоста Linux, добавляя управляемую среду выполнения, управление и соответствие требованиям (Business добавляет контейнерные артефакты FIPS/STIG, экспорт аудита SIEM/WORM и экспорт состояния безопасности). **Olivares AI Enterprise** (контракт) охватывает офлайн-зеркала для изолированных сред (air-gap), несколько юридических лиц и несколько активных экземпляров. На устройстве Olivares AI Server пакет `olivares-appliance-selinux` (модуль `olivares_appliance`) сопровождает `olivares-selinux` для изоляции сервисов и портов самого устройства.

## Как Olivares AI разделяет наблюдение за изоляцией и принудительное ограничение deny-closed

Проверка изоляции Linux-хоста требует чётко различать то, что администратор *инспектирует* вне тракта данных, и то, что ядро и движок *принудительно блокируют* при нарушении границ:

- **Внеполосное наблюдение:** Команды `sudo olivares doctor`, `systemctl show olivares`, `ps -eZ`, `semodule -lfull`, `getsebool`, `aa-status`, `stat` и `ausearch -m AVC` проверяют состояние изоляции, контексты SELinux, профили AppArmor, параметры systemd и отказы ядра, не вмешиваясь в трафик агентов и консоли.
- **Принудительное ограничение deny-closed:** В режиме SELinux `Enforcing` движок (`olivares_t`) и его дочерние домены (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`, `olivares_container_hook_t`, `olivares_container_relay_t`) ограничены мандатным контролем доступа ядра (с изоляцией MCS для `olivares_tool_t` и `olivares_cmd_t`). Перед запуском любого инструмента агента или stdio MCP-сервера движок сбрасывает `CAP_NET_BIND_SERVICE` и применяет Landlock и пространства имён Linux для каждой сессии; на ядре без Landlock (или без требуемых пространств имён) запуск сессии **отклоняется по принципу deny-closed**, а не выполняется без изоляции. Аналогично хуки с проверкой через движок (например, хуки Claude Code) блокируют выполнение по принципу deny-closed, когда движок недоступен.

## Границы редакций

| Возможность | Community | Engineer | Business | Enterprise (контракт) |
|---|---|---|---|---|
| Пакетная учётная запись `olivares`, усиленный юнит `olivares.service`, targeted-политика `olivares-selinux`, профиль AppArmor `olivares-engine`, Landlock + пространства имён на сессию, проверки `sudo olivares doctor` | Да | Да | Да | Да |
| Локальные трассировки и метрики, привязка секретов управляемых MCP, выдача секретов сессии отдельным пользователям | Нет | Да | Да | Да |
| Контейнерные артефакты FIPS/STIG, оснастка OpenSCAP, экспорт аудита SIEM/WORM, экспорт состояния безопасности | Нет | Нет | Да | Да |
| Офлайн-зеркала air-gap, несколько юридических лиц, несколько активных экземпляров | Нет | Нет | Нет | Да |

## Обзор уровней изоляции Linux

| Уровень | Пакетный артефакт или юнит | Обеспечиваемая граница | Область дистрибутивов |
|---|---|---|---|
| **Targeted-политика SELinux** | `olivares-selinux` (CIL-модуль `olivares`, приоритет 200) | Изолирует `/usr/bin/olivares` (`olivares_exec_t` → `olivares_t`), инструменты агентов (`olivares_tool_t`), команды (`olivares_cmd_t`), терминалы (`olivares_terminal_t`) и каталоги данных (`/var/lib/olivares`, `/etc/olivares`, `/run/olivares`) | Семейство RHEL, Fedora, AlmaLinux, openSUSE Leap |
| **Профиль AppArmor** | `/etc/apparmor.d/usr.bin.olivares` (`packaging/apparmor/olivares-engine.conf`) | Разрешает `userns` для `/usr/bin/olivares` на хостах с ограничением непривилегированных пользовательских пространств имён без выдачи привилегий хоста | Хосты Ubuntu / Debian с ограничением AppArmor `userns` |
| **Профиль конвертера документов** | `/etc/apparmor.d/olivares-documents` (пакет `olivares-documents`); `olivares_documents_t` в политике SELinux | Разрешает конвертеру документов только чтение собственного Python, системных библиотек и шрифтов: без записи, сети, других программ, домашних каталогов и данных сервера | Хосты Ubuntu / Debian с AppArmor; хосты с SELinux |
| **Усиление юнита systemd** | `/usr/lib/systemd/system/olivares.service` | Non-root `olivares:olivares`, `NoNewPrivileges=true`, только `CAP_NET_BIND_SERVICE` (сбрасывается у дочерних процессов), `ProtectSystem=full`, `PrivateDevices=true` + `/dev/net/tun`, `RestrictNamespaces`, фильтр системных вызовов `@system-service` с `SystemCallErrorNumber=EPERM`, `UMask=0027` | Хосты `.deb` и `.rpm` под systemd |
| **Посессионный Landlock и пространства имён** | Применяется внутри процесса до `exec` инструмента/MCP | Ограничивает запись каждой сессии её рабочим каталогом, каталогом инструмента и временной директорией; изолирует пространства имён user, net, mnt, pid и ipc; запрещает доступ к ключевым файлам `/var/lib/olivares` и `/etc/olivares` | Все Linux-хосты с ядром, поддерживающим Landlock |
| **Non-root разграничение файловой системы** | Скрипты после установки (`postinstall.sh`) | `/var/lib/olivares` принадлежит `olivares:olivares` (`0750`), `/etc/olivares/olivares.env` - `root:olivares` (`0640`), `/var/lib/olivares-package` - `root` | Пакеты `.deb`, `.rpm` и `.apk` (OpenRC) |

:::note[Alpine Linux и OpenRC]
Пакет `.apk` работает под управлением OpenRC от имени непривилегированной учётной записи `olivares` и сохраняет разграничение прав файловой системы (`/var/lib/olivares`, `/etc/olivares/olivares.env`, `/var/log/olivares.log`), однако директивы песочницы systemd под OpenRC не применяются.
:::

## Предварительные требования

- Хост Linux с Olivares AI, установленным из официальных пакетов `.rpm`, `.deb` или `.apk` (см. [Установка из пакетов Linux](/ru/how-to/install-from-packages/)).
- Права `root` или `sudo` для проверки системных юнитов, хранилища политик SELinux, состояния AppArmor и владельцев `/var/lib/olivares`.
- На хостах с targeted-политикой SELinux: установленные `policycoreutils`, `policycoreutils-python-utils`, `container-selinux`, `passt-selinux` и `olivares-selinux`.

## Шаг 1: Запустите `olivares doctor` с правами root

На пакетной установке всегда запускайте `olivares doctor` через `sudo`, чтобы проверялась системная установка (`/var/lib/olivares`, `/usr/lib/systemd/system/olivares.service`, SELinux и межсетевой экран хоста), а не ваш личный каталог:

```bash
sudo olivares doctor
```

Проверьте результаты следующих проверок изоляции:

| Проверка doctor | Что проверяется |
|---|---|
| `selinux-confinement` | Работает ли запущенный процесс движка в домене `olivares_t` на хосте с SELinux |
| `selinux-policy` | Загружен ли и актуален ли установленный модуль политики `olivares-selinux` |
| `selinux-tool-home-check` | Имеют ли домашние каталоги инструментов ожидаемые метки `olivares_tool_home_t` / `olivares_tool_homes_t` |
| `selinux-named-homes` | Размечены ли для SELinux персональные каталоги пользователей в `/var/lib/olivares` |
| `session-confinement` | Доступны ли Landlock и необходимые пространства имён Linux для запуска сессий |
| `document-converter-confinement` | Работает ли конвертер документов под своим профилем AppArmor или в своём домене SELinux; если нет, проверка предупреждает, а преобразование продолжает работать |
| `service-unit` / `service-overrides` | Активен ли `olivares.service` и не нарушают ли drop-in-переопределения изоляцию |
| `service-syscall-errno` | Сохранено ли `SystemCallErrorNumber=EPERM`, чтобы отфильтрованные вызовы возвращали `EPERM` вместо завершения оболочек |
| `service-account` / `ownership` / `data-directory` | Существует ли `olivares:olivares` и владеет ли `/var/lib/olivares` с безопасными правами |

## Шаг 2: Проверьте режим Enforcing SELinux, домены, булевы флаги и метки

На хостах RHEL, AlmaLinux, Fedora или openSUSE Leap с targeted-политикой SELinux:

1. **Убедитесь, что SELinux в режиме `Enforcing`, а модуль `olivares` загружен:**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` должен вывести `Enforcing`, а `semodule -lfull`: модуль `olivares` (приоритет `200`, устанавливаемый как CIL из `/usr/share/selinux/packages/targeted/olivares.cil.bz2`). На устройстве Olivares AI Server также присутствует `olivares_appliance`.

2. **Проверьте домен запущенного движка и контексты файлов:**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   Ожидаемые контексты:
   - Процесс движка: `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`: `olivares_exec_t`
   - `/etc/olivares`: `olivares_etc_t` (`/etc/olivares/trust`: `olivares_trust_t`, `/etc/olivares/netfolders`: `olivares_netfolder_cred_t`)
   - `/var/lib/olivares`: `olivares_var_lib_t` (`/var/lib/olivares/workspaces` и `session-workspaces`: `olivares_workspace_t`, `/var/lib/olivares/tools`: `olivares_tool_exec_t`, `/var/lib/olivares/backups`: `olivares_backups_t`)
   - `/run/olivares`: `olivares_engine_tmp_t`

3. **Проверьте булевы флаги SELinux Olivares:**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   При стандартной RPM-установке `olivares_engine_bind_http` и `olivares_engine_connect_local_models` по умолчанию включены (`on`), чтобы движок мог слушать порт `8443` и обращаться к локальным средам моделей на `1234`, `8000`, `8080` без изменения портов базовой политики, а `olivares_operate_runtime` выключен (`off`). На Olivares AI Server пакет `olivares-appliance-selinux` назначает выделенные типы портов и переводит первые два флага в `off`.

4. **Проверьте недавние отказы AVC:**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## Шаг 3: Проверьте профиль AppArmor для userns в Ubuntu и Debian

Ubuntu 24.04+ и усиленные ядра Debian ограничивают непривилегированные пользовательские пространства имён (`kernel.apparmor_restrict_unprivileged_userns=1`). Пакет `.deb` поставляет профиль AppArmor `olivares-engine` (`abi <abi/4.0>`) для `/usr/bin/olivares`, который разрешает `userns` для песочниц сессий без выдачи привилегий хоста и без ослабления глобального sysctl.

1. **Проверьте sysctl и загруженный профиль AppArmor:**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **Подтвердите привязку `/usr/bin/olivares` к `olivares-engine`:**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   Ожидаемый вывод - `olivares-engine (unconfined)` (`flags=(unconfined)` используется исключительно для разрешения `userns`, тогда как основную изоляцию обеспечивают systemd, Landlock и пространства имён). Локальные правила размещайте в `/etc/apparmor.d/local/usr.bin.olivares`, чтобы они сохранялись при обновлениях.

## Шаг 4: Проверьте директивы усиления systemd

Проверьте действующие параметры `olivares.service`:

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

Убедитесь, что ключевые параметры соответствуют пакетному юниту:

- `User=olivares`, `Group=olivares`, `NoNewPrivileges=yes`, `UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` и `AmbientCapabilities=cap_net_bind_service` (позволяет слушать порты ниже 1024, например `443` через `olivares port set 443`; движок сбрасывает эту привилегию перед запуском любого дочернего процесса)
- `ProtectSystem=full`, `PrivateDevices=yes` с `DeviceAllow=/dev/net/tun rw` (требуется для `pasta`/`slirp4netns` в сетевых пространствах имён сессий)
- `ProtectClock=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`, `RestrictRealtime=yes`, `LockPersonality=yes`, `SystemCallArchitectures=native`, `SystemCallErrorNumber=EPERM`

:::caution[Не добавляйте `ProtectKernelTunables=true` и `ProtectKernelLogs=true` через drop-in]
Обе директивы монтируют перекрытия поверх записей `/proc`. Если любая запись `/proc` движка перекрыта, ядро Linux запрещает монтировать отдельный `/proc` внутри пространств имён сессий на многопользовательском сервере, из-за чего запуск сессий завершается ошибкой. Пакетный юнит уже защищает `/sys/fs/bpf`, `/sys/kernel/debug` и `/sys/kernel/tracing` через `ReadOnlyPaths=`, скрывает `/dev/kmsg` через `PrivateDevices=true` и блокирует `syslog` в `SystemCallFilter=`. Параметры `ProtectHome=false`, `PrivateTmp=false` и `MemoryDenyWriteExecute=false` также заданы намеренно, чтобы работали выбранные каталоги сессий и JIT-среды Node/V8, а границы файловой системы обеспечивались Landlock для каждой сессии.
:::

Для общей оценки защищённости юнита выполните:

```bash
systemd-analyze security olivares
```

## Шаг 5: Проверьте non-root границы и права файловой системы

Проверьте владельцев и права пакетных каталогов и файлов конфигурации:

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

Ожидаемое состояние:

| Путь | Ожидаемые права | Владелец:группа | Назначение |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | Каталог данных движка (БД, ключи, рабочие области); пакетные скрипты от root никогда не выполняют внутри рекурсивные `chown`/`chmod` |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | Переопределения окружения (`OLIVARES_EXTRA_ARGS`, пути TLS); доступен движку на чтение, запись - только для `root` |
| `/run/olivares` | `755` | `olivares:olivares` | Каталог времени выполнения от systemd; хранит несекретные `console.json` и `tls.crt` для `olivares login`, а каждый прокси сессии использует подкаталог `0700` |
| `/var/lib/olivares-package` | `755` или `700` | `root:root` | Состояние пакета во владении root, отделённое от данных сервисной учётной записи |

Убедитесь, что у сервисной учётной записи нет интерактивной оболочки входа:

```bash
getent passwd olivares
```

## Устранение неполадок в эксплуатации

| Симптом | Причина | Действие |
|---|---|---|
| `olivares doctor` не проходит `selinux-confinement` или `ps -eZ` показывает `unconfined_service_t` | Не установлен `olivares-selinux` или `/usr/bin/olivares` утратил метку `olivares_exec_t` | Установите `olivares-selinux`, выполните `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` и перезапустите `olivares`. |
| Сессии не запускаются в Ubuntu 24.04+ с ошибкой `EPERM` при создании userns | Активен `kernel.apparmor_restrict_unprivileged_userns=1`, а профиль `olivares-engine` не загружен | Перезагрузите профиль командой `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` и перезапустите `olivares`. |
| Сессии перестают запускаться после добавления drop-in для systemd | Drop-in включил `ProtectKernelTunables=true`, `ProtectKernelLogs=true` или `ProtectSystem=strict` без `ReadWritePaths=` | Проверьте `systemctl cat olivares`, удалите несовместимую директиву, выполните `sudo systemctl daemon-reload` и перезапустите `olivares`. |
| Интерактивные терминалы или инструменты немедленно завершаются с `SIGSYS` | Drop-in удалил `SystemCallErrorNumber=EPERM` или сузил `SystemCallFilter=` | Восстановите `SystemCallErrorNumber=EPERM` и убедитесь, что `sudo olivares doctor` проходит `service-syscall-errno`. |
| `olivares doctor` сообщает об ошибке `session-confinement` из-за Landlock | Ядро хоста не поддерживает Landlock или он отключён в параметрах загрузки | Включите `landlock` в списке LSM ядра (`lsm=...,landlock`) или перейдите на ядро с поддержкой Landlock; Olivares AI отклоняет запуск сессий в режиме deny-closed вместо работы без изоляции. |
| Служба не запускается после ручной правки `/etc/olivares/olivares.env` | Права или группа не позволяют `olivares` прочитать файл | Выполните `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` и `sudo restorecon /etc/olivares/olivares.env`. |

## Связанные страницы

- [Установка из пакетов Linux](/ru/how-to/install-from-packages/)
- [Изменение порта и TLS-сертификата](/ru/how-to/change-port-and-certificate/)
- [Руководство по самостоятельному размещению](/ru/how-to/self-hosting/)
- [Модель безопасности](/ru/explanation/security/security-model/)
- [Модель угроз](/ru/explanation/security/threat-model/)
- [Справочник конфигурации](/ru/reference/configuration/)
- [Справочник CLI](/ru/reference/cli/)
