<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Все AI-инструменты. Один сервер. Любой браузер.**

[Установка](#установка) · [Документация](https://docs.olivares.ai) · [Релизы](https://github.com/olivaresai/olivares/releases) · [Архитектура](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · **Русский** · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Экран «Обзор» консоли Olivares AI Community для организации Larkspur Freight: сегодняшние сессии и подтверждения, запросы, которые ждут вашего ответа, и сессии в работе во всех официальных AI-инструментах">
</picture>

</div>

Olivares AI запускает официальные AI-агенты для программирования и ваши локальные модели на вашем собственном Linux-сервере, а все работают с ними из браузера. Он запускает Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI и инструменты из ACP Registry в том виде, в каком их выпускают поставщики, рядом с моделями на Ollama, vLLM или llama.cpp, изолирует каждую сессию ядром Linux и записывает выполненное в подписанный журнал. Этот репозиторий — Olivares AI Community: сервер, движок и веб-консоль с открытым исходным кодом.

## Что вы получаете

- **Сессии в браузере.** Запускайте, отслеживайте, направляйте, останавливайте и возобновляйте сессии официальных инструментов и следите за каждым вызовом инструмента и каждым субагентом по ходу работы. Сессия продолжает работать, когда ноутбук закрыт.
- **Собственные провайдеры и локальные модели.** Вход у поставщика, API-ключ, OpenAI-совместимый эндпоинт или Ollama, vLLM и llama.cpp. Сохранённый ключ остаётся на сервере: каждая сессия получает собственный токен, но не сам ключ.
- **Терминал, файлы и Git.** Терминалы на Linux-хосте рядом с агентом, файловый браузер, diff каждого изменения и Git вплоть до pull request.
- **Сессии, изолированные ядром.** В Linux каждая сессия работает в изоляции, а сессии, транскрипты и учётные записи каждого человека принадлежат ему, включая администратора. Насколько далеко заходит изоляция, зависит от инструмента: [поддерживаемые инструменты](https://docs.olivares.ai/ru/reference/supported-tools/).
- **Подтверждения, аварийная остановка и подписанная запись.** Вы отвечаете на вопросы вашего агента, один переключатель останавливает все сессии, а [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) проверяет запись о выполненном, связанную цепочкой хешей и подписанную Ed25519.
- **Проверки deny-closed.** В Olivares AI есть четыре закрытые по умолчанию (deny-closed) точки принуждения, которые проверяют действие до его выполнения. В Olivares AI Community входят две из них: хук Claude Code и шлюз вызовов инструментов MCP.
- **Без ограничения числа людей.** Локальные пользователи без подсчёта мест. Каждая установка сама делает резервную копию каждый день и раз в неделю проверяет восстановление.
- **Один бинарный файл на Go.** 33 модуля и 136 интеграций за REST API, подмножеством gRPC и CLI, на SQLite или на PostgreSQL с защитой на уровне строк.

## Установка

Сервер работает на Linux (или в Docker Desktop на macOS и Windows); люди пользуются консолью из браузера в любой системе. Каждый релиз подписан с помощью Sigstore.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 и Fedora 45.** Пакет `.rpm` добавляет защищённую службу `olivares` с её политикой SELinux, приносит `git`, а на работающем systemd-хосте запускает службу сам.

**openSUSE Leap 16.0.** Тот же `.rpm`, установленный через `zypper` вместе с его политикой SELinux, добавляет ту же защищённую службу `olivares`, а на работающем systemd-хосте запускает её.

**Debian 12, Debian 13, Ubuntu 24.04 LTS и Ubuntu 26.04 LTS.** Пакет `.deb` добавляет защищённую службу `olivares`, а на работающем systemd-хосте запускает её сам. В Ubuntu 24.04 и новее он также загружает профиль AppArmor, который нужен сессиям.

Шаги для пакетов в `INSTALL.md` проверяют подписанные контрольные суммы с помощью `cosign` и пакет с помощью `sha256sum` перед установкой и показывают, как открыть межсетевой экран. Все файлы релиза: [страница релиза](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Образ для нескольких архитектур на основе AlmaLinux 10, который работает от имени пользователя без прав root. [Шаги для Docker](../../INSTALL.md#docker) проверяют подпись образа с помощью `cosign`, загружают профили сессий и запускают проверенный дайджест. В Windows: установщик `OlivaresAI-Setup-<version>-x64.exe`, `install.ps1` (WSL 2) или Docker Desktop, см. [установку в Windows](https://docs.olivares.ai/how-to/install-on-windows/).

Первый запуск, одноразовый токен настройки и сертификат сервера: [`INSTALL.md`](../../INSTALL.md) и [установка в вашей сети](https://docs.olivares.ai/ru/how-to/install-on-your-network/).

## Документация

Всё находится на [docs.olivares.ai](https://docs.olivares.ai): [Быстрый старт](https://docs.olivares.ai/ru/start/quickstart/) · [Ваш первый час](https://docs.olivares.ai/ru/how-to/first-hour/) · [Резервное копирование и восстановление](https://docs.olivares.ai/ru/how-to/backup-and-restore/) · [Обновление и откат](https://docs.olivares.ai/ru/how-to/upgrade-and-rollback/) · [Сетевые адреса назначения](https://docs.olivares.ai/reference/network-destinations/) · [Все модули](https://docs.olivares.ai/ru/reference/modules/overview/).

Как всё устроено: [`ARCHITECTURE.md`](../ARCHITECTURE.md). Все коннекторы: [`connectors/README.md`](../../connectors/README.md). Что изменилось: [`CHANGELOG.md`](../../CHANGELOG.md).

## Безопасность

Нашли уязвимость? Сообщите о ней конфиденциально по инструкции в [`SECURITY.md`](../../SECURITY.md). В Olivares AI нет обязательной телеметрии. Olivares AI Community никогда не обращается к Olivares AI. Лицензия самообслуживания Olivares AI Engineer или Olivares AI Business требует однократной онлайн-активации в сервисе лицензий (`licenses.olivares.ai`) и продлевает 72-часовую аренду каждые 12 часов при наличии связи; команды обновления и канала пакетов также обращаются к сервису при запуске. Для работы без исходящих обращений к Olivares AI используйте Olivares AI Community или офлайн-лицензию по контракту Olivares AI Enterprise. Все четыре deny-closed точки принуждения работают одинаково: если проверка в одной из них не может принять решение, действие не выполняется. [Модель безопасности](https://docs.olivares.ai/ru/explanation/security/security-model/) · [Защита установки](https://docs.olivares.ai/ru/how-to/security-hardening/).

## Участие

Мы приветствуем вклад в проект. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) описывает настройку среды, sign-off и устройство коннекторов. [Кодекс поведения](../../.github/CODE_OF_CONDUCT.md) · [Управление проектом](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) подскажет, куда направлять вопросы и ошибки.

## Лицензия

Движок, модули и консоль распространяются по **AGPL-3.0-only**, а SDK, коннекторы и клиенты по **Apache-2.0**: [`LICENSING.md`](../../LICENSING.md). Для вклада нужны подпись DCO (`git commit -s`) и [CLA](../../.github/CLA.md). Предоставляется **как есть**, без каких-либо гарантий и без ответственности за потерю данных, прерывание бизнеса или упущенную выгоду: [`DISCLAIMER.md`](../../DISCLAIMER.md).
