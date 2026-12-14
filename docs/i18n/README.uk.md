<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Кожен ШІ-інструмент. Один сервер. Будь-який браузер.**

[Встановлення](#встановлення) · [Документація](https://docs.olivares.ai) · [Релізи](https://github.com/olivaresai/olivares/releases) · [Архітектура](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · **Українська** · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Екран «Огляд» консолі Olivares AI Community для організації Larkspur Freight: сесії та підтвердження за сьогодні, запити, що чекають на вас, і сесії в роботі в офіційних ШІ-інструментах">
</picture>

</div>

Olivares AI запускає офіційних ШІ-агентів для програмування та ваші локальні моделі на вашому власному сервері Linux, а всі працюють з ними в браузері. Він запускає Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI та інструменти з ACP Registry у тому вигляді, в якому їх випускають постачальники, поруч із моделями на Ollama, vLLM або llama.cpp, ізолює кожну сесію ядром Linux і записує виконане до підписаного журналу. Цей репозиторій — Olivares AI Community: сервер, рушій і вебконсоль з відкритим кодом.

## Що ви отримуєте

- **Сесії в браузері.** Запускайте, відстежуйте, спрямовуйте, зупиняйте й відновлюйте сесії офіційних інструментів і стежте за кожним викликом інструмента й кожним субагентом під час їхньої роботи. Сесія працює далі, коли ноутбук закрито.
- **Власні постачальники та локальні моделі.** Вхід у постачальника, API-ключ, OpenAI-сумісний ендпоінт або Ollama, vLLM і llama.cpp. Збережений ключ залишається на сервері: кожна сесія отримує власний токен, а не сам ключ.
- **Термінал, файли та Git.** Термінали на хості Linux поруч з агентом, файловий браузер, diff кожної зміни та Git аж до pull request.
- **Сесії, ізольовані ядром.** У Linux кожна сесія працює в ізоляції, а сесії, транскрипти й облікові записи кожної людини, зокрема адміністратора, належать лише їй. Наскільки далеко сягає ізоляція, залежить від інструмента: [підтримувані інструменти](https://docs.olivares.ai/reference/supported-tools/).
- **Підтвердження, аварійна зупинка та підписаний запис.** Ви відповідаєте на запитання вашого агента, один перемикач зупиняє всі сесії, а [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) перевіряє запис виконаного, пов'язаний ланцюжком гешів і підписаний Ed25519.
- **Перевірки deny-closed.** В Olivares AI є чотири deny-closed точки застосування, які перевіряють дію до її виконання. До Olivares AI Community входять дві з них: хук Claude Code і шлюз викликів інструментів MCP.
- **Без обмеження кількості людей.** Локальні користувачі без підрахунку місць. Кожне встановлення саме щодня робить резервну копію й раз на тиждень перевіряє відновлення.
- **Один бінарний файл Go.** 33 модулі та 136 інтеграцій за REST API, підмножиною gRPC та CLI, на SQLite або на PostgreSQL із захистом на рівні рядків.

## Встановлення

Сервер працює на Linux (або в Docker Desktop на macOS і Windows); люди користуються консоллю в браузері в будь-якій системі. Кожен реліз підписано за допомогою Sigstore.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 і Fedora 45.** Пакет `.rpm` додає захищену службу `olivares` з її політикою SELinux, приносить `git`, а на працюючому systemd-хості запускає службу сам.

**openSUSE Leap 16.0.** Той самий `.rpm`, встановлений через `zypper` разом із його політикою SELinux, додає ту саму захищену службу `olivares`, а на працюючому systemd-хості запускає її.

**Debian 12, Debian 13, Ubuntu 24.04 LTS і Ubuntu 26.04 LTS.** Пакет `.deb` додає захищену службу `olivares`, а на працюючому systemd-хості запускає її сам. В Ubuntu 24.04 і новіших він також завантажує профіль AppArmor, потрібний сесіям.

Кроки для пакетів у `INSTALL.md` перевіряють підписані контрольні суми за допомогою `cosign` і пакет за допомогою `sha256sum` перед встановленням і показують, як відкрити мережевий екран. Усі файли релізу: [сторінка релізу](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Образ для кількох архітектур на основі AlmaLinux 10, який працює від імені користувача без прав root. [Кроки для Docker](../../INSTALL.md#docker) перевіряють підпис образу за допомогою `cosign`, завантажують профілі сесій і запускають перевірений дайджест. У Windows: інсталятор `OlivaresAI-Setup-<version>-x64.exe`, `install.ps1` (WSL 2) або Docker Desktop, див. [встановлення у Windows](https://docs.olivares.ai/how-to/install-on-windows/).

Перший запуск, одноразовий токен налаштування та сертифікат сервера: [`INSTALL.md`](../../INSTALL.md) і [встановлення у вашій мережі](https://docs.olivares.ai/how-to/install-on-your-network/) (англійською).

## Документація

Уся документація на [docs.olivares.ai](https://docs.olivares.ai) (англійською): [Швидкий старт](https://docs.olivares.ai/start/quickstart/) · [Ваша перша година](https://docs.olivares.ai/how-to/first-hour/) · [Резервне копіювання та відновлення](https://docs.olivares.ai/how-to/backup-and-restore/) · [Оновлення та відкат](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Мережеві адреси призначення](https://docs.olivares.ai/reference/network-destinations/) · [Усі модулі](https://docs.olivares.ai/reference/modules/overview/).

Як усе влаштовано: [`ARCHITECTURE.md`](../ARCHITECTURE.md). Усі конектори: [`connectors/README.md`](../../connectors/README.md). Що змінилося: [`CHANGELOG.md`](../../CHANGELOG.md).

## Безпека

Знайшли вразливість? Повідомте про неї конфіденційно за інструкцією в [`SECURITY.md`](../../SECURITY.md). В Olivares AI немає обов'язкової телеметрії. Olivares AI Community ніколи не звертається до Olivares AI. Ліцензія самообслуговування Olivares AI Engineer або Olivares AI Business потребує одноразової онлайн-активації в сервісі ліцензій (`licenses.olivares.ai`) і подовжує 72-годинну оренду кожні 12 годин за наявності зв'язку; команди оновлення та каналу пакетів також звертаються до сервісу під час запуску. Для роботи без вихідних звернень до Olivares AI використовуйте Olivares AI Community або офлайн-ліцензію за контрактом Olivares AI Enterprise. Дії перевіряють чотири deny-closed точки застосування: коли перевірка в одній із них не може ухвалити рішення, дія не виконується. [Модель безпеки](https://docs.olivares.ai/explanation/security/security-model/) · [Захист встановлення](https://docs.olivares.ai/how-to/security-hardening/).

## Участь

Внески вітаються. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) описує налаштування середовища, sign-off і влаштування конекторів. [Кодекс поведінки](../../.github/CODE_OF_CONDUCT.md) · [Керування проєктом](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) підкаже, куди надсилати запитання й помилки.

## Ліцензія

Рушій, модулі та консоль поширюються під **AGPL-3.0-only**, а SDK, конектори та клієнти під **Apache-2.0**: [`LICENSING.md`](../../LICENSING.md). Внески потребують підтвердження DCO (`git commit -s`) і [CLA](../../.github/CLA.md). Надається **«як є»**, без жодних гарантій і без відповідальності за втрату даних, переривання діяльності чи втрачений прибуток: [`DISCLAIMER.md`](../../DISCLAIMER.md).
