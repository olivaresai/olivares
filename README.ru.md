<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: все AI-инструменты. Один сервер. Любой браузер." width="720">
</picture></a>

### Все AI-инструменты. Один сервер. Любой браузер.

Запускайте официальных AI-агентов для программирования и локальные модели на собственном Linux-сервере, для одного разработчика, инженерной команды или всех отделов, ничего не устанавливая ни на чей компьютер.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: все AI-инструменты, один сервер, любой браузер. Сессия Claude Code в консоли Olivares AI с вкладками Antigravity, OpenCode, Kimi Code, Codex и Ollama, работающая на сервере в вашей собственной сети" width="840">
</picture></a>

**Языки:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · **Русский** · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Почему Olivares AI](#почему-olivares-ai) · [Что вы получаете](#что-даёт-olivares-ai-community) · [Инструменты](#инструменты-которые-запускает-olivares-ai) · [Архитектура](#архитектура) · [Редакции](#редакции) · [Установка](#установка-в-linux) · [Первый час](#первый-час) · [Документация](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Почему Olivares AI

Большинство команд внедряют AI-инструменты по одному ноутбуку за раз: на каждой машине свой CLI, API-ключи скопированы в dotfiles, сессии обрываются, когда закрывается крышка ноутбука, а у ИТ-отдела и нетехнических подразделений нет способа безопасно присоединиться.

Olivares AI представляет собой AI-сервер организации. ИТ-специалисты устанавливают его один раз на машине в сети и управляют им там. Все остальные открывают `https://<host>:8443` в любом браузере, и на их компьютеры ничего не устанавливается. Он обслуживает одного человека, команду из десяти или компанию из сотен человек.

Он запускает официальные AI-инструменты в том виде, в каком их выпускают разработчики, в первую очередь Claude Code, и не переписывает их заново. Olivares AI запускает каждый инструмент, связывает его с людьми, папками, учётными записями и локальными моделями, хранит нужные ему секреты, изолирует его средствами ядра Linux и записывает, что было выполнено, в подписанный журнал.

| Принцип | Что это значит на практике |
|---|---|
| **Официальные инструменты без изменений** | Собственная программа каждого разработчика в том виде, в каком она выпущена, рядом со средами выполнения локальных моделей, которые вы используете. |
| **Сессии на сервере** | Работа идёт там, где находятся ваши репозитории, GPU, хосты и базы данных. Сессия продолжает работать, когда ноутбук закрывается, и снова открывается из любого браузера. |
| **Приватность, обеспеченная ядром** | Сессии, транскрипты и учётные записи каждого человека принадлежат только ему, включая администратора, и каждая сессия работает в Linux в изоляции. |
| **Ключи, которыми пользуются агенты, но которые никто не читает** | Сохранённый ключ провайдера остаётся на сервере: каждая сессия получает собственный токен, но никогда не сам ключ. |
| **Неограниченное число людей в каждой редакции** | Начните бесплатно с Olivares AI Community (AGPL-3.0) для одного человека или целой компании. Ни одна редакция не считает рабочие места. |

Этот репозиторий и есть **Olivares AI Community**: сервер, движок и встроенная веб-консоль с открытым исходным кодом. Запускайте официальные AI-инструменты на собственном сервере и работайте с ними из браузера: сессии, чат, собственные провайдеры, терминал, файлы, изменения и Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Экран «Обзор» консоли Olivares AI Community для организации Larkspur Freight: сегодняшние сессии и подтверждения, запросы, которые ждут вашего ответа, и сессии в работе во всех официальных AI-инструментах">
</picture>
<br><sub><b>Обзор</b>: что ждёт вашего ответа по вашим правилам и каждая сессия в работе с её инструментом, моделью и стоимостью.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Сессия Claude Code в консоли Olivares AI Community: разговор, diff правки, которую она внесла в компонент оформления заказа, и панель «Изменения» с файлами, которые она изменила">
</picture>
<br><sub><b>Сессия</b>: разговор, diff каждой правки и файлы, которые изменила сессия, готовые для Git и pull request.</sub>
</div>

## Что даёт Olivares AI Community

- **Сессии, чат и субагенты.** Запускайте, отслеживайте, направляйте, останавливайте и возобновляйте сессии официальных инструментов из браузера и следите за каждым вызовом инструмента и каждым субагентом по ходу работы. В разделе [«Инструменты»](#инструменты-которые-запускает-olivares-ai) перечислены те, что запускает эта сборка.
- **Собственные провайдеры и локальные модели.** Вход у поставщика, API-ключ, эндпоинт или локальная модель (Ollama, vLLM, llama.cpp). Сохранённый ключ остаётся на сервере: инструмент получает токен для своей сессии, но не сам ключ.
- **Настоящий терминал** в каждой сессии, на Linux-хосте рядом с агентом: несколько терминалов, вкладки и разделённый вид.
- **Файлы, изменения и Git.** Просматривайте, загружайте и скачивайте файлы, читайте изменения сессии в виде diff и доводите их через Git до pull request.
- **Локальные пользователи, резервные копии и обновление.** Число людей не ограничено. Каждая установка сама делает резервную копию каждый день и раз в неделю проверяет восстановление.
- **Сессии, изолированные операционной системой.** В Linux каждая сессия работает в изоляции, а сессии, транскрипты и учётные записи каждого человека принадлежат ему, включая администратора. Изоляция зависит от инструмента и подключения: см. [поддерживаемые инструменты](https://docs.olivares.ai/ru/reference/supported-tools/#изоляция-зависит-от-подключения). Сеть принадлежит вашей организации: до каких адресов добирается сессия, решают её маршрутизатор, межсетевой экран, DNS и Linux, а не Olivares AI ([сетевые адреса назначения для каждого инструмента](https://docs.olivares.ai/reference/network-destinations/)).
- **Собственные подтверждения, аварийная остановка и подписанная запись.** Вы отвечаете на подтверждения и вопросы вашего агента, один переключатель останавливает все сессии, а запись о том, что выполнялось, связанную цепочкой хешей и подписанную Ed25519, можно проверить командой `olivares audit verify`.
- **Проверки deny-closed.** В Olivares AI есть четыре закрытые по умолчанию (deny-closed) точки принуждения, которые проверяют действие до его выполнения. В Olivares AI Community входят две из них: хук Claude Code и шлюз вызовов инструментов MCP. Прокси моделей входит в Olivares AI Engineer, а делегирование между агентами в Olivares AI Business.

## Инструменты, которые запускает Olivares AI

Каждый инструмент запускается без изменений, как собственная программа разработчика, вместе с выбранными вами моделями, в одном рабочем пространстве и по одному набору правил:

| Вид | В этой сборке | Как подключается |
|---|---|---|
| **Официальные AI-инструменты** | Сначала **Claude Code**; затем **Codex**, **Antigravity** (инструмент Google), **Grok Build**, **OpenCode** и **Cursor CLI** | Собственный вход поставщика, API-ключ или провайдер, которого вы добавили в Olivares AI. |
| **Из ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** и **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code и GLM Agent также работают с провайдером, которого вы добавили в Olivares AI, а GitHub Copilot входит через Olivares AI по коду устройства. Muse Code работает со входом, который уже хранится в домашнем каталоге его профиля: вход через Olivares AI для него в этой сборке пока не поддерживается. |
| **Провайдеры и локальные модели** | Ключи Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi и Z.ai; OpenAI-совместимые эндпоинты; **Ollama**, **vLLM** и **llama.cpp** | Добавляются один раз на сервере, поэтому облачные учётные записи и модели на ваших собственных GPU стоят рядом в одном списке выбора. |

Каждая сессия выполняется в изоляции средствами операционной системы; насколько далеко заходит изоляция, зависит от инструмента и от способа входа или подключения. Что умеет каждый инструмент в сессии и какова изоляция для каждого способа входа: [поддерживаемые инструменты](https://docs.olivares.ai/ru/reference/supported-tools/).

## Архитектура

Olivares AI представляет собой один самостоятельно размещаемый бинарный файл на Go для Linux со встроенной веб-консолью: **33 модуля** и **136 интеграций**, доступные через REST API, компактное подмножество gRPC, CLI и провайдер Terraform. Данные он хранит в SQLite сразу после установки или в PostgreSQL с принудительной защитой на уровне строк (row-level security).

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Архитектура Olivares AI: официальные AI-инструменты, локальные модели, MCP-серверы, навыки и память, а также 136 интеграций подключаются к одному самостоятельно размещаемому Linux-серверу; внутри него один бинарный файл на Go со встроенной веб-консолью, 33 модуля в изоляции, политика, которую применяют четыре deny-closed точки принуждения, и подписанный журнал аудита поверх SQLite или PostgreSQL; он обслуживает веб-консоль, REST и gRPC API, терминалы хоста и Git, а также CLI">
</picture>
</div>

Как всё устроено, границы доверия и карта пакетов: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Редакции

Ни одна редакция не ограничивает число людей. Лицензия активна одновременно только на одном сервере.

| Редакция | Цена | Что это |
|---|---|---|
| **Olivares AI Community** | Бесплатно, AGPL-3.0 | Запускайте официальные AI-инструменты на собственном сервере и работайте с ними из браузера: всё, что перечислено выше. |
| **Olivares AI Engineer** | US$19 в месяц или US$190 в год | Всё из Olivares AI Community, плюс то, чем управляет опытный пользователь или небольшая команда: **кокпит** многих сессий, **карта доступа**, **правила**, **навыки**, **знания**, **память** агентов, **MCP-серверы**, точка принуждения в прокси моделей, использование и лимиты (ваши собственные, а для администраторов также каждого человека и общие), папки, выданные людям, общие провайдеры и секреты, которые используют ваши агенты. |
| **Olivares AI Business** | US$99 в месяц или US$990 в год | Всё из Olivares AI Engineer, плюс то, что нужно компании: каждый человек входит с удостоверением организации (внутренние пользователи, LDAP/AD, Keycloak или любой SSO), **группы и отделы**, папки, провайдеры, подключения и секреты, выданные людям, группам и отделам, **портал участника** для людей, которые никогда не открывают терминал, использование по отделам, стоимость по людям и по отделам, надзор, экспорт и хранение журнала, а также парк узлов. Его Compliance Packs сопоставляют доказательства с **26 каталогами фреймворков** и создают отчёты для вашей команды безопасности и аудиторов. |
| **Olivares AI Enterprise** | По договору | Несколько организаций в одном развёртывании и изолированные площадки (air-gapped). |
| **Olivares AI Server** | Olivares AI Community; лицензия добавляет Olivares AI Engineer или Olivares AI Business | Устанавливаемая система на AlmaLinux 10 с SELinux в режиме enforcing (ISO, диск qcow2 и OVA), которая загружается в перечисленные выше редакции. |

Лицензия на сервере включает Olivares AI Engineer или Olivares AI Business в лицензированной сборке ([установка лицензии](https://docs.olivares.ai/ru/how-to/install-a-license/)). [Сравнить редакции и купить](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [Что открыто, а что коммерческое](LICENSING.md)

## Установка в Linux

Linux служит серверной платформой: сессиям нужен хост с Linux, а все остальные подключаются из браузера в любой системе. Выберите один способ и скопируйте его блок. Каждый релиз подписан. Блоки пакетов проверяют то, что скачивают, прежде чем установить, а у образа Docker есть собственный шаг проверки ([проверьте загрузку сами](INSTALL.md#verifying-a-release)). Проверка установки релиза охватывает пакет `.rpm` на AlmaLinux 10, пакет `.deb` на Debian 12 и 13 и Ubuntu 24.04 и 26.04 LTS, а также образ контейнера: см. [что квалифицировано](INSTALL.md#installation-qualification).

**Прежде чем копировать блок пакета:** он проверяет подпись версии с помощью `cosign` (Sigstore), которого нет в только что установленных AlmaLinux, Debian и Ubuntu; сначала установите cosign ([проверка версии](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** Пакет добавляет пользователя `olivares` без возможности входа и защищённую службу, приносит `git`, а на работающем systemd-хосте запускает службу сам.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12, Debian 13, Ubuntu 24.04 LTS и Ubuntu 26.04 LTS.** Пакет добавляет пользователя `olivares` без возможности входа и защищённую службу, а на работающем systemd-хосте запускает её сам. Блок сначала выполняет `apt-get update`: пакет зависит от `git`, которого в списках пакетов новой машины может ещё не быть. В Ubuntu 24.04 и новее пакет также загружает профиль AppArmor, который позволяет сессиям создавать собственные пространства имён пользователей; больше ничего не нужно.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

На хосте с firewalld, по умолчанию в установке Server для AlmaLinux, другие машины попадают в консоль только после того, как вы откроете её порты: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. В Ubuntu с ufw: `sudo ufw allow 'Olivares AI'`. Сообщение об установке пакета печатает соответствующую команду.

Все файлы релиза: <!-- release -->[страница релиза](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Несколько архитектур. Образ основан на AlmaLinux 10, системе Olivares AI Server (с Node.js 24 для инструментов агентов), и работает от имени пользователя без прав root. На amd64 ему нужен процессор с x86-64-v2: такой есть у всех 64-битных процессоров Intel и AMD примерно с 2009 года; более старые процессоры и модели процессора qemu64 и kvm64 виртуальных машин не поддерживаются, поэтому дайте виртуальной машине модель процессора хоста или x86-64-v2. Он слушает на всех интерфейсах хоста; чтобы оставить его только локальным, поставьте `127.0.0.1:` перед каждым `-p`. Сначала скачайте образ:

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` — адрес, который открывают с других машин. Внутри контейнера сервер видит только имя и адреса самого контейнера, поэтому его сертификат, адрес, который он выводит, и ключи доступа (passkeys) следуют этой настройке: `hostname -f` даёт полное имя этого хоста, то же, что выводят пакеты. Если к серверу обращаются по другому имени, укажите это имя с портом, который публикует первый `-p`.

Каждый образ подписан без ключей с помощью Sigstore. Блок проверяет с помощью cosign (он должен быть установлен) подпись только что скачанного дайджеста и останавливается, если проверка не прошла. Перед запуском контейнера он извлекает профили из образа, потому что сессиям нужен профиль seccomp, который поставляет образ, а на хостах, где AppArmor ограничивает пользовательские пространства имён (Debian 13, Ubuntu 24.04 и новее), ещё и профиль AppArmor, который блок загружает через `sudo`. Опция `--security-opt systempaths=unconfined` позволяет изолированным сессиям на многопользовательском сервере монтировать собственный `/proc`, а профиль AppArmor сессий блокирует пути хоста, которые Docker перестаёт скрывать. Он запускает образ по дайджесту, который проверил, а не по тегу: см. [Docker](INSTALL.md#docker) для Docker Compose (`deploy/compose/docker-compose.yml`) и [Windows](https://docs.olivares.ai/how-to/install-on-windows/) для `OlivaresAI-Setup-<version>-x64.exe` (с проверкой по `checksums.txt` и `cosign`), `install.ps1` (WSL 2), Docker Desktop и серверного ISO.
<!-- /install-blocks -->

## Первый час

1. **Прочитайте одноразовый токен настройки.** Он выводится один раз и хранится только в виде хеша. Используйте строку для вашего способа установки:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   Первая строка для пакета: журнал, который могут читать и другие учётные записи, кроме root, никогда не показывает токен, поэтому эта команда выпускает новый токен и один раз выводит его в вашем терминале. Вторая строка для Docker.
2. **Откройте консоль с другой машины:** `https://<name>:8443`, где `<name>` означает имя хоста или адрес сервера. Браузер принимает сертификат только для имени, которое в нём указано. Если люди будут вводить другое имя, объявите его через `OLIVARES_PUBLIC_URL` до первого запуска или позже в разделе **Настройки**, **Адрес сервера**: [установка в вашей сети](https://docs.olivares.ai/ru/how-to/install-on-your-network/).
3. **Добавьте центр сертификации сервера в доверенные.** Сервер создал собственный центр сертификации и подписал им свой сертификат, поэтому браузер выдаёт предупреждение. Скачайте центр сертификации по адресу `https://<name>:8443/v1/server/ca.crt` или откройте `https://<name>:8443/trust`, сверьте его отпечатки с отпечатками на панели настройки и один раз добавьте его в браузер или систему каждой машины. Если у вашей компании уже есть центр сертификации, вместо этого загрузите сертификат компании в разделе **Настройки**, **Сертификат**.
4. **Создайте первого администратора** с помощью токена настройки, своей электронной почты и пароля.
5. **Войдите в инструмент или добавьте модель.** Откройте **Инструменты ИИ**, установите нужный инструмент и завершите его собственный вход либо добавьте API-ключ или локальную модель в разделе **Инструменты ИИ**.
6. **Запустите сессию.** Откройте **Сессии**, выберите **Новая сессия**, готовый инструмент и папку и нажмите **Запустить**.
7. **Добавьте людей, которые будут им пользоваться.** Откройте **Люди**, пригласите каждого человека и задайте начальный пароль. Каждый выбирает собственный пароль при первом входе, а его сессии, учётные записи и хранилище остаются его собственными.

Те же шаги с каждым экраном: [Быстрый старт](https://docs.olivares.ai/ru/start/quickstart/) · [Ваш первый час](https://docs.olivares.ai/ru/how-to/first-hour/).

## Документация

Всё находится на [docs.olivares.ai](https://docs.olivares.ai):

- **Начало работы:** [Что такое Olivares AI](https://docs.olivares.ai/ru/start/what-is-olivares-ai/) · [Быстрый старт](https://docs.olivares.ai/ru/start/quickstart/) · [Ваш первый час](https://docs.olivares.ai/ru/how-to/first-hour/)
- **Эксплуатация:** [Установка в вашей сети](https://docs.olivares.ai/ru/how-to/install-on-your-network/) · [Резервное копирование и восстановление](https://docs.olivares.ai/ru/how-to/backup-and-restore/) · [Обновление и откат](https://docs.olivares.ai/ru/how-to/upgrade-and-rollback/) · [Защита установки](https://docs.olivares.ai/ru/how-to/security-hardening/)
- **Справочник:** [Поддерживаемые инструменты](https://docs.olivares.ai/ru/reference/supported-tools/) · [Сетевые адреса назначения](https://docs.olivares.ai/reference/network-destinations/) · В Olivares AI 33 модуля и 136 интеграций: [все модули](https://docs.olivares.ai/ru/reference/modules/overview/) · [все коннекторы](connectors/README.md) · Как всё устроено: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Релизы:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Безопасность

Нашли уязвимость? Сообщите о ней конфиденциально по инструкции в [`SECURITY.md`](SECURITY.md). В Olivares AI нет обязательной телеметрии. Olivares AI Community никогда не обращается к Olivares AI. Сервер, активированный лицензией Olivares AI Engineer или Olivares AI Business, продлевает свою аренду в сервисе лицензий; сервер, лицензированный файлом, никуда не обращается. Все четыре deny-closed точки принуждения работают одинаково: если проверка в одной из них не может принять решение, действие не выполняется. [Модель безопасности](https://docs.olivares.ai/ru/explanation/security/security-model/) · [Защита установки](https://docs.olivares.ai/ru/how-to/security-hardening/).

## Участие

Мы приветствуем вклад в проект. [`CONTRIBUTING.md`](CONTRIBUTING.md) описывает настройку среды, sign-off и устройство коннекторов. [Кодекс поведения](CODE_OF_CONDUCT.md) · [Управление проектом](GOVERNANCE.md).

## Поддержка

Об ошибках и вопросах пишите в issues и обсуждения GitHub: в [`SUPPORT.md`](SUPPORT.md) сказано, куда что. Olivares AI разрабатывается открыто. Если он вам помогает, поддержите разработку через GitHub Sponsors или угостите нас кофе на Ko-fi. Спонсоры, пожелавшие указать своё имя, перечислены в [`SUPPORTERS.md`](SUPPORTERS.md). Спонсорство не является договором поддержки.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Лицензия

Движок, модули и консоль распространяются по **AGPL-3.0-only**, а SDK, коннекторы и клиенты по **Apache-2.0**. Коммерческий код собирается отдельно и не входит в этот репозиторий; коммерческие лицензии: `enterprise@olivares.ai`. Для вклада нужны подпись DCO (`git commit -s`) и [CLA](CLA.md).

> Предоставляется **как есть**, без каких-либо гарантий и без ответственности за потерю данных, прерывание бизнеса или упущенную выгоду. См. [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Все AI-инструменты. Один сервер. Любой браузер.</strong> · Достоверная картина корпоративного AI · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
