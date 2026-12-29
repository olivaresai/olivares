---
title: Справочник консоли — все экраны и требуемые разрешения
description: >-
  Все маршруты консоли Olivares AI, сгруппированные по областям консоли, с
  требуемым разрешением RBAC и справочной страницей, которую открывает
  встроенная ссылка помощи. Сгенерировано из собственной переписи маршрутов консоли.
---

:::note[Редакция]
SSO через провайдера OIDC или SAML, SCIM, источники каталогов (LDAP, Okta/Entra и IdP агентов/нагрузок) и жизненный цикл управляемых идентичностей, которые наполняют инвентаризацию идентичностей, требуют Olivares AI Business. Чтение инвентаризации идентичностей остаётся во всех редакциях. Access Map и результаты проверок безопасности входят в Olivares AI Engineer и Olivares AI Business. Olivares AI Community сохраняет общий приём наблюдений, каталог ресурсов, локальные учётные записи, роли и привязки, политики и одобрения. Платные панели и команды CLI скрыты; их опубликованные API-маршруты возвращают HTTP `501`. Включение модуля не добавляет реализацию Olivares AI Business.
:::

Эта страница — карта консоли. Здесь перечислен **каждый маршрут, монтируемый приложением**,
а не выборка или только те маршруты, которые кто-то вспомнил описать, с разрешением,
необходимым субъекту для входа, и ссылкой на дополнительные сведения.

У консоли **одна навигация: левая боковая панель**. В ней **Сессии**, **Файлы** и
**Инструменты**, затем **Ещё**, которая открывает под собой **Обзор**, **Правила**,
**Использование**, **Аудит**, **Люди**, **Безопасность** и **Эксплуатация**, — и «Настройки»
внизу; редакция и её лицензия — раздел настроек. «Ещё» сначала закрыта, а место под ней
остаётся видимым, пока вы в нём или пока там что-то ждёт вас («Правила» с ожидающим
одобрением). Каждый экран находится в одном месте, а строка ссылок над экраном перечисляет
другие экраны этого места. Место появляется, только если ваши права разрешают хотя бы один
из его экранов, а экран Olivares AI Business — только в редакции Olivares AI Business. Панель сворачивается до
значков и снова раскрывается; на узком экране та же панель открывается как выдвижная по
кнопке меню. Верхняя строка содержит заголовок страницы, поиск (⌘K или Ctrl+K), уведомления
и меню учётной записи. Палитра команд ищет те же экраны с теми же правами. Бывшие адреса
каталогов областей (`/areas/…`) открывают место, где теперь находятся их экраны, сохраняя
запрос и фрагмент.

Новая установка показывает только первую задачу: Обзор, Сессии, Инструменты ИИ,
Одобрения, мастер настройки и Настройки. Любой другой экран в ней —
предварительная версия: его адрес, API и CLI продолжают работать, а навигация, палитра
команд и сочетания клавиш его не показывают. Установка, существовавшая до обновления,
показывает все экраны, которые показывала раньше; так же ведёт себя установка, в которой
администратор выбрал модули (со следующего запуска), и установка с демонстрационными данными.

Страница **сгенерирована**. Перечень берётся из `web/src/features/route-census.json` —
только дополняемой переписи, которую `registry.route-conservation.test.ts` сверяет с
собранным роутером. Экран нельзя добавить, переместить или потерять без изменения этой
страницы. Название и однострочное описание каждого экрана — **собственные строки консоли**
из того же каталога переводов, который отображает консоль; здесь вы читаете то же,
что видите в продукте. Таблицы ниже группируют эти строки по областям: после «Обзора» и перед входом,
настройкой и учётной записью. Девять бывших адресов каталогов областей стоят вместе с маршрутами,
смонтированными вне реестра функций; каждый теперь перенаправляет в своё место.

:::note[Разрешения применяет движок, а не эта таблица]
Столбец `Требуется` указывает разрешение, которое консоль проверяет перед отображением
маршрута, используя действующие разрешения, полученные от движка. Движок независимо
авторизует запросы к API, включая запросы вне консоли. Видимость пункта не подтверждает,
что модуль настроен или готов к работе.
См. [Роли и разрешения](/ru/reference/modules/vi-governance/).
:::

## Как читать эту страницу

- **Экран** — название в строке ссылок над экраном и в палитре команд.
- **Путь** — URL относительно origin консоли вашего развёртывания. Это опубликованный
  контракт: закладка, прямая ссылка из runbook и перекрёстная ссылка документации используют
  именно эту строку.
- **Требуется** — разрешение RBAC. `любой вошедший пользователь` означает, что маршрут открыт
  каждому аутентифицированному субъекту; **вход не требуется** означает, что он обслуживается
  ещё до появления сессии.
- **Справка** — страница, которую открывает собственная ссылка помощи консоли для этого экрана.

Следующие заголовки — это области реестра, по которым перепись маршрутов группирует экраны:
Инфраструктура, ИИ, Данные и контекст, Работа и коммуникации, Автоматизация,
Безопасность и идентичность, Поставка, Надзор, затем
Система и настройки.

<!-- BEGIN GENERATED olivares-console-routes: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

Консоль публикует **74 маршрута**. Каждый из них приведён в таблицах ниже вместе с требуемым
разрешением и справочной страницей, которую открывает встроенная ссылка помощи.
Экран с пометкой Engineer или Business входит в эту редакцию и в более высокие; консоль
Community отвечает на его адрес, называя редакцию.

### Обзор

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Обзор | `/now` | Обзор инфраструктуры и её здоровья | любой вошедший пользователь | [главная документации](/ru/) |

### Инфраструктура

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Ресурсы | `/estate` | Что вы настроили и как части зависят друг от друга, включая рабочие элементы. | `tenant:admin` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Инвентаризация · **[Engineer](https://olivares.ai/pricing)** | `/inventory` | Агенты, MCP-серверы и модели, замеченные коннекторами, и когда каждый из них был виден в последний раз. | `inventory:catalog:read` | reference/modules/i-inventory (Olivares AI Engineer) |
| Рабочая область | `/workspace` | Агенты, сессии, ресурсы и активность в пределах одной рабочей области | `sessions:workspace:read` | [reference/modules/xx-multi-tenancy](/ru/reference/modules/xx-multi-tenancy/) |

### ИИ

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Инструменты ИИ | `/agent-tools` | Учётные записи, с которыми работают сессии; устанавливают и подключают инструменты администраторы развёртывания | `sessions:account:read` | [how-to/add-a-provider](/ru/how-to/add-a-provider/) |
| Управление сессиями | `/agentops` | Запускайте сессии и следите за работой каждой, включая те, что находит Olivares | `sessions:run:read` | [how-to/run-claude-code-with-olivares](/ru/how-to/run-claude-code-with-olivares/) |
| Операции с моделями · **[Engineer](https://olivares.ai/pricing)** | `/model-operations` | Собственные модели, допуск и развёртывания | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Модели · **[Engineer](https://olivares.ai/pricing)** | `/models` | Модели, маршрутизация и управление | `models:catalog:read` | reference/modules/x-models (Olivares AI Engineer) |
| Платформы · **[Engineer](https://olivares.ai/pricing)** | `/platforms` | Поверхности платформ провайдеров, матрица соответствия и жизненный цикл моделей по платформам; справочник, а не ваши серверы | `models:platforms:read` | reference/modules/x-models (Olivares AI Engineer) |
| Аккаунты провайдеров | `/provider-accounts` | Список именованных аккаунтов провайдеров и принятие существующего профиля провайдера как аккаунта | `sessions:account:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Привязки источников | `/provider-bindings` | Связывание настроенных источников с профилями провайдеров | `sessions:profile-binding:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Профили провайдеров | `/provider-profiles` | Регистрация и администрирование домашних каталогов провайдеров, под которыми запускаются сессии, и чтение их конфигурации по запросу | `sessions:profile:write` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Провайдеры | `/providers` | Регистрация API-ключей и конечных точек, с которыми запускаются сессии; их проверка, замена и отзыв | `sessions:provider:read` | [how-to/add-a-provider](/ru/how-to/add-a-provider/) |
| Ограничения частоты запросов · **[Engineer](https://olivares.ai/pricing)** | `/rate-limits` | Инвентарь лимитов Anthropic и их доступность (справочник только для чтения) | `models:ratelimits:read` | reference/modules/x-models (Olivares AI Engineer) |
| Песочница · **[Engineer](https://olivares.ai/pricing)** | `/sandbox` | Изолированное тестирование и воспроизведение агентов | `sandbox:run:read` | reference/modules/xvii-sandbox (Olivares AI Engineer) |
| Сессии | `/sessions` | Запускайте сессии и следите за работой каждой, включая те, что находит Olivares | `sessions:live:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Голос · **[Engineer](https://olivares.ai/pricing)** | `/voice` | Голосовые сессии и сессии реального времени | `voice:session:read` | reference/modules/xvi-voice (Olivares AI Engineer) |
| Шаблоны · **[Engineer](https://olivares.ai/pricing)** | `/workspace-templates` | Повторно используемые снимки конфигурации сессии: hooks, настройки, коннекторы и политики. | `sessions:template:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |

### Данные и контекст

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Agent Artifacts · **[Engineer](https://olivares.ai/pricing)** | `/agent-artifacts` | Навыки, расширения MCP и файлы инструкций: реестр, состояние и BOM цепочки поставок | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Расширения · **[Engineer](https://olivares.ai/pricing)** | `/capabilities` | Управление серверами MCP, навыками и инструментами | `capabilities:catalog:read` | reference/modules/v-capabilities (Olivares AI Engineer) |
| Каталог · **[Business](https://olivares.ai/pricing)** | `/catalog` | Курируемые и одобренные агенты и возможности | `catalog:entry:read` | reference/modules/xiv-catalog (Olivares AI Business) |
| Знания · **[Engineer](https://olivares.ai/pricing)** | `/knowledge` | Базы знаний, RAG и родословная данных | `knowledge:kb:read` | reference/modules/viii-knowledge (Olivares AI Engineer) |

### Работа и коммуникации

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Каналы · **[Engineer](https://olivares.ai/pricing)** | `/communications` | Сообщения между людьми и сессиями и каналы, по которым они идут | `sessions:channel:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Администрирование каналов · **[Engineer](https://olivares.ai/pricing)** | `/communications/administration` | Управляйте каналами и доступом к ним; это никогда не даёт права читать их сообщения | `sessions:channel:admin` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Передачи · **[Engineer](https://olivares.ai/pricing)** | `/communications/handoffs` | Работа, которую другие предлагают передать вам: прочитайте её, затем примите или отклоните | `sessions:delivery:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Ящик коммуникаций · **[Engineer](https://olivares.ai/pricing)** | `/communications/inbox` | Сообщения, отправленные вам: откройте каждое и подтвердите его | `sessions:delivery:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Новый канал · **[Engineer](https://olivares.ai/pricing)** | `/communications/new` | Создайте канал и выберите, кто может им пользоваться | `sessions:channel:write` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Привязки протоколов · **[Engineer](https://olivares.ai/pricing)** | `/communications/protocol-bindings` | Подключайте агентов к другим агентам и к MCP-серверам и смотрите, работает ли каждое подключение | `sessions:protocol-binding:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Кокпит · **[Engineer](https://olivares.ai/pricing)** | `/sessions/cockpit` | Ваши работающие сессии сразу, сначала те, которым нужны вы | `sessions:run:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Расписания сессий · **[Engineer](https://olivares.ai/pricing)** | `/sessions/schedules` | Сессии, которые запускаются по расписанию от имени владельца, и причина отклонённого запуска | `sessions:schedule:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |
| Работа · **[Engineer](https://olivares.ai/pricing)** | `/work` | Общая работа: единицы, зависимости, приемка и решения | `sessions:work:read` | [reference/modules/ii-sessions](/ru/reference/modules/ii-sessions/) |

### Автоматизация

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Оповещения · **[Engineer](https://olivares.ai/pricing)** | `/alerting` | Маршрутизация находок к назначениям и проверка доставок | `notify:route:read` | reference/modules/xv-notify (Olivares AI Engineer) |
| Webhooks · **[Engineer](https://olivares.ai/pricing)** | `/eventing` | Исходящие webhook-подписки, журнал перехваченных событий, доставки и очередь недоставленных сообщений | `eventing:subscription:read` | reference/modules/eventing (Olivares AI Engineer) |

### Безопасность и идентичность

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Карта доступа · **[Engineer](https://olivares.ai/pricing)** | `/access-map` | Что каждый агент читает и записывает (R/RW) | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Экспорт политик · **[Business](https://olivares.ai/pricing)** | `/agentcore-export` | Планирование, проверка и применение проекции правил управления этого тенанта на AWS AgentCore в виде политик Cedar; планирование ничего не записывает | `governance:agentcore-export:admin` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Управляемая политика · **[Engineer](https://olivares.ai/pricing)** | `/claude-policy` | Управляемая политика, hooks, MCP, песочница и policy-as-code | `governance:claude-policy:read` | [how-to/connectors/claude-code-hooks-pep](/ru/how-to/connectors/claude-code-hooks-pep/) |
| Риск агентов | `/agent-risk` | Что разрешено каждому агенту, какие риски с этим связаны и какие решения по ним приняты. | `governance:agent-risk:read` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Личности | `/identities` | Личности, группы и привязки агентов за каждым действием, заданные вручную или полученные из каталога. | `governance:identity:read` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Люди | `/identity` | SSO, SCIM и личности, которые используют ваши агенты | `user:read` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Прокси инференса · **[Engineer](https://olivares.ai/pricing)** | `/inference-proxy` | Шлюзы прокси, правила DLP исходящего трафика и одобрения устройств | `inferenceproxy:config:read` | reference/modules/inferenceproxy (Olivares AI Engineer) |
| Kill switch | `/killswitch` | Экстренная остановка, восстановление двумя людьми и локализация guardian | `governance:killswitch:admin` | [how-to/cookbook/kill-switch-drill](/ru/how-to/cookbook/kill-switch-drill/) |
| Разрешения | `/permissions` | Идентичности, роли и одобрения | `governance:identity:read` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Политики рутин · **[Engineer](https://olivares.ai/pricing)** | `/routine-policies` | Нижние границы периодичности, лимиты параллелизма, требования согласования, разрешённые cron-выражения и заблокированные окружения для рутин Claude Code | `governance:routine:read` | [reference/modules/vi-governance](/ru/reference/modules/vi-governance/) |
| Безопасность · **[Engineer](https://olivares.ai/pricing)** | `/security` | Ограничители, расследования и аномалии | `security:finding:read` | reference/modules/ix-security (Olivares AI Engineer) |

### Поставка

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Публикация в Git | `/git-publication` | Отправка коммитов, открытие pull request и слияние через одобренные цели Git | `gitpublish:target:read` | [reference/modules/gitpublish](/ru/reference/modules/gitpublish/) |

### Надзор

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Внедрение · **[Business](https://olivares.ai/pricing)** | `/adoption` | Продуктивность, принятие результатов и состав моделей | `adoption:metrics:read` | reference/modules/claudeadoption (Olivares AI Business) |
| Цепочка поставок | `/attestation` | Аттестация релиза: SLSA, SBOM, VEX и Scorecard | `observability:attestation:read` | [how-to/verify-a-release](/ru/how-to/verify-a-release/) |
| Реестр | `/audit` | Журнал свидетельств с обнаружением подмены | `audit:read` | reference/modules/ix-security (Olivares AI Engineer) |
| Панели · **[Business](https://olivares.ai/pricing)** | `/dashboards` | KPI руководства и отчётность | `tenant:admin` | reference/modules/xxi-executive-dashboards (Olivares AI Business) |
| Оценки · **[Engineer](https://olivares.ai/pricing)** | `/evals` | Качество, оценки и регрессии | `evals:run:read` | reference/modules/xii-evals (Olivares AI Engineer) |
| Состояние · **[Engineer](https://olivares.ai/pricing)** | `/health` | Время работы и SLA агентов и MCP | `health:status:read` | reference/modules/xxii-health (Olivares AI Engineer) |
| Наблюдаемость · **[Engineer](https://olivares.ai/pricing)** | `/observability` | Здоровье приёма по стандартам и детализация трассировок | `health:status:read` | reference/modules/observability (Olivares AI Engineer) |
| Операции | `/operations` | Хост, его диски, активные сессии и их использование за 24 часа, 7 или 30 дней. | `health:read` | [reference/console](/ru/reference/console/) |
| Охват · **[Engineer](https://olivares.ai/pricing)** | `/reach` | Смотрите, до каких адресов может дотянуться каждый инструмент и какие ждут одобрения. | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Хранение · **[Business](https://olivares.ai/pricing)** | `/retention` | Срок хранения каждого класса записей, проход, который его применяет, и его запечатанные сертификаты | `compliance:retention:read` | reference/modules/xiii-compliance (Olivares AI Business) |
| Бюджеты · **[Business](https://olivares.ai/pricing)** | `/stored-budgets` | Потребление относительно каждого сохранённого лимита. Зарезервированная ёмкость засчитывается в лимит. | `finops:budget:read` | reference/modules/xi-finops (Olivares AI Business) |
| Использование · **[Engineer](https://olivares.ai/pricing)** | `/usage` | Что использовали сессии за выбранные дни, рядом с 5-часовыми и недельными лимитами каждого аккаунта. | `sessions:run:read` | [reference/console](/ru/reference/console/) |

### Система и настройки

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| API Playground | `/api-playground` | Интерактивное изучение и тестирование API сервера | `tenant:admin` | [reference/modules/xix-api-manage-as-code](/ru/reference/modules/xix-api-manage-as-code/) |
| Резервные копии | `/backups` | Зашифрованные резервные копии сервера: создание, планирование, загрузка и восстановление | `system:admin` | [how-to/backup-and-restore](/ru/how-to/backup-and-restore/) |
| Администрирование | `/console` | Пользователи, SSO/IdP, рабочие пространства, группы агентов, роли, секреты, коннекторы, API-ключи и лицензия этой установки | `tenant:admin` | [reference/modules/xx-multi-tenancy](/ru/reference/modules/xx-multi-tenancy/) |
| Сравнение источника · **[Engineer](https://olivares.ai/pricing)** | `/console/sources/diff` | Сравнение базовой и head-ревизии подключённого Git-репозитория, файл за файлом | `system:admin` | [reference/console](/ru/reference/console/) |
| Журналы | `/logs` | Поток журнала движка в реальном времени с фильтрацией по уровню и модулю, поиском и паузой. | `system:admin` | [how-to/troubleshooting](/ru/how-to/troubleshooting/) |
| Начальная настройка | `/onboarding` | Пошаговая настройка развёртывания | `system:admin` | [start/quickstart](/ru/start/quickstart/) |
| Обновления | `/updates` | Версия, которую выполняет этот движок, самый новый подписанный релиз его канала и одно действие для установки | `system:admin` | [how-to/upgrade-and-rollback](/ru/how-to/upgrade-and-rollback/) |
| Хранилище | `/vault` | Ваши пароли, заметки и коды аутентификатора | `tenant:read` | [reference/console](/ru/reference/console/) |

### Вход, настройка и учётная запись

Эти маршруты монтируются вне реестра функций. Маршруты с отметкой **вход не требуется**
обслуживаются до появления сессии; только эти маршруты консоли работают так.

| Экран | Путь | Назначение | Требуется | Справка |
|---|---|---|---|---|
| Стартовая страница | `/` | Открывает сохранённую стартовую страницу или раздел «Сессии», если страница не выбрана. | любой вошедший пользователь | нет |
| Принять приглашение | `/accept-invite` | Страница, на которую ведёт приглашение по электронной почте: приглашённый задаёт пароль и присоединяется к рабочему пространству без предварительной сессии. | **вход не требуется** | нет |
| Выбрать новый пароль | `/choose-password` | Страница, где сессия, всё ещё использующая пароль, заданный администратором, должна прежде всего задать свой; до этого движок отклоняет остальные её запросы. | **вход не требуется** | нет |
| Войти | `/login` | Страница входа по учётным данным и токену для уже подготовленной учётной записи. | **вход не требуется** | нет |
| Подключить устройство | `/pair` | Страница одноразовой ссылки для подключения устройства: новое устройство входит без предварительной сессии. | **вход не требуется** | нет |
| Настройки | `/settings` | Настройки рабочего пространства и учётной записи | любой вошедший пользователь | нет |
| Первоначальная настройка | `/setup` | Одноразовая страница, превращающая новое развёртывание в готовое к работе: она поглощает setup-токен и создаёт первую учётную запись владельца. | **вход не требуется** | нет |
| Публичное состояние | `/status-page` | Здоровье компонентов для пользователей без входа, автоматически обновляемое, пока страница открыта. | **вход не требуется** | нет |
| Доверять этому серверу | `/trust` | Страница, где пользователь скачивает собственный удостоверяющий центр сервера, сверяет его отпечаток и выполняет шаги для своей системы, без предварительной сессии. | **вход не требуется** | нет |

<!-- END GENERATED olivares-console-routes -->

## Чего эта страница не сообщает

Это карта, а не руководство. Она говорит, какие экраны существуют, где они находятся и кто
может их открыть, но не проводит через задачу. Для этого начните с
[Путей по ролям](/ru/start/paths-by-role/) или [практических руководств](/ru/how-to/self-hosting/).

Экраны, чей backend отказывает закрыто, пока оператор его не подготовит, приведены здесь как
обычно: маршрут существует, и разрешение реально. Активные и ограниченные модули перечислены
в [обзоре модулей](/ru/reference/modules/overview/), а общее правило сформулировано на странице
[Ограничения](/ru/start/honesty-and-limits/). Список каталога области — не живое
чтение возможности или готовности.
