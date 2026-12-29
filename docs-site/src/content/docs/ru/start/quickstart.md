---
title: Быстрый старт
description: >-
  Установите Olivares AI на сервер с Linux двумя командами, откройте его со своего компьютера и начните первую сессию с Claude Code или другим ИИ-инструментом.
---

Нужен сервер с Linux, где вам доступен `sudo`, и компьютер с браузером.

## 1. Установите на сервер

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Первая команда ставит подписанный пакет и запускает службу. Вторая выводит одноразовый токен настройки.

Для Docker, Windows, macOS или готового образа сервера смотрите [другие способы установки](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Для целой компании смотрите [установку в вашей сети](/ru/how-to/install-on-your-network/).

**Чтобы попробовать без root**, выполните вместо этого следующие команды и не закрывайте терминал:

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` выводит адрес и токен. В Ubuntu 24.04 и новее установщик предлагает вместо этого подписанный пакет и спрашивает, прежде чем выполнить `sudo`.

## 2. Откройте со своего компьютера

1. Откройте `https://<server>:8443`. Браузер предупредит вас, потому что сервер сам подписывает свой сертификат. Страница `https://<server>:8443/trust` показывает, как один раз ему довериться.
2. Вставьте токен, введите свой адрес почты и пароль. Теперь вы администратор.
<!-- olv-act: first-admin -->

## 3. Войдите в инструмент

Откройте **Инструменты ИИ**, установите нужный и войдите в него под своей учётной записью. Для ключа API или локальной модели выберите **Провайдеры**: смотрите [как добавить провайдера](/ru/how-to/add-a-provider/).

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="Диалог входа в Claude Code: кнопка открывает страницу входа, а в поле вводится код с этой страницы.">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="Диалог входа в Claude Code: кнопка открывает страницу входа, а в поле вводится код с этой страницы.">

## 4. Начните сессию

1. Откройте **Сессии** и выберите **Новая сессия**.
2. Выберите инструмент и папку на сервере.
3. Нажмите **Запустить** и напишите, что нужно сделать.

Агент работает на сервере, поэтому браузер можно закрыть и вернуться позже. В сессии **Открыть терминал** даёт терминал в той же папке, а **Изменения** показывают diff.

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="Сессия: разговор, каждая команда и каждое изменение, а также изменённые файлы.">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="Сессия: разговор, каждая команда и каждое изменение, а также изменённые файлы.">

## Если что-то не получилось

- **Страница не открывается:** откройте TCP-порт 8443 в межсетевом экране сервера.
- **`this server cannot confine sessions`:** сервер работает на Mac, или его Linux не позволяет изолировать сессии. На Mac или Windows используйте [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
- **Что-то другое:** выполните на сервере `olivares doctor` и напишите нам в [Discussions](https://github.com/olivaresai/olivares/discussions), на чём всё остановилось.

## Дальше

- [Установка для команды](/ru/how-to/install-on-your-network/): имя, сертификат и первые люди.
- [Проверка подписанной записи](/ru/tutorials/zero-to-graph/) о том, что выполнялось.
- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).
- [Что умеет каждый инструмент](/ru/reference/supported-tools/) и [ограничения](/ru/start/honesty-and-limits/).
