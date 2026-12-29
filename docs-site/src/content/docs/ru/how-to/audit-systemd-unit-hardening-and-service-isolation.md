---
title: "Аудит усиления systemd-юнита и изоляции сервиса"
description: >-
  Проверьте параметры безопасности systemd-юнита Olivares AI, набор
  capabilities, фильтры системных вызовов и изоляцию Linux на уровне сессий.
---

:::note[Редакция]
Усиление сервиса на уровне `systemd` и изоляция сессий средствами ядра Linux (Landlock, seccomp, пространства имён user/net/mnt/pid/ipc и интеграция с SELinux или AppArmor) входят в базовый уровень безопасности **во всех редакциях** (Olivares AI Community, Engineer и Business).
:::

При установке Olivares AI из пакетов `.deb`, `.rpm`, Arch или через `install-service.sh --system` сервер запускается под усиленным юнитом `olivares.service`. Командам безопасности и Linux-эксплуатации часто требуется сверить этот юнит с внутренними стандартами (`systemd-analyze security`), зафиксировать причины отдельных настроек и подтвердить активность ядерной изоляции сессий. Ниже приведены точные команды проверки, таблица директив и безопасные шаблоны drop-in.

## 1. Два уровня изоляции в Linux

Olivares AI разделяет изоляцию на два самостоятельных уровня вместо одной общей песочницы юнита:

1. **Уровень сервиса (`olivares.service`):** Ограничивает основной процесс движка выделенным системным пользователем и группой `olivares`, строгой маской `UMask`, минимальными capabilities, путями ОС только для чтения, ограничениями пространств имён и нативным фильтром системных вызовов.
2. **Уровень сессии (изоляция ядром):** Перед запуском любого инструмента агента, терминала папки, команды Git или stdio MCP-сервера движок помещает дочерний процесс в собственные пространства имён user и net за посессионным прокси, применяет политику Landlock для папки сессии и каталога инструмента и подключает seccomp-фильтр, блокирующий хостовые Unix-сокеты и выход из пространств имён. На сервере с двумя и более пользователями каждая сессия дополнительно получает собственные пространства имён PID и IPC.

При любой ошибке настройки пространств имён, seccomp или Landlock запуск сессии отклоняется до старта инструмента. В Alpine Linux пакеты `.apk` работают под OpenRC, а не `systemd`, поэтому директивы `systemd` там не применяются, но ядерная изоляция сессий остаётся обязательной.

## 2. Инспекция активного юнита и состояния хоста

Выполните следующие команды только для чтения на хосте Olivares AI, чтобы получить действующее описание юнита, оценку экспозиции `systemd`, эффективные свойства и диагностику изоляции:

```bash
# 1. Вывести эффективный юнит-файл вместе со всеми drop-in переопределениями
systemctl cat olivares.service

# 2. Оценить индекс экспозиции systemd и детализацию по каждому контролю
systemd-analyze security olivares.service

# 3. Проверить точные действующие значения директив усиления
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Запустить встроенную проверку хоста и механизмов изоляции Olivares AI
olivares doctor
```

Используйте `systemctl show` как источник истины для аудита: команда учитывает как пакетный юнит, так и локальные переопределения в `/etc/systemd/system/olivares.service.d/*.conf`.

## 3. Проверка штатных директив усиления `systemd`

Сравните вывод `systemctl show olivares.service` со штатной базовой конфигурацией:

| Директива | Штатное значение | Назначение безопасности |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | Запуск движка под выделенной непривилегированной учётной записью |
| `UMask` | `0027` | Исключает создание общедоступных для чтения файлов |
| `NoNewPrivileges` | `true` | Блокирует повышение привилегий через SUID/SGID или file capabilities |
| `RestrictSUIDSGID` | `true` | Запрещает создание файлов и каталогов с битами SUID/SGID |
| `RestrictRealtime` | `true` | Запрещает классы планирования реального времени |
| `LockPersonality` | `true` | Запрещает смену домена исполнения Linux |
| `ProtectSystem` | `full` | Монтирует `/usr`, `/boot`, `/efi` и `/etc` только для чтения, сохраняя доступ к выбранным папкам |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | Создаёт `/var/lib/olivares` с ограниченными правами (`ReadWritePaths=/var/lib/olivares`) |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755` (пакеты) или `0700` (установщик) | Временный `/run/olivares` для сокетов посессионных прокси (`0700` на прокси) и несекретных `console.json` / `tls.crt` |
| `PrivateDevices` | `true` | Изолирует `/dev`, закрывая доступ к физическим устройствам и `/dev/kmsg` |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | Открывает только чтение/запись TUN (без `mknod`) для маршрутизации `pasta` или `slirp4netns` |
| `ProtectClock` | `true` | Запрещает изменение системных и аппаратных часов |
| `ProtectKernelModules` | `true` | Запрещает загрузку и выгрузку модулей ядра |
| `ProtectControlGroups` | `true` | Монтирует `/sys/fs/cgroup` только для чтения |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | Оставляет файловые системы BPF, debug и tracing только для чтения |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | Разрешает только пространства имён, необходимые сессиям, хелперам монтирования и `pasta` |
| `SystemCallArchitectures` | `native` | Блокирует системные вызовы чужих архитектур |
| `SystemCallFilter` | `@system-service` + Landlock + именованные вызовы; `~@privileged @resources` | Разрешает Landlock и локальные вызовы внутри пространств имён, запрещая привилегированные и ресурсные вызовы |
| `SystemCallErrorNumber` | `EPERM` | Возвращает `EPERM` вместо аварийного завершения обычных оболочек и утилит сигналом `SIGSYS` |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | Разрешает порты ниже 1024 (например `443`); сбрасывается перед запуском любого инструмента или оболочки сессии |

Убедитесь, что в `CapabilityBoundingSet` присутствует только `CAP_NET_BIND_SERVICE` (для пользовательского сервиса набор пуст). Движок использует `CAP_NET_BIND_SERVICE` исключительно для собственных слушателей и сбрасывает её перед запуском дочерних процессов; вместе с `NoNewPrivileges=true` ни один инструмент агента, терминал или Git не получает хостовых capabilities.

## 4. Почему отдельные ограничения намеренно ослаблены

Сканеры вроде `systemd-analyze security` отмечают несколько директив, оставленных открытыми по архитектурным причинам. Зафиксируйте эти исключения вместе с компенсирующими мерами:

- **`ProtectHome=false` и `PrivateTmp=false`:** Операторы часто регистрируют рабочие каталоги в `/home` или используют общие временные пути. Маскирование на уровне юнита скрыло бы выбранные каталоги. Вместо этого перед запуском каждого инструмента или stdio MCP-сервера применяется посессионная политика **Landlock**, разрешающая запись только в папку сессии, домашний каталог инструмента и его временный каталог, одновременно блокируя `/var/lib/olivares`, `/etc/olivares` и учётные данные сервиса.
- **`MemoryDenyWriteExecute=false`:** Инструменты агентов и MCP-серверы на базе Node.js/V8 требуют исполняемую JIT-память. Включение `MemoryDenyWriteExecute=true` нарушает работу JIT-сред.
- **Отсутствие `ProtectKernelTunables=` и `ProtectKernelLogs=`:** Обе директивы монтируют перекрытия поверх записей `/proc`. Ядро Linux запрещает сессии монтировать собственный `/proc`, если хотя бы одна запись родительского `/proc` перекрыта, из-за чего на многопользовательском сервере сессии не запустятся. Защита вне `/proc` сохранена явно: `/sys/fs/bpf`, `/sys/kernel/debug` и `/sys/kernel/tracing` защищены через `ReadOnlyPaths=`, `/dev/kmsg` отсутствует при `PrivateDevices=true`, а `syslog` исключён из `SystemCallFilter`.
- **`BindPaths=-/dev/net/tun` с `DeviceAllow=/dev/net/tun rw`:** Требуется для `pasta` или `slirp4netns`, подключающих пользовательский сетевой стек внутри сетевого пространства имён сессии (например, Git по SSH). Открытие `/dev/net/tun` не даёт сетевых прав на хосте, так как у движка нет хостовой `CAP_NET_ADMIN`.
- **Отсутствие глобального `RestrictAddressFamilies=` для сессий:** Чтобы не нарушать работу легитимных локальных/IPv4/IPv6-слушателей движка, ограничения сокетов сессий применяются посессионным seccomp-фильтром, который запрещает создание `socket` `AF_UNIX` (`ssh-agent`, `gpg-agent`, сокет Docker) и не-IP семейств сокетов, оставляя разрешённым анонимный `socketpair` для IPC.

## 5. Проверка Landlock, seccomp, SELinux и AppArmor для сессий

После аудита `systemd`-юнита проверьте ядерные слои изоляции активных сессий:

### Landlock и seccomp

1. Убедитесь, что ядро поддерживает Landlock ABI 3 или выше (Linux 6.2+), чтобы профили рабочих пространств только для чтения защищали файлы от усечения:

```bash
uname -r
olivares doctor
```

2. Подтвердите активность сетевой и seccomp-границы сессий:
   - Каждая нативная сессия и терминал папки работают за посессионным прокси, который блокирует loopback хоста (`127.0.0.0/8`, `::1`), link-local диапазоны (`169.254.0.0/16`, `fe80::/10`), облачные метаданные (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `168.63.129.16`, `192.0.0.192`), адреса интерфейсов сервера и контейнерные мосты.
   - Посессионный seccomp-фильтр запрещает создание `socket` `AF_UNIX`, `setns`, `unshare`, `clone`/`clone3` пространств имён, `ptrace`, `process_vm_readv`/`process_vm_writev`, `pidfd_getfd` и `io_uring`.

### SELinux (RHEL, Fedora, Rocky, AlmaLinux, openSUSE Leap)

На системах с SELinux в режиме enforcing и пакетом `olivares-selinux` проверьте загруженный модуль и домен процесса:

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

Убедитесь, что `getenforce` возвращает `Enforcing`, модуль `olivares` загружен, а основной процесс движка выполняется в ограниченном домене, а не в `unconfined_service_t`.

### AppArmor (Debian 13, Ubuntu 24.04+)

На хостах с AppArmor проверьте статус профилей, особенно при контейнерных развёртываниях (Debian 13 и Ubuntu 24.04+ по умолчанию ограничивают непривилегированные user-пространства имён):

```bash
sudo aa-status | head -n 30
```

Для развёртываний Docker или Compose на хостах с AppArmor следуйте инструкциям по профилям seccomp и AppArmor в руководстве [развёртывание в Docker](/ru/how-to/docker-deployment/).

## 6. Дополнительное ужесточение через drop-in

Если все рабочие каталоги хранятся в отдельной директории вне `/home` и `/tmp`, а JIT-инструменты Node/V8 не используются, можно дополнительно ужесточить юнит через drop-in (`sudo systemctl edit olivares.service`):

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

Проверьте и примените изменения перед перезапуском:

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

Не добавляйте `ProtectKernelTunables=true` или `ProtectKernelLogs=true` на многопользовательском сервере и не включайте `MemoryDenyWriteExecute=true`, если операторы используют Claude Code, Codex или другие инструменты и MCP-серверы на базе Node/V8.

## Связанные материалы

- [Усиление развёртывания](/ru/how-to/security-hardening/): безопасные значения по умолчанию, административный step-up, mTLS для удалённых коллекторов и экспорт аудита.
- [Установка из пакетов](/ru/how-to/install-from-packages/): детали пакетов `.deb`, `.rpm`, Arch и Alpine и поведение политики SELinux.
- [Развёртывание в Docker](/ru/how-to/docker-deployment/): контейнерные профили seccomp и AppArmor для изоляции сессий.
- [Эксплуатация сессий провайдеров](/ru/how-to/operate-provider-sessions/): требования к Landlock ABI и профили только для чтения.
- [Модель безопасности](/ru/explanation/security/security-model/): границы доверия, разделение привилегий и криптографические гарантии журнала аудита.
