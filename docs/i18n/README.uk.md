<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI — один ШІ-сервер для кількох людей: родини, невеликої команди або компанії.** Встановіть його один раз на машину з Linux, і кожен працює з Claude Code, Antigravity, OpenCode, Codex або локальною моделлю з браузера.

Кожен має свій вхід, свої облікові записи й сесії. Робота триває, коли ви закриваєте ноутбук, і повернутися до неї можна з телефона.

[![версія](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=%D0%B2%D0%B5%D1%80%D1%81%D1%96%D1%8F)](https://github.com/olivaresai/olivares/releases/latest)
[![ліцензія: AGPL-3.0](https://img.shields.io/badge/%D0%BB%D1%96%D1%86%D0%B5%D0%BD%D0%B7%D1%96%D1%8F-AGPL--3.0-28282B)](../../LICENSING.md)
[![запитання: Discussions](https://img.shields.io/badge/%D0%B7%D0%B0%D0%BF%D0%B8%D1%82%D0%B0%D0%BD%D0%BD%D1%8F-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · **Українська** · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Сесія Claude Code у консолі Olivares AI. Вона виправила запізніле попередження про сертифікат, змінила два файли Go і запустила тести. Праворуч показано два її субагенти, на бічній панелі ще три сесії.">
</picture>

<sub>Сесія Claude Code в Olivares AI. Інструмент, правки й тести справжні; слова моделі написані за сценарієм.</sub>

</div>

## Встановлення

На сервері з Linux:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Перша команда встановлює підписаний пакет і запускає службу. Друга показує одноразовий токен налаштування.

1. Відкрийте `https://<сервер>:8443` на будь-якому комп’ютері. Браузер попередить вас один раз, бо сервер сам підписує свій сертифікат: на сторінці `https://<сервер>:8443/trust` показано, як йому довіряти. Якщо на сервері є брандмауер, відкрийте порт 8443.
2. Вставте токен і створіть адміністратора.
3. У розділі **Інструменти ШІ** встановіть інструмент і увійдіть у нього. Ключ API або локальну модель додають у розділі **Постачальники**.
4. У розділі **Сесії** виберіть папку й почніть.

Перевірено на AlmaLinux, Rocky Linux і RHEL 10, Fedora 44 і 45, Debian 12 і 13, Ubuntu 24.04 і 26.04 та openSUSE Leap 16 (для неї є [окремі кроки](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**Інші способи:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [репозиторії apt, dnf та apk](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [готовий образ сервера](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [з вихідного коду](../INSTALL-OTHER-WAYS.md#from-source) · [усі способи](../INSTALL-OTHER-WAYS.md)

## Чим він відрізняється від інструмента, запущеного через `npx`

- **Linux ізолює кожну сесію.** Кожна має власні простори імен користувача, мережі й процесів, а поверх них Landlock і seccomp. Якщо сервер не може це налаштувати, сесія не запускається.
- **Ваші ключі API ніколи не потрапляють до агента.** Ключ залишається на сервері. Агент отримує токен, який діє лише для його власної сесії.
- **Один сервер для кількох людей та інструментів різних виробників.** Кількість людей не обмежена. Почніть у Claude Code і продовжте в OpenCode або Codex: нова сесія починається зі зведення першої, і його можна відредагувати.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Ми встановлюємо кожен інструмент без змін — від його видавця або з ACP Registry. GLM Agent — проєкт спільноти, а не продукт Z.ai. Локальні моделі працюють через Ollama, vLLM, llama.cpp або LM Studio. Поруч з агентом ви маєте термінали на сервері, файли, diff кожної зміни та Git аж до pull request. Ви відповідаєте на його запитання з браузера, один перемикач зупиняє всі сесії, а підписаний журнал зберігає все, що було виконано. [Що вміє кожен інструмент](https://docs.olivares.ai/reference/supported-tools/).

## Чого він не робить

- **Він не має власного ШІ.** Ви використовуєте свої підписки, ключі API або власні моделі й платите їхнім виробникам напряму.
- **На macOS і Windows він сам по собі не запускає сесій.** Там потрібен Docker Desktop або WSL 2.
- **Це не брандмауер.** Сесія може звертатися туди, куди її пускає ваша мережа, крім самого сервера.
- **Він не приховує особистий вхід від самого інструмента.** Коли ви входите в Claude Code зі своєю підпискою, ці дані зберігаються у вашій приватній папці на сервері, як зберігалися б на ноутбуці.
- **Це не найшвидший шлях для однієї людини з одним ноутбуком.** Для цього використовуйте сам інструмент виробника.

## Редакції

- **Olivares AI Community**, безкоштовна, з відкритим кодом: усе, що описано на цій сторінці.
- **Olivares AI Engineer**, 19 доларів США на місяць: багато сесій на одному екрані, спільні постачальники й папки, правила, skills, знання та ліміти використання.
- **Olivares AI Business**, 99 доларів США на місяць: вхід через корпоративний обліковий запис, відділи, витрати за людьми та матеріали для аудиту.

Ціна вказана за сервер, а не за людину. [Порівняти](https://olivares.ai/uk/pricing). Для кількох організацій або майданчика без інтернету є Olivares AI Enterprise, за договором.

## Запитайте або розкажіть, де все зупинилося

- Запитання або встановлення, що застрягло: [Discussions](https://github.com/olivaresai/olivares/discussions)
- Помилка: [відкрийте issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Вразливість: повідомте приватно, як описано в [`SECURITY.md`](../../SECURITY.md)

## Більше

[Швидкий старт](https://docs.olivares.ai/start/quickstart/) · [Документація](https://docs.olivares.ai/) · [Модель безпеки](https://docs.olivares.ai/explanation/security/security-model/) · [Архітектура](../ARCHITECTURE.md) · [Плани](../ROADMAP.md) · [Зміни](../../CHANGELOG.md) · [Долучитися](../../.github/CONTRIBUTING.md) · [Підтримати](https://github.com/sponsors/olivaresai)

Olivares AI Community не потребує ліцензійного ключа й не надсилає телеметрії. Сервер і консоль — під AGPL-3.0; SDK, конектори й клієнти — під Apache-2.0 ([ліцензії](../../LICENSING.md)). Постачається без гарантій ([відмова від відповідальності](../../DISCLAIMER.md)).
