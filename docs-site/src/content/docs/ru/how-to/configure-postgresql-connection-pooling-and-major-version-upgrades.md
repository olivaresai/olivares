---
title: "Настройка пулинга подключений PostgreSQL и обновлений мажорных версий"
description: >-
  Рассчитайте пулы подключений PostgreSQL в Olivares AI с помощью
  OLIVARES_DB_MAX_CONNS, используйте пулинг в режиме сессии и роли с
  минимальными правами, выполняйте онлайн-миграции expand-contract и проводите
  проверенные обновления мажорных версий PostgreSQL 15–18.
---

**Краткое резюме:** По умолчанию Olivares AI ограничивает прикладной пул PostgreSQL на каждом узле **20 подключениями** через `OLIVARES_DB_MAX_CONNS`, дополнительно открывая выделенные подключения для выбора лидера HA, миграций схемы и (опционально) межтенантного администрирования (`--admin-dsn`). При использовании пулера подключений, например PgBouncer, **необходимо применять пулинг на уровне сессии (`pool_mode = session`)**: транзакционный пулинг нарушает fail-closed закрепление `search_path` и рекомендательные блокировки (*advisory locks*) уровня сессии. Для обновления мажорных версий PostgreSQL в поддерживаемом диапазоне (**PostgreSQL 15, 16, 17 и 18**) сочетайте зашифрованную резервную копию `olivares dr` и проверку во временной БД с командами `olivares db check --strict` и `olivares migrate status`.

## Архитектура и предварительные требования

Olivares AI использует PostgreSQL для многотенантного масштабирования, защиты на уровне строк (`FORCE ROW LEVEL SECURITY`) и координации HA в схеме «активный - резервный». Перед настройкой пулов или обновлением мажорной версии убедитесь в выполнении следующих требований:

- **Поддерживаемые мажорные версии PostgreSQL:** PostgreSQL **15, 16, 17 и 18** (проверенные контракты контроля восстановления DR охватывают версии 15, 16, 17 и 18).
- **Совпадение клиентских утилит:** Установите пакет `postgresql-client-<major>`, чтобы версии `pg_dump --version` и `pg_restore --version` совпадали с мажорной версией целевого сервера PostgreSQL.
- **Модель ролей с минимальными привилегиями:**
  - `--dsn` (роль приложения, например `olivares_app`): обязана иметь `NOSUPERUSER NOBYPASSRLS`. Движок отказывается запускаться под суперпользователем или ролью с `BYPASSRLS`.
  - `--owner-dsn` (опциональное разделение владельца и приложения, например `olivares_owner`): обязана иметь `NOSUPERUSER NOBYPASSRLS`; владеет таблицами и выполняет DDL-миграции.
  - `--admin-dsn` (межтенантная административная роль, например `olivares_admin`; для запуска Olivares AI Community нужна она или функция инвентаризации тенантов): обязана иметь `NOSUPERUSER BYPASSRLS`; используется для резервных копий DR, каталога тенантов и межтенантных задач.
- **Безопасная передача DSN:** Передавайте DSN через `file:/etc/olivares/secrets/app.dsn` (права `0600`) или `env:DATABASE_URL`, а не в открытом виде в аргументах командной строки.

## 1. Расчет размера пулов подключений PostgreSQL

Каждый узел Olivares AI открывает не только прикладной пул. Настройте параметр PostgreSQL `max_connections` с учетом всех классов подключений на всех узлах:

| Класс подключений | Управление | Потребление на узел | Назначение |
| --- | --- | --- | --- |
| Прикладной пул | `OLIVARES_DB_MAX_CONNS` (по умолчанию `20`) | До `OLIVARES_DB_MAX_CONNS` | Чтение и запись данных тенантов под защитой RLS |
| Блокировка лидера HA | Выделенная сессия с keepalive | `1` постоянное подключение | Удерживает рекомендательную блокировку уровня сессии `olivares.leader.v1` |
| Межтенантный пул администратора | `--admin-dsn` | Ограниченный административный пул | Фоновый каталог тенантов, дампы DR и межтенантные задания |
| Сессия DDL / миграций | `--owner-dsn` (или `--dsn` в одноролевом режиме) | Временное при старте или `migrate apply` | Выполняет миграции expand-contract под рекомендательной блокировкой |
| Блокировка координации DR | Выделенная одиночная сессия | Временное на время `olivares dr` | Сериализует операции резервного копирования и восстановления без конкуренции с прикладным пулом |

Используйте следующую формулу для расчета `max_connections`:

```text
max_connections >= (узлы * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + операционный_запас
```

Для двухузлового кластера HA «активный - резервный» со значением по умолчанию `OLIVARES_DB_MAX_CONNS=20` и небольшим административным пулом стандартного лимита PostgreSQL `max_connections = 100` достаточно. Для высоконагруженных многотенантных систем увеличьте `OLIVARES_DB_MAX_CONNS` в среде сервиса и пропорционально повысьте `max_connections` в PostgreSQL:

```bash
# Пример: файл окружения сервиса (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

Если `OLIVARES_DB_MAX_CONNS` не задан, не положителен или не является числом, Olivares AI записывает предупреждение и возвращает значение `20` вместо неограниченного пула.

## 2. Безопасная настройка внешних пулеров подключений

Olivares AI корректно работает за пулером в режиме сессии (например, PgBouncer), не требуя хрупких параметров пакета запуска:

1. **Обязательно используйте `pool_mode = session`:** Никогда не направляйте Olivares AI через пулер в режиме транзакции (`pool_mode = transaction`) или оператора.
   - **Fail-closed закрепление `search_path`:** На каждом новом физическом подключении Olivares AI закрепляет `search_path` на схеме движка командой `SELECT pg_catalog.set_config('search_path', $1, false)` на этапах проверки и допуска в пул, проверяя возвращенное значение. Движок намеренно не добавляет параметры в `RuntimeParams` стартового пакета, поэтому пулер не отклоняет соединения с ошибкой `FATAL: unsupported startup parameter`. В транзакционном режиме состояние `search_path` уровня сессии теряется или сбрасывается между транзакциями.
   - **Рекомендательные блокировки уровня сессии:** Выбор лидера HA (`olivares.leader.v1`), сериализация миграций и координация DR используют блокировки `pg_try_advisory_lock`. Транзакционный пулинг мультиплексирует серверные сессии и нарушает владение блокировкой.
2. **Не подавляйте параметры запуска молча:** Избегайте обходных настроек `ignore_startup_parameters`; Olivares AI проверяет `search_path` на каждом физическом подключении и отклоняет его при подмене посредником.
3. **Сохраняйте TCP keepalive:** Убедитесь, что таймауты простоя между Olivares AI, пулером и PostgreSQL не разрывают незаметно сессию лидера HA.

Минимальный фрагмент конфигурации PgBouncer для Olivares AI:

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. Проверка ролей и управление миграциями expand-contract

Перед любым обновлением движка или PostgreSQL проверьте права ролей и статус примененных миграций.

### Проверка ролей в режиме только для чтения

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- Код выхода `0`: все проверенные роли соответствуют требованиям запуска.
- Код выхода `1`: роль нарушает требования (например, `SUPERUSER`, `BYPASSRLS` у `--dsn`/`--owner-dsn` или отсутствие `BYPASSRLS` у `--admin-dsn`).
- Код выхода `6`: ошибка подключения или доступа не позволила вынести вердикт.

### Просмотр истории миграций

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI использует онлайн-модель **expand-contract** (`schema_migrations_core` и таблицы отслеживания модулей). Откат бинарного файла через миграцию фазы `contract` небезопасен; всегда проверяйте `migrate status` перед даунгрейдом.

### Выполнение предварительной проверки прав в схеме владелец/приложение

При разделении ролей владельца и приложения запуск проверяет до первого изменения схемы, получит ли `olivares_app` эффективные DML-права на новые таблицы. Выберите один из двух поддерживаемых вариантов:

```bash
# Вариант A: права по умолчанию на будущие таблицы (настраивается командой `olivares db init --owner-role`)
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# Вариант B: явное трехфазное развертывание (migrate -> grant -> serve) для ручной выдачи GRANT
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

Команда `olivares migrate apply` применяет схему и завершается без открытия сетевых портов, выбора лидера и без приема `--admin-dsn`.

## 4. Обновление мажорной версии PostgreSQL (с 15 на 16, 17 или 18)

При переходе между мажорными версиями PostgreSQL учитывайте три особенности Olivares AI:

1. **Контракт контроля восстановления DR:** Зарегистрированные контроли DR привязаны к мажорной версии PostgreSQL (проверенные контракты: **15, 16, 17 и 18**). Контроль никогда не исправляется автоматически после `pg_upgrade` на месте; при несовпадении каталога или прав новой версии проверка DR отклонит его.
2. **Защита от `pg_maintain` в PostgreSQL 17+:** Начиная с PostgreSQL 17 предопределенная роль `pg_maintain` выдает права `MAINTAIN`. Olivares AI проверяет `server_version_num` и отклоняет прикладные роли с эффективными правами `MAINTAIN` / `pg_maintain`. Не назначайте `pg_maintain` роли `olivares_app`.
3. **Совпадение клиентских бинарных файлов:** Перед запуском новых резервных копий убедитесь, что `pg_dump` и `pg_restore` на хосте Olivares AI соответствуют новой мажорной версии.

### Пошаговая процедура обновления

1. **Выполните предварительные проверки здоровья и миграций:**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **Создайте и проверьте зашифрованную резервную копию DR до изменения PostgreSQL:**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Плавно остановите узлы Olivares AI:**
   Сначала остановите резервные узлы, затем активного лидера. Лидер освобождает рекомендательную блокировку в пределах 5-секундного таймаута, закрывая активные сессии.
4. **Обновите PostgreSQL (рекомендуется чистый целевой кластер + логическое восстановление, либо поэтапный `pg_upgrade`):**
   - **Чистый целевой кластер (рекомендуется для смены мажорной версии):** Разверните новую версию PostgreSQL, инициализируйте роли командой `olivares db init`, установите соответствующий `postgresql-client-<major>` и восстановите проверенный DR-пакет (указав `--owner-dsn file:/etc/olivares/secrets/owner.dsn` при разделении владелец/приложение).
   - **Обновление на месте (`pg_upgrade`):** Выполните официальную процедуру `pg_upgrade`, запустите `VACUUM ANALYZE`, обновите `postgresql-client-<major>` на хосте и заново проверьте конфигурацию DR перед возобновлением плановых бэкапов.
5. **Повторно проверьте роли, запустите Olivares AI и выполните проверку после обновления:**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # Запустите сервис и проверьте готовность и состояние схемы
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **Создайте новую базовую резервную копию DR на обновленной версии PostgreSQL** и проверьте ее командой `olivares dr verify --scratch-dsn ...`.

## Устранение неполадок

| Симптом | Вероятная причина | Решение |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × число узлов плюс подключения лидера/администратора превышают `max_connections` | Уменьшите `OLIVARES_DB_MAX_CONNS` или увеличьте `max_connections` по формуле емкости |
| Ошибка запуска `search_path reads back as ...` или нестабильность блокировок | Пулер работает в режиме `transaction` или `statement`, либо посредник меняет `search_path` | Переведите PgBouncer в `pool_mode = session` и отключите переписывание параметров сессии |
| `olivares db check --strict` возвращает код `1` после обновления | Роль `olivares_app` получила `SUPERUSER`, `BYPASSRLS` или (в PostgreSQL 17+) `pg_maintain` | Отзовите избыточные права у `olivares_app` и повторите `olivares db check --strict` |
| Отказ запуска на проверке прав (`SQLSTATE 42501` предотвращен) | В схеме владелец/приложение нет прав по умолчанию или ручных `GRANT` на новые таблицы | Выполните `ALTER DEFAULT PRIVILEGES` или последовательность `migrate apply` → `GRANT` → `serve` |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | Версия вне диапазона 15-18 или после `pg_upgrade` остался устаревший контроль | Перейдите на PostgreSQL 15-18 и проверьте полный цикл DR-копирования/восстановления на целевой версии |
| `pg_dump: server version mismatch` при резервном копировании | Пакет `postgresql-client` на хосте старше обновленного сервера PostgreSQL | Установите `postgresql-client-<major>` под версию сервера и проверьте `pg_dump --version` |

## Замечания по безопасности и управлению

- **Целостность RLS:** Никогда не ослабляйте требование `NOSUPERUSER NOBYPASSRLS` для `--dsn` или `--owner-dsn` ради обхода ошибок обновления - это незаметно отключает `FORCE ROW LEVEL SECURITY`.
- **Гигиена учетных данных:** Храните файлы DSN с правами `0600` и владельцем - учетной записью сервиса; не передавайте пароли в аргументах оболочки или unit-файлах.
- **Непрерывность аудита:** Всегда предваряйте обновление мажорной версии зашифрованной копией `olivares dr` и храните ключ подписи аудита (`OLIVARES_AUDIT_SIGNING_KEY_FILE`) и KEK раздельно.

## Часто задаваемые вопросы

### Можно ли использовать PgBouncer в режиме транзакционного пулинга с Olivares AI?

Нет. Olivares AI закрепляет `search_path` на каждом физическом подключении с проверкой fail-closed и использует рекомендательные блокировки уровня сессии для выбора лидера HA (`olivares.leader.v1`), сериализации миграций и координации DR. Используйте `pool_mode = session` или прямое подключение к PostgreSQL с настроенным `OLIVARES_DB_MAX_CONNS`.

### Что произойдет, если не задать `OLIVARES_DB_MAX_CONNS`?

Olivares AI автоматически ограничит прикладной пул PostgreSQL значением `20` подключений на узел. При неверном или неположительном значении выводится предупреждение и также применяется `20`.

### Какие мажорные версии PostgreSQL поддерживаются для контролей восстановления DR?

Проверенные контракты контроля восстановления DR действуют для PostgreSQL 15, 16, 17 и 18. Поддерживайте совпадение версий `pg_dump`/`pg_restore` с сервером и выполняйте проверку во временной БД после каждого мажорного обновления.
