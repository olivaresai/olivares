---
title: Развёртывание с Docker
description: >-
  Загрузите и проверьте образ из Docker Hub, затем запустите Olivares AI в
  продакшене с Docker — усиленный однонодовый SQLite, мультиарендный Postgres,
  запланированные DR-бэкапы, терминация TLS на обратном прокси, обновления и
  закрепление по digest.
---

> Пакеты развёртывания предоставляются через канал Olivares AI Business; их публикация здесь не подтверждена. Перед использованием локального чарта проверьте пакет и издателя по инструкции канала. Пример манифеста использует файл Olivares AI Business `business-install.yaml`. Изолированная установка требует Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


Это руководство для инженеров и SRE, выводящих Olivares AI в
продакшен с Docker. Весь продукт — это один образ — движок со
встроенным веб-интерфейсом — поэтому один хост может запускать топологию SQLite
без внешних зависимостей, а переопределение для Postgres даёт мультиарендную
топологию, когда она вам нужна. Образы контейнеров основаны на AlmaLinux 10, системе Olivares AI Server (с
Node.js 24 для инструментов агентов), и запускаются от имени пользователя без прав root. На amd64
образу нужен процессор с x86-64-v2: такой есть у всех 64-битных процессоров Intel и AMD примерно с
2009 года; более старые процессоры и модели процессора qemu64 и kvm64 виртуальных машин не
поддерживаются, поэтому дайте виртуальной машине модель процессора хоста или x86-64-v2. Запущенный
на процессоре без него, контейнер сообщает причину и останавливается. Каждый путь сохраняет одни и те же безопасные
значения по умолчанию: никаких учётных данных по умолчанию, одноразовый токен
настройки и TLS, включённый по умолчанию. Порт хоста публикуется на всех интерфейсах,
потому что это сервер — ограничивайте его осознанно, как показано ниже.

:::note[Опубликованные образы контейнеров]
Образы контейнеров Olivares AI, контрольные суммы и подписи публикуются в Docker Hub и GHCR для каждого релиза. Проверяйте каждый digest перед использованием.
:::

Обзор всех вариантов развёртывания и их значений по умолчанию на странице
решений см. в разделе [Самостоятельный хостинг Olivares AI](/ru/how-to/self-hosting/).
Для отключённых площадок см. [Установку в air-gapped окружении](/ru/how-to/air-gap-install/);
для масштабирования вширь см. путь Kubernetes/Helm ниже.

## 1. Загрузите и проверьте образ

Основная загрузка контейнера — **Docker Hub**:

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

То же содержимое также публикуется в `ghcr.io/olivaresai/olivares` — идентичное
по digest, используется как резерв и как реестр сборки. Docker Hub ограничивает частоту
**анонимных** пулов; ghcr.io не ограничивает анонимные пулы публичных образов — поэтому
`docker login` или координата ghcr.io и есть выход, если узел CI или большой парк упирается
в лимит. Теги несут **без
ведущего `v`**: `:<version>` закрепляет релиз, а `:latest` плавает в обоих публичных
реестрах (`linux/amd64`, `linux/arm64`). Усиленные контейнерные образы FIPS 140-3 и
STIG распространяются через `licenses.olivares.ai` в виде подписанных архивов для
`docker load` (только `linux/amd64`), а не в виде тегов публичных реестров.

Olivares AI работает на ваших хостах, поэтому проверяйте перед запуском.
Подпись **бесключевая** (Sigstore) против идентичности GitHub Actions проекта и
работает одинаково с любым из реестров — подписи и аттестации копируются в
Docker Hub через `cosign copy`, поэтому digest тот же:

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ crane digest "$IMAGE:$tag" >/dev/null || IMAGE=ghcr.io/olivaresai/olivares; } &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Полная цепочка — подпись контрольных сумм, SBOM, OpenVEX, происхождение SLSA —
в разделе [Проверьте то, что вы загрузили](/ru/how-to/verify-a-release/). После
проверки развёртывайте по **digest**, который вы проверили, а не по
изменяемому тегу (см. [§8](#8-закрепление-по-digest-для-продакшена)).

## 2. Один узел, SQLite

### Через `docker run` (усиленный)

Команда образа по умолчанию привязывается к `0.0.0.0` **внутри контейнера**,
чтобы вы могли поставить перед ним ingress; сопоставление портов на стороне
хоста решает, что доступно: ниже он публикуется на всех интерфейсах хоста — используйте
`-p 127.0.0.1:8443:8443`, чтобы оставить консоль только на хосте. Запускайте его не от root, в
режиме read-only, со сброшенными всеми capabilities:

```bash
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares \
  --hostname olivares \
  --user 65532:65532 \
  --read-only \
  --tmpfs /tmp \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  -p 8443:8443 \
  -p 8444:8444 \
  "$img" \
  serve \
    --listen=0.0.0.0:8443 \
    --grpc-listen=0.0.0.0:8444 \
    --data-dir=/var/lib/olivares \
    --checkpoint-interval=1h
```

Блок проверяет с помощью cosign только что скачанный digest и останавливается, если проверка не прошла (cosign должен быть установлен). Затем он запускает образ по этому digest, а не по тегу.

| Флаг | Зачем |
|---|---|
| `--user 65532:65532` | запуск под не-root UID `nonroot`, встроенным в образ |
| `--read-only` | корневая файловая система неизменяема; записываемы только том данных и `/tmp` |
| `--tmpfs /tmp` | записываемый временный tmpfs, требуемый из-за того, что rootfs только для чтения |
| `--cap-drop ALL` | движку не нужны Linux-capabilities |
| `--security-opt no-new-privileges` | блокировка повышения привилегий через setuid-бинарники |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | seccomp-профиль сессий, прочитанный из образа первой командой: стандартный профиль Docker плюс пространства имён пользователя, сети, монтирования, PID и IPC, в которых сессия изолирует свой инструмент (там, где Docker использует AppArmor, как в Debian и Ubuntu, `$apparmor` также выбирает AppArmor-профиль сессий, загруженный блоком) |
| `--security-opt systempaths=unconfined` | на сервере с двумя и более людьми сессия монтирует собственный `/proc`, в чём ядро отказывает, пока Docker закрывает записи `/proc` контейнера; без этой опции такая сессия не запускается, и отказ называет опцию. AppArmor-профиль сессий запрещает пути, которые Docker перестаёт закрывать ([что измерено](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)) |
| `--device /dev/net/tun` | устройство TUN, нужное маршруту сессии в вашу сеть (pasta в образе даёт каждой сессии свою сеть); без него сессия добирается только до HTTP и HTTPS через свой прокси, а Git по SSH или база данных в вашей сети не отвечают |
| `-v olivares-data:/var/lib/olivares` | сохранение каталога данных (см. [§5](#5-операционные-заметки)) |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` — адрес, который открывают с других машин. Внутри контейнера сервер видит только имя и адреса самого контейнера, поэтому его сертификат, адрес, который он выводит, и ключи доступа (passkeys) следуют этой настройке: `hostname -f` даёт полное имя этого хоста. Если к серверу обращаются по другому имени, укажите это имя с портом, который публикует первый `-p`. |
| `-p 8443:8443` | публикация HTTPS (REST + веб-интерфейс) **на всех интерфейсах хоста** |
| `-p 8444:8444` | публикация gRPC (приём и gRPC API) на всех интерфейсах хоста |

Прочитайте одноразовый токен настройки из логов и создайте первого
администратора:

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` принимает самоподписанный сертификат, который движок чеканит при первой
загрузке; замените его настоящим сертификатом через обратный прокси
([§6](#6-обратный-прокси--терминация-tls)) или собственным TLS-материалом. Токен
показывается **один раз** и одноразовый.

### Через Docker Compose

В репозитории поставляется стек Compose, который связывает том, сопоставление
опубликованные порты и те же флаги усиления, что и выше:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Where the console answers, and whether first setup is still pending:
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# Read the one-time first-boot setup token:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# What is running, and how to stop it. Every command needs the -f: this file lives in
# deploy/compose/, so a bare `docker compose ps` answers "no configuration file provided".
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down

# Then open https://localhost:8443 (self-signed TLS by default)
```

Строка `printf` один раз записывает в `deploy/compose/.env` адрес, который открывают с других машин: полное имя этого хоста из `hostname -f`. Внутри контейнера сервер видит только имя самого контейнера, поэтому его сертификат, адрес, который он выводит, и ключи доступа (passkeys) следуют `OLIVARES_PUBLIC_URL`. Если к серверу обращаются по другому имени, измените эту строку в `deploy/compose/.env` до `up`.

Базовый файл по умолчанию задаёт тег этого релиза в `docker.io/olivaresai/olivares` (Docker
Hub); для проверяемого продакшен-развёртывания задайте `OLIVARES_IMAGE` в
`deploy/compose/.env` на ссылку, закреплённую по digest (см.
[§8](#8-закрепление-по-digest-для-продакшена)). Данные сохраняются в томе
`olivares-data`.

### Выбор токена настройки

Сервер создаёт одноразовый токен и печатает его в своём логе. Вы можете выбрать его сами, например
на платформе, которая генерирует значения и показывает их в своей форме. Задайте не менее 32
случайных символов (`openssl rand -hex 32` печатает 64) в одной из этих настроек:

| Настройка | Назначение |
|---|---|
| `OLIVARES_SETUP_TOKEN` | Сам токен. В Compose задайте его в `deploy/compose/.env`. Тот, кто администрирует Docker, может прочитать его через `docker inspect`. |
| `OLIVARES_SETUP_TOKEN_FILE` | Путь внутри контейнера к файлу с токеном, например к секрету Compose или Kubernetes. UID `65532` должен иметь право его читать. |

Тогда сервер не печатает токен: его лог называет настройку. С коротким или угадываемым токеном он не
запускается, а когда появляется первая учётная запись, больше не читает эту настройку.

### Если терминалы и сессии инструментов не запускаются

Контейнер без профилей сессий отдаёт консоль, но отклоняет терминалы и сессии инструментов. Отказ,
первые шаги консоли и страница **Люди** называют недостающую опцию.

| Чего не хватает | Что вы видите |
|---|---|
| seccomp-профиля сессий | Ни одна сессия не запускается: `operation not permitted`. |
| AppArmor-профиля сессий там, где Docker использует AppArmor | Сессии одного человека запускаются, а когда на сервере появляется второй человек, не запускается ни одна. С Docker до 29.5 на Debian 13 не запускается ни одна сессия. |
| `systempaths=unconfined` | Когда на сервере появляется второй человек, не запускается ни одна сессия. |

Создайте контейнер заново с помощью блока выше; том данных сохраняет всё, что хранит сервер.
Платформа, которая создаёт контейнер из шаблона, не может загрузить AppArmor-профиль: загрузите его
один раз на хосте командами из блока.

## 3. Мультиарендный Postgres

Для мультиарендной топологии наложите переопределение Postgres поверх базового
файла. Сначала задайте три разных пароля, используя только `A-Z a-z 0-9 . _ ~ -`
для этой демо-топологии Compose, затем поднимите стек:

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

Переопределение поднимает `postgres:16-alpine`, при первой инициализации
провижинит **least-privilege** роль `olivares_app` и базу данных `olivares`
(запуская канонический `deploy/postgres/01-app-role.sql` через
`initdb/10-app-role.sh`) и направляет движок на эту не-суперпользовательскую
роль через `--engine=postgres`. Это делает реальным арендный заслон FORCE-RLS:
движок **отказывается стартовать** против роли суперпользователя/`BYPASSRLS`.

Override также создаёт `olivares_admin`, отдельную роль `NOSUPERUSER BYPASSRLS`
с доступом только для чтения к таблицам движка. Движок использует её через
`--admin-dsn` для чтения данных разных арендаторов, в том числе при первичной настройке.

:::caution[`sslmode=disable` только для демо внутри сети]
DSN в переопределении использует `sslmode=disable`, потому что оба контейнера
разделяют одну Docker-сеть. **В продакшене используется TLS с
`sslmode=verify-full`.** Для усиленного развёртывания предпочитайте Helm-чарт с
DSN в Secret и управляемым (или собственным) Postgres — см.
[§8](#8-закрепление-по-digest-для-продакшена).
:::

## 4. Бэкапы для аварийного восстановления

Профиль бэкапа создаёт запланированные, безопасные для непрерывности журнала
DR-бандлы: снимок хранилища плюс ключи подписи, зашифрованные под вашим KEK, с
манифестом верхушек цепочек по каждому арендатору.

Храните парольную фразу в закрытом файле вне репозитория и образа, а её копию —
в безопасном месте вне этого хоста: без неё нельзя восстановить ни один бандл.
Предоставьте контейнеру резервного копирования доступ к файлу только для чтения
(образ запускается с UID `65532`):

```bash
sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-dr
sudo install -o 65532 -g 65532 -m 0400 /path/to/private-passphrase /srv/olivares-dr/dr-pass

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

Задание разделяет том данных движка, пишет бандл в том `olivares-backups` и
оставляет хранение хосту: подчищайте старые бандлы
через cron на хосте (`find <backups> -name '*.drbundle' -mtime +14 -delete`).
Оберните запуск в cron на хосте для запланированного RPO и **зеркальте том
`olivares-backups` за пределы площадки** — бэкап на том же хосте не является
аварийным восстановлением. Восстановите и проверьте через:

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

Полная процедура RPO/RTO, ответственного хранения ключей и DR-учений живёт
вместе с DR-руководством репозитория; обзор более высокого уровня — в разделе
[Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).

## 5. Операционные заметки

**Проверка здоровья.** Проверка здоровья образа выполняет `olivares readyz`, поэтому `docker ps` и
ваша платформа показывают `healthy`, когда движок готов. Движок также отвечает на `/livez` и `/readyz`
на HTTPS-порту, для пробы с хоста или из вашего оркестратора:

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

Достижимость `/readyz` — это сигнал доступности; подключите его к внешнему
мониторингу (см. [Мониторинг с Prometheus](/ru/how-to/monitor-with-prometheus/)).

**Токен настройки появляется только один раз, в логах**, если вы не выбрали его сами
([§2](#выбор-токена-настройки)). При первой загрузке в
вывод контейнера печатается одноразовый токен `olst_…`. Захватите его через
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` (или эквивалент Compose) до
того, как буфер прокрутится; он расходуется при создании первого
администратора.

**Делайте бэкап каталога данных.** `/var/lib/olivares` (том `olivares-data`)
хранит **хранилище SQLite, ключ подписи аудита и TLS-материал**. Его потеря
теряет подписывающую идентичность журнала и нарушает непрерывность аудита,
поэтому защищайте и бэкапьте том — используйте DR-профиль из
[§4](#4-бэкапы-для-аварийного-восстановления), а не разовую копию живого
хранилища.

### Консоль на порту 443

Внутри контейнера консоль слушает 8443; порт, на который приходят люди, определяет сопоставление портов
хоста. Опубликуйте на неё 443 и объявите адрес без порта, чтобы сообщение при запуске, сертификат и имя
relying party для passkey указывали 443:

- `docker run`: добавьте `-p 443:8443` (или замените им `-p 8443:8443`) и `-e OLIVARES_PUBLIC_URL=https://olivares.example.com`.
- Compose: добавьте `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"` в `ports:` в override-файле
  и задайте `OLIVARES_PUBLIC_URL` в `.env` (`deploy/compose/README.md`, «Serve the console on port 443»).

Порт хоста открывает демон Docker, поэтому `--cap-drop ALL` остаётся. Настройка порта консоли
(Настройки › Адрес сервера, `olivares port set`) в контейнере не действует: она отвечает
`port_set_by_deployment` с указанием изменить сопоставление, потому что перенос порта внутри оставил бы
сопоставление указывающим в никуда. Порт, сохранённый раньше (том данных, перенесённый с установки из
пакета), сохраняется, но не обслуживается. Пакеты открывают 443 сами
([Установка из пакета](/ru/how-to/install-from-packages/)).

## 6. Обратный прокси / терминация TLS

Из коробки движок отдаёт собственный **самоподписанный** сертификат, что годится
для оценки, но не для клиентов, которые проверяют доверие. В продакшене
ограничьте движок петлевым адресом (`OLIVARES_BIND=127.0.0.1`) и поставьте перед ним обратный прокси, который
терминирует TLS сертификатом, предоставленным оператором (из вашего CA или
ACME), и пусть прокси будет единственным, что выставлено в сеть.

Поскольку сам движок говорит на TLS, прокси подключается к нему по HTTPS на порту
ограниченный порт. Минимальный серверный блок nginx:

```nginx
server {
  listen 443 ssl;
  server_name olivares.example.com;

  ssl_certificate     /etc/ssl/olivares/fullchain.pem;   # operator-provided cert
  ssl_certificate_key /etc/ssl/olivares/privkey.pem;

  location / {
    proxy_pass         https://127.0.0.1:8443;   # engine restricted to loopback, own TLS
    proxy_ssl_verify   off;                       # engine cert is self-signed
    proxy_set_header   Host              $host;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
  }
}
```

Эквивалент на Caddy, который провижинит публичный сертификат автоматически:

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

Держите порты хоста движка привязанными к `127.0.0.1` (значения по умолчанию
выше), чтобы достижим был только прокси. Порт приёма gRPC (`8444`) предназначен
для коллекторов; выставляйте его осознанно, с собственным TLS-путём, только если
вы запускаете распределённую топологию.

### Прокси работает в контейнере

Traefik, nginx или Caddy в собственном контейнере либо прокси платформы, такой как Dokploy, Coolify или
Easypanel, может подключаться к движку по незашифрованному HTTP в сети Docker, общей для обоих.
Используйте `docker-compose.proxy.yml` вместо `docker-compose.yml`:

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

Направьте домен на `http://olivares:8443`. На платформе выберите этот файл из репозитория, направьте
домен на сервис `olivares`, порт 8443, по HTTP и задайте в `OLIVARES_PUBLIC_URL` адрес домена с
`https://`.

Если консоль открывают с частных адресов, например из сети компании или через VPN, укажите в
`OLIVARES_LOGIN_TRUSTED_PROXIES` только сеть прокси. По умолчанию этот файл доверяет всем частным
диапазонам, поэтому браузер из такого диапазона мог бы сам выбрать адрес, на который записываются его
неудачные попытки входа. Настройте прокси и так, чтобы он заменял `X-Forwarded-For`; в nginx:
`proxy_set_header X-Forwarded-For $remote_addr;`.

С `docker run` возьмите блок из [§2](#через-docker-run-усиленный) и измените следующее:

- Уберите обе опции `-p`.
- Добавьте `--network <network>`, сеть прокси.
- Добавьте `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`.
- Задайте в `OLIVARES_PUBLIC_URL` адрес прокси с `https://`. Без него сервер не запускается.
- Добавьте `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>`, диапазон этой сети:
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` печатает его.

:::caution[Никогда не публикуйте эти порты]
Здесь пароли и токены проходят через 8443 и 8444 без шифрования. Доступ к ним должен быть только у
контейнеров в сети прокси.
:::

Если при входе сообщается, что сервер не доверяет обратному прокси, добавьте адрес прокси в
`OLIVARES_LOGIN_TRUSTED_PROXIES` и создайте контейнер заново. Лог сервера называет этот адрес.

## 7. Обновления

Том данных сохраняется при замене контейнеров, поэтому обновление таково:
сделать бэкап, загрузить новый закреплённый тег, пересоздать контейнер.

```bash
# docker run: back up first (see §4), then run the whole §2 block again with this line added right
# before its "docker run -d". The old container is removed only once the new image is verified and
# its session profiles are ready, and the olivares-data volume is reused. If a step fails, correct
# what it names and run the whole block again.
if docker container inspect olivares >/dev/null 2>&1; then docker stop olivares && docker rm olivares; fi &&
```

```bash
# Compose: back up first (see §4), pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>
# then set OLIVARES_IMAGE to the new digest in .env, and:
docker compose -f deploy/compose/docker-compose.yml up -d
```

Пересоздание контейнера не затрагивает именованный том, поэтому хранилище, ключ
подписи и TLS-материал переносятся. Всегда **делайте бэкап перед обновлением** и
переверифицируйте новый образ перед пересозданием.

Контейнеру, активированному для Olivares AI Engineer или Olivares AI Business, другой шаг не нужен: при первом запуске нового образа сервер загружает лицензированную сборку новой версии в том данных, прежде чем начать обслуживание. Пока эта сборка недоступна, он выполняет уже имеющуюся лицензированную сборку ([Установка лицензии](/ru/how-to/install-a-license/#docker-и-compose)).

## 8. Закрепление по digest для продакшена

Изменяемые теги (`:<version>`, `:latest`) — для оценки. В продакшене закрепляйте
**digest**, который вы проверили — digest неизменяем и есть ровно то, что вы
утвердили:

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

Для Compose задайте ссылку на digest в `deploy/compose/.env`:

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

Для масштабирования вширь и мультинодовых конфигураций используйте чарт из
`./business-chart` и закрепляйте опубликованный образ по digest. Публикация чарта в OCI
не подтверждена (`publication-unverified`): из этого репозитория он ни разу не публиковался, а сторона реестра не наблюдаема. См. [Самостоятельный хостинг Olivares AI](/ru/how-to/self-hosting/)
для команды из исходников и [Установку в air-gapped окружении](/ru/how-to/air-gap-install/)
для полностью отключённых площадок.
