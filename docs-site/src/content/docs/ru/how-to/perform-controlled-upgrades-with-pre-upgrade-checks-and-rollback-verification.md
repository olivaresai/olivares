---
title: Выполнение контролируемых обновлений с предварительными проверками и проверкой отката
description: >-
  Корпоративное руководство по обновлению и откату self-hosted Olivares AI:
  предварительные проверки doctor и канала обновлений, проверка зашифрованных
  DR-бэкапов, 90-секундное окно корректного завершения, обновление бинарника,
  пакетов и Docker Compose, проверки миграций PostgreSQL и отработанный откат.
---

## Краткое резюме

Контролируемое обновление Olivares AI состоит из пяти последовательных этапов: проверка состояния хоста и применимости обновления с помощью `olivares doctor`, `olivares migrate status` и `olivares upgrade --check`; создание и проверка зашифрованного пакета аварийного восстановления (DR) **текущим установленным** бинарником до внесения каких-либо изменений; соблюдение 90-секундного окна корректной остановки и завершения запросов при переключении; выполнение обновления по пути, соответствующему способу развёртывания (менеджер пакетов, `olivares upgrade` или обновление Docker Compose с закреплением по digest); и подтверждение готовности после обновления вместе с проверенной процедурой отката.

Поскольку более старый бинарник Olivares AI **отказывается запускаться с версией основной схемы базы данных новее поддерживаемой**, понижение версии только бинарника никогда не откатывает данные. Проверенный DR-пакет до обновления вместе с его парольной фразой или KEK обязателен при любом релизе, повышающем версию основной схемы.

## Архитектура и предварительные требования

Olivares AI поддерживает пять путей обновления, каждый из которых сохраняет каталог данных (`/var/lib/olivares`), ключи подписи аудита и TLS-материал, применяя идемпотентные онлайн-миграции expand-contract при запуске:

| Тип развёртывания | Поддерживаемый путь обновления | Поведение предварительного снимка |
|---|---|---|
| Нативный пакет `deb`, `rpm`, `apk` или Arch | Менеджер пакетов хоста (`olivares upgrade` завершается с кодом `2` на пакетных установках) | На systemd-хостах `deb` и `rpm` обновления создают локальный снимок в `/var/lib/olivares/backups/pre-upgrade/` (хранятся последние 3; для PostgreSQL требуются `--admin-dsn` в `/etc/olivares/olivares.env` и `pg_dump`) |
| Отдельный бинарник под systemd | `olivares upgrade`, затем `systemctl restart olivares` | Сохраняет резервную копию исполняемого файла с меткой времени; **не** делает бэкап базы данных - сначала выполните `olivares dr backup` |
| Лицензированный Olivares AI Engineer или Business | Лицензионный пакетный канал для `deb`/`rpm`; `olivares upgrade --edition engineer` или `--edition business` для отдельных бинарников | Обычный `olivares upgrade` отклоняется на лицензионных сборках, чтобы публичный канал Community не понизил редакцию |
| Docker или Docker Compose | Загрузить проверенный образ с закреплённым digest и пересоздать контейнер на том же томе `olivares-data` | Лицензированные контейнеры загружают соответствующую лицензионную сборку в `ota/` внутри тома данных до начала обслуживания |
| Kubernetes / Helm (Olivares AI Business) | Декларативное обновление образа (`helm upgrade` или `spec.image` в `ControlPlane`) | Никогда не запускайте `olivares upgrade` внутри пода - следующий выкат отменит его |

### Бюджет корректной остановки и завершения запросов (90 секунд)

И `packaging/systemd/olivares.service` (`TimeoutStopSec=90s`, `KillMode=mixed`), и `deploy/compose/docker-compose.yml` (`stop_grace_period: 90s`) выделяют **90 секунд** на корректное завершение. При контролируемой остановке движок выполняет последовательность длительностью до 89 секунд:

1. Завершает обслуживание основных HTTP/gRPC-слушателей (до 20 с) и вспомогательных слушателей редакции (до 5 с).
2. Записывает финальный checkpoint журнала аудита (до 10 с).
3. Закрывает управляемые инструменты агентов (до 5 с).
4. Ожидает остановки циклов среды выполнения, завершения активных сессий и отзыва их учётных данных (до 30 с).
5. Складывает лидерство HA (до 5 с) и освобождает ресурсы редакции (до 2 с).
6. Сбрасывает трассировки и закрывает шину событий и пулы (до 5 с).
7. Корректно закрывает хранилище (до 7 с).

Не уменьшайте `TimeoutStopSec` или `stop_grace_period` ниже `90s`. Стандартный 10-секундный таймаут Docker посылает `SIGKILL` посреди завершения запросов и превращает штатное обновление в аварийную остановку.

## Шаг 1. Предварительные проверки состояния, схемы и канала

Перед любыми изменениями проверьте исходное состояние службы, статус миграций и план целевого релиза:

```bash
# 1. Проверить состояние хоста/контейнера и изоляцию сессий
olivares doctor

# 2. Подтвердить локальную готовность (код 0 = готов)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. Проверить текущее состояние миграций схемы (только чтение)
olivares migrate status --data-dir /var/lib/olivares

# 4. Просмотреть план обновления без изменения файлов
olivares upgrade --check
```

Обратите внимание на строку статуса, выводимую `olivares upgrade --check`:

- `up to date` или `upgrade available`: можно переходить к следующему шагу.
- `DOWNGRADE (blocked unless --force-rollback)`: остановитесь и проверьте целевой канал (`--channel stable` или `--channel security`).
- `UNKNOWN`: не удалось определить установленную версию (например, монтирование `noexec` или сборка из исходников). Передайте `--current-version <installed-version>`, чтобы защита от отката и проверка минимальной версии оставались активными.

Для изолированных (air-gapped) сред (офлайн-установка требует Olivares AI Enterprise; Community позволяет выполнить `--check` только для чтения):

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## Шаг 2. Создание и проверка DR-бэкапа до обновления

Создайте зашифрованный DR-пакет с проверкой непрерывности журнала аудита с помощью **текущего установленного** релиза. Пока движок запущен, `olivares dr backup` фиксирует бэкап в журнале аудита, поэтому выполните вход под суперадминистратором (`sudo olivares login`) или передайте `--token-file <file>`.

### Развёртывание SQLite на хосте

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Развёртывание PostgreSQL (разделение ролей owner/app/admin)

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Развёртывание Docker Compose

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

Скопируйте проверенный файл `.drbundle` на удалённую площадку и убедитесь, что файл парольной фразы также сохранён вне хоста.

## Шаг 3. Выполнение контролируемого обновления

### Путь A. Отдельный бинарник под systemd (`olivares upgrade`)

`olivares upgrade` загружает подписанный манифест канала, проверяет подпись Ed25519 офлайн, применяет защиту от отката и проверку минимальной версии, сверяет SHA-256 артефакта, проверяет `version` кандидата, атомарно заменяет бинарник с сохранением резервной копии предыдущего и не затрагивает работающий процесс до перезапуска:

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

Используйте `--channel security` для внеочередных обновлений безопасности или `--if-eligible --yes` для поэтапных когорт выката.

### Путь B. Нативный пакет (`deb`, `rpm`, `apk`, Arch)

Установите новый пакет через менеджер пакетов хоста (`apt-get install --only-upgrade olivares`, `dnf upgrade` или `apk upgrade`). На systemd-хостах `deb` и `rpm` пакетный скрипт сохраняет снимок в `/var/lib/olivares/backups/pre-upgrade/` и корректно перезапускает службу в пределах `TimeoutStopSec=90s`.

### Путь C. Docker Compose (обновление с закреплением по digest)

Проверьте новый образ с помощью `cosign verify`, обновите `OLIVARES_IMAGE` в `deploy/compose/.env` до нового `@sha256:<digest>`, выполните `pull` и пересоздайте контейнер:

```bash
# Однонодовый SQLite:
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# Мультиарендное переопределение PostgreSQL:
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### Путь D. PostgreSQL с ручной выдачей прав (`migrate -> grant -> serve`)

Если в PostgreSQL разделены `olivares_owner` и `olivares_app`, а права на таблицы выдаются вручную (без `ALTER DEFAULT PRIVILEGES`), запуск отказывается коммитить миграции, недоступные роли приложения. Сначала примените схему явно, выдайте DML-права и только затем запустите движок:

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## Шаг 4. Проверка обновлённого развёртывания

Выполните все проверки после обновления до закрытия окна обслуживания:

```bash
# 1. Подтвердить, что запущенная версия соответствует целевому релизу
olivares version

# 2. Подтвердить, что канал сообщает up to date
olivares upgrade --check

# 3. Подтвердить готовность HTTP 200 (код 0)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. Проверить применённые миграции (только чтение)
olivares migrate status --data-dir /var/lib/olivares

# 5. Повторно запустить doctor для проверки изоляции и здоровья службы
olivares doctor
```

В Docker Compose выполняйте те же команды через `docker compose -f deploy/compose/docker-compose.yml exec olivares ...`.

## Шаг 5. Репетиция и выполнение проверки отката

### Репетиция восстановления до обновления продакшена

Перед обновлением продакшена убедитесь во временном каталоге, что предыдущий бинарник способен восстановить DR-пакет:

```bash
# PREVIOUS и CANDIDATE указывают на проверенные предыдущий и новый бинарники.
# DATA, RESTORED, BUNDLE и PASSPHRASE — временные пути (RESTORED изначально отсутствует).
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# Запустите CANDIDATE на DATA, выполните вход и остановите его.
# Если основная схема обновилась, запуск PREVIOUS на DATA должен завершиться ошибкой:
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Требуйте код возврата `0` и подтверждение непрерывности журнала, запустите `$PREVIOUS` на `$RESTORED`, войдите под исходной учётной записью и проверьте сохранность исходного открытого ключа аудита и данных. Для неразрушающих проверок RTO также доступен `olivares dr drill` (с `--scratch-dsn` для PostgreSQL).

### Процедура отката в продакшене

Если новый релиз не прошёл проверку после обновления:

1. **Остановите все экземпляры движка**, подключённые к хранилищу, и сохраните обновлённый каталог данных, конфигурацию, TLS-материал и внешние ключи запечатывания для последующей сверки.
2. **Восстановите DR-пакет до обновления с помощью бинарника предыдущего релиза**:
   - **SQLite:** восстановите в новый каталог (`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`) либо используйте `--in-place --operator <name> --reason <ticket>` при замене исходного каталога.
   - **PostgreSQL:** подготовьте пустую целевую базу командой `olivares db init` и запустите `olivares dr restore` с `--engine postgres`, `--dsn`, `--owner-dsn`, `--admin-dsn` и новым каталогом ключей подписи.
3. **Подтвердите непрерывность журнала и ключей аудита** (код `0` от `dr restore`).
4. **Перенаправьте службу или том Compose** на восстановленное хранилище, верните бинарник или digest предыдущего релиза, запустите службу и проверьте её командами `olivares readyz` и `olivares doctor`.

## Устранение неполадок

| Симптом | Причина | Решение |
|---|---|---|
| `olivares upgrade` завершается с кодом `2` на Linux-сервере | Бинарник управляется пакетом `deb`, `rpm`, `apk` или Arch (`/usr/bin/olivares`) | Используйте менеджер пакетов хоста; `olivares upgrade --check` по-прежнему показывает план |
| `olivares upgrade` завершается с кодом `5` («another olivares upgrade is already installing») | Эксклюзивная блокировка обновления удерживается другим процессом | Дождитесь завершения и повторите; при аварийном завершении ядро освобождает блокировку автоматически |
| `olivares upgrade --check` выводит `UNKNOWN` | Не удалось измерить установленную версию (`noexec`-монтирование или сборка из исходников) | Повторите с `--current-version <installed-version>`, чтобы сохранить защиту от отката и проверку `min_ver` |
| Предыдущий бинарник не запускается после отката с ошибкой `core schema version newer than this binary supports` | Новый релиз повысил версию основной схемы; замена одного бинарника не отменяет миграции | Восстановите DR-пакет до обновления предыдущим бинарником; никогда не редактируйте историю миграций |
| Движок завершается с кодом `15`, а systemd его не перезапускает | `RestartPreventExitStatus=15` предотвращает бесконечный цикл перезапуска при ошибке конфигурации или хранилища | Проверьте `journalctl -u olivares`, устраните причину и запустите юнит |
| `olivares.service` пропускает запуск по `ExecCondition` | Прерванный откат оставил маркер `/var/lib/olivares-snapshots/rollback-in-progress` | Повторно выполните откат для чистого завершения восстановления и удаления маркера |

## Замечания по безопасности и управлению

- **Отсутствие горячего патчинга:** Olivares AI никогда не патчит работающий бинарник в памяти. Без перезапуска применяются данные, источники, коннекторы, секреты, политики и лицензии; смена бинарника всегда выполняется через контролируемое завершение и перезапуск.
- **Аудируемость `--force-rollback`:** флаг `--force-rollback` разрешает установку более старого исполняемого файла с записью в журнал аудита, но никогда не отключает проверку потолка версии основной схемы или порога `min_ver` манифеста.
- **Один агент обновления на бинарник:** не настраивайте пересекающиеся таймеры для разных каналов; установите не более одного таймера (`olivares upgrade --install-timer`) и при необходимости меняйте `--channel` в этом юните.

## Часто задаваемые вопросы

### Создаёт ли `olivares upgrade` резервную копию базы данных автоматически?

Нет. `olivares upgrade` сохраняет только копию заменяемого исполняемого файла с меткой времени. Всегда выполняйте `olivares dr backup` и `olivares dr verify` перед обновлением.

### Что происходит с записями, сделанными после предварительного бэкапа, при откате?

Восстановление DR-пакета возвращает хранилище и журнал аудита точно к моменту этого бэкапа. Сохраните обновлённое хранилище перед восстановлением, чтобы команда могла отдельно сверить последующие записи.

### Как проверить, достаточно ли для отката заменить только образ контейнера?

Проверьте `olivares migrate status --data-dir /var/lib/olivares` до и после обновления и обязательно испытайте релиз-кандидат на временной копии. Если релиз повышает версию основной схемы, старый бинарник откажется открывать базу, и для отката потребуется восстановление DR-пакета до обновления.
