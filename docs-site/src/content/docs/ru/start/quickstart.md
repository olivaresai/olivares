---
title: Быстрый старт
description: >-
  Установите Olivares AI Community, откройте консоль с другой машины, создайте
  первого администратора, добавьте провайдера, поработайте в папке и проверьте
  подписанную запись.
---

Эта страница проведёт вас через первый час с Olivares AI Community. Каждый шаг
использует только то, что входит в бесплатную редакцию. Шаги, которым нужен
Olivares AI Engineer, собраны в [отдельном разделе](#olivares-ai-engineer-карта-доступа)
в конце.

Страница описывает путь обучения на одном сервере. Все варианты установки описаны в
[self-hosting](/ru/how-to/self-hosting/). Путь через Docker Compose подробно разобран
в [первом часе](/ru/how-to/first-hour/).

:::note[Для сессий нужен хост с Linux или Docker Desktop]
Для сессий (шаги 5 и 6) нужен хост с Linux для изоляции на уровне ОС. Нативный сервер на macOS отказывается запускать сессию: он отвечает HTTP 502 и `this server cannot confine sessions`. На Mac (или Windows) пропустите нативную установку ниже и запускайте сервер в Docker Desktop — см. [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
:::

## 1. Установка

На Linux-сервере установите пакет из подписанного репозитория пакетов
(`https://packages.olivares.ai`, отпечаток OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`).

**AlmaLinux 10 (dnf):**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 и 13, Ubuntu 24.04 и 26.04 (apt):**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Выполняйте команду в POSIX-совместимой оболочке (`bash`, `sh` или `zsh`, но не `fish`).

При установке из пакета выпустите одноразовый токен первоначальной настройки от имени root
в терминале сервера: `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
(см. [Установка из пакета](/ru/how-to/install-from-packages/)). Пакет уже запустил сервер
(`systemctl status olivares`): переходите к шагу 2 с именем или адресом этого сервера.

Чтобы попробовать Olivares AI на Linux в одном терминале без root (на macOS используйте Docker Desktop выше), скачайте
установщик, прочитайте его и только потом запустите. В Alpine сначала выполните `apk add curl` от имени root.

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

Установщик помещает `olivares` в `~/.local/bin` или в `/usr/local/bin`, если может туда
писать. Там, где `~/.local/bin` нет в `PATH` (как в Debian, Arch и Alpine), выполните строку `export` и
во втором терминале. На хостах, где ядро ограничивает непривилегированные пространства имён пользователей через AppArmor (по умолчанию на хостах Ubuntu 24.04 и 26.04), установщик ничего не устанавливает и объясняет причину: устанавливайте из [репозитория APT](/ru/how-to/install-from-packages/).

После установщика запустите сервер и оставьте его работать. Команды следующих шагов выполняйте во втором
терминале:

```bash
olivares quickstart
```

`olivares quickstart` запускает сервер с безопасными настройками по умолчанию: TLS с
сертификатом, который сервер создаёт сам, без учётных данных по умолчанию и с
хранилищем SQLite. Он слушает на всех интерфейсах: порт 8443 для консоли и порт 8444
для gRPC. Он выводит адрес консоли и одноразовый токен настройки.

Чтобы консоль была доступна только на этой машине, добавьте адреса loopback:

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

Другие способы установки описаны в [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md).
Проверка первого часа для релиза выполняется на пути через Docker Compose.

## 2. Откройте консоль с другой машины

На второй машине в той же сети откройте в браузере `https://<host>:8443`. `<host>`
это имя или адрес, который `olivares quickstart` вывел как `Console (LAN)`, либо, после установки из пакета, имя или адрес этого сервера.

Браузер предупредит о сертификате, потому что сервер создал его сам. Чтобы один раз
довериться ему, скачайте собственный центр сертификации сервера и добавьте его в
браузер или в систему:

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

Для скачивания вход не нужен. Файл идёт по каналу, которому вы ещё не доверяете,
поэтому перед добавлением убедитесь, что открываете именно свой сервер.

Каждый, кто пользуется консолью, один раз доверяет серверу на своём компьютере, без
командной строки: страница `https://<host>:8443/trust` предлагает тот же файл и шаги для
Windows, macOS, Linux, Firefox, Android и iPhone. Если у вашей компании есть собственный
сертификат, ИТ-отдел загружает его в **Настройки**, **Адрес сервера**, **Сертификат**, и
никому ничего не нужно устанавливать. См.
[установку в вашей сети](/ru/how-to/install-on-your-network/).

## 3. Создайте первого администратора

В консоли введите одноразовый токен из шага 1, свою электронную почту и пароль. Консоль
выполнит вход и откроет **Сессии**. Храните токен и пароль в тайне.

Локальные пользователи бесплатны и не ограничены по числу. Приглашайте других людей из
консоли, когда будете готовы.

## 4. Добавьте провайдера

Откройте **Инструменты ИИ** (`/agent-tools`). Для каждого официального инструмента
показано, установлен ли он и выполнен ли вход. Установите нужный инструмент и пройдите
его собственный процесс входа.

Чтобы вместо этого использовать ключ API или локальную модель, откройте **Инструменты**,
выберите **Провайдеры** и нажмите **Добавить API-ключ**. См.
[добавить провайдера](/ru/how-to/add-a-provider/).

## 5. Запустите сессию в папке

1. Откройте **Сессии** и выберите **Новая сессия**.
2. Выберите готовый инструмент и папку на сервере.
3. Нажмите **Запустить** и отправьте первое сообщение в разговоре.

В Linux сессия работает внутри изоляции операционной системы. Сессии и учётные записи
каждого человека принадлежат только ему, включая администратора.

## 6. Терминал, diff и Git

У каждой сессии есть настоящий терминал в её папке. Выберите **Открыть терминал** в
сессии. **Новый терминал** открывает ещё один.

Вкладка **Изменения** показывает в виде diff, что сессия изменила в папке. Вкладка
**Файлы** позволяет просматривать, открывать, загружать и скачивать файлы сессии.
Раздел **Git** индексирует изменения, делает коммиты и переключает ветки. Для push или
pull request нужно одно согласование на всю публикацию.

Git в терминале работает только в репозитории, конфигурация которого не может запустить программу или отправить учётные данные в другое место, или в репозитории, который вы приняли в нынешнем виде; любой другой отклоняется с командой, которая его принимает, `olivares git trust <path>`, или **Принять репозиторий Git…** в меню терминала. Последующее изменение конфигурации отменяет принятие, а агент принять не может никогда. См. [Git в терминале человека](/ru/reference/session-runtime-api/).

## 7. Проверьте подписанную запись

Olivares AI ведёт подписанную запись того, что выполнялось. Откройте **Реестр аудита**
в консоли, чтобы прочитать её. Чтобы проверить, что запись не изменена, проверьте её из
командной строки.

Для командной строки нужны `curl`, `python3` и файл `olivares-ca.crt`, который вы
сохранили на шаге 2. Сначала прочитайте идентификатор своего тенанта на сервере.
Введите свою электронную почту, затем пароль по запросу. Команды работают в bash и в
zsh:

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

Затем на сервере, от имени пользователя, который его запускает:

```bash
olivares audit verify --tenant "$TENANT"
```

Обе команды аудита читают каталог данных, который использует `olivares quickstart`.
Сервер, запущенный из пакетного юнита systemd, хранит данные в `/var/lib/olivares`, и
читать их может только пользователь `olivares`: запускайте команды от его имени и
добавляйте `--data-dir /var/lib/olivares`, например
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`.

Отчёт в формате JSON. `chain` и `event_sigs` охватывают каждое событие. `status` равен
`ok`, когда подписанная контрольная точка охватывает цепочку, а `latest_attested_at`
сообщает, когда эта контрольная точка была подписана. Сервер подписывает её по
завершении первоначальной настройки, при каждом запуске и по расписанию, поэтому новый
сервер уже сообщает `ok`. `unattested` означает, что подписанной контрольной точки ещё
нет. Это не подмена. Записи, сделанные после последней контрольной точки, охватит
следующая. Чтобы охватить их сейчас, запишите контрольную точку и проверьте снова. С
`--strict` команда завершается со статусом 0 только тогда, когда статус `ok`:

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer: карта доступа

Карта доступа требует Olivares AI Engineer. Ни один из шагов выше её не использует.

Сервер с Olivares AI Community отклоняет любой запрос к карте доступа, включая чтение.
Он отвечает `403` с кодом `edition_required` и называет Olivares AI Engineer.

На сервере с лицензией Olivares AI Engineer
([установить лицензию](/ru/how-to/install-a-license/)) карта доступа на новом сервере
выключена. Администратор включает **Карта доступа** в **Настройки > Модули** и выбирает
**Применить**. Изменение вступает в силу сразу, и ни одна работающая сессия не
останавливается. Затем два запроса читают граф и его расхождение Permitted-vs-Observed:

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

На сервере с Olivares AI Community, как и в этой проверке, оба запроса выводят `403`.

`$BASE`, `$TOKEN` и `$TENANT` те же, что на шаге 7. Граф полон лишь настолько, насколько
полны подключённые вами источники: см. [подключить источник](/ru/how-to/connect-a-source/)
и справочник по карте доступа (Olivares AI Engineer). Проверка этой
страницы доказывает отказ на Olivares AI Community. Она не измеряет ответы сервера с
Olivares AI Engineer.

Маршруты `/v1/m/accessmap/*` не входят в стабильный контракт ядра из {{core-paths}}
путей. Они опубликованы отдельным бета-документом,
[справочником маршрутов модулей](/reference/api-beta/).

## Проверьте эту страницу сами

Команды этой страницы и есть тест. Из клона репозитория `scripts/check-docs-commands.py`
читает каждый блок `bash` этой страницы и двух туториалов и выполняет именно эти
символы, по порядку, на свежей установке бинарного файла, собранного из дерева. Блок,
который нельзя запускать, помечен в исходнике страницы с указанием причины. Браузерный
шаг создания первого администратора проверка выполняет запросом настройки, а сессий не
запускает, поэтому шаги с 4 по 6 в неё не входят. Второй тест,
`TestFirstHourPagesMatchThePlacement`, сверяет маркеры редакций и блоки команд API этих
страниц с размещением на сервере и сверяет названные платные редакции с маркерами их
абзаца.

```bash
task smoke:quickstart
```

## Дальше

- [Первый час](/ru/how-to/first-hour/): установка через Docker Compose шаг за шагом.
- [Один узел (systemd)](/ru/tutorials/getting-started/single-node/): сервис на одной машине с Linux.
- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/): резервная копия сервера и его восстановление на второй машине.
- [Укрепление безопасности](/ru/how-to/security-hardening/): безопасные настройки по умолчанию и проверка релиза.
- [Ограничения](/ru/start/honesty-and-limits/): что работает сегодня, а что нет.
