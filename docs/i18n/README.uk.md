<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Усі інструменти ШІ. Один сервер. Будь-який браузер. Огляд у консолі показує запит, що чекає на схвалення, шість активних сесій у Claude Code, Antigravity, OpenCode, Kimi Code, Codex і на локальній моделі, готові інструменти та перевірений підписаний журнал.">
</picture></a><br><sub>Малюнок із прикладними даними.</sub>

**Ваш власний сервер ШІ.** Встановіть його один раз на Linux, і всі працюватимуть з офіційними інструментами ШІ та вашими локальними моделями з браузера: одна людина, команда чи вся компанія.

[**Встановлення**](#встановлення) · [Перша сесія](#перша-сесія) · [Що ви отримуєте](#що-ви-отримуєте) · [Редакції](#редакції) · [Жива демонстрація](https://demo.olivares.ai) · [Документація](https://docs.olivares.ai/)

[![Останній випуск](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · **Українська** · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## Встановлення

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

**На сервері Linux достатньо однієї команди.** Вона визначає вашу систему, встановлює підписаний пакет і запускає службу:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Пакети перевірено на AlmaLinux, Rocky Linux і RHEL 10, Fedora 44 і 45, Debian 12 і 13, Ubuntu 24.04 і 26.04 та openSUSE Leap 16. Команди призначені для `bash`, `sh` і `zsh`. У `fish` спочатку запустіть `bash`.

Потім відкрийте `https://<server>:8443` з будь-якого комп’ютера й перейдіть до розділу [Перша сесія](#перша-сесія). Щоб скористатися менеджером пакетів своєї системи або іншою платформою, відкрийте потрібний блок:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL і Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 і Fedora 45. Політика SELinux входить до пакета.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian і Ubuntu</b></summary>

Debian 12 і 13, Ubuntu 24.04 і 26.04. Профіль AppArmor входить до пакета.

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

Від імені root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

На будь-якому хості з Docker Engine. Блок бере останній випуск, читає з образу профілі безпеки сесій і запускає сервер:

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

Токен налаштування міститься в журналі контейнера:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

Той самий образ доступний у `ghcr.io/olivaresai/olivares:$tag` для amd64 і arm64. З файлом, який можна тримати в Git, з PostgreSQL і резервними копіями: [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

У PowerShell від імені адміністратора. Команда встановлює збірку для Linux в окреме середовище WSL 2, запускає її разом із Windows і відкриває консоль:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Є також програма встановлення `OlivaresAI-Setup-<version>-x64.exe` в [останньому випуску](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 або новіша: [усі кроки](https://docs.olivares.ai/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

Командний рядок і консоль через Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Щоб запускати сесії на Mac, скористайтеся [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 і OVA</b></summary>

Операційна система й Olivares AI в одному образі для порожньої машини. Усе готово після першого завантаження. Завантажте його з [останнього випуску Server](https://github.com/olivaresai/olivares-server/releases/latest).

| Де | Образ |
|---|---|
| Фізичний сервер або будь-яка віртуальна машина | `olivares-appliance-server-amd64.iso` |
| Те саме, з робочим столом GNOME | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM і libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware і VirtualBox | `olivares-appliance-server-amd64.ova` |

Від 2 vCPU (x86-64-v3), 4 ГБ пам’яті та 12 ГБ диска: [Proxmox і vSphere, крок за кроком](https://docs.olivares.ai/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

Якщо встановити з пакета, нові випуски надходять разом з оновленнями системи. Відбиток ключа репозиторію: `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

Інші способи, кожен зі своїми командами: [Arch Linux, завантажений `.rpm`, `.deb` або `.apk`, окремий двійковий файл, збирання з вихідного коду](../INSTALL-OTHER-WAYS.md). Як перевірити завантажене: [перевірка випуску](../../INSTALL.md#verifying-a-release).

## Перша сесія

1. **Покажіть токен налаштування** на сервері:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Відкрийте `https://<server>:8443`** у будь-якому браузері на комп’ютері чи телефоні. Сервер сам підписує свій сертифікат: довіртеся йому один раз на `https://<server>:8443/trust`.

   <details>
   <summary>Якщо працює брандмауер, відкрийте його порти</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Створіть адміністратора** за допомогою токена.
4. У розділі **Інструменти ШІ** встановіть інструмент і увійдіть у нього. Ключ API або локальну модель додають у розділі **Постачальники**.
5. У розділі **Сесії** виберіть папку й почніть.

Кожен екран по черзі: [Ваша перша година](https://docs.olivares.ai/how-to/first-hour/).

## Що ви отримуєте

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Сесія Claude Code у консолі: розмова з командою push, що чекає на схвалення, головний агент із трьома субагентами, diff файлу Go з кнопками Commit і Create PR та два термінали, де виконуються go test і git diff.">
</picture><br><sub>Одна сесія: розмова, її субагенти, diff, pull request і термінали. Малюнок із прикладними даними.</sub>
</p>

- **Усі офіційні інструменти поруч.** Кожен встановлюється без змін, і кожна людина працює зі своїм обліковим записом. GLM Agent є проєктом спільноти, а не продуктом Z.ai.
- **Ваші ключі та ваші моделі.** Ключ API залишається на сервері, а кожна сесія отримує власний токен. Локальні моделі працюють через Ollama, vLLM, llama.cpp або LM Studio.
- **Робота триває.** Закрийте ноутбук, і сесія продовжиться на сервері. Поверніться до неї з телефона.
- **Термінал, файли та Git.** Кілька терміналів, diff кожної зміни та Git аж до pull request.
- **Сесії ізолює Linux.** Кожну оточують namespaces, seccomp і Landlock. Сесії та облікові записи кожної людини належать лише їй.
- **Вирішуєте ви.** Схвалюйте важливе з браузера, зупиняйте всі сесії одним перемикачем і перевіряйте підписаний журнал командою `olivares audit verify`.
- **Без обмеження кількості людей** у будь-якій редакції.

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

Що вміє кожен інструмент у сесії: [підтримувані інструменти](https://docs.olivares.ai/reference/supported-tools/).

## Редакції

Ціна вказана за сервер, без обмеження кількості людей. Кожна редакція містить попередню, а ліцензія вмикає її на сервері, який у вас уже є.

| | Для кого | Що додає |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Безкоштовно,&nbsp;AGPL-3.0 | Одна людина, родина, перша команда | Сесії, чат, власні постачальники, термінал, файли, Git, погодження та підписаний журнал |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;$&nbsp;США&nbsp;на&nbsp;місяць | Досвідчений користувач або невелика команда | Багато сесій на одному екрані, карта доступу, правила, навички, знання, пам’ять, сервери MCP, використання та ліміти, спільні постачальники, папки, відкриті окремим людям, і секрети, якими агенти користуються, але яких ніхто не читає |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;$&nbsp;США&nbsp;на&nbsp;місяць | Компанія | Вхід через ваш каталог (LDAP, SAML, OIDC, SCIM), групи й відділи, підключення до ваших серверів, баз даних і API, портал для тих, хто не програмує, витрати за людьми та відділами й докази для аудиту |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>За&nbsp;договором | Кілька організацій або майданчик без інтернету | Багато організацій в одному розгортанні та встановлення, ізольовані від мережі |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: шість активних сесій на одному екрані в Claude Code, Antigravity, Kimi Code, Codex, OpenCode і Grok Build, з тестами, diff, командою push, що чекає на схвалення, і локальною моделлю. Нижче: робочі завдання, передавання роботи між агентами й карта того, що кожна сесія прочитала, записала й викликала.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: один сервер для розробки, фінансів, операцій і юристів, люди беруться з каталогу компанії. Розгортання чекає на друге схвалення, фінансисти звіряють рахунки із замовленнями без термінала, підписана подія запускає агента, робочий процес порівнює договори. Сервер зберігає ключі до GitHub, серверів SSH, PostgreSQL, HTTP API і серверів MCP та веде підписаний журнал.">
</picture>
</p>

### Olivares AI Server

Система, рушій та інструменти в одному образі для порожньої машини. [Встановити](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="З чого складається Olivares AI Server: люди, програми, SSH і адміністратор заходять через порти, які відкриває firewalld. Рушій містить вхід, ролі, схвалення, аварійну зупинку, збережені ключі, проксі кожної сесії, підписаний журнал і сертифікати. Кожен інструмент працює за namespaces, seccomp і Landlock на AlmaLinux 10 із SELinux, firewalld і Cockpit.">
</picture>
</p>

[Порівняти редакції](https://olivares.ai/pricing) · [Увімкнути ліцензію](https://docs.olivares.ai/how-to/install-a-license/) · [Спробувати демо](https://demo.olivares.ai)

## Документація

[Швидкий старт](https://docs.olivares.ai/start/quickstart/) · [Ваша перша година](https://docs.olivares.ai/how-to/first-hour/) · [У вашій мережі](https://docs.olivares.ai/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/how-to/docker-deployment/) · [Резервне копіювання та відновлення](https://docs.olivares.ai/how-to/backup-and-restore/) · [Оновлення](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Посилення захисту](https://docs.olivares.ai/how-to/security-hardening/) · [Модель безпеки](https://docs.olivares.ai/explanation/security/security-model/) · [Архітектура](../ARCHITECTURE.md) · [План розвитку](../ROADMAP.md) · [Список змін](../../CHANGELOG.md)

Olivares AI Community не потребує ліцензійного ключа, не надсилає телеметрію та ніколи не зв’язується з нами.

## Спільнота

- Запитання або встановлення, що застрягло: [Discussions](https://github.com/olivaresai/olivares/discussions).
- Помилка: [створіть issue](https://github.com/olivaresai/olivares/issues/new/choose). Вразливість: повідомте конфіденційно, як описано в [`SECURITY.md`](../../SECURITY.md).
- Зміна: підготовку та підпис описано в [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md).

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Усі інструменти ШІ. Один сервер. Будь-який браузер.</strong><br>
Сервер і консоль: AGPL-3.0. SDK, конектори та клієнти: Apache-2.0. <a href="../../LICENSING.md">Ліцензії</a> · <a href="../../DISCLAIMER.md">Відмова від відповідальності</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
