---
title: "Справочник конфигурации"
description: "Проверенная поверхность конфигурации сервера Olivares AI: флаги serve, переменные окружения, выбор хранилища и безопасные значения по умолчанию из коробки."
---

:::note[Olivares AI Business]
Экспорт аудита (`GET /v1/audit/export`, `olivares audit export`), доказательства по дереву (`olivares audit tree verify`, `olivares audit tree prove`), архивы в каталогах и проверка внешних архивов требуют Olivares AI Business. Во всех редакциях сохраняются подписанный журнал, его чтение, `olivares dr backup` и проверка собственного журнала (`olivares audit verify`, `GET /v1/audit/verify`); в других редакциях маршруты и команды Olivares AI Business возвращают HTTP 501 или код выхода 9. Пересылка аудита и перенос DDIL с сегментами аудита также требуют Olivares AI Business.
:::

Начиная с 0.1, ключи подписи и файлы конфигурации, запечатанные с помощью KMS (CMEK), требуют сборки Olivares AI Business. Ключи подписи, предоставленные оператором, и `keys status` остаются в Olivares AI Community. Заявления о хранении ключей BYOK (`OLIVARES_KEY_CUSTODY=byok`) и HYOK (`OLIVARES_LEDGER_CUSTODY=hyok`), внешняя подпись контрольных точек (`OLIVARES_LEDGER_SIGNER`) и `olivares audit key-transition` требуют сборки Olivares AI Business; Olivares AI Community отказывает им с кодом выхода 9. Olivares AI Community отказывает установке с настроенным CMEK до открытия хранилища или создания ключей. Для `dr backup` и `keys unseal` используйте Olivares AI Business с KMS клиента; восстановление не требует действующей лицензии.

Эта страница документирует поверхность конфигурации движка — единого Go-бинарника с именем `olivares`. Она охватывает флаги, принимаемые подкомандой `serve`, переменные окружения, которые движок читает при загрузке, то, как выбираются хранилище и policy decision point, и безопасные значения по умолчанию, которые действуют вообще без какой-либо конфигурации.

Всё перечисленное здесь взято из собственных определений команд движка и composition root. Там, где настройку нельзя подтвердить в исходном коде, она не указана. О концептуальной модели безопасности, стоящей за этими значениями по умолчанию, см. [модель безопасности](/ru/explanation/security/security-model/); о запускаемом end-to-end-пути см. [self-hosting](/ru/how-to/self-hosting/).

:::note[Философия конфигурации]
Движок конфигурируется флагами и переменными окружения, а не разросшимся файлом конфигурации. Все читаемые им переменные перечислены ниже и генерируются из самих исходников. Секреты, подключающие реальные источники, остаются в файлах, удерживаемых оператором и упоминаемых переменной окружения — никогда в хранилище. Значения по умолчанию выбраны так, чтобы падать закрыто: TLS включён, нет учётных данных по умолчанию, токен настройки одноразовый. Привязки — это dual-stack-шаблон (`:8443`, `:8444`): это сервер, и безопасность никогда не обеспечивалась привязкой.
:::

**Доставка событий NATS:** Мост Core NATS и NATS JetStream требуют Olivares AI Business Identity & Scale. Olivares AI Community доставляет события внутри процесса.

## Подкоманда `serve`

`olivares serve` запускает REST/web-HTTP-сервер и gRPC-сервер в одном процессе, причём веб-интерфейс выдаётся с того же origin, что и API. Флаги ниже — это проверенные входы конфигурации для этой команды.

| Флаг | По умолчанию | Назначение |
| --- | --- | --- |
| `--listen` | `:8443` | Адрес прослушивания HTTP (REST API + встроенный веб-интерфейс). |
| `--login-trusted-proxies` | `$OLIVARES_LOGIN_TRUSTED_PROXIES`, иначе пусто | CIDR доверенных прокси для адреса ограничения попыток входа по паролю и для пересланных хоста и схемы запроса. Явно пустое значение флага отменяет значение переменной окружения; сетевая политика, сессия и аудит по-прежнему используют удалённую сторону транспортного соединения. |
| `--grpc-listen` | `:8444` | Адрес прослушивания gRPC (API сервера / ingest API коллектора). |
| `--data-dir` | `$OLIVARES_DATA_DIR`, существующая установка в `./olivares-data`, иначе `$XDG_DATA_HOME/olivares` или `~/.local/share/olivares` | Каталог данных: ключ подписи аудита, TLS-материал и (для SQLite) файл хранилища. |
| `--engine` | `sqlite` | Движок хранилища: `sqlite` или `postgres`. |
| `--dsn` | пусто (файл SQLite в каталоге данных) | Строка подключения к хранилищу. |
| `--checkpoint-interval` | `1h` | Как часто записывается подписанный чекпойнт аудита поверх цепочки каждого тенанта. `0` отключает. |
| `--insecure` | выкл | Выдавать HTTP/gRPC в открытом виде. Опасно; только для локальной разработки. |
| `--seed-demo` | выкл | Загрузить синтетический пример estate для демо/E2E. Отказывается запускаться на не-loopback-привязке. |

TLS включён по умолчанию. Когда `--tls-cert`/`--tls-key` не предоставлены, движок один раз, заранее, обеспечивает наличие самоподписанного сертификата в каталоге данных до того, как какой-либо слушатель примет соединение, так что и HTTP-, и gRPC-серверы используют один и тот же сертификат, и ни один не откатывается к открытому тексту. Когда движок генерирует самоподписанный сертификат, он логирует `cert_fingerprint_sha256` (хэш сертификата — то, что показывает браузер) и `pin_sha256` (хэш SPKI конечного сертификата). `--pin-sha256` принимает второй, в base64 или hex; отпечаток сертификата — другой хэш: он разбирается без ошибки, 32 байта в любой записи, и затем падает на handshake с `TLS SPKI pin mismatch`, где указано, какое значение использовать.

:::caution[`--insecure` по замыслу только для loopback]
`--insecure` выдаёт HTTP и gRPC в открытом виде, что выставило бы bearer-токены в сети. Путь gRPC **падает закрыто** (fail closed): вне `--insecure` сервер отказывается конструировать незашифрованный слушатель, а не молча деградирует. Используйте `--insecure` только против `127.0.0.1` во время локальной разработки, никогда на опубликованном адресе.
:::

:::danger[`--seed-demo` синтетический и самозащитный]
`--seed-demo` провижинит демо-администратора с **публичным паролем из дерева исходного кода** и сфабрикованными данными estate. Он только для демо и E2E. Движок отказывается запускать его на не-loopback-слушателе: если либо `--listen`, либо `--grpc-listen` не является loopback-адресом, команда завершается с ошибкой. Используйте одноразовый каталог данных; никогда не направляйте его на реальные данные.
:::

Полный список флагов — включая флаги только-для-Postgres и mutual-TLS, используемые в распределённых развёртываниях — находится в [Справочнике CLI](/ru/reference/cli/). Эта страница документирует общую поверхность конфигурации; некоторые продвинутые флаги управляют мультиузловыми топологиями, описанными в [обзоре архитектуры](/ru/explanation/architecture/overview/).

## Переменные окружения

Три группы ниже — те, с которыми оператор сталкивается в первую очередь; для них подробно описано поведение. После них следует полный перечень, сгенерированный из исходного кода движка, поэтому он не может отстать от бинарника.

### Каталог данных

| Переменная | Эффект |
| --- | --- |
| `OLIVARES_DATA_DIR` | Каталог данных по умолчанию, когда `--data-dir` не задан. Без него движок использует существующую установку в `./olivares-data`, иначе `$XDG_DATA_HOME/olivares` или `~/.local/share/olivares` — но никогда текущий рабочий каталог, где он оставил бы приватные ключи. |

Каталог данных хранит ключ подписи аудита, TLS-сертификат и ключ, и — для движка SQLite — файл хранилища. Сохраняйте его между перезапусками.

### Подключение реальных источников

| Переменная | Эффект |
| --- | --- |
| `OLIVARES_SOURCES_CONFIG` | Путь к JSON-файлу, который подключает реальные источники наблюдений и провайдеров реестра идентичностей до старта движка. |

`OLIVARES_SOURCES_CONFIG` — это единственный вход, через который разрешаются не-демо-источники сигналов и провайдеры реестра идентичностей. Это несущая секреты конфигурация оператора, и она намеренно держится вне хранилища. Движок читает её при загрузке и регистрирует каждый источник **до** старта рантайма.

При запуске различаются незаданная переменная и заданный файл конфигурации:

- **Отсутствующая** переменная даёт пустую конфигурацию, и движок предупреждает, что ничего реального не подключено.
- Если заданный файл **отсутствует, недоступен для чтения или содержит невалидный JSON**, `olivares serve` **завершается с кодом `1`**. Ошибка начинается с `load sources operator config: OLIVARES_SOURCES_CONFIG` и содержит `refusing to start instead of silently omitting operator configuration`.
- Настроенный, но **пустой** список источников предупреждает, что ни один коннектор не будет принимать данные, так что estate работает без живого трафика, вместо того чтобы молча выглядеть здоровым.
- Пустой список **идентичностей** предупреждает, что реестр остаётся пустым, а синхронизация реестра становится no-op.

Если файл задан, исправьте путь, права чтения или JSON и перезапустите движок. Движок отказывается молча пропускать конфигурацию оператора. Чтобы заполнить карту доступа, настройте хотя бы один источник — см. [подключение источника](/ru/how-to/connect-a-source/) и, для кооперативного пути Claude Code поверх OpenTelemetry и MCP, [подключение Claude Code](/ru/how-to/connect-claude-code/).

### Authorization decision point (PDP)

**Редакция:** внешний PDP — возможность Olivares AI Business. Сборка Olivares AI Community отказывается запускаться, если `OLIVARES_PDP_ENGINE` равен `cedar`, `opa` или любому другому значению движка; отказ называет Olivares AI Business и завершается с кодом выхода 9. Не задано, пусто или `none` допустимо в любой редакции.

Policy decision point авторизации выбирается в composition root по окружению. Нативный движок attribute-based access control (ABAC) и role-based access control (RBAC) управляют всегда; внешний PDP, когда он выбран, является дополнительным слоем **только-ограничения** (restrict-only), который никогда не может расширить доступ.

| Переменная | Эффект |
| --- | --- |
| `OLIVARES_PDP_ENGINE` | Выбирает внешний PDP: `cedar`, `opa` или `none` (пусто или `none` означает только нативный ABAC). |
| `OLIVARES_PDP_CEDAR_FILE` | Только движок Cedar: путь к файлу политики Cedar оператора. |
| `OLIVARES_PDP_OPA_URL` | Только движок OPA: базовый URL эндпойнта Open Policy Agent. |
| `OLIVARES_PDP_OPA_PATH` | Только движок OPA: путь решения, запрашиваемый под этим эндпойнтом. |
| `OLIVARES_PDP_OPA_TOKEN` | Только движок OPA: bearer-токен для эндпойнта OPA. |

За одним швом сидят два адаптера: **встроенный Cedar**-вычислитель (основной, чисто-Go-путь) и адаптер **OPA-over-HTTP**. Оператор выбирает один движок; оба могут только ограничить, но никогда не расширить решение, которое уже принял встроенный RBAC.

:::note[Недопустимая конфигурация внешнего PDP блокирует создание набора модулей]
Если `OLIVARES_PDP_ENGINE` явно выбирает внешний движок с недопустимой конфигурацией, набор модулей не может быть создан. Команды, которые его создают, включая `serve`, сообщают об ошибке конфигурации вместо молчаливого перехода к одной лишь нативной авторизации. Исправьте конфигурацию. Явное значение `none` означает осознанный выбор работы без внешнего слоя, который может только ограничивать доступ, при сохранении действия нативного ABAC и RBAC; это не автоматический откат и не замена обязательной внешней политики.

Незаданный или пустой селектор, а также `none`, по-прежнему допустимы и используют нативную авторизацию. Для `cedar` имя файла политики необязательно: незаданная или пустая `OLIVARES_PDP_CEDAR_FILE`, а также читаемый пустой файл дают допустимый пустой слой ограничений. Создание адаптера OPA не отправляет сетевых запросов и не подтверждает доступность его конечной точки.
:::

О модели deny-by-default, привилегированной природе просмотра графа доступа и о том, как каждое чтение авторизации аудируется, см. [модель безопасности](/ru/explanation/security/security-model/).

Задайте `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` как массив JSON с правилами, содержащими поля `origin`, `key` и `values`. Каждое правило разрешает только точное совпадение источника HTTP(S), ключа baggage и указанных несекретных значений. Ограничения: 16 КиБ JSON, 32 правила, восемь значений на правило и от 1 до 64 байт ASCII на ключ или значение. Продолжение `traceparent` и `tracestate` не зависит от этой политики; авторизация назначения также выполняется отдельно.

<!-- BEGIN GENERATED olivares-env-reference: regenerate with `bash scripts/check-config-env-docs.sh --write`; do not edit by hand -->

### Complete variable reference

The table below is generated from the product's own sources: 296 variables and 18 runtime-constructed families, covering the engine, the CLI and the connectors. It is regenerated and checked against those sources on every change, so it does not fall behind the binary.

**Required** means the feature that reads the variable does not start without it; most variables are optional and the engine runs with none of them set.

| Variable | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_ACTOR` | No | — | Default `--actor` for the decision-bearing eventing verbs, so a scripted change still records who made it. |
| `OLIVARES_ADMIN_DSN` | No | — | Privileged connection string the Kubernetes operator uses for schema migration, separate from the least-privilege runtime role. |
| `OLIVARES_AGENTCORE_EXPORT_CONFIG` | No | — | Path to the JSON configuration of the AgentCore usage export. |
| `OLIVARES_AGENT_GATEWAY_CONFIG` | No | — | Path to the JSON configuration of the MCP agent gateway. |
| `OLIVARES_ALLOW_CLEARTEXT` | No | — | Dangerous opt-in: lets a request carrying a credential reach a NON-loopback host over plain HTTP, for surfaces with no --allow-cleartext flag of their own. |
| `OLIVARES_APPROVAL_BRIDGE_CONFIG` | No | — | Path to the JSON configuration of the bridge that routes approvals to an external system. |
| `OLIVARES_AUDIT_ARCHIVE_CONFIG` | No | — | Path to the JSON settings for the Business Regulated Operations `s3archive` sink. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_AUDIT_ARCHIVE_DIR` | No | — | Root directory for the `dir` archive sink. |
| `OLIVARES_AUDIT_ARCHIVE_INTERVAL` | No | `24h` | How often sealed audit segments are archived, as a Go duration. |
| `OLIVARES_AUDIT_ARCHIVE_RETAIN_DAYS` | No | `2555` | How long archived audit segments are retained, in days. |
| `OLIVARES_AUDIT_ARCHIVE_SEGMENT_EVENTS` | No | — | How many events a sealed archive segment holds before the next one is started. |
| `OLIVARES_AUDIT_ARCHIVE_SINK` | No | — | Where sealed audit segments are archived: unset for off, `dir` for a local directory, `s3archive` for object storage in Business Regulated Operations. |
| `OLIVARES_AUDIT_LEGALHOLD_INTERVAL` | No | — | How often the long-horizon legal-hold sweep runs, as a Go duration. |
| `OLIVARES_AUDIT_LEGALHOLD_RECONCILE` | No | — | Булев переключатель, а не путь к файлу, для долгосрочного механизма сверки legal hold, который устанавливает legal hold Object Lock на архивные сегменты аудита тенантов с активным legal hold. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_reg`, при запуске движка; изменение вступает в силу после перезапуска. Включает его только значение, которое `strconv.ParseBool` принимает как true, например `true` или `1`; если переменная не задана, равна false или не разбирается, он остаётся выключенным без ошибки. Кроме того, он остаётся выключенным, пока архив аудита не настроен на sink, способный устанавливать legal hold Object Lock. |
| `OLIVARES_AUDIT_META_BLINDING` | No | — | Whether audit metadata commitments are written blinded, and how strictly that is required. |
| `OLIVARES_AUDIT_SIGNING_KEY` | No | — | The Ed25519 key that signs every audit event, inline: a PKCS#8 PEM or the base64 of the 64-byte key. Prefer the file form so the key never sits in a process environment. |
| `OLIVARES_AUDIT_SIGNING_KEY_FILE` | No | — | Path to the operator-held Ed25519 key that signs every audit event: a PKCS#8 PEM (`openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the 64-byte key, readable by the service account and not by others (0640 root:olivares or 0600 olivares). Keep a copy with the backups: a restore needs it. |
| `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the audit signing key wrapped by a key management service, unwrapped at boot. |
| `OLIVARES_AUDIT_SPOOL_MAX_BYTES` | No | — | Upper bound on the on-disk audit spool before the full-spool rule applies. |
| `OLIVARES_AUDIT_SPOOL_ON_FULL` | No | — | What happens when the audit spool is full: the deny-closed posture refuses the write rather than dropping the record. |
| `OLIVARES_AUTHZEN_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to reach the AuthZEN endpoints. Unset leaves the endpoint reachable wherever the listener is. |
| `OLIVARES_AUTHZEN_DISABLED` | No | — | Set to a true value to turn the AuthZEN decision endpoint off. |
| `OLIVARES_AUTHZEN_EXPORT_DISABLED` | No | — | Set to a true value to turn the AuthZEN export endpoint off. |
| `OLIVARES_AUTHZEN_SEARCH_DISABLED` | No | — | Set to a true value to turn the AuthZEN search endpoints off while leaving decisions on. |
| `OLIVARES_BASE_URL` | No | — | Public base URL of this engine, used where an absolute link back to it has to be produced. |
| `OLIVARES_BUS_CONFIG` | No | — | Path to the JSON configuration of the message bus the engine publishes on. |
| `OLIVARES_CAEP_TRANSMITTER_CONFIG` | No | — | Path to the JSON configuration of the CAEP transmitter that pushes shared-signal events. |
| `OLIVARES_CATALOG_SIGNING_KEY` | No | — | Catalog signing key, inline. Prefer the file form. |
| `OLIVARES_CATALOG_SIGNING_KEY_FILE` | No | — | Path to the catalog signing key. |
| `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the catalog signing key wrapped by a key management service. |
| `OLIVARES_CIRCUIT_BREAKER_CONFIG` | No | — | Булев переключатель, а не путь к файлу, несмотря на суффикс `_CONFIG`, для circuit breaker среды выполнения; его правила для каждого тенанта здесь не задаются. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`, при запуске движка; изменение вступает в силу после перезапуска. Если переменная не задана или её значение `strconv.ParseBool` принимает как false, circuit breaker остаётся выключенным. Значение, не являющееся булевым, записывается в журнал как ошибка и тоже оставляет его выключенным. Значение true включает его, когда доступны данные модуля; иначе в журнал записывается предупреждение, и он остаётся выключенным. |
| `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG` | No | — | Path to the JSON configuration of the administrative actuator that applies changes at the model provider. |
| `OLIVARES_CLAUDE_ADMIN_KEY` | No | — | Administrative API key used to read identity posture from the model provider. |
| `OLIVARES_CLAUDE_ERASER_CONFIG` | No | — | Path to the JSON configuration of the erasure actuator that carries out deletion requests. |
| `OLIVARES_CLAUDE_FILES_CONFIG` | No | — | Path to the JSON configuration of the provider file inventory scan. |
| `OLIVARES_CLAUDE_INFERENCE_KEY` | No | — | API key the engine uses for its own inference calls. Unset leaves the inference-backed features off. |
| `OLIVARES_CLAUDE_WORKSPACE_ID` | No | — | Workspace whose identity posture is read, when the administrative key spans several. |
| `OLIVARES_CLI_CONFIG` | No | — | Path to the CLI configuration file, replacing the default per-user location. Used by hermetic automation. |
| `OLIVARES_CLI_TRAMPOLINE` | No | — | Set to `1` inside a re-executed child process so the binary runs the requested subcommand instead of the outer test harness. |
| `OLIVARES_CODEX_HOOK_ACCOUNT` | No | — | Account the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_AGENT` | No | — | Agent identity the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_ORG` | No | — | Organization the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Codex hook enforcement point server. |
| `OLIVARES_CODEX_HOOK_TENANT` | No | — | Tenant the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_TOKEN` | No | — | Token the Codex hook client presents to the enforcement point. |
| `OLIVARES_CODEX_HOOK_URL` | No | — | Base URL of the enforcement point the Codex hook client calls. |
| `OLIVARES_COMMUNICATION_ACTIVATION` | No | — | REQUESTED K3 communication activation (`on` or `off`; default off), read at boot only by Engineer and Business; a Community binary logs once that the variable is ignored. `on` binds the local outbox pump witness and enables the dual runtime credential posture before the first leadership election; whether a communication credential can actually be minted is decided per launch from the EFFECTIVE readiness conjunction (store proof, sealer, directory resolver, permissions, pump), never from this flag alone. `on` needs both keyring files below; when either is not declared, cannot be opened or does not load, boot continues with K3 OFF and the cause visible (composition log, pump lane verdict `custody_unavailable`, non-effective readiness) while core, K1 and K2 serve. Only an unrecognized value is a configuration error. |
| `OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE` | Yes | — | Path to the JSON keyring the communication content sealer loads at boot (cmd/olivares/boot.go). Secret-bearing, so it is a file rather than a value: sealed message bodies are verified against the keys it carries, and an engine started without it cannot open content sealed by a peer that had one. |
| `OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE` | Yes | — | Path to the JSON keyring (`olivares.communication-cursor-keyring.v1`) that signs and verifies inbox cursor navigation tokens, loaded at boot through the same custody mechanism as the content keyring. Read only by Engineer and Business; a Community binary logs once that the variable is ignored. Secret-bearing, so it is a file rather than a value; a rotated-out key marked `retired_at` keeps verifying for the token retention window and is dropped afterwards, and a restart never mints a fresh key. |
| `OLIVARES_COMMUNICATION_TOKEN` | Yes | — | Собственные учётные данные сессии для связи, внедряемые механизмом запуска сессий и читаемые командами сообщений. Зарезервированы на пути запуска; операторы не должны их передавать. Их значение всегда скрывается. |
| `OLIVARES_COMPUTER_USE_CONFIG` | No | — | Путь к JSON-файлу политик шлюза computer use. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`. Если переменная не задана, шлюз остаётся выключенным; файл, который не удаётся прочитать или разобрать, заставляет шлюз запрещать весь computer use, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_CONFIG_STRICT` | No | — | Set to `1` to make `olivares config effective` and `config validate` reject any unrecognized `OLIVARES_*` key. |
| `OLIVARES_CONTENT_FIREWALL_CONFIG` | No | — | Путь к JSON-файлу политик content firewall, который проверяет трафик инференса во встроенном (inline) прокси. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`. Если переменная не задана, эта проверка остаётся выключенной; файл, который не удаётся прочитать или разобрать, заставляет firewall отклонять каждый проверяемый им запрос, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_CONTEXT_MAX_TOKENS` | No | — | Upper bound on the context a governed session may assemble, in tokens. |
| `OLIVARES_CONTEXT_STRATEGY` | No | — | Which strategy assembles a governed session's context when the bound is reached. |
| `OLIVARES_CREDENTIAL_MINTER_CONFIG` | No | — | Путь к JSON-конфигурации посерверного модуля выпуска upstream-учётных данных (обмен токенов по RFC 8693) шлюза MCP. Содержит секреты, поэтому задаётся файлом, а не значением. Читается сборками, скомпилированными с тегом `enterprise`, когда движок запускается и строит шлюз для upstream URL. Если переменная не задана, сохраняются статические upstream-учётные данные; файл, который не удаётся прочитать или разобрать, приводит к отказу в любых upstream-учётных данных, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_DATA_DIR` | No | — | Data directory used when `--data-dir` is not given: audit signing key, TLS material and, for SQLite, the store file. |
| `OLIVARES_DB_MAX_CONNS` | No | — | Upper bound on pooled database connections. Unset leaves the driver default. |
| `OLIVARES_DEPLOY_EXECUTOR_CONFIG` | No | — | Path to the JSON configuration of the executor that applies deployment changes. |
| `OLIVARES_DR_KEK_FILE` | No | — | Path to a raw 32-byte key-encryption key for backups, for the path where a key management service does the unwrapping. |
| `OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE` | No | — | Path to the file holding the offsite access key id, so the credential stays out of the environment. |
| `OLIVARES_DR_OFFSITE_BUCKET` | No | — | Offsite bucket for disaster-recovery bundles. Setting it turns offsite replication on. |
| `OLIVARES_DR_OFFSITE_ENDPOINT` | No | — | S3-compatible endpoint for offsite replication. Unset means AWS S3 in the configured region. |
| `OLIVARES_DR_OFFSITE_PREFIX` | No | — | Key prefix for bundles inside the offsite bucket. |
| `OLIVARES_DR_OFFSITE_REGION` | No | — | Region for offsite replication. |
| `OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE` | No | — | Path to the file holding the offsite secret access key. |
| `OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE` | No | — | Path to the file holding an offsite session token, for temporary credentials. |
| `OLIVARES_DR_PASSPHRASE_FILE` | No | — | Path to the backup passphrase file, from which the backup key-encryption key is derived. |
| `OLIVARES_DR_SCHEDULE_INTERVAL` | No | — | How often the scheduled backup runs, as a Go duration. |
| `OLIVARES_DSN` | No | — | Store connection string injected by the Kubernetes operator into the engine it manages. |
| `OLIVARES_DURABLE_BUS_CONFIG` | No | — | Path to the JSON configuration of the durable bus, for at-least-once delivery across replicas. |
| `OLIVARES_ELICITATION_MEDIATOR_CONFIG` | No | — | Путь к JSON-файлу политик медиатора MCP elicitation. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`. Если переменная не задана, медиация остаётся выключенной; файл, который не удаётся прочитать или разобрать, заставляет медиатор отклонять каждый запрос elicitation, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_EMBEDDINGS_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_BASE_URL` | No | — | Endpoint the openai embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_DIM` | No | — | Vector dimension the openai provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_GEO` | No | — | Region or data-residency hint sent to the openai provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_KEY` | No | — | Api key for the openai embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_MODEL` | No | — | Embedding model requested from the openai provider. |
| `OLIVARES_EMBEDDINGS_PROVIDER` | No | — | Which embeddings provider is used, pinning one instead of taking the first that is configured. |
| `OLIVARES_EMBEDDINGS_REQUIRE` | No | — | Set to a true value to make a missing or unusable embeddings provider a refusal rather than a degraded index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_BASE_URL` | No | — | Endpoint the self-hosted embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_DIM` | No | — | Vector dimension the self-hosted provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_GEO` | No | — | Region or data-residency hint sent to the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_KEY` | No | — | Api key for the self-hosted embeddings provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_MODEL` | No | — | Embedding model requested from the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_BASE_URL` | No | — | Endpoint the voyage embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_VOYAGE_DIM` | No | — | Vector dimension the voyage provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_VOYAGE_GEO` | No | — | Region or data-residency hint sent to the voyage provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_KEY` | No | — | Api key for the voyage embeddings provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_MODEL` | No | — | Embedding model requested from the voyage provider. |
| `OLIVARES_EVALS_MONITOR_WINDOW` | No | — | Time window the evaluation monitor scores, as a Go duration. |
| `OLIVARES_EVENTING_ALLOW_LOOPBACK` | No | — | Set to a true value to allow loopback destinations. Single-box development only, because the default refusal is what blocks server-side request forgery. |
| `OLIVARES_EVENTING_DISPATCH_INTERVAL` | No | `15s` | How often queued events are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_EVENTING_EGRESS_POLICY` | No | — | Path to the JSON policy that decides which destinations outbound events may reach. A policy that does not parse leaves eventing unwired rather than open. |
| `OLIVARES_EVENTING_RETENTION` | No | `168h` | How long delivered events are kept for replay, as a Go duration. |
| `OLIVARES_EVENTING_SECRET_KEY` | No | — | Key that encrypts eventing subscription signing secrets at rest. |
| `OLIVARES_EXECUTION_ENVIRONMENT_ID` | No | — | Explicit execution-environment reference for this node, read at boot by cmd/olivares/providerprofiles.go. Unset, the engine generates one identity once into `execution-environment-id` in the data directory (0600, atomic exclusive create) and reuses it; set, the value must be 1..256 printable bytes with no whitespace, colon or vertical bar, and a malformed value refuses boot instead of degrading in silence. It is REQUIRED on a topology with only shared state and no node-local data directory: there, without it, profiled session launches stay deny-closed. |
| `OLIVARES_EXTRA_ARGS` | No | — | Extra `serve` arguments appended by the packaged service unit, for operators who configure the daemon through an environment file. |
| `OLIVARES_FINOPS_ADMISSION_LEGACY_WRITERS_STOPPED_AT` | No | — | Instant every writer of the earlier FinOps admission build stopped, as an RFC 3339 time in UTC ending in `Z`. Read once at startup. Recovery retires a claim those writers left, but only once five minutes have passed since this instant and only while no row they left is dated later; empty, the default, or text that is not such an instant retires none. |
| `OLIVARES_GITPUBLISH_SWEEP_INTERVAL` | No | `1m` | Интервал, заданный как длительность Go, с которым фоновый обход публикаций Git завершает устаревшие отправки и повторно наблюдает публикации с неопределённым состоянием. `0` отключает его. |
| `OLIVARES_GROK_HOOK_ACCOUNT` | No | — | Account the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_AGENT` | No | — | Agent identity the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_ORG` | No | — | Organization the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Grok Build hook enforcement point server. Absent mounts nothing; a path given must be readable and valid or startup fails closed. |
| `OLIVARES_GROK_HOOK_TENANT` | No | — | Tenant the Grok Build hook client acts in. |
| `OLIVARES_GROK_HOOK_TOKEN` | No | — | Bearer credential the Grok Build hook client presents to the enforcement point. |
| `OLIVARES_GROK_HOOK_URL` | No | — | Endpoint of the enforcement point the Grok Build hook client calls; unset denies, deny-closed. |
| `OLIVARES_GUARDIAN_SWEEP_INTERVAL` | No | — | How often the guardian sweep runs, as a Go duration. `0` disables it. |
| `OLIVARES_HA_LEADER_GATE` | No | — | Set to `1` to make background loops run only on the elected leader, so a multi-replica deployment does not run them twice. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HA_LEADER_LABEL` | No | — | Label this replica publishes when it holds leadership, so an operator can route to the leader. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HITL_CONFIG` | No | — | Path to the JSON configuration of the human-in-the-loop review path. |
| `OLIVARES_HOOK_FIREWALL_CONFIG` | No | — | Path to the JSON configuration of the data-loss firewall that runs inside the hook. Unset leaves that half off. |
| `OLIVARES_HOOK_PEP_ACCOUNT` | No | — | Account the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_AGENT` | No | — | Agent identity the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the hook enforcement point server. |
| `OLIVARES_HOOK_PEP_ORG` | No | — | Organization the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TENANT` | No | — | Tenant the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TOKEN` | No | — | Token the Claude Code hook client presents to the enforcement point. |
| `OLIVARES_HOOK_PEP_URL` | No | — | Base URL of the enforcement point the Claude Code hook client calls. |
| `OLIVARES_INCIDENTLOOP_CONFIG` | No | — | Path to the JSON configuration of the incident close-the-loop subscriber. Read by the Business edition. |
| `OLIVARES_INFERENCE_PROXY_CONFIG` | No | — | Path to the JSON configuration of the governed inference proxy. |
| `OLIVARES_INGEST_TOKEN` | No | — | Bearer token the collector ingest endpoint requires from telemetry senders. |
| `OLIVARES_INSECURE` | No | — | Set to `1` to let the CLI talk to a plaintext or untrusted-TLS endpoint. Local development only. |
| `OLIVARES_INVITE_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file, scoped to no tenant, that invitations are mailed through. Without it, and without a declared console address, invite mode is unavailable. |
| `OLIVARES_KEY_CUSTODY` | No | — | Business edition only. Custody posture required of the audit signing key: whether a raw on-disk key is accepted or a wrapped one is demanded. Community refuses to run with `byok` or `cmek`; unset is valid in every edition. |
| `OLIVARES_KEY_WRAP_AWS_KEY_ID` | No | — | Key identifier in AWS KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AWS_REGION` | No | — | Region of the AWS KMS key. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_NAME` | No | — | Key name in Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_VERSION` | No | — | Key version in Azure Key Vault. Unset uses the current version. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_VAULT_URL` | No | — | Azure Key Vault URL. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_KEY` | No | — | Fully qualified key version name in Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN` | No | — | Token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN_FILE` | No | — | Path to the file holding the token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_OLD` | No | — | Previous key management backend during a rewrap migration, so keys wrapped by it can still be unwrapped. |
| `OLIVARES_LEDGER_CUSTODY` | No | — | Business edition only. Custody posture required of the ledger checkpoint signer, the ledger counterpart of the audit key posture. Community refuses to run with `hyok`; unset is valid in every edition. |
| `OLIVARES_LEDGER_KMS_AWS_KEY_ID` | No | — | Business edition only. Key identifier in AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_REGION` | No | — | Business edition only. Region of the AWS KMS key. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG` | No | — | Business edition only. Signing algorithm requested from AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_NAME` | No | — | Business edition only. Key name in Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION` | No | — | Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN` | No | — | Business edition only. Token used against Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_VAULT_URL` | No | — | Business edition only. Azure Key Vault URL. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_KEY` | No | — | Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN` | No | — | Business edition only. Token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE` | No | — | Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_SIGNER` | No | — | Business edition only. Off-box checkpoint signer to use: which key management backend signs audit checkpoints instead of a local key. Community refuses to run with any value except unset, `on-box` or `ed25519`. |
| `OLIVARES_LICENSE` | No | — | License document itself, inline, for deployments that cannot mount a file. |
| `OLIVARES_LICENSE_PATH` | No | — | Path to the license document on disk. Takes effect before the inline form. |
| `OLIVARES_LICENSE_PUBKEY` | No | — | Public key the engine verifies the license signature against. |
| `OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS` | No | — | Set to `1` to make live ingest inspect observed references, which costs more per event. |
| `OLIVARES_LOGIN_ENFORCEMENT` | No | — | Аварийный переключатель (break-glass), а не путь к файлу, для принудительного применения правил входа (require-SSO и список разрешённых IP для входа). Читается любой сборкой при запуске движка; изменение вступает в силу после перезапуска. Значения `off`, `0`, `false`, `no` или `disabled` в любом регистре и без учёта окружающих пробелов выбирают аварийный режим оператора; если переменная не задана или содержит любое другое значение, применение следует posture, сохранённой через консоль. Сборка, в которую скомпонован компонент применения, в этом случае перестаёт применять сохранённую posture и записывает предупреждение. Сборка без этого компонента фиксирует тот же осознанный выбор: движок пропускает отказ в запуске, который иначе выдал бы при наличии истории применения и настроенной posture, и добавляет устойчивое событие восстановления оператором при повышении узла. |
| `OLIVARES_LOGIN_TRUSTED_PROXIES` | No | — | Разделённые запятыми CIDR прокси IPv4/IPv6, которым разрешено задавать через X-Forwarded-For адрес для ограничения попыток входа по паролю, а через X-Forwarded-Host и X-Forwarded-Proto — адрес, на который пришёл запрос (relying party для passkey, step-up по умолчанию, проверка того же источника, ссылки). Пустое значение означает, что ни один прокси не считается доверенным: эти заголовки от любой другой стороны игнорируются. Флаг --login-trusted-proxies имеет приоритет, в том числе при явно пустом значении. Недопустимые CIDR или пустые элементы списка запрещают запуск. Считывается один раз при запуске; политика, сессия и аудит по-прежнему используют удалённую сторону транспортного соединения. Ограничения запроса в 8192 байта и 64 элемента описаны в docs/SECURITY-HARDENING.md. |
| `OLIVARES_LOG_LEVEL` | No | — | Minimum log level the engine emits: `debug`, `info`, `warn` or `error`. |
| `OLIVARES_MCP_TASK_KILLSWITCH_SWEEP` | No | — | How often a running MCP task is re-checked against the kill switch, as a Go duration. |
| `OLIVARES_METRICS_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to scrape the metrics endpoint. |
| `OLIVARES_METRICS_TOKEN` | No | — | Bearer token the metrics endpoint requires. Unset leaves the endpoint unauthenticated behind whatever the listener exposes. |
| `OLIVARES_MODEL_GATEWAY_CHAT_MODE` | Нет | `disabled` | Режим активации синхронной управляемой отправки Chat. Если переменная не задана или равна `disabled`, отправка остаётся выключенной; `development_precheck` явно включает существующую неатомарную предварительную проверку маршрутизации в режиме fail-open, а не жёсткий денежный бюджет. Любое другое значение останавливает запуск. |
| `OLIVARES_MODEL_GATEWAY_PROFILES_CONFIG` | Нет | — | Путь к локальному JSON-файлу с неизменяемыми профилями выполнения шлюза моделей. Если переменная не задана, профили не загружаются; недоступный для чтения или недопустимый файл останавливает запуск. |
| `OLIVARES_NHI_ACTUATORS_CONFIG` | No | — | Path to the JSON configuration of the actuators that act on non-human identities. |
| `OLIVARES_NIS2INCIDENT_CONFIG` | No | — | Path to the JSON configuration of NIS2 incident reporting. Read by the Business edition. |
| `OLIVARES_NOTIFY_CONFIG` | No | — | Path to the JSON list of notification destinations. Secret-bearing, so it stays out of the store. |
| `OLIVARES_NOTIFY_DISPATCH_INTERVAL` | No | — | How often queued notifications are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_OIDC_CLIENT_ID` | Yes | — | OIDC client id for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_CLIENT_SECRET` | Yes | — | OIDC client secret for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_GROUPS_CLAIM` | No | — | ID-token or UserInfo claim carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_OIDC_ISSUER` | Yes | — | OIDC issuer URL. Required when the protocol is `oidc`. |
| `OLIVARES_ONBOARDING_CONFIG` | No | — | Путь к JSON-конфигурации модуля оценки готовности к онбордингу. Читается сборками, скомпилированными с тегом `enterprise`, при каждом выполнении `olivares enterprise readiness`, а не при запуске движка. `{}` выбирает стандартный профиль. Если переменная не задана или файл не удаётся прочитать или разобрать, эта команда сообщает, что готовность к онбордингу не настроена. |
| `OLIVARES_ORCH_CADENCE_INTERVAL` | No | — | How often the orchestration cadence loop runs, as a Go duration. `0` disables it. |
| `OLIVARES_ORCH_DISPATCH_CONFIG` | No | — | Path to the JSON configuration for orchestration dispatch targets. |
| `OLIVARES_ORCH_WORKFLOW_INTERVAL` | No | `15s` | How often the orchestration workflow loop advances waiting runs, as a Go duration. |
| `OLIVARES_ORCH_WORKFLOW_MAX` | No | — | Upper bound on concurrently advancing workflow runs. |
| `OLIVARES_ORCH_WORKFLOW_STEPS_MAX` | No | — | Upper bound on the steps one workflow run may take, which stops a loop from running forever. |
| `OLIVARES_OTA_PUBKEY` | No | — | Public key the engine verifies a downloaded update bundle against. |
| `OLIVARES_OTEL_ENABLED` | No | — | Set to a true value to export traces. Setting an endpoint turns export on as well. |
| `OLIVARES_OTEL_ENDPOINT` | No | — | OTLP endpoint traces are exported to. Falls back to the standard `OTEL_EXPORTER_OTLP_ENDPOINT`. |
| `OLIVARES_OTEL_GENAI_COMPAT` | No | — | Set to a true value to also emit the generative-AI semantic-convention attributes on spans. |
| `OLIVARES_OTEL_INSECURE` | No | — | Set to a true value to export traces over plaintext. Local development only. |
| `OLIVARES_OTEL_PROTOCOL` | No | — | OTLP protocol used for export. Falls back to the standard `OTEL_EXPORTER_OTLP_PROTOCOL`. |
| `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` | No | `[]` | JSON array of exact HTTP(S) origin, baggage key and non-secret control values allowed through the mounted AnthropicHTTPClient; empty denies baggage. Invalid policy reports a bounded reason once at construction and suppresses baggage without blocking inference. |
| `OLIVARES_OTEL_SAMPLE_RATIO` | No | — | Fraction of traces sampled, between 0 and 1. |
| `OLIVARES_OTEL_SERVICE_NAME` | No | — | Service name reported on exported traces. |
| `OLIVARES_PDF_RENDER_TIMEOUT` | No | `30s` | Максимальное время одного рендеринга PDF-отчёта в Chromium, заданное положительной длительностью Go с единицами измерения. Дополнение для отчётов считывает значение при каждом рендеринге; значение, не являющееся положительной длительностью, отклоняется с указанием имени переменной до запуска Chromium. Увеличьте его на медленных хостах, где структурный рендеринг не укладывается в ограничение по умолчанию. |
| `OLIVARES_PDP_CEDAR_FILE` | No | — | Business edition only. Path to the Cedar policy file, for the `cedar` decision point. |
| `OLIVARES_PDP_ENGINE` | No | — | Business edition only. External policy decision point to add on top of the native engine: `cedar`, `opa` or `none`. Community refuses serving with `cedar`, `opa` or any other engine value; unset, blank or `none` is valid there. |
| `OLIVARES_PDP_OPA_PATH` | No | — | Business edition only. Decision path queried under the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_TOKEN` | No | — | Business edition only. Bearer token for the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_URL` | No | — | Business edition only. Base URL of the Open Policy Agent endpoint, for the `opa` decision point. |
| `OLIVARES_PIV_CONFIG` | No | — | Path to the JSON configuration for Business Identity & Scale smart-card privileged login. Community refuses serving with this setting; data backup remains available. |
| `OLIVARES_PLUGIN` | No | — | Handshake cookie an out-of-process connector plugin must present. Set by the engine when it launches the plugin, not by the operator. |
| `OLIVARES_POLICY_MAX_STALENESS` | No | — | How stale a cached policy decision may be before it is refused, as a Go duration. |
| `OLIVARES_POLICY_SIGNING_KEY` | No | — | Policy bundle signing key, inline. Prefer the file form. |
| `OLIVARES_POLICY_SIGNING_KEY_FILE` | No | — | Path to the policy bundle signing key. |
| `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the policy signing key wrapped by a key management service. |
| `OLIVARES_PQC_POSTURE_CONFIG` | No | — | Путь к JSON-конфигурации модуля оценки постквантовой позиции. Читается сборками, скомпилированными с тегом `enterprise`, при каждом выполнении `olivares enterprise pqc-posture`, а не при запуске движка. `{}` выбирает CNSA 2.0 с целевым годом 2033. Если переменная не задана или файл не удаётся прочитать или разобрать, эта команда сообщает, что позиция PQC не настроена. |
| `OLIVARES_PUBLIC_URL` | No | — | The address a browser reaches this console at, as scheme://host[:port]. It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of the listen address. The --public-url flag wins over this variable, and passing that flag empty clears it. Read at start-up only: a change takes a restart. Refused values are reported by field and failure class and are never echoed, and support bundles keep this value redacted. |
| `OLIVARES_RATELIMIT_CONFIG` | No | — | Path to the JSON rate-limit policy the engine applies to its own endpoints. Without it, each person of an organization writes up to 20 requests per second (bursts of 40) and reads up to 50 (bursts of 100), and the people of one organization together up to 1000 writes per second (bursts of 2000) and 2500 reads (bursts of 5000); the policy's tiers `default` and `organization` change them. |
| `OLIVARES_RATELIMIT_STORE` | No | — | Where rate-limit counters live, which decides whether limits are per replica or shared. |
| `OLIVARES_RENDER_INSPECTOR_CONFIG` | No | — | Путь к JSON-файлу политик инспектора отрисованного содержимого MCP App. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`. Если переменная не задана, эта проверка остаётся выключенной; файл, который не удаётся прочитать или разобрать, заставляет инспектор отклонять всё отрисованное содержимое, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_REPORTING_CONFIG` | No | — | Path to the JSON configuration of the reporting add-on. Read by the Business edition. |
| `OLIVARES_REPORTING_SCHEDULE_INTERVAL` | No | — | How often scheduled reports are generated, as a Go duration. |
| `OLIVARES_REPORT_CACHE_DIR` | No | — | Directory where generated report artifacts are cached. |
| `OLIVARES_REPORT_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file that scheduled reports are mailed through, as the schedule's tenant: the destination's tenants list applies. Read only by the Business edition. Without it, or without a declared console address, a schedule refuses recipients. |
| `OLIVARES_RETENTION_GOVERNOR_CONFIG` | No | — | Путь к JSON-конфигурации модуля управления нормативными минимальными сроками хранения. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_reg`, при запуске движка. Если переменная не задана, минимальный срок хранения не применяется; файл, который не удаётся прочитать или разобрать, устанавливает для каждого класса хранения минимальный срок 100 лет, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_RETENTION_SWEEP_INTERVAL` | No | — | How often the retention sweep deletes data past its retention window, as a Go duration. Read only by the Business edition; Community runs no sweep and ignores it. |
| `OLIVARES_RTBF_DEPTH_CONFIG` | No | — | Путь к JSON-конфигурации координатора криптографического уничтожения (crypto-shred) для RTBF. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_reg`, при запуске движка. Если переменная не задана, криптографическое уничтожение open core остаётся без изменений; файл, который не удаётся прочитать или разобрать, блокирует каждое уничтожение, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_SAML_ACS_URL` | Yes | — | Assertion consumer service URL of this service provider, where the identity provider posts the assertion. |
| `OLIVARES_SAML_EMAIL_ATTRIBUTE` | No | — | Assertion attribute carrying the user's email. Unset tries the common attribute names. |
| `OLIVARES_SAML_GROUPS_ATTRIBUTE` | No | — | Multi-valued assertion attribute carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_SAML_IDP_METADATA_URL` | No | — | Identity-provider metadata URL, from which the SAML endpoints and certificate are read. |
| `OLIVARES_SAML_IDP_SSO_URL` | No | — | Identity-provider single sign-on URL, for the path where metadata is not fetched. |
| `OLIVARES_SAML_SP_CERT_PEM` | No | — | Service-provider encryption certificate in PEM, published as the encryption key descriptor. |
| `OLIVARES_SAML_SP_ENTITY_ID` | Yes | — | Entity id this engine presents as the SAML service provider. Required when the protocol is `saml`. |
| `OLIVARES_SAML_SP_KEY_PEM` | No | — | Service-provider encryption private key in PEM, which decrypts encrypted assertions. |
| `OLIVARES_SAML_SP_SIGN_CERT_PEM` | No | — | Service-provider signing certificate in PEM, published as the signing key descriptor. |
| `OLIVARES_SAML_SP_SIGN_KEY_PEM` | No | — | Service-provider signing private key in PEM, which signs authentication requests. |
| `OLIVARES_SANDBOX_RUNTIME_CONFIG` | No | — | Path to the JSON configuration of the sandbox runtime that isolates agent execution. |
| `OLIVARES_SECRETREF_AWS_REGION` | No | — | Region used for AWS Secrets Manager references. Falls back to `AWS_REGION` and `AWS_DEFAULT_REGION`. |
| `OLIVARES_SECRETREF_AZURE_API_VERSION` | No | — | Azure Key Vault API version requested. |
| `OLIVARES_SECRETREF_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. |
| `OLIVARES_SECRETREF_AZURE_VAULT_URL` | No | — | Default Azure Key Vault URL for references that do not name one. |
| `OLIVARES_SECRETREF_GCP_ENDPOINT` | No | — | Endpoint override for Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_PROJECT` | No | — | Default Google Cloud project for Secret Manager references that do not name one. |
| `OLIVARES_SECRETREF_GCP_TOKEN` | No | — | Token used against Google Secret Manager. |
| `OLIVARES_SECRETREF_INFISICAL_ENV` | No | — | Default Infisical environment for references that do not name one. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN` | No | — | Token used against Infisical. |
| `OLIVARES_SECRETREF_INFISICAL_URL` | No | — | Base URL of the Infisical server secret references resolve against. |
| `OLIVARES_SECRETREF_INFISICAL_WORKSPACE_ID` | No | — | Default Infisical workspace for references that do not name one. |
| `OLIVARES_SECRETREF_K8S_APISERVER` | No | — | Kubernetes API server secret references resolve against. |
| `OLIVARES_SECRETREF_K8S_CA_FILE` | No | — | Path to the certificate authority bundle used to verify the Kubernetes API. |
| `OLIVARES_SECRETREF_K8S_TOKEN_FILE` | No | — | Path to the service-account token file used against the Kubernetes API. |
| `OLIVARES_SECRETREF_VAULT_ADDR` | No | — | Address of the HashiCorp Vault server secret references resolve against. Falls back to `VAULT_ADDR`. |
| `OLIVARES_SECRETREF_VAULT_NAMESPACE` | No | — | Vault namespace secret references resolve in. Falls back to `VAULT_NAMESPACE`. |
| `OLIVARES_SECRETREF_VAULT_TOKEN` | No | — | Token used against HashiCorp Vault. |
| `OLIVARES_SECRET_STORE_KEY` | No | — | Key that encrypts operator secrets held in the store. |
| `OLIVARES_SERVERTOOL_EGRESS_CONFIG` | No | — | Путь к JSON-файлу разрешений (grants) шлюза egress для серверных инструментов провайдера (веб-поиск, веб-загрузка, выполнение кода) во встроенном прокси. Читается только сборками, скомпилированными с тегами `enterprise` и `addon_airs`. Если переменная не задана, эти инструменты остаются в режиме только наблюдения; файл, который не удаётся прочитать или разобрать, запрещает каждый распознанный серверный инструмент с egress, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_SERVER_URL` | No | — | Base URL of the engine the CLI talks to, when `--server` is not given. |
| `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN` | No | — | Адрес прослушивания конечной точки регистрации агентов в формате `host:port`: конечная точка только с серверным TLS, где агент узла регистрируется с одноразовым токеном до получения сертификата. Считывается при запуске; пустое значение по умолчанию означает отсутствие слушателя. Сборка Community эту переменную не читает. |
| `OLIVARES_SESSIONS_AGENT_LINK_LISTEN` | No | — | Адрес прослушивания канала связи с агентами в формате `host:port`: конечная точка с взаимным TLS, которую редакция, собранная из этого дерева исходников, предоставляет своим агентам узлов. Считывается при запуске; пустое значение по умолчанию означает отсутствие слушателя. Сборка Community эту переменную не читает. |
| `OLIVARES_SESSIONS_MANAGED_STOP_ADMISSION_TIMEOUT` | No | `10s` | Максимальное время допуска управляемого запроса Stop, заданное положительной длительностью Go с единицей измерения. Читается при запуске; недопустимое или неположительное значение не позволяет запустить приложение. Не ограничивает время завершения процесса. |
| `OLIVARES_SESSION_BUDGET_AVAILABILITY` | No | — | Whether session budget enforcement is required, and what happens when the budget service cannot answer. |
| `OLIVARES_SESSION_CONTEXT_AVAILABILITY` | No | — | Whether session context governance is required, and what happens when the context service cannot answer. |
| `OLIVARES_SESSION_KILLSWITCH_SWEEP` | No | `15s` | How often an active session is re-checked against the kill switch, as a Go duration. `0` leaves only the check at launch. |
| `OLIVARES_SESSION_PEP_TOKEN_FILE` | No | — | Path to the file holding the token the session enforcement point requires. |
| `OLIVARES_SESSION_PEP_URL` | No | — | Base URL of the policy enforcement point a governed agent session calls before acting. |
| `OLIVARES_SESSION_RUNTIME_BASE_URL` | No | — | Base URL the launched session runtime calls back to. |
| `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN` | No | `claude` | Executable the session runtime launches. |
| `OLIVARES_SESSION_RUNTIME_CODEX_BIN` | No | — | Explicit override selecting the official Codex executable instead of the newest verified managed install or `codex` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_GEMINI_BIN` | No | — | Pinned official Gemini CLI executable the session runtime may operate; unset, the Gemini CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GROK_BIN` | No | — | Explicit override selecting the official Grok executable instead of the newest verified managed install or `grok` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` | No | — | Явный выбор официального исполняемого файла OpenCode вместо новейшей проверенной управляемой установки или `opencode` из `PATH` движка. Драйвер регистрируется при запуске даже без этой переменной; если исполняемый файл не найден, запуск сеанса отклоняется. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` | No | — | Path to the file holding the session runtime's credential, refreshed by rotation. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_TTL` | No | `15m` | Lifetime of a minted session runtime credential, as a Go duration. |
| `OLIVARES_SESSION_RUNTIME_WIF` | No | — | Whether the session runtime takes its credential from workload identity federation instead of a token file. |
| `OLIVARES_SESSION_RUNTIME_WIF_RULE` | No | — | Which federation rule the session runtime exchanges its workload identity under. |
| `OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX` | No | `olivares/` | Prefix of the branch a session gets when it is started with a new git worktree; git checks the resulting branch name. |
| `OLIVARES_SESSION_WORKTREE_DIR` | No | — | Directory that holds the git worktrees of sessions started with a new worktree; the default is session-worktrees in the data directory. |
| `OLIVARES_SIEM_FORWARD_INTERVAL` | No | — | How often signed ledger records are forwarded to the configured SIEM, as a Go duration. |
| `OLIVARES_SOURCES_CONFIG` | No | — | Path to the JSON file that wires real observation sources and identity roster providers before the engine starts. |
| `OLIVARES_SSO_PROTOCOL` | No | — | Single sign-on protocol to wire: `oidc` or `saml`. Unset means no federation, and the endpoints report it rather than half-wiring one. |
| `OLIVARES_SSO_SECRET_KEY` | No | — | Key that encrypts the federation client secret and service-provider private keys at rest. |
| `OLIVARES_TARGET_BINDING_KEY` | No | — | Key that binds an orchestration target to this deployment, inline. Prefer the file form. |
| `OLIVARES_TARGET_BINDING_KEY_FILE` | No | — | Path to the orchestration target binding key. |
| `OLIVARES_TENANT` | No | — | Default tenant for CLI commands, when `--tenant` is not given. |
| `OLIVARES_THREATINTEL_CONFIG` | No | — | Path to the JSON configuration of threat-intelligence ingest. Read by the Business edition. |
| `OLIVARES_THREATINTEL_SIGNING_KEY` | No | — | Signing key for threat-intelligence bundles the engine publishes. |
| `OLIVARES_TOKEN` | No | — | API token the CLI authenticates with, when no token flag such as `--token-file` is given. |
| `OLIVARES_TOOL_PIN_CONFIG` | No | — | Путь к необязательной JSON-конфигурации (`require_pin_approval`) хранилища закреплений инструментов MCP, которое сборки, скомпилированные с тегом `enterprise`, запускают независимо от того, задана ли эта переменная. Читается при запуске движка. Если переменная не задана, сохраняется доверие при первом использовании (trust on first use); файл, который не удаётся прочитать или разобрать, требует одобрения оператора для неизвестных инструментов, пока файл не будет исправлен, а движок перезапущен. |
| `OLIVARES_TOTP_SEED_KEY` | No | — | 32-байтный ключ в кодировке Base64, который запечатывает хранимые секреты TOTP. Задайте один и тот же ключ на узлах HA; если он не задан, движок создаёт закрытый файл totp-seed.key в своём каталоге данных. |
| `OLIVARES_UPDATE_CHANNEL` | No | — | Release channel the update check asks for, such as `stable`. |
| `OLIVARES_UPDATE_ENDPOINT` | No | — | Base URL the update check queries. Unset leaves the update check off. |
| `OLIVARES_UPGRADE_TOKEN` | No | — | Download token `olivares upgrade` presents when fetching a build from a credentialed repository. |
| `OLIVARES_VECTOR_API_KEY` | No | — | API key for the external vector index. |
| `OLIVARES_VECTOR_BACKEND` | No | — | Which vector index backs knowledge search. Unset keeps the in-process index, which is the air-gapped default. |
| `OLIVARES_VECTOR_DIM` | No | — | Vector dimension of the index, which has to match the embeddings model. |
| `OLIVARES_VECTOR_DSN` | No | — | Connection string for the external vector index. |
| `OLIVARES_VECTOR_NAMESPACE` | No | `knowledge_ann` | Table or collection the vector index writes to. |
| `OLIVARES_VECTOR_TIMEOUT` | No | — | Per-request timeout for the vector index, as a Go duration. |
| `OLIVARES_VOICE_CALL_CONFIG` | No | — | Path to the JSON configuration of the inbound voice webhook. |
| `OLIVARES_VOICE_DISPATCH_CONFIG` | No | — | Path to the JSON configuration of outbound voice dispatch. |
| `OLIVARES_WEBAUTHN_ORIGINS` | No | — | Comma-separated origins accepted for WebAuthn ceremonies. |
| `OLIVARES_WEBAUTHN_RPID` | No | — | WebAuthn relying-party id for the privileged-login flow. It has to match the site's registrable domain. |
| `OLIVARES_WEBAUTHN_RP_NAME` | No | — | Display name of the WebAuthn relying party, as shown by the authenticator. |
| `OLIVARES_WIF_BASE_URL` | No | — | Endpoint the workload identity exchange is performed against. |
| `OLIVARES_WIF_REFRESH_SLACK` | No | `60s` | How long before expiry a federated credential is refreshed, as a Go duration. |
| `OLIVARES_WIF_SPIFFE_SOCKET` | No | — | Path to the SPIFFE workload API socket the engine fetches its identity from. |
| `OLIVARES_WIF_TRUST_DOMAIN` | No | — | SPIFFE trust domain accepted for workload identity. |
| `OLIVARES_WORK_OUTBOX_INTERVAL` | No | — | How often the work-kernel outbox is drained, as a Go duration. `0` disables the pump. |
| `OLIVARES_WORK_TOKEN` | No | — | Собственные учётные данные сессии с ограниченной областью действия для работы, внедряемые механизмом запуска сессий и читаемые командами work. Операторы не должны их передавать. Их значение всегда скрывается. |

### Variable families

These prefixes name families whose member variables are built at runtime — the per-provider and per-backend keys the engine composes from a provider name. The concrete members it composes are in the table above.

| Prefix | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_AUDIT_ARCHIVE_` | No | — | Family prefix for the audit archive settings listed above. |
| `OLIVARES_CODEX_HOOK_` | No | — | Family prefix for the Codex hook client and server settings listed above. |
| `OLIVARES_DR_OFFSITE_` | No | — | Family prefix for the offsite replication settings listed above. |
| `OLIVARES_EMBEDDINGS` | No | — | Family stem for the unprefixed embeddings settings, which configure the OpenAI-compatible provider. |
| `OLIVARES_EMBEDDINGS_` | No | — | Family prefix from which the per-provider embeddings keys are built, by appending the provider name and then the setting. |
| `OLIVARES_GROK_HOOK_` | No | — | Family prefix for the Grok Build hook client and server settings listed above. |
| `OLIVARES_HOOK_PEP_` | No | — | Family prefix for the Claude Code hook client and server settings listed above. |
| `OLIVARES_KEY_WRAP` | No | — | Family stem naming the key management backend that wraps signing keys. |
| `OLIVARES_KEY_WRAP_` | No | — | Family prefix from which the per-backend key-wrapping keys are built. |
| `OLIVARES_LEDGER_KMS_` | No | — | Business edition only. Family prefix from which the per-backend ledger signer keys are built. |
| `OLIVARES_OIDC_` | No | — | Family prefix for the OIDC federation settings listed above. |
| `OLIVARES_OTEL_` | No | — | Family prefix for the trace export settings listed above. |
| `OLIVARES_SAML_` | No | — | Family prefix for the SAML federation settings listed above. |
| `OLIVARES_SECRETREF_` | No | — | Family of settings for external secret-reference backends, including token-file references. |
| `OLIVARES_SESSION_RUNTIME_` | No | — | Family prefix for the session runtime settings listed above. |
| `OLIVARES_VECTOR_` | No | — | Family prefix for the vector index settings listed above. |
| `OLIVARES_WIF_` | No | — | Family prefix for the workload identity federation settings listed above. |
| `OLIVARES_WORK_` | No | — | Family prefix for the per-run values the engine passes into a launched work session. |

<!-- END GENERATED olivares-env-reference -->

## Выбор хранилища

Движок выбирает движок своего хранилища из `--engine`.

| Движок | Когда использовать | Примечания |
| --- | --- | --- |
| `sqlite` (по умолчанию) | Единый бинарник, один узел, air-gapped-установки. | Чисто-Go встроенное хранилище; ноль внешних зависимостей. Без `--dsn` файл хранилища лежит в каталоге данных. |
| `postgres` | Мульти-тенантные и scale-out-развёртывания. | Добавляет изоляцию тенантов через row-level-security. Требует роль приложения с минимальными привилегиями. |

SQLite — это значение по умолчанию, и ему не нужен внешний сервис. Выбор `postgres` включает страховку row-level-security, изолирующую тенантов: движок **отказывается запускаться** против роли Postgres-суперпользователя или роли `BYPASSRLS`, если эта защита явно не переопределена, потому что такая роль отключила бы страховку изоляции тенантов. Оверлей Compose Postgres провижинит роль приложения с минимальными привилегиями при первой инициализации, так что эта страховка реальна.

:::tip[Хранилище по умолчанию намеренно скучное]
SQLite здесь не игрушечное значение по умолчанию. Это готовое-к-air-gap, без-зависимостей хранилище для одноузловой топологии, и это то хранилище, которое запускает развёртывание Docker Compose одной командой. Переходите на Postgres, когда вам нужна мульти-тенантная изоляция или горизонтальное масштабирование, не раньше. См. [self-hosting](/ru/how-to/self-hosting/) и [обзор архитектуры](/ru/explanation/architecture/overview/).
:::

## Интервал чекпойнтов аудита

Журнал аудита является append-only, hash-chained и заякорен подписанными Ed25519 чекпойнтами. `--checkpoint-interval` управляет тем, как часто записывается подписанный чекпойнт поверх цепочки каждого тенанта (по умолчанию `1h`; `0` отключает чекпойнты). Финальный чекпойнт при завершении записывается до закрытия хранилища, так что цепочка заякорена как при чистом завершении, так и по интервалу. Подписанный путь экспорта и пересылки описан в пересылка аудита в Splunk (Olivares AI Business).

## Безопасные значения по умолчанию

Это позиции, действующие без какой-либо конфигурации, кроме `serve`. Это стойка безопасности продукта по умолчанию, а не опциональное ужесточение.

| Область | По умолчанию | Что это значит |
| --- | --- | --- |
| Учётные данные | Не поставляются | Имени пользователя или пароля по умолчанию не существует. При первой загрузке без пользователей движок выпускает одноразовый setup-токен и печатает его только в стандартный вывод — никогда в логи. |
| Настройка при первом запуске | Одноразовый токен | Администратор создаёт первого пользователя этим токеном, затем входит в систему. Токен показывается один раз и одноразов. |
| Транспорт | TLS включён | HTTP и gRPC по умолчанию обслуживаются поверх TLS; самоподписанный сертификат генерируется в каталоге данных, если ни один не предоставлен, и логируются как его отпечаток сертификата, так и его значение `--pin-sha256`. |
| Адрес привязки | Все интерфейсы | `--listen` и `--grpc-listen` по умолчанию — `:8443` и `:8444`. Ограничивайте движок его собственным хостом намеренно: `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`. |
| Режим открытого текста | Выкл | `--insecure` — единственный способ выдавать открытый текст, и путь gRPC падает закрыто, а не деградирует. Предназначен только для локальной разработки. |
| Демо-сидинг | Выкл | `--seed-demo` выключен по умолчанию и отказывается от любой не-loopback-привязки, потому что он выпускает демо-администратора с публичным паролем. |
| Дом телеметрии | Выкл | Движок не звонит домой: канала телеметрии-к-вендору нет, и ничего не отправляется как побочный эффект работы. Исходящие соединения существуют к источникам, которые вы настраиваете, плюс `olivares upgrade`, когда вы его запускаете, и аренда лицензии сервера, активированного лицензией Engineer или Business. `olivares upgrade` обращается к каналу обновлений, если `--endpoint` или `--bundle` не указывают в другое место. Именно это делает возможной [air-gapped-установку](/ru/how-to/air-gap-install/) с нулевым egress. |

:::caution[Достижим по умолчанию, ограничивается по намерению]
Привязки по умолчанию принимают соединения на всех интерфейсах: это сервер, и защищают его включённый TLS, отсутствие учётных данных по умолчанию и одноразовый токен настройки. Намеренное решение оператора — это ограничение: `--listen 127.0.0.1:8443` для бинарника, `OLIVARES_BIND=127.0.0.1` для стека Compose. Никогда не сочетайте не-loopback-привязку с `--insecure`: движок отказывается от такой комбинации.
:::

### Первая загрузка на практике

При свежей установке движок печатает блок `FIRST-BOOT SETUP` в стандартный вывод, содержащий одноразовый setup-токен. Администратор использует его, чтобы создать первого пользователя, затем аутентифицируется. Под Docker Compose токен читается из логов контейнера:

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
# затем откройте https://localhost:8443 (самоподписанный TLS по умолчанию)
```

Setup-эндпойнт и login-эндпойнт являются частью контракта OpenAPI продукта; см. [Справочник API](/reference/api/). Непрозрачная (opaque) модель токенов сессии и API-ключей, стоящая за ними, описана в [модели безопасности](/ru/explanation/security/security-model/).

## Что эта страница не покрывает

Это проверенная, общая поверхность конфигурации. Она **не** перечисляет каждый продвинутый флаг для мультиузловых и mutual-TLS-топологий — они относятся к распределённым и air-gapped-развёртываниям, описанным в [обзоре архитектуры](/ru/explanation/architecture/overview/) и перечисленным полностью в [Справочнике CLI](/ru/reference/cli/). Там, где настройка находится на стадии проектирования или специфична для топологии, она документирована там, а не представлена здесь как стабильная ручка.

О границах того, что продукт наблюдает, и о том, где покрытие разбито на уровни, читайте [Ограничения](/ru/start/honesty-and-limits/).
