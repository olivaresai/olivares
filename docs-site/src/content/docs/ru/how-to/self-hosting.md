---
title: Самостоятельный хостинг Olivares AI
description: >-
  Запускайте Olivares AI самостоятельно (один бинарный файл, Docker Compose или
  Kubernetes) с безопасными настройками по умолчанию: без учётных данных по умолчанию,
  с одноразовым токеном установки, с включённым TLS и без обязательной телеметрии.
---

> Пакеты развёртывания предоставляются через канал Olivares AI Business; их публикация здесь не подтверждена. Перед использованием локального чарта проверьте пакет и издателя по инструкции канала. Пример манифеста использует файл Olivares AI Business `business-install.yaml`. Изолированная установка требует Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Опубликованные артефакты Olivares AI <!-- release -->`1.0.7`<!-- /release --> подписаны с помощью cosign / Sigstore и снабжены аттестациями SBOM и SLSA. Проверяйте каждый загруженный артефакт перед запуском.

Olivares AI рассчитан **прежде всего на самостоятельное размещение**. Весь продукт — один
статический бинарный файл со встроенным веб-интерфейсом, поэтому самое простое развёртывание —
один файл; для нескольких узлов и рабочей среды есть Compose и Kubernetes. У всех путей одинаковые
безопасные настройки по умолчанию: нет учётных данных по умолчанию, одноразовый токен установки,
включённый TLS.

Обязательной телеметрии нет. Olivares AI Community никогда не обращается к Olivares AI. Olivares AI Engineer и Olivares AI Business, купленные онлайн, обращаются к `licenses.olivares.ai`, чтобы активировать лицензию и продлевать её 72-часовую аренду. Договор Olivares AI Enterprise может включать лицензию, которую сервер проверяет сам, без этого обращения. Всё остальное, что выходит из вашей сети, вы настраиваете или запускаете сами: обращения к API ваших моделей, выходы SIEM и webhook, внешний поставщик эмбеддингов, `olivares upgrade`.

Это руководство представляет собой **страницу принятия решения** о развёртывании —
варианты и их безопасные настройки по умолчанию с первого взгляда. Пошаговую установку
для каждого сценария руководства по началу работы описывают от и до:
[один узел (systemd)](/ru/tutorials/getting-started/single-node/) ·
[Docker Compose](/ru/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/ru/tutorials/getting-started/kubernetes/) ·
[изолированная среда (air-gapped)](/ru/tutorials/getting-started/air-gapped/). Чтобы
сначала криптографически проверить артефакты, см.
[Проверка того, что вы скачали](/ru/how-to/verify-a-release/); для отключённых от сети
площадок см. [Установка в изолированной среде (air-gapped)](/how-to/air-gap-install/).

**Доставка событий NATS:** Мост Core NATS и NATS JetStream требуют Olivares AI Business Identity & Scale. Olivares AI Community доставляет события внутри процесса.

## Безопасные настройки по умолчанию (все пути)

| По умолчанию | Поведение |
|---|---|
| **Учётные данные** | отсутствуют. При первой загрузке выводится **одноразовый токен установки** (`olst_…`); с его помощью вы создаёте первого администратора. |
| **TLS** | включён по умолчанию. `--insecure` (открытый текст) предназначен только для локальной разработки на localhost. |
| **Привязка (bind)** | по умолчанию **все интерфейсы** (`:8443`, `:8444`) — это сервер. Чтобы ограничить его этим хостом, передайте `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`. |
| **Лицензия** | В открытом (AGPL) бинарнике лицензия проверяется **офлайн** (Ed25519) и служит только для аттестации: она никогда не блокирует и не ухудшает открытый продукт, и это не изменится. Olivares AI Business включает Regulated Operations, AI Runtime Security, Compliance Packs и Identity & Scale в одну подписку. Клиенты могут включать или отключать каждое семейство. Olivares AI Engineer и Olivares AI Business используют один лицензированный исполняемый файл. Остальной коммерческий код закрыт. |
| **Телеметрия-домой** | отключена. С Olivares AI Engineer или Olivares AI Business, купленным онлайн, сервер продлевает лицензию через `licenses.olivares.ai` примерно в течение минуты после каждого запуска. |

## Репозиторий пакетов (рекомендуется)

На Linux-сервере установите Olivares AI из подписанного репозитория пакетов
(`https://packages.olivares.ai`, отпечаток OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`). Для Alpine, прямой загрузки пакетов и правил
брандмауэра см. [Установка из пакета](/ru/how-to/install-from-packages/).

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Выполняйте команду в POSIX-совместимой оболочке (`bash`, `sh` или `zsh`, но не `fish`).

## Вариант 1 — единый бинарный файл

Соберите один статический артефакт (хранилище SQLite на чистом Go, поэтому
C-инструментарий не требуется) и запустите его:

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

При первой загрузке движок выводит баннер установки:

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

Создайте первого администратора, затем войдите в систему:

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

Каталог данных содержит базу данных SQLite, ключ подписи аудита и материал TLS —
делайте его резервную копию и защищайте его.

### Сертификат компании

Браузер доверяет серверу после того, как человек установит собственный центр сертификации сервера со страницы `https://<имя>:8443/trust`, или сразу, если сервер выдаёт сертификат компании. Чтобы сервер выдавал сертификат компании:

1. Сохраните адрес сервера в **Настройки › Адрес сервера**. Этот адрес должен быть в сертификате.
2. В разделе **Сертификат** вставьте или выберите цепочку сертификатов (сначала сертификат сервера, затем промежуточные сертификаты, PEM) и выберите файл её закрытого ключа (PEM, без парольной фразы). Страница никогда не показывает ключ: она называет файл, его размер и алгоритм ключа, например «Ключ RSA, 2048 бит». Файл, в котором цепочка и ключ лежат вместе, кладут в поле цепочки, и страница извлекает из него ключ.
3. Выберите **Загрузить и использовать**. Работающий сервер сразу начинает выдавать сертификат. Перезапуска нет.

В терминале то же делает `olivares certificate upload --cert chain.pem --key server-key.pem`, а `olivares certificate show` показывает используемый сертификат.

Для изменения нужна дополнительная проверка для административных действий (totp или ключ доступа), и журнал аудита его записывает. Сервер отклоняет ключ, который не относится к сертификату, ключ слабее RSA 2048 или ECDSA P-256, сертификат с истёкшим сроком или без адреса сервера и цепочку, которая не доходит до центра сертификации. Отклонённая загрузка ничего не меняет. Файл `.pfx` или `.p12` сначала преобразуйте в PEM: `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` и `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`.

Сервер записывает ключ туда же, где хранит собственный ключ TLS: в `tls.key` в каталоге данных, который может читать только учётная запись сервера. Ни один маршрут его не возвращает. Пока используется сертификат компании, сервер хранит собственную пару как `tls.crt.local` и `tls.key.local`. **Использовать собственный центр сертификации сервера** (или `olivares certificate revert --yes`) возвращает эту пару. Каждый сертификат, который заменила загрузка или убрал возврат, сохраняется как `tls.crt.operator-<UTC>` и `tls.key.operator-<UTC>`. Сервер хранит три самые новые пары и удаляет более старые. Удаляйте их вручную, когда они больше не нужны.

### Пользовательский каталог данных (`layout: custom`)

Раскладка native по умолчанию — `/var/lib/olivares`. Подписанный адаптер службы
(`install.sh --data-dir`, `scripts/install-service.sh`) допускает
**пользовательский** каталог данных по **форме**, а не по списку разрешённых.
Манифест владения записывает `"layout": "custom"` (`INSTALL.md`).

SDD 04 §6: каждое настраиваемое поле объявляет владельца, схему, допустимые
источники и валидатор. Здесь адаптер владеет выделенным каталогом; оператор
владеет родителем. Это собственные строки отказа адаптера
(`scripts/install-service.sh`):

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` использует то же правило двух уровней для `OLIVARES_DATA_DIR`:
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`. Он учитывает `OLIVARES_DATA_DIR` и явно выбранный
`OLIVARES_WORKSPACE_DIR`.

Юнит выводит каталог как `ReadWritePaths=<data-dir>`. Он задаёт `ProtectHome=false` и
`PrivateTmp=false`, поэтому каталогу под `/home`, `/root`, `/run/user`, `/tmp` или
`/var/tmp` не нужно дополнительного монтирования. Установщик предупреждает, что `/tmp` и
`/var/tmp` могут очищаться при загрузке или по таймеру.

`olivares uninstall` допускает этот пользовательский каталог только когда юнит
по индексированному пути запускает движок с ним, или когда preserve уже оставил
свидетель удаления рядом с конфигурацией службы. Диагностируйте записанную
раскладку AgentOps командой `olivares doctor` — см.
[Устранение неполадок](/ru/how-to/troubleshooting/#agentops-layout-check).

Для пакетных установок значение по умолчанию остаётся `/var/lib/olivares`. См.
[Установка из пакета](/ru/how-to/install-from-packages/). На macOS см.
[Установка через Homebrew](/ru/how-to/install-from-homebrew/).

## Вариант 2 — Docker Compose (один узел, SQLite)

Репозиторий поставляется со стеком Compose:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

Строка `printf` один раз записывает в `deploy/compose/.env` адрес, который открывают с других машин: полное имя этого хоста из `hostname -f`. Внутри контейнера сервер видит только имя самого контейнера, поэтому его сертификат, адрес, который он выводит, и ключи доступа (passkeys) следуют `OLIVARES_PUBLIC_URL`. Если к серверу обращаются по другому имени, измените эту строку в `deploy/compose/.env` до `up`.

Для многоарендного бэкенда Postgres задайте пароли и наложите оверрайд Postgres:

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[На каких интерфейсах хоста слушают порты]
Команда по умолчанию контейнера привязывается к `0.0.0.0` *внутри контейнера*; кто его
достигает, решает отображение портов на хосте. Стек Compose по умолчанию публикует порты
8443 и 8444 на всех интерфейсах хоста: задайте `OLIVARES_BIND=127.0.0.1` в
`deploy/compose/.env`, чтобы оставить их только на самом хосте. Для одного контейнера без
Compose используйте усиленный рецепт `docker run` из [Развёртывание с Docker](/ru/how-to/docker-deployment/).
Если TLS терминирует обратный прокси в контейнере, используйте `docker-compose.proxy.yml`, который не
публикует ни одного порта: [Прокси работает в контейнере](/ru/how-to/docker-deployment/#прокси-работает-в-контейнере).
:::

## Вариант 3 — Kubernetes (Helm)

Пакеты развёртывания предоставляются через канал Olivares AI Business; их публикация здесь не подтверждена. Перед использованием локального чарта проверьте пакет и издателя по инструкции канала. Пример манифеста использует файл Olivares AI Business `business-install.yaml`. Изолированная установка требует Olivares AI Enterprise.

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## Выбор топологии

| Топология | Когда | Хранилище | Шина событий |
|---|---|---|---|
| **Единый бинарный файл** | один узел, лаборатория, небольшой estate, изолированная среда | SQLite (встроенный) | внутрипроцессная |
| **Распределённая** | несколько хостов, масштабирование, многоарендность | Postgres + RLS | внутрипроцессная + **мост NATS** (`OLIVARES_BUS_CONFIG`; межузловая доставка честно реализована не более одного раза (at-most-once)) |
| **Изолированная (air-gapped)** | исходящий трафик запрещён | SQLite или Postgres | внутрипроцессная (мост NATS опционален внутри периметра) |

**Плоскость данных (коллекторы) всегда работает на вашей инфраструктуре** — сервер
— это единственное, для чего вы выбираете, где его размещать.
[Обзор архитектуры](/ru/explanation/architecture/overview/) объясняет компромиссы.

## Подключение реальных источников

Свежая установка имеет пустой estate. Подключите реальные источники (Postgres pgAudit,
CloudTrail, OpenTelemetry от агентов, eBPF), чтобы access map заполнялась — см.
[подключение источника](/ru/how-to/connect-a-source/) и
[подключение Claude Code](/ru/how-to/connect-claude-code/). Для поверхности конфигурации
см. [справочник по конфигурации](/ru/reference/configuration/).
