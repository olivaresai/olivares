---
title: "Резервное копирование и восстановление состояния Olivares AI"
description: >-
  Полный перечень состояния и руководство по восстановлению для рабочих станций
  и серверов Olivares AI: снимки SQLite и PostgreSQL, хранение KEK и ключей
  запечатывания, внешняя репликация, ротация ключей и проверенное
  восстановление через olivares dr.
---

В Olivares AI полное резервное копирование и восстановление на чистой машине, плановые копии, внешняя репликация и ротация ключа хранилища входят в **Olivares AI Community** и работают во **всех редакциях** (Olivares AI Community, Olivares AI Engineer и Olivares AI Business). По правилам хранения данных редакций Olivares AI любые данные, записанные возможностями старше Olivares AI Community, сохраняются в базе данных и в бандлах `olivares dr backup`, поэтому при восстановлении на лицензированном сервере доступ к ним возвращается без потери данных. **Olivares AI Business** добавляет внешнее подписывание контрольных точек (`OLIVARES_LEDGER_SIGNER`), принудительное KMS-хранение ключей (`OLIVARES_KEY_CUSTODY`, `OLIVARES_LEDGER_CUSTODY`). И `GET /v1/audit/verify`, и `olivares audit verify` доступны в каждой редакции.

Резервная копия Olivares AI - это не простая копия файлов базы данных. Каждый бандл (`*.drbundle`) должен сохранять **непрерывность цепочки хэшей по каждому тенанту** и **хранение ключей подписи**, чтобы восстановленный журнал аудита проверялся целиком. Если восстановление не может доказать непрерывность журнала, `olivares dr restore` завершается с ненулевым кодом.

## 1. Что включает состояние Olivares AI

`olivares dr backup` упаковывает снимок хранилища, криптографическую идентичность и локальное состояние хоста в сжатый gzip бандл, где снимок хранилища запечатан блоками AES-256-GCM по 1 МиБ (`aes-256-gcm-chunked-v1`), а манифест аутентифицирован вашим ключом шифрования ключей (`hmac-sha256-kek-v1`).

| Класс состояния | Что переносит бандл | Примечания и правила хранения |
|---|---|---|
| **Снимок хранилища** | SQLite (`VACUUM INTO`) или PostgreSQL (`pg_dump --format=custom`), либо указатель метаданных `--pitr-ref` | Поддерживаемые основные версии PostgreSQL: **15, 16, 17 и 18**; PITR-компаньоны не содержат байтов хранилища и работают в паре с архивированием WAL |
| **Ключи подписи и наборы ключей** | `*-signing.key` (`audit-signing.key`, `catalog-signing.key`, `policy-signing.key`), `memory-portability.key`, `communication-content-keyring.json`, `communication-cursor-keyring.json` | Зашифрованы под KEK бандла; наборы ключей должны быть обычными файлами с правами `0400`, `0440`, `0600` или `0640`. Ключ оператора `OLIVARES_AUDIT_SIGNING_KEY_FILE` и ключи BYOK/CMEK в обёртке остаются вне бандла (`operator_keys`) |
| **Ключи запечатывания и пробы** | `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key`, а также пробы HMAC-SHA-256 | Ключи, задаваемые через `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY` или `OLIVARES_EVENTING_SECRET_KEY`, принадлежат развёртыванию и в бандл не помещаются; задайте те же значения при восстановлении |
| **Идентичность среды выполнения** | `execution-environment-id` | Привязывает учётные записи провайдеров; если на целевом узле задан другой `OLIVARES_EXECUTION_ENVIRONMENT_ID`, восстановление отказывает до записи |
| **TLS- и ACME-материалы** | `tls.crt`, `tls.key`, локальный CA, резервная пара `.local` и состояние продления ACME (`acme.json`, `acme-account.key`, `acme-credential-namespace`) из каталога данных | Внешние пути `--tls-cert` / `--tls-key` остаются за развёртыванием и указываются в `not_included` |
| **Файлы состояния сервера** | `sftp-host-key`, `enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`, `upgrade-audit.log` | Запечатаны под KEK бандла (`O_NOFOLLOW`: файлы-символические ссылки исключаются и указываются в `not_included`); восстанавливаются с правами `0600`, владельцем движка и метками SELinux |
| **Хранение лицензии** | `license.key`, `license-trust.json`, `activation-refresh.json`, `channel-credential.tok`, `connect/` (файлы идентификации) | Восстанавливается активной только при совпадении `/etc/machine-id`; новый хост получает только документ доверия (`sudo olivares activate --transfer` или `sudo olivares license install <file>`). Привязанные к хосту блокировки в `connect/` исключаются по правилу. Переопределения `OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` остаются за развёртыванием |
| **Домашние каталоги инструментов, хранилища модулей и папки** | Копии `profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, объявленных редакцией хранилищ модулей (`session-cockpit` в Engineer/Business: снимок `VACUUM INTO` в SQLite и ключ/сертификат узла в PostgreSQL) и зарегистрированных папок. В собственных папках каталога данных маскируются токены сессий и значения из хранилища секретов сервера. Собственные данные входа ИИ-инструментов в них и зарегистрированные папки копируются как есть и запечатываются ключом KEK бандла | Исключаются и указываются в `not_included`: `session-attachments`, `session-worktrees` (включая незафиксированные изменения), `terminal-history`, `connect/` как дерево данных, папки с `backup: false` или символическими ссылками, каталоги сессий без зарегистрированной папки (`session-workspaces`, `local-node-workspaces`), загруженные веса моделей (`ollama`, `model-servers`) и SMB-файлы `/etc/olivares/netfolders/<name>.cred`. Корневые символические ссылки поддеревьев каталога данных раскрываются и восстанавливаются как обычные каталоги. Любой необъявленный элемент записывается с типом `unknown`: бандл записывается и сохраняется без него, CLI завершается с кодом `7`, а задачи API — со статусом `failed` и `failure_reason: "unknown_content"`, если имя не указано в `OLIVARES_DR_LEAVE_OUT` |

:::note[Ключ аудита оператора в продакшен-PostgreSQL]
При профиле настройки `postgres-prod` сервер подписывает события ключом `/etc/olivares/pki/audit-ed25519.pem` (`OLIVARES_AUDIT_SIGNING_KEY_FILE`). Поскольку бандл сохраняет только его открытый отпечаток (`operator_keys`) и никогда не включает сам закрытый ключ, сохраняйте резервную копию `/etc/olivares/pki/audit-ed25519.pem` рядом с бандлами (отдельно от KEK для DR).
:::

## 2. Выбор и защита KEK для DR

Любой запуск `olivares dr backup`, `dr verify` и `dr restore` требует **ровно один** источник ключа шифрования ключей (KEK):

- **Файл с парольной фразой Argon2id:** `--passphrase-file <path>` или `OLIVARES_DR_PASSPHRASE_FILE`
- **Файл с сырым или base64 32-байтным ключом (путь через KMS):** `--kek-key-file <path>` или `OLIVARES_DR_KEK_FILE`

Без KEK невозможно расшифровать ни ключи подписи, ни снимок хранилища. Храните KEK в системе, отдельной от файлов `.drbundle`.

При первом запуске установка без сохранённого расписания создаёт ежедневное задание (`02:00 UTC`, хранение 30 дней, еженедельная проверка по воскресеньям в `03:00 UTC`), записывающее бандлы в `<data-dir>/backups/` и запечатывающее их ключом `<data-dir>/dr-recovery.key`, если не задана `OLIVARES_DR_PASSPHRASE_FILE`. Проверьте это состояние и вынесите копии с хоста:

```bash
sudo -u olivares olivares dr status
```

Чтобы направить плановые резервные копии на выделенную локальную точку монтирования (например, `/mnt/olivares-backups/<uuid>`):

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# Или вернуть каталог backups/ внутри каталога данных:
sudo olivares dr target --default
```

## 3. Создание согласованных резервных копий

Пока работает `olivares serve`, `olivares dr backup` записывает событие резервного копирования в системный журнал аудита через API движка. Войдите под учётной записью superadmin (`sudo olivares login` для пакетной установки под root) или передайте `--token-file <file>` / `OLIVARES_TOKEN` с токеном superadmin (`olivares tokens issue --superadmin`).

### SQLite (рабочие станции и одноузловые серверы)

Резервные копии SQLite используют `VACUUM INTO` поверх WAL, что безопасно при работающем `serve`:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Если действующий ключ запечатывания (например, `OLIVARES_SECRET_STORE_KEY` или `secret-store.key`) не соответствует хранилищу, `dr backup` отказывает до записи бандла.

### PostgreSQL (логический снимок или компаньон PITR)

В PostgreSQL утилита `pg_dump` сохраняет `row_security=off` и прерывается при `FORCE ROW LEVEL SECURITY`, если запускается от роли приложения. Передавайте `--dsn`, `--owner-dsn` (при разделении owner/app) и `--admin-dsn` (`NOSUPERUSER BYPASSRLS`) через ссылки `file:` или `env:`:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

В `olivares dr backup` предусмотрены ещё два сценария для PostgreSQL:

- **Готовый дамп (`--snapshot-file <path>`):** упаковывает заранее созданный файл `pg_dump --format=custom` вместе с ключами и манифестом вершин цепочки (всё равно передайте `--admin-dsn`, чтобы мультитенантный манифест был полным).
- **Компаньон для PITR (`--pitr-ref <uri>`):** записывает бандл только с ключами и манифестом без байтов хранилища для совместной работы с непрерывным архивированием WAL (`deploy/postgres/backup/pitr-setup.md`).

Подробный разбор стандартных и контейнерных расписаний приведён в [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).

## 4. Внешняя репликация и политика хранения (3-2-1)

Бандл, хранящийся только на защищаемом хосте, не является аварийным восстановлением. Настройте прямую репликацию в S3-совместимый бакет (AWS S3, Cloudflare R2, MinIO, Wasabi) и ротацию по схеме Grandfather-Father-Son (GFS):

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

Для защиты от программ-вымогателей на бакете с S3 Object Lock разделите учётные данные записи и очистки:

1. Выполняйте `dr backup ... --offsite-immutable` хотя бы с одним уровнем `--gfs-*` от имени учётной записи без `s3:DeleteObject`. Каждый бандл блокируется в режиме `COMPLIANCE` на минимальный период GFS.
2. Запускайте `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` с административного хоста под отдельной учётной записью очистки.

Управлять уже загруженными внешними бандлами можно напрямую через `olivares dr push`, `olivares dr ls --offsite` и `olivares dr pull`:

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. Инспекция, проверка и учения до инцидента

Просмотрите несекретный манифест бандла (движок, тенанты, вершины цепочек, пути `not_included`) без расшифровки:

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

Проверьте бандл без разрушения рабочей среды (распаковка, расшифровка, восстановление во временное расположение и проверка каждой подписи события, контрольной точки и вершины цепочки):

```bash
# SQLite (сервер баз данных не требуется):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL (создаёт временную базу данных и роли через --scratch-dsn):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Чтобы измерить RTO на реальном бандле SQLite относительно целевых показателей SLO и записать подписанное событие аудита `dr.drill`:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. Чистое восстановление состояния

Остановите работающий движок перед восстановлением, чтобы активный писатель не конфликтовал с восстанавливаемым хранилищем или файлами. Если для `--data-dir` отвечает запущенный движок, `olivares dr restore` отказывает и ничего не изменяет.

### Проверки перед восстановлением

1. Установите на целевой хост ту же (или совместимую более новую) версию Olivares AI.
2. На клонированных виртуальных машинах сделайте `/etc/machine-id` уникальным (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`) до восстановления, если не планируете переносить идентичность исходной машины.
3. Экспортируйте или настройте все ключи запечатывания уровня развёртывания (`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, `OLIVARES_EVENTING_SECRET_KEY`) и `OLIVARES_EXECUTION_ENVIRONMENT_ID` в соответствии с исходной средой.
4. На PostgreSQL разместите ключ подписи аудита оператора по пути `/etc/olivares/pki/audit-ed25519.pem` (`0640`, группа `olivares`) и создайте роли базы данных с помощью `olivares setup` или `olivares db init`.
5. В PostgreSQL 15, 16, 17 и 18 задайте `max_locks_per_transaction = 256` в `postgresql.conf` и перезапустите PostgreSQL перед восстановлением, которое заменяет существующую базу.

### Восстановление на SQLite

Используйте `--in-place` на существующей установке SQLite, чтобы подготовить и проверить восстановление до переноса текущего хранилища и ключей в `*.pre-restore-<timestamp>`:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

Если зарегистрированные папки должны быть восстановлены под новым родительским каталогом на запасном хосте, добавьте `--files-root /srv/olivares-folders`.

### Восстановление на PostgreSQL

При восстановлении бандла, содержащего изолированную процедуру инвентаризации каталога, передайте `--superuser-dsn` с указанием целевой базы данных (например, `.../olivares` вместо `.../postgres`), а после проверки удалите временный файл суперпользовательского DSN:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

Локальные элементы управления восстановлением можно просмотреть без запуска движка командой `olivares dr restore-status --data-dir /var/lib/olivares -o json`.

### Проверка после восстановления

1. Убедитесь, что служба запустилась без ошибок, и проверьте `olivares doctor` и `olivares dr status`.
2. Повторно проверьте журнал аудита из CLI и сверьте с внешней закреплённой контрольной точкой:
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. На PostgreSQL, если в развёртывании используется ограждение записи eventing (**Olivares AI Engineer** и **Business**), проверьте его работу:
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. При восстановлении на другой сервер в платной редакции перенесите или установите лицензию (`sudo olivares activate --transfer` или `sudo olivares license install <file>`).

## 7. Ротация и восстановление ключей шифрования хранилища

Ключ `secret-store.key` (запечатывающий ключи провайдеров, секреты для агентов, учётные данные подключений и элементы личного хранилища) можно сменить при остановленном движке командой `olivares keys rotate-store`:

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- Если ключ задаётся через `OLIVARES_SECRET_STORE_KEY` (например, на многоузловых репликах PostgreSQL), передайте `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key` и обновите `OLIVARES_SECRET_STORE_KEY` на каждом узле перед запуском любого из них.
- Если ротация была прервана и оставила файл `secret-store-next.key`, повторно запустите `olivares keys rotate-store` для завершения либо передайте `--abandon`, если ни один секрет ещё не переупакован.
- Только при безвозвратной утрате ключа хранилища во всех резервных копиях и на всех узлах выполните при остановленном движке `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>`, чтобы удалить нечитаемые секреты и зафиксировать событие в журнале аудита перед повторным вводом учётных данных.
- Проверить хранение ключей подписи и конверты KMS в любой момент можно командой `olivares keys status` (или `--verify-envelopes` для проверки конвертов через настроенный KMS).

## Связанные руководства

- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)
- [Обновление и откат](/ru/how-to/upgrade-and-rollback/)
- [Усиление защиты развёртывания](/ru/how-to/security-hardening/)
- [Устранение неполадок](/ru/how-to/troubleshooting/)
