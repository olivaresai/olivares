---
title: "Запуск диагностики olivares doctor и создание очищенных пакетов поддержки"
description: >-
  Корпоративное руководство по запуску olivares doctor на узлах типа service,
  local и client, проверке проб живучести и готовности, а также сборке пакетов
  поддержки с безотказным редактированием секретов через CLI или API консоли.
---

## Краткое резюме

Используйте `olivares doctor` для проверки состояния установки на узле, изоляции службы, TLS-проб, согласованности хранилища и опциональной целостности цепочки аудита без вывода каких-либо секретных значений. При эскалации инцидента запускайте `olivares support bundle` (или конечную точку консоли `POST /v1/console/support-bundle`), чтобы собрать атомарный архив `.tar.gz` с правами `0600` по закрытому списку разрешённых записей, с безотказной (*fail-closed*) очисткой конфигурации, полнотекстовой очисткой журналов, контрольным файлом `manifest.json` и финальным защитным фильтром, который отказывается создавать архив при обнаружении нескрытых секретов или персональных данных из каталога шаблонов.

## Архитектура и предварительные требования

Olivares AI разделяет интерактивную диагностику узла и переносимые диагностические архивы:

| Сценарий | Команда или конечная точка | Обработка секретов | Результат |
|---|---|---|---|
| Диагностика узла | `olivares doctor` (добавьте `-o json` для автоматизации) | Никогда не читает значения из env-файла и URL хуков PEP в вывод | Структурированный отчёт (`olivares.ai/doctor/v1`) с кодом возврата `0`, `1` или `2` |
| Живые пробы | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | Только неаутентифицированные данные живучести, готовности и публичного статуса | HTTP `200` / `503` и JSON-ответ статуса |
| Пакет поддержки CLI | `olivares support bundle` | Закрытый список разрешённых путей, fail-closed `config/effective.txt`, канонический редактор, инвентарь секретов с nil-sealer, финальная проверка (флага `--no-redact` нет) | Архив `0600` `.tar.gz` (`olivares.support.bundle.v1`) с SHA-256 в `manifest.json` |
| Пакет поддержки API | `POST /v1/console/support-bundle` | Только данные внутри процесса (без `journalctl` и loopback HTTP); требует усиленной аутентификации (*step-up*) и пишет событие в аудит | Потоковый `0600` `.tar.gz` с заголовком `X-Olivares-Manifest-SHA256` |

**Предварительные требования:**

- Установленный CLI `olivares` на целевом узле (для пакетных системных установок используйте `sudo`, чтобы `doctor` и `support bundle` могли читать `/var/lib/olivares` и `/etc/olivares/olivares.env`).
- Для онлайн-проверок TLS при самоподписанном сертификате первого запуска - файл УЦ (`/var/lib/olivares/tls.crt`) или пин SPKI (`pin_sha256`, выведенный при первом запуске).
- `tar` и `jq` для проверки собранного архива перед передачей.

## Шаг 1. Запустите `olivares doctor` с учётом формы установки

`olivares doctor` автоматически определяет тип узла по файловой системе (поле `install_shape` в отчёте):

- `service`: пакетная или управляемая службой установка с манифестом владения и/или юнитом systemd, OpenRC или launchd.
- `local`: каталог данных `quickstart` или `serve` без юнита службы (служебные проверки возвращают `not_applicable`).
- `client`: рабочая станция только с CLI без локального каталога данных, но с сохранённым контекстом `olivares login` (проверяет `build-and-anchors`, удалённый `/livez`, `/v1/auth/whoami` и совпадение версий в `/v1/server-info`).

Полная проверка на пакетном узле Linux:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Машиночитаемый вывод JSON (`olivares.ai/doctor/v1`) для автоматизации или прикрепления к заявке:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

Включите строгую локальную проверку цепочки аудита для арендатора и проверку подписанного канала обновлений:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

Если `olivares serve` подключается к PostgreSQL через `--dsn`, а не через хранилище, записанное в каталоге данных, передайте те же флаги `--engine` и `--dsn` (включая ссылки `file:` или `env:`), чтобы проверка `secret-store-key` смогла проверить хранилище:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### Интерпретация кодов возврата `olivares doctor`

| Код возврата | Значение | Следующее действие |
|---|---|---|
| `0` | Исправно - все обязательные проверки пройдены | Исправления на узле не требуются |
| `1` | Обнаружен дефект - одна или несколько обязательных проверок не пройдены | Выполните инструкцию `remediation` для каждой неуспешной проверки |
| `2` | Неопределённо - обязательную проверку не удалось измерить (например, нет прав на чтение `/var/lib/olivares`) | Повторите с `sudo olivares doctor` или передайте `--engine`/`--dsn` |

## Шаг 2. Проверьте живые пробы живучести, готовности и статуса

Перед сбором пакета убедитесь, что процесс движка запущен, готов к записи и отвечает на запросы статуса:

```bash
# Проба живучести (процесс работает)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# Проба готовности (200, если хранилище доступно, узел — активный писатель и состояние настройки корректно; иначе 503)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# Проверка статуса через CLI с сертификатом УЦ движка (или --pin-sha256 <pin_sha256>)
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

Если `/livez` возвращает `200`, а `/readyz`: `503`, процесс запущен, но либо недоступно хранилище, либо узел находится в режиме резервной реплики (*standby*), либо состояние первичной настройки заблокировано или нечитаемо (`setup_token_unreadable`).

## Шаг 3. Сформируйте очищенный пакет поддержки

`olivares support bundle` включает только записи из закрытого разрешённого списка: `config/effective.txt`, `status/status.json`, `logs/engine.log`, `manifests/schema.json`, `manifests/dr-*.json`, `verify/report-*.json`, `secrets/inventory.txt` и `manifest.json`. Закрытые ключи (`*-signing.key`, `secret-store.key`, закрытые ключи TLS) и произвольные файлы каталога данных физически не могут попасть в архив.

### Онлайн-пакет с журналами systemd journald

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

При указании `--journal` команда запускает `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso` (с ограничением 32 МиБ) и прогоняет канонический редактор по всему тексту целиком, чтобы отлавливать в том числе многострочные PEM-блоки.

### Офлайн-пакет при остановленном движке

Используйте `--offline`, чтобы пропустить `GET /status`, и выберите только нужные разделы (`config`, `status`, `logs`, `manifests`, `verify`, `secrets`):

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### Приложение DR-манифестов и отчётов проверки аудита

Приложите несекретные манифесты пакетов аварийного восстановления (`--dr-bundle`) и очищаемые JSON-отчёты проверки (`--verify-report`):

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### Генерация пакета через HTTP API консоли

Администраторы, прошедшие усиленную аутентификацию (*step-up*), могут скачать очищенный пакет напрямую через `POST /v1/console/support-bundle`. Обработчик собирает архив строго из данных внутри процесса (эффективная конфигурация, текущий статус, кольцевой буфер журналов в памяти, заметка манифеста схемы и метаданные секретов - без запуска `journalctl` и loopback HTTP), записывает событие в журнал аудита и возвращает дайджест манифеста в заголовке `X-Olivares-Manifest-SHA256`.

## Шаг 4. Проверьте очистку и целостность манифеста перед отправкой

Всегда проверяйте список файлов архива и `manifest.json` перед прикреплением пакета к внешней заявке:

```bash
# 1. Убедиться в правах 0600 и наличии только разрешённых записей (ноль файлов *.key)
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. Проверить счётчики редактирования, SHA-256 по разделам и уведомление безопасности
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. Просмотреть config/effective.txt: должны быть видны только публичные ключи и буквальные ссылки
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

Убедитесь, что `manifest.json` содержит `"tool_version": "olivares.support.bundle.v1"` и уведомление `notice`, подтверждающее, что ссылки `file:`, `env:` и `store:` записаны буквально без разыменования, а ключи подписи и шифрования исключены.

## Устранение неполадок

| Симптом | Диагноз | Исправление |
|---|---|---|
| `olivares doctor` завершается с кодом `2` и сообщает `root-checks: unknown` | Запуск от непривилегированного пользователя для пакетной системной установки | Повторите с `sudo olivares doctor --mode system --data-dir /var/lib/olivares` |
| `olivares doctor` сообщает об ошибке `secret-store-key` | `OLIVARES_SECRET_STORE_KEY` или `secret-store.key` не совпадает с хранилищем, либо остался `secret-store-next.key` после прерванной ротации | Восстановите нужный ключ или завершите `olivares keys rotate-store`; для PostgreSQL с `--dsn` передайте `doctor` флаги `--engine postgres --dsn ...` |
| `olivares support bundle` завершается с `refusing to emit <path>: unredacted secret/PII detected` | Финальный fail-closed фильтр обнаружил нескрытый секрет или ПДн из каталога в одном из каналов | Не пытайтесь обойти очистку; проверьте указанный источник, удалите или очистите проблемную строку и соберите пакет повторно |
| Ошибка проверки TLS при онлайн-вызове `support bundle` или `status` | Самоподписанный сертификат первого запуска не добавлен в системное хранилище доверия | Укажите `--ca-cert /var/lib/olivares/tls.crt` или `--pin-sha256 <pin_sha256>` (избегайте `--insecure` в продуктивной среде) |
| В архиве отсутствует `logs/engine.log` | В `olivares support bundle` не переданы ни `--logs`, ни `--journal` | Повторите с `--journal --since "24 hours ago"` (для systemd) или `--logs /путь/к/engine.log` |

## Замечания по безопасности и управлению

- **Безотказная очистка конфигурации:** В `config/effective.txt` имена ключей сохраняются, но значения выводятся буквально только если ключ входит в проверенный список публичных параметров (и не содержит каталожного секрета или учётных данных в URL) либо значение является точной ссылкой `file:`, `env:` или `store:`. Неизвестные ключи, DSN, учётные данные и `OLIVARES_EXTRA_ARGS` структурно заменяются на `[REDACTED]`.
- **Недосягаемые значения секретов:** `secrets/inventory.txt` перечисляет только метаданные (имя, подсказку, описание, время обновления), открывая хранилище секретов с пустым (nil) sealer, поэтому вызовы `Resolve`/`Get` недостижимы.
- **Визуальная проверка текстовых каналов:** Очистка журналов, статуса и отчётов проверки основана на каталоге шаблонов (API-ключи, JWT, bearer-токены, PEM-блоки, банковские карты, email, IP и пары `ключ=значение`). Неструктурированная строка высокой энтропии или ПДн вне каталога в журнале либо описании секрета может не совпасть с правилом - никогда не вставляйте сырые секреты в описания или журналы и просматривайте архив перед внешней передачей.

## Часто задаваемые вопросы (FAQ)

### Существует ли флаг `--no-redact` для внутренних инженерных пакетов?

Нет. Очистка и финальный fail-closed фильтр безусловно активны как в `olivares support bundle`, так и в `POST /v1/console/support-bundle`.

### Почему в `config/effective.txt` всё равно видны `file:/etc/olivares/db.pass` или `store:smtp-pass`?

Канонические ссылки на секреты (`file:`, `env:`, `store:`) записываются буквально без разыменования, чтобы инженеры поддержки видели, какой локатор настроен, тогда как само значение секрета остаётся нетронутым.

### Когда использовать `olivares doctor`, а когда `olivares support bundle`?

Сначала запускайте `olivares doctor` для быстрой диагностики узла в режиме только для чтения и автоматизированных проверок состояния (коды возврата `0`, `1`, `2`). Запускайте `olivares support bundle`, когда нужен переносимый очищенный снимок `.tar.gz` с хешами целостности для передачи специалистам реагирования на инциденты или в службу поддержки.
