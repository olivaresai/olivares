---
title: "Настройка пользовательских пакетов УЦ и корпоративных исходящих TLS-прокси"
description: >-
  Корпоративное руководство по настройке доверия к частным корневым УЦ в Linux,
  systemd и контейнерах, конфигурации исходящих HTTPS_PROXY и NO_PROXY и
  сохранению строгой проверки TLS для коннекторов, провайдеров и изолированных сессий.
---

## Краткое резюме

Используйте это руководство для работы Olivares AI за корпоративным исходящим HTTPS-прокси или с внутренними сервисами, подписанными частным корпоративным удостоверяющим центром (УЦ), без отключения проверки TLS. Установка корневого корпоративного УЦ в системное хранилище доверия Linux (или указание `SSL_CERT_FILE` на объединённый пакет корневых сертификатов) автоматически распространяет доверие на движок Olivares AI, провайдеров моделей, коннекторы, федерацию OIDC и изолированные сессии агентов, а `HTTPS_PROXY` и `NO_PROXY` направляют внешний трафик через корпоративный прокси, не нарушая локальный служебный трафик.

## Архитектура: как Olivares AI определяет корневые УЦ и исходящие прокси

Olivares AI по умолчанию проверяет сертификаты TLS для всех исходящих соединений и никогда не включает `InsecureSkipVerify`, если оператор не задал это явно в конкретном исполнителе или отладочном флаге CLI.

| Компонент | Разрешение хранилища доверия | Поведение исходящего прокси |
|---|---|---|
| **Движок Olivares AI** (коннекторы, провайдеры моделей, вебхуки) | Системные корни Linux из Go `crypto/x509` (`/etc/ssl/certs/ca-certificates.crt`, `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`, `/etc/ssl/cert.pem` и др.) или `SSL_CERT_FILE` / `SSL_CERT_DIR`. | Учитывает `HTTPS_PROXY`, `HTTP_PROXY` и `NO_PROXY` (в верхнем и нижнем регистре) через `http.ProxyFromEnvironment` в Go. |
| **OIDC / Федерация** (Olivares AI Business) | Читает файлы и каталоги доверия хоста (или `SSL_CERT_FILE` / `SSL_CERT_DIR`) и отслеживает их размер и время изменения, чтобы обновлённые корневые сертификаты применялись. | Учитывает стандартные переменные окружения прокси. |
| **Изолированные сессии агентов** (прокси исходящего трафика сессии) | Читает `SSL_CERT_FILE` (или первый системный пакет доверия Linux), добавляет эфемерный УЦ прокси данного запуска и записывает файл доверия с правами `0600`, экспортируемый дочернему процессу через `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` и `GIT_SSL_CAINFO`. | Сессии выполняются в изолированном сетевом пространстве имён за прокси сессии движка, который блокирует loopback, адреса хоста, мосты контейнеров и `169.254.169.254`. |
| **Помощник ACME DNS-01** | Наследует `SSL_CERT_FILE` и `SSL_CERT_DIR` из окружения движка. | Наследует `HTTPS_PROXY`, `HTTP_PROXY` и `NO_PROXY` из окружения движка. |
| **CLI (`olivares`)** | Использует системное хранилище, `--ca-cert <путь>` или закрепление SPKI конечного сертификата (`--pin-sha256`). | Учитывает `HTTPS_PROXY` / `NO_PROXY`. |
| **Исполнители развёртывания** (Kubernetes, Nomad, удалённый Docker; Olivares AI Business) | Используют системные корни или явные пути PEM (`ca_file` / `remote_ca_file` / `status_ca_file`) в конфигурации исполнителя. | Учитывают переменные прокси, если адрес не исключён в `NO_PROXY`. |

## Предварительные требования

Перед началом подготовьте:

1. **Сертификаты корпоративного УЦ в формате PEM** (`.crt` или `.pem` с блоками `-----BEGIN CERTIFICATE-----`: корневой УЦ и необходимые промежуточные УЦ, без закрытых ключей).
2. **URL корпоративного прокси** (например, `http://proxy.corp.example:3128`) и точный список внутренних имён хостов, доменов и CIDR, которые должны идти напрямую.
3. **Права администратора хоста (`sudo`)** для обновления системного хранилища УЦ и редактирования `/etc/olivares/olivares.env` (пакетные установки systemd/OpenRC) или монтирования томов (Docker/Compose).

## Шаг 1. Установите корпоративный корневой УЦ в системное хранилище Linux

Обновление системного хранилища ОС - самый надёжный способ: публичные УЦ сохраняются рядом с вашим частным УЦ, а доверие автоматически наследуется движком, федерацией и прокси исходящего трафика сессий.

### Debian и Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Команда пересобирает `/etc/ssl/certs/ca-certificates.crt`.

### RHEL, Rocky Linux, AlmaLinux и Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

Команда пересобирает `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem` (и `/etc/pki/tls/certs/ca-bundle.crt`).

### Alpine Linux (OpenRC)

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Команда обновляет `/etc/ssl/cert.pem`.

## Шаг 2. Настройте `SSL_CERT_FILE` и исходящие прокси для systemd или OpenRC

Пакетные установки считывают переменные окружения оператора из `/etc/olivares/olivares.env` (`root:olivares`, сохраняется при обновлениях).

:::caution[`SSL_CERT_FILE` заменяет системный пакет УЦ по умолчанию]
Задание `SSL_CERT_FILE` указывает `crypto/x509` в Go и прокси исходящего трафика сессии читать **только** этот файл вместо системного пакета УЦ. Если движок обращается и к внутренним хостам (подписанным корпоративным УЦ), и к публичным адресам (например, `api.anthropic.com` или `api.github.com`) без прокси с переподписью TLS, предварительно объедините системный пакет ОС и корпоративный УЦ в один файл PEM.
:::

### Создание объединённого пакета УЦ (при использовании `SSL_CERT_FILE`)

```bash
# Пример для Debian/Ubuntu (для семейства RHEL используйте /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem)
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### Добавление переменных прокси и доверия в `/etc/olivares/olivares.env`

Отредактируйте `/etc/olivares/olivares.env`, задав корпоративный прокси и исключения `NO_PROXY`:

```dotenv
# Необязательно: задавайте только если используете собственный объединённый пакет вместо хранилища ОС
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# Исходящий корпоративный прокси
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# Всегда исключайте loopback и внутреннюю инфраструктуру из маршрутизации через прокси
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

Перезапустите службу для применения настроек:

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## Шаг 3. Настройка пользовательских пакетов УЦ и прокси в контейнерах

В развёртываниях Docker или Docker Compose примонтируйте объединённый пакет УЦ в режиме только для чтения и передайте `SSL_CERT_FILE`, `HTTPS_PROXY` и `NO_PROXY` через переменные окружения:

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

Если вы запускаете нативные сессии внутри контейнера, сохраняйте проброс устройства `/dev/net/tun` согласно [Развёртыванию в Docker](/ru/how-to/docker-deployment/) и [Сетевым назначениям по инструментам](/ru/reference/network-destinations/), чтобы прокси исходящего трафика сессии обеспечивал сетевую изоляцию и наследовал примонтированный `SSL_CERT_FILE`.

## Шаг 4. Настройка клиентов CLI, коллекторов и входящего TLS движка

- **Доверие CLI к движку**: передавайте `--ca-cert /путь/к/corp-root-ca.pem` (или закрепляйте конечный сертификат через `--pin-sha256 <hash>`) при входе `olivares login`. Не используйте `--insecure` вне локальной разработки.
- **Использование корпоративного сертификата на консоли**: загрузите цепочку сертификатов и закрытый ключ командой `olivares certificate upload --cert chain.pem --key server-key.pem` или задайте их в `/etc/olivares/olivares.env` через `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key`. См. [Изменение порта и сертификата](/ru/how-to/change-port-and-certificate/).
- **Взаимный TLS для коллекторов (Olivares AI Business)**: передайте `--grpc-client-ca /путь/к/collector-ca.pem` ядру, чтобы удалённые коллекторы проходили аутентификацию клиентскими сертификатами вашего корпоративного УЦ.

## Шаг 5. Проверьте цепочку доверия и исходящее соединение

Перед допуском пользователей проверьте пакет PEM и реальное TLS-рукопожатие через прокси:

```bash
# 1. Проверить корректность PEM корпоративного УЦ, субъект и срок действия
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. Проверить исходящий HTTPS-запрос через корпоративный прокси с этим пакетом
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. Проверить готовность и диагностику движка
olivares readyz
olivares doctor

# 4. Проверить журнал службы на наличие ошибок TLS или прокси
sudo journalctl -u olivares -n 100 --no-pager
```

## Устранение неполадок

| Симптом | Вероятная причина | Решение |
|---|---|---|
| `x509: certificate signed by unknown authority` для внутреннего форджа или IdP | Корневой или промежуточный корпоративный УЦ отсутствует в хранилище хоста или `SSL_CERT_FILE` | Добавьте полную цепочку УЦ (корневой + промежуточные) в хранилище ОС, выполните `update-ca-certificates` / `update-ca-trust extract` и перезапустите `olivares`. |
| Внутренние хосты работают, а публичные провайдеры моделей падают с `unknown authority` | `SSL_CERT_FILE` содержит только частный корпоративный УЦ и заменяет публичные корни | Объедините системный пакет ОС и корпоративный УЦ в один файл или удалите `SSL_CERT_FILE`, используя обновлённое хранилище ОС. |
| `git` внутри сессии агента не проходит проверку TLS, хотя `node` и `curl` работают | Пользовательский УЦ задан только в `NODE_EXTRA_CA_CERTS`, а не в хранилище хоста / `SSL_CERT_FILE` | Установите УЦ в хранилище ОС или `SSL_CERT_FILE` движка, чтобы прокси сессии автоматически экспортировал `GIT_SSL_CAINFO` вместе с `SSL_CERT_FILE` и `CURL_CA_BUNDLE`. |
| Локальные проверки готовности, Postgres или loopback-вызовы падают по таймауту или с `502`/`403` | Недостающие записи в `NO_PROXY` направляют loopback или внутренние сервисы через корпоративный прокси | Добавьте `localhost,127.0.0.1,::1` и внутренние имена хостов/CIDR в `NO_PROXY` и `no_proxy`. |
| Ошибка аутентификации на прокси или утечка учётных данных в логи | Спецсимволы не закодированы в URL или URL прокси выводится в скриптах | Храните учётные данные в `/etc/olivares/olivares.env` (`0640 root:olivares`), кодируйте спецсимволы и по возможности используйте списки разрешённых IP или Kerberos/mTLS-прокси. |
| Вход по OIDC перестал работать после ротации УЦ корпоративного IdP | Старый УЦ удалён до распространения нового в хранилище хоста | На период ротации держите оба УЦ одновременно, выполните `update-ca-certificates` / `update-ca-trust extract`, проверьте вход и удалите старый УЦ после переключения. |

## Замечания по безопасности и управлению

- **Защита от подмены хранилища доверия**: Olivares AI запрещает недоверенным проектным конфигурациям workspace переопределять `SSL_CERT_FILE` или `NODE_EXTRA_CA_CERTS`, а шлюз MCP (Olivares AI Engineer) очищает пользовательские переменные `SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `AWS_CA_BUNDLE` и переменные прокси при запуске управляемых MCP-серверов.
- **Никогда не отключайте проверку TLS в продакшене**: избегайте `--insecure` в CLI и `insecure_skip_verify` в исполнителях развёртывания; корректный пакет УЦ сохраняет защиту от атак «человек посередине».
- **Защитите `/etc/olivares/olivares.env`**: сохраняйте строгие права доступа (`root:olivares`, режим `0640`), особенно если `HTTPS_PROXY` содержит учётные данные.

## Часто задаваемые вопросы (FAQ)

### Нужно ли отдельно задавать `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` и `GIT_SSL_CAINFO` для сессий агентов?
Нет. Когда корпоративный УЦ установлен в хранилище доверия Linux (или задан в `SSL_CERT_FILE` движка), прокси исходящего трафика сессии Olivares AI объединяет пакет хоста с эфемерным УЦ прокси сессии и автоматически экспортирует `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` и `GIT_SSL_CAINFO` в каждую сессию.

### Стоит ли задавать переменные и в верхнем (`HTTPS_PROXY`, `NO_PROXY`), и в нижнем (`https_proxy`, `no_proxy`) регистре?
Да. Библиотека `net/http` в Go сначала проверяет верхний регистр, а затем нижний, тогда как часть дочерних утилит предпочитает нижний регистр. Согласованное задание обоих вариантов исключает расхождение маршрутизации.

### Обходит ли `HTTPS_PROXY` на движке сетевую изоляцию сессий Olivares AI?
Нет. Нативные сессии агентов остаются изолированными в собственном сетевом пространстве имён с фильтром сокетов за прокси сессии, который по-прежнему блокирует доступ к loopback сервера, адресам хоста, сетям контейнеров и облачным метаданным (`169.254.169.254`).

### Как узнать, какие адреса должны разрешать межсетевой экран и корпоративный прокси для каждого инструмента?
Изучите [Сетевые назначения по инструментам](/ru/reference/network-destinations/), где перечислены API провайдеров, хосты входа поставщиков и реестры пакетов для каждого поддерживаемого инструмента.
