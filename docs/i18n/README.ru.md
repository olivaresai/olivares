<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Все инструменты ИИ. Один сервер. Любой браузер. Обзор в консоли показывает запрос, который ждёт одобрения, шесть работающих сессий в Claude Code, Antigravity, OpenCode, Kimi Code, Codex и на локальной модели, готовые инструменты и проверенный подписанный журнал.">
</picture></a><br><sub>Рисунок с примерными данными.</sub>

**Ваш собственный сервер ИИ.** Установите его один раз на Linux, и все работают с официальными инструментами ИИ и вашими локальными моделями из браузера: один человек, команда или вся компания.

[**Установка**](#установка) · [Первая сессия](#первая-сессия) · [Что вы получаете](#что-вы-получаете) · [Редакции](#редакции) · [Живая демонстрация](https://demo.olivares.ai) · [Документация](https://docs.olivares.ai/ru/)

[![Последний выпуск](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · **Русский** · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## Установка

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**На сервере Linux достаточно одной команды.** Она определяет вашу систему, устанавливает подписанный пакет и запускает службу:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Пакеты проверены на AlmaLinux, Rocky Linux и RHEL 10, Fedora 44 и 45, Debian 12 и 13, Ubuntu 24.04 и 26.04 и openSUSE Leap 16. Команды рассчитаны на `bash`, `sh` и `zsh`. В `fish` сначала запустите `bash`.

Затем откройте `https://<server>:8443` с любого компьютера и перейдите к разделу [Первая сессия](#первая-сессия). Чтобы использовать менеджер пакетов своей системы или другую платформу, откройте нужный блок:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL и Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 и Fedora 45. Политика SELinux входит в пакет.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian и Ubuntu</b></summary>

Debian 12 и 13, Ubuntu 24.04 и 26.04. Профиль AppArmor входит в пакет.

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

От имени root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

На любом хосте с Docker Engine. Блок берёт последний выпуск, читает из образа профили безопасности сессий и запускает сервер:

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

Токен настройки находится в журнале контейнера:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

Тот же образ доступен в `ghcr.io/olivaresai/olivares:$tag` для amd64 и arm64. С файлом, который можно хранить в Git, с PostgreSQL и резервными копиями: [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

В PowerShell от имени администратора. Команда устанавливает сборку для Linux в отдельную среду WSL 2, запускает её вместе с Windows и открывает консоль:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Есть и программа установки `OlivaresAI-Setup-<version>-x64.exe` в [последнем выпуске](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 или новее: [все шаги](https://docs.olivares.ai/ru/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

Командная строка и консоль через Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Чтобы запускать сессии на Mac, используйте [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 и OVA</b></summary>

Операционная система и Olivares AI в одном образе для пустой машины. Всё готово после первой загрузки. Скачайте его из [последнего выпуска Server](https://github.com/olivaresai/olivares-server/releases/latest).

| Где | Образ |
|---|---|
| Физический сервер или любая виртуальная машина | `olivares-appliance-server-amd64.iso` |
| То же, с рабочим столом GNOME | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM и libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware и VirtualBox | `olivares-appliance-server-amd64.ova` |

От 2 vCPU (x86-64-v3), 4 ГБ памяти и 12 ГБ диска: [Proxmox и vSphere, шаг за шагом](https://docs.olivares.ai/ru/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

При установке из пакета новые выпуски приходят вместе с обновлениями системы. Отпечаток ключа репозитория: `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

Другие способы, каждый со своими командами: [Arch Linux, скачанный `.rpm`, `.deb` или `.apk`, отдельный двоичный файл, сборка из исходного кода](../INSTALL-OTHER-WAYS.md). Как проверить скачанное: [проверка выпуска](../../INSTALL.md#verifying-a-release).

## Первая сессия

1. **Покажите токен настройки** на сервере:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Откройте `https://<server>:8443`** в любом браузере на компьютере или телефоне. Сервер сам подписывает свой сертификат: доверьтесь ему один раз на `https://<server>:8443/trust`.

   <details>
   <summary>Если работает брандмауэр, откройте его порты</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Создайте администратора** с помощью токена.
4. В разделе **Инструменты ИИ** установите инструмент и войдите в него. Ключ API или локальная модель добавляются в разделе **Провайдеры**.
5. В разделе **Сессии** выберите папку и начните.

Каждый экран по порядку: [Ваш первый час](https://docs.olivares.ai/ru/how-to/first-hour/).

## Что вы получаете

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Сессия Claude Code в консоли: разговор с командой push, которая ждёт одобрения, главный агент с тремя субагентами, diff файла Go с кнопками Commit и Create PR и два терминала, где выполняются go test и git diff.">
</picture><br><sub>Одна сессия: разговор, её субагенты, diff, pull request и терминалы. Рисунок с примерными данными.</sub>
</p>

- **Все официальные инструменты рядом.** Каждый устанавливается без изменений, и каждый человек работает со своей учётной записью. GLM Agent является проектом сообщества, а не продуктом Z.ai.
- **Ваши ключи и ваши модели.** Ключ API остаётся на сервере, а каждая сессия получает собственный токен. Локальные модели работают через Ollama, vLLM, llama.cpp или LM Studio.
- **Работа продолжается.** Закройте ноутбук, и сессия продолжится на сервере. Вернитесь к ней с телефона.
- **Терминал, файлы и Git.** Несколько терминалов, diff каждого изменения и Git вплоть до pull request.
- **Сессии изолирует Linux.** Каждую окружают namespaces, seccomp и Landlock. Сессии и учётные записи каждого человека принадлежат только ему.
- **Решаете вы.** Одобряйте важное из браузера, останавливайте все сессии одним переключателем и проверяйте подписанный журнал командой `olivares audit verify`.
- **Без ограничения числа людей** в любой редакции.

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

Что умеет каждый инструмент в сессии: [поддерживаемые инструменты](https://docs.olivares.ai/ru/reference/supported-tools/).

## Редакции

Цена указана за сервер, без ограничения числа людей. Каждая редакция включает предыдущую, а лицензия включает её на сервере, который у вас уже есть.

| | Для кого | Что добавляет |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Бесплатно,&nbsp;AGPL-3.0 | Один человек, семья, первая команда | Сессии, чат, собственные провайдеры, терминал, файлы, Git, согласования и подписанный журнал |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;$&nbsp;США&nbsp;в&nbsp;месяц | Опытный пользователь или небольшая команда | Много сессий на одном экране, карта доступа, правила, навыки, знания, память, серверы MCP, расход и лимиты, общие провайдеры, папки, открытые отдельным людям, и секреты, которыми агенты пользуются, но которые никто не читает |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;$&nbsp;США&nbsp;в&nbsp;месяц | Компания | Вход через ваш каталог (LDAP, SAML, OIDC, SCIM), группы и отделы, подключения к вашим серверам, базам данных и API, портал для тех, кто не программирует, расходы по людям и отделам и доказательства для аудита |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>По&nbsp;договору | Несколько организаций или площадка без интернета | Много организаций в одном развёртывании и установки, изолированные от сети |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: шесть работающих сессий на одном экране в Claude Code, Antigravity, Kimi Code, Codex, OpenCode и Grok Build, с тестами, diff, командой push, которая ждёт одобрения, и локальной моделью. Ниже: рабочие задачи, передача работы между агентами и карта того, что каждая сессия прочитала, записала и вызвала.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: один сервер для разработки, финансов, операций и юристов, люди берутся из каталога компании. Развёртывание ждёт второго одобрения, финансисты сверяют счета с заказами без терминала, подписанное событие запускает агента, рабочий процесс сравнивает договоры. Сервер хранит ключи к GitHub, серверам SSH, PostgreSQL, HTTP API и серверам MCP и ведёт подписанный журнал.">
</picture>
</p>

### Olivares AI Server

Система, движок и инструменты в одном образе для пустой машины. [Установить](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Из чего состоит Olivares AI Server: люди, программы, SSH и администратор входят через порты, которые открывает firewalld. В движке находятся вход, роли, одобрения, аварийная остановка, сохранённые ключи, прокси каждой сессии, подписанный журнал и сертификаты. Каждый инструмент работает за namespaces, seccomp и Landlock на AlmaLinux 10 с SELinux, firewalld и Cockpit.">
</picture>
</p>

[Сравнить редакции](https://olivares.ai/pricing) · [Включить лицензию](https://docs.olivares.ai/ru/how-to/install-a-license/) · [Попробовать демо](https://demo.olivares.ai)

## Документация

[Быстрый старт](https://docs.olivares.ai/ru/start/quickstart/) · [Ваш первый час](https://docs.olivares.ai/ru/how-to/first-hour/) · [В вашей сети](https://docs.olivares.ai/ru/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/ru/how-to/docker-deployment/) · [Резервное копирование и восстановление](https://docs.olivares.ai/ru/how-to/backup-and-restore/) · [Обновление](https://docs.olivares.ai/ru/how-to/upgrade-and-rollback/) · [Усиление защиты](https://docs.olivares.ai/ru/how-to/security-hardening/) · [Модель безопасности](https://docs.olivares.ai/ru/explanation/security/security-model/) · [Архитектура](../ARCHITECTURE.md) · [План развития](../ROADMAP.md) · [Список изменений](../../CHANGELOG.md)

Olivares AI Community не требует лицензионного ключа, не отправляет телеметрию и никогда не связывается с нами.

## Сообщество

- Вопрос или установка, которая застряла: [Discussions](https://github.com/olivaresai/olivares/discussions).
- Ошибка: [создайте issue](https://github.com/olivaresai/olivares/issues/new/choose). Уязвимость: сообщите конфиденциально, как описано в [`SECURITY.md`](../../SECURITY.md).
- Изменение: подготовка и подпись описаны в [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md).

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Все инструменты ИИ. Один сервер. Любой браузер.</strong><br>
Сервер и консоль: AGPL-3.0. SDK, коннекторы и клиенты: Apache-2.0. <a href="../../LICENSING.md">Лицензии</a> · <a href="../../DISCLAIMER.md">Отказ от ответственности</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
