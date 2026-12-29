---
title: "Настройка изоляции службы systemd и структурированного журналирования journald"
description: >-
  Корпоративное руководство по усилению защиты юнита systemd Olivares AI с помощью
  drop-in-переопределений, прав доступа с минимальными привилегиями, изоляции
  seccomp и пространств имён, а также конвейеров UTC logfmt и journald JSON.
---

## Краткое резюме

В пакетных установках Linux движок Olivares AI работает как юнит systemd `olivares.service` от имени выделенной учётной записи `olivares` с `NoNewPrivileges=true`, минимальным набором привилегий `CAP_NET_BIND_SERVICE`, `ProtectSystem=full`, ограничением пространств имён (`user net mnt pid ipc uts`), фильтром seccomp с `SystemCallErrorNumber=EPERM` и `UMask=0027`. Движок выводит единый структурированный формат UTC logfmt (`time=…Z level=… msg=…`), управляемый через `OLIVARES_LOG_LEVEL`, в stdout/stderr; `systemd-journald` перехватывает этот поток для структурированных JSON-запросов (`journalctl -o json`) и отправки в SIEM. Размещайте локальные настройки в drop-in-файлах `/etc/systemd/system/olivares.service.d/` и в `/etc/olivares/olivares.env`, чтобы обновления пакетов не перезаписывали конфигурацию защиты.

## Архитектура и предварительные требования

Пакетный юнит разделяет неизменяемые файлы ОС, конфигурацию оператора, сокеты времени выполнения и постоянное состояние по чётким границам:

| Путь | Владелец / Режим | Назначение |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | Базовый пакетный юнит из RPM/DEB; никогда не редактируйте напрямую |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | Локальные drop-in-переопределения поверх базового юнита |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | Файл окружения `config\|noreplace`, подключаемый через `EnvironmentFile=-/etc/olivares/olivares.env` |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares` для хранилища, ключа подписи аудита и материалов TLS |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares`, публикующий несекретные `console.json` и `tls.crt`; прокси-сокеты отдельных сессий остаются в подкаталогах `0700` |

**Предварительные требования:**

- Пакетная установка Olivares AI на Linux под управлением systemd (`systemctl status olivares`).
- Права `root` или `sudo` на узле.
- Установленная утилита `jq`, если вы фильтруете `journalctl -o json` локально.

## Шаг 1. Проверьте пакетную конфигурацию изоляции systemd

Базовый юнит `olivares.service` поставляется с директивами глубокой защиты, настроенными как для самого движка, так и для его изолированных дочерних процессов сессий:

| Директива | Значение в пакете | Эксплуатационная причина |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | Изолирует файлы движка от других локальных учётных записей |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | Позволяет занимать порты ниже 1024 (например, 443); снимается перед запуском дочерних процессов сессий |
| `NoNewPrivileges=` | `true` | Предотвращает повышение привилегий через setuid/setgid-бинарники или файловые capabilities |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | Оставляет каталоги ОС доступными только для чтения, позволяя движку применять правила Landlock по каталогам для сессий и дочерних MCP-процессов |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | Скрывает устройства узла, но позволяет `pasta` или `slirp4netns` подключать сетевые стеки сессий в пространстве пользователя через `BindPaths=-/dev/net/tun` |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | Блокирует изменение часов, модулей ядра и cgroup; `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` защищает файловые системы ядра без перекрытия `/proc` |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | Разрешает только типы пространств имён, необходимые для изоляции сессий и `pasta` |
| `MemoryDenyWriteExecute=` | `false` | Требуется для JIT-компиляции Node/V8 в средах выполнения агентов и MCP |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + системные вызовы Landlock/сессий / `EPERM` | Отклоняет привилегированные вызовы с `EPERM`, не завершая аварийно интерактивные оболочки и инструменты |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | Даёт движку до 89 секунд на завершение слушателей, запись финальной контрольной точки аудита, остановку сессий, сброс трассировок и закрытие хранилища |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | Перезапускает при временных сбоях (5 попыток за 120 секунд), но останавливается при коде возврата 15 (отказ конфигурации или хранилища, требующий вмешательства оператора) |

:::note[Почему отсутствуют `ProtectKernelTunables` и `ProtectKernelLogs`]
Обе директивы монтируют слои «только для чтения» поверх записей в `/proc`, из-за чего ядро Linux отказывает изолированным дочерним процессам сессий в собственном монтировании `/proc`. Вместо этого пакетный юнит защищает файловые системы ядра через `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, скрывает `/dev/kmsg` с помощью `PrivateDevices=true` и фильтрует `syslog(2)` через seccomp.
:::

Перед внесением изменений проверьте итоговый юнит и все активные drop-in-файлы:

```bash
systemctl cat olivares
```

## Шаг 2. Усильте защиту `/etc/olivares/olivares.env` и прав на секреты

Формируйте и обновляйте `/etc/olivares/olivares.env` командами `sudo olivares setup` или `sudo olivares config generate`, а не вставляйте открытые учётные данные вручную. Храните секреты в отдельных файлах с правами `0600` (`olivares:olivares`) или `0640` (`root:olivares`) и ссылайтесь на них через `file:<путь>` или `store:<имя>`.

1. Ограничьте владельца и права доступа для `/etc/olivares/olivares.env`:

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. Явно задайте параметры сети, прокси и уровня логирования в `/etc/olivares/olivares.env`:

   ```ini
   # Ограничить слушатели loopback-интерфейсом за локальным обратным прокси
   # или указать собственный сертификат и ключ TLS.
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # Чистый origin для браузера (scheme://host[:port], без пути и параметров).
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # Список доверенных CIDR прокси через запятую для X-Forwarded-Host и X-Forwarded-Proto.
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # Минимальный уровень журналов движка: debug, info (по умолчанию), warn или error.
   OLIVARES_LOG_LEVEL=info
   ```

3. Проверьте права на закрытый ключ TLS при использовании собственных сертификатов:

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## Шаг 3. Примените локальные drop-in-переопределения systemd

Всегда используйте `systemctl edit olivares` для создания `/etc/systemd/system/olivares.service.d/override.conf`. Никогда не изменяйте `/usr/lib/systemd/system/olivares.service` напрямую.

```bash
sudo systemctl edit olivares
```

Добавьте только необходимые для вашей площадки директивы - например, дополнительные пути записи для рабочих пространств, лимиты ресурсов и параметры ограничения частоты journald:

```ini
[Service]
# Разрешить запись в дополнительный каталог рабочих пространств за пределами /var/lib/olivares.
ReadWritePaths=/srv/olivares-workspaces

# Ограничить число файловых дескрипторов и задач для предсказуемой мультитенантной работы.
LimitNOFILE=65536
TasksMax=4096

# Предотвратить потерю всплесков структурированных ошибок в journald при инцидентах.
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[Никогда не сбрасывайте `SystemCallErrorNumber=EPERM`]
Если пользовательский юнит или drop-in обнуляет `SystemCallErrorNumber=` или переключает его на `SIGSYS`, отклонённые системные вызовы (например, `setfsuid`) будут немедленно завершать интерактивные оболочки сессий. Всегда сохраняйте `SystemCallErrorNumber=EPERM`.
:::

Перезагрузите конфигурацию systemd и перезапустите службу:

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

Если во время исправления ошибки конфигурации юнит достиг лимита `StartLimitBurst=5`, сначала сбросьте счётчик сбоев:

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## Шаг 4. Настройте постоянное хранилище journald и структурированные JSON-запросы

Olivares AI записывает каждую строку журнала движка в едином формате UTC logfmt (`time=2026-11-18T14:10:36.000Z level=INFO msg=…`), управляемом `OLIVARES_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; флаг `--quiet` принудительно задаёт `error` для одного запуска CLI). Systemd сохраняет stdout и stderr в `systemd-journald` вместе с метаданными юнита (`_SYSTEMD_UNIT`, `_PID`, `PRIORITY`, `__REALTIME_TIMESTAMP`), а сам движок дополнительно хранит кольцевой буфер в памяти на 2 000 записей для консоли.

1. Включите постоянное ограниченное хранилище журнала в `/etc/systemd/journald.conf.d/olivares.conf`:

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. Просматривайте читаемые журналы в ISO-8601 UTC для движка и временных scope-юнитов сессий:

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. Выгружайте структурированный JSON из journald для конвейеров SIEM или локального разбора через `jq`:

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. Отфильтруйте только события `WARN` и `ERROR`:

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## Шаг 5. Проверьте изоляцию, состояние службы и журналирование

После применения drop-in-файлов или настроек journald выполните проверки:

```bash
# 1. Проверить синтаксис юнита и объединение drop-in-файлов
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. Подтвердить активные параметры защиты работающего юнита
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. Проверить статус запуска sd_notify и последние записи logfmt
systemctl status olivares --no-pager

# 4. Запустить встроенную диагностику узла (юнит, drop-in, права доступа и syscall errno)
sudo olivares doctor
```

Ожидаемые показатели:

- `SystemCallErrorNumber=1` (`EPERM`)
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` завершается с кодом `0`, а проверки `service-unit`, `service-account`, `ownership` и `service-syscall-errno` возвращают `pass`.

## Устранение неполадок

| Симптом | Диагноз | Исправление |
|---|---|---|
| `olivares.service` перестаёт перезапускаться после изменения конфигурации | `systemctl status olivares` показывает `status=15` (`RestartPreventExitStatus=15`) или `start-limit-hit` | Проверьте `journalctl -u olivares -n 50 --no-pager`, устраните ошибку конфигурации или хранилища, выполните `sudo systemctl reset-failed olivares`, затем `sudo systemctl start olivares` |
| Интерактивные терминалы сессий закрываются сразу после запуска | `sudo olivares doctor` указывает на `service-syscall-errno` или `systemctl show olivares -p SystemCallErrorNumber` пусто | Верните `SystemCallErrorNumber=EPERM` в drop-in или удалите конфликтующее переопределение, затем выполните `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| Служба не запускается после прерванного отката | `ExecCondition` обнаружил `/var/lib/olivares-snapshots/rollback-in-progress` и пропустил запуск | Завершите процедуру отката, чтобы она восстановила том данных и удалила файл-маркер |
| `olivares doctor` выдаёт предупреждение `service-overrides` | Присутствует `/etc/systemd/system/olivares.service.d/agentops.conf` от нативной раскладки AgentOps | Проверьте drop-in через `systemctl cat olivares`, чтобы убедиться в соответствии `HOME` и `ReadWritePaths`; отредактированные вручную drop-in сохраняются при обновлениях |
| `OLIVARES_LOG_LEVEL=debug` не добавляет подробных записей | Опечатка в значении или служба не перезапущена после правки `/etc/olivares/olivares.env` | Укажите `OLIVARES_LOG_LEVEL=debug` (допустимо: `debug`, `info`, `warn`, `error`) и выполните `sudo systemctl restart olivares` |

## Замечания по безопасности и управлению

- **Видимость журнала и токены первого запуска:** В большинстве дистрибутивов Linux участники групп `adm`, `wheel` или `systemd-journal` могут читать системный журнал. Поэтому Olivares AI никогда не печатает токен первичной настройки в journald; создавайте его интерактивно на узле командой `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
- **Никаких открытых секретов в файлах окружения:** Не храните пароли и токены напрямую в `OLIVARES_EXTRA_ARGS` и `/etc/olivares/olivares.env`. Используйте ссылки `file:<путь>` или `store:<имя>`, чтобы ни `systemctl show`, ни диагностические выгрузки не раскрывали значения секретов.
- **Корректная фиксация контрольных точек аудита:** Сохраняйте `KillMode=mixed` и `TimeoutStopSec=90s`, чтобы движок всегда успевал записать финальную контрольную точку аудита и состояние остановки сессий до получения `SIGKILL`.

## Часто задаваемые вопросы (FAQ)

### Есть ли у `olivares serve` флаг `--log-format=json`?

Нет. Движок использует единый формат UTC logfmt (`time=…Z level=… msg=…`) в режимах `serve` и `quickstart`, чтобы метки времени и имена полей никогда не расходились. Для получения структурированных JSON-конвертов с полными метаданными systemd используйте `journalctl -u olivares -o json` или агент доставки journald в SIEM (Fluent Bit, Vector, rsyslog).

### Нужно ли редактировать `/usr/lib/systemd/system/olivares.service` напрямую?

Нет. Обновления пакетов перезаписывают файлы в `/usr/lib/systemd/system/`. Размещайте все локальные настройки в `/etc/systemd/system/olivares.service.d/override.conf` с помощью `sudo systemctl edit olivares` и в `/etc/olivares/olivares.env`.

### Как перезагрузить сертификаты TLS без разрыва активных сессий?

В `olivares.service` задана директива `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`. После обновления файлов, указанных в `--tls-cert` и `--tls-key`, выполните `sudo systemctl reload olivares`. Изменение переменных окружения в `/etc/olivares/olivares.env` (`OLIVARES_PUBLIC_URL`, `OLIVARES_LOGIN_TRUSTED_PROXIES`, `OLIVARES_LOG_LEVEL` и др.) требует полного перезапуска через `sudo systemctl restart olivares`.
