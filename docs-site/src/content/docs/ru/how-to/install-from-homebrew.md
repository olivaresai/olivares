---
title: Установка через Homebrew
description: >-
  Координата macOS Homebrew cask для Olivares AI, ограничения изоляции ядра
  в macOS и что cask делает с Gatekeeper.
draft: false
---

:::caution[В macOS работают CLI и веб-клиент; сессии агентов запускайте на Linux или в Docker Desktop]
В macOS отсутствует изоляция сессий на уровне ядра Linux (`cgroup`, ограничения памяти и процессов). Нативный сервер в macOS отклоняет запуск интерактивных сессий агентов с ошибкой **`HTTP 502`**, хотя CLI, веб-клиент и режим `--seed-demo` доступны. Чтобы запускать реальные сессии агентов на Mac, используйте [Docker Desktop](/ru/how-to/docker-deployment/) или подключитесь к [серверу Linux](/ru/how-to/install-from-packages/).
:::

Cask Homebrew для выпуска <!-- release -->`1.0.7`<!-- /release --> — это путь macOS, который `INSTALL.md` рекомендует для CLI и клиентского интерфейса. Он ставит подписанный двоичный файл `olivares` и снимает карантин Gatekeeper. Для серверов Linux используйте [Установка из пакета](/ru/how-to/install-from-packages/) или [Развёртывание с Docker](/ru/how-to/docker-deployment/).

:::note[Как cask соответствует релизу]
Задание выпуска обновляет `Casks/olivares.rb` в tap из `.goreleaser.yaml` `homebrew_casks:` для выпуска <!-- release -->`1.0.7`<!-- /release -->, указывая четыре архива платформ, чьи SHA-256 совпадают с подписанным `checksums.txt`. Проверяйте артефакты по инструкции [Проверить выпуск](/ru/how-to/verify-a-release/), а манифест поверхностей см. в <!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release -->.
:::

## 1. Установить cask

```sh
brew install olivaresai/tap/olivares
```

Homebrew сверяет каждую загрузку cask с записанным SHA-256 (`INSTALL.md`).
Cask ставит подписанный двоичный файл и **снимает карантин Gatekeeper**.

Двоичные файлы Darwin подписаны cosign (доверие цепочки поставки) и **не
нотаризованы Apple**. Ручная загрузка архива попадает в карантин; cask это
обрабатывает, или снимите его через
`xattr -d com.apple.quarantine olivares`, как показывает `INSTALL.md` для
ручного пути.

## 2. Первый запуск

```sh
olivares quickstart
```

Безопасные значения по умолчанию: TLS включён, слушатели на всех интерфейсах, нет учётных данных
по умолчанию. Движок печатает URL консоли и одноразовый токен установки.
Продолжайте с [Ваш первый час](/ru/how-to/first-hour/).

Эфемерный синтетический estate (loopback, открытый текст) только чтобы
посмотреть:

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` не экскурсия по продукту. См.
[Ваш первый час](/ru/how-to/first-hour/).

## Связанное

- [Самостоятельно разместить Olivares AI](/ru/how-to/self-hosting/) — другие формы установки.
- [Проверить выпуск](/ru/how-to/verify-a-release/) — cosign, SBOM, происхождение.
- [Установка из пакета](/ru/how-to/install-from-packages/) — Linux `.deb` / `.rpm` / `.apk`.
