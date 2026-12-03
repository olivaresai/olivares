<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: кожен ШІ-інструмент. Один сервер. Будь-який браузер." width="720">
</picture></a>

### Кожен ШІ-інструмент. Один сервер. Будь-який браузер.

Запускайте офіційних ШІ-агентів для програмування та локальні моделі на власному Linux-сервері, для одного розробника, інженерної команди чи всіх відділів, нічого не встановлюючи на комп'ютери людей.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: кожен ШІ-інструмент, один сервер, будь-який браузер. Сесія Claude Code в консолі Olivares AI з вкладками Antigravity, OpenCode, Kimi Code, Codex і Ollama, що працює на сервері у вашій власній мережі" width="840">
</picture></a>

**Мови:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · **Українська** · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Чому Olivares AI](#чому-olivares-ai) · [Що ви отримуєте](#що-дає-olivares-ai-community) · [Інструменти](#інструменти-які-запускає-olivares-ai) · [Архітектура](#архітектура) · [Редакції](#редакції) · [Встановлення](#встановлення-в-linux) · [Перша година](#перша-година) · [Документація](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Чому Olivares AI

Більшість команд впроваджують ШІ-інструменти по одному ноутбуку: на кожній машині інший CLI, API-ключі скопійовані в dotfiles, сесії обриваються, щойно закривається кришка ноутбука, а ІТ-відділ і нетехнічні підрозділи не мають безпечного способу долучитися.

Olivares AI є ШІ-сервером організації. ІТ-фахівці встановлюють його один раз на машині в мережі й керують ним там. Усі інші відкривають `https://<host>:8443` у будь-якому браузері, і на їхні комп'ютери нічого не встановлюється. Він обслуговує одну людину, команду з десяти або компанію з сотень людей.

Він запускає офіційні ШІ-інструменти в тому вигляді, в якому їх випускають розробники, насамперед Claude Code, і не переписує їх заново. Olivares AI запускає кожен інструмент, поєднує його з людьми, теками, обліковими записами та локальними моделями, зберігає потрібні йому секрети, ізолює його засобами ядра Linux і записує в підписаний реєстр, що виконувалося.

| Принцип | Що це означає на практиці |
|---|---|
| **Офіційні інструменти без змін** | Власна програма кожного розробника в тому вигляді, в якому її випущено, поруч із середовищами виконання локальних моделей, які ви запускаєте. |
| **Сесії на сервері** | Робота виконується там, де ваші репозиторії, GPU, хости й бази даних. Сесія продовжує працювати, коли ноутбук закривається, і знову відкривається з будь-якого браузера. |
| **Приватність на рівні ядра** | Сесії, транскрипти й облікові записи кожної людини, зокрема адміністратора, належать лише їй, а кожна сесія працює в Linux в ізоляції. |
| **Ключі, якими користуються агенти, але ніхто не читає** | Збережений ключ постачальника залишається на сервері: кожна сесія отримує власний токен, а не сам ключ. |
| **Необмежена кількість людей у кожній редакції** | Почніть безкоштовно з Olivares AI Community (AGPL-3.0) для однієї людини чи цілої компанії. Жодна редакція не рахує місць. |

Цей репозиторій і є **Olivares AI Community**: сервер із відкритим кодом, рушій і вбудована вебконсоль. Запускайте офіційні ШІ-інструменти на власному сервері та працюйте з ними в браузері: сесії, чат, власні постачальники, термінал, файли, зміни та Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Екран «Огляд» консолі Olivares AI Community для організації Larkspur Freight: сесії та підтвердження за сьогодні, запити, що чекають на вас, і сесії в роботі в офіційних ШІ-інструментах">
</picture>
<br><sub><b>Огляд</b>: що чекає на вас відповідно до ваших правил і кожна сесія в роботі з її інструментом, моделлю і вартістю.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Сесія Claude Code в консолі Olivares AI Community: розмова, diff правки, яку вона внесла в компонент оформлення замовлення, і панель «Зміни» з файлами, які вона змінила">
</picture>
<br><sub><b>Сесія</b>: розмова, diff кожної правки та файли, які змінила сесія, готові для Git і pull request.</sub>
</div>

## Що дає Olivares AI Community

- **Сесії, чат і субагенти.** Запускайте, відстежуйте, спрямовуйте, зупиняйте й відновлюйте сесії офіційних інструментів у браузері та стежте за кожним викликом інструмента й кожним субагентом під час їхньої роботи. У розділі [«Інструменти»](#інструменти-які-запускає-olivares-ai) перелічено ті, що запускає ця збірка.
- **Власні постачальники та локальні моделі.** Вхід у постачальника, API-ключ, ендпоінт або локальна модель (Ollama, vLLM, llama.cpp). Збережений ключ залишається на сервері: інструмент отримує токен для своєї сесії, а не сам ключ.
- **Справжній термінал** у кожній сесії, на хості Linux поруч з агентом: кілька терміналів, вкладки та розділений вигляд.
- **Файли, зміни та Git.** Переглядайте, завантажуйте й вивантажуйте файли, читайте зміни сесії у вигляді diff і доводьте їх через Git до pull request.
- **Локальні користувачі, резервні копії та оновлення.** Кількість людей не обмежена. Кожне встановлення саме щодня робить резервну копію й раз на тиждень перевіряє відновлення.
- **Сесії, ізольовані операційною системою.** У Linux кожна сесія працює в ізоляції, а сесії, транскрипти й облікові записи кожної людини, зокрема адміністратора, належать лише їй. Ізоляція залежить від інструмента та підключення: див. [підтримувані інструменти](https://docs.olivares.ai/reference/supported-tools/#confinement-depends-on-the-connection). Мережа належить вашій організації: до яких адрес дістається сесія, вирішують її маршрутизатор, мережевий екран, DNS і Linux, а не Olivares AI ([мережеві адреси призначення для кожного інструмента](https://docs.olivares.ai/reference/network-destinations/)).
- **Власні підтвердження, аварійна зупинка та підписаний запис.** Ви відповідаєте на підтвердження й запитання вашого агента, один перемикач зупиняє всі сесії, а запис того, що виконувалося, пов'язаний ланцюжком гешів і підписаний Ed25519, можна перевірити командою `olivares audit verify`.
- **Перевірки deny-closed.** В Olivares AI є чотири deny-closed точки застосування, які перевіряють дію до її виконання. До Olivares AI Community входять дві з них: хук Claude Code і шлюз викликів інструментів MCP. Проксі моделей входить до Olivares AI Engineer, а делегування між агентами до Olivares AI Business.

## Інструменти, які запускає Olivares AI

Кожен інструмент запускається без змін, як власна програма розробника, разом із вибраними вами моделями, в одному робочому просторі та за одним набором правил:

| Тип | У цій збірці | Як підключається |
|---|---|---|
| **Офіційні ШІ-інструменти** | Насамперед **Claude Code**; **Codex**, **Antigravity** (інструмент Google), **Grok Build**, **OpenCode** і **Cursor CLI** | Власний вхід розробника, API-ключ або постачальник, якого ви додали в Olivares AI. |
| **З ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** і **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code і GLM Agent також працюють із постачальником, якого ви додали в Olivares AI, а GitHub Copilot входить через Olivares AI за кодом пристрою. Muse Code працює із входом, який уже зберігається в домашній теці його профілю: вхід через Olivares AI для нього в цій збірці ще не підтримується. |
| **Постачальники та локальні моделі** | Ключі Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi і Z.ai; ендпоінти, сумісні з OpenAI; **Ollama**, **vLLM** і **llama.cpp** | Додаються один раз на сервері, тож хмарні облікові записи й моделі на ваших власних GPU стоять поруч в одному списку вибору. |

Кожна сесія виконується в ізоляції засобами операційної системи; наскільки далеко сягає ізоляція, залежить від інструмента та від способу входу чи підключення. Що вміє кожен інструмент у сесії та яка ізоляція для кожного способу входу: [підтримувані інструменти](https://docs.olivares.ai/reference/supported-tools/).

## Архітектура

Olivares AI є одним самостійно розміщуваним бінарним файлом Go для Linux із вбудованою вебконсоллю: **33 модулі** та **136 інтеграцій** за REST API, вибраною підмножиною gRPC, CLI і провайдером Terraform. Дані він зберігає в SQLite одразу після встановлення або в PostgreSQL із примусовим захистом на рівні рядків (row-level security).

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Архітектура Olivares AI: офіційні ШІ-інструменти, локальні моделі, MCP-сервери, навички й пам'ять, а також 136 інтеграцій під'єднуються до одного самостійно розміщуваного сервера Linux; усередині нього один бінарний файл Go із вбудованою вебконсоллю, 33 ізольовані модулі, чотири deny-closed точки застосування політики та підписаний реєстр аудиту поверх SQLite або PostgreSQL; він обслуговує вебконсоль, REST і gRPC API, термінали хоста й Git, а також CLI">
</picture>
</div>

Як усе влаштовано, межі довіри та карта пакетів: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Редакції

Жодна редакція не обмежує кількість людей. Ліцензія активна одночасно лише на одному сервері.

| Редакція | Ціна | Що це |
|---|---|---|
| **Olivares AI Community** | Безкоштовно, AGPL-3.0 | Запускайте офіційні ШІ-інструменти на власному сервері та працюйте з ними в браузері: усе, що перелічено вище. |
| **Olivares AI Engineer** | US$19 на місяць або US$190 на рік | Усе з Olivares AI Community, а також те, чим керує досвідчений користувач або невелика команда: **кокпіт** багатьох сесій, **карта доступу**, **правила**, **навички**, **знання**, **пам'ять** агентів, **MCP-сервери**, точка застосування в проксі моделей, використання та ліміти (ваші власні, а для адміністраторів також кожної людини й загальні), теки, надані людям, спільні постачальники та секрети, які використовують ваші агенти. |
| **Olivares AI Business** | US$99 на місяць або US$990 на рік | Усе з Olivares AI Engineer, а також те, що потрібно компанії: кожна людина входить із посвідченням організації (внутрішні користувачі, LDAP/AD, Keycloak або будь-який SSO), **групи й відділи**, теки, постачальники, підключення та секрети, надані людям, групам і відділам, **портал учасника** для людей, які ніколи не відкривають термінал, використання за відділами, вартість за людьми й за відділами, нагляд, експорт і зберігання журналу, а також парк вузлів. Його Compliance Packs зіставляють докази з вимогами **26 каталогів фреймворків** і створюють звіти для вашої служби безпеки та аудиторів. |
| **Olivares AI Enterprise** | За договором | Кілька організацій в одному розгортанні та ізольовані майданчики (air-gapped). |
| **Olivares AI Server** | Olivares AI Community; ліцензія додає Olivares AI Engineer або Olivares AI Business | Система для встановлення на базі AlmaLinux 10 з SELinux у режимі enforcing (ISO, диск qcow2 і OVA), яка завантажується в перелічені вище редакції. |

Ліцензія на сервері вмикає Olivares AI Engineer або Olivares AI Business у ліцензованій збірці ([встановлення ліцензії](https://docs.olivares.ai/how-to/install-a-license/)). [Порівняти редакції та купити](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [Що відкрите, а що комерційне](LICENSING.md)

## Встановлення в Linux

Linux є серверною платформою: для сесій потрібен хост із Linux, а всі інші підключаються з браузера в будь-якій системі. Оберіть один спосіб і скопіюйте його блок. Кожен реліз підписано. Блоки пакетів перевіряють те, що завантажують, перш ніж встановити, а образ Docker має власний крок перевірки ([перевірте завантаження самі](INSTALL.md#verifying-a-release)). Перевірка встановлення релізу охоплює пакет `.rpm` на AlmaLinux 10, пакет `.deb` на Debian 12 і 13 та Ubuntu 24.04 і 26.04 LTS, а також образ контейнера: див. [що кваліфіковано](INSTALL.md#installation-qualification).

**Перш ніж копіювати блок пакета:** він перевіряє підпис версії за допомогою `cosign` (Sigstore), якого немає у щойно встановлених AlmaLinux, Debian та Ubuntu; спершу встановіть cosign ([перевірка версії](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** Пакет додає користувача `olivares` без можливості входу та захищену службу, приносить `git`, а на працюючому systemd-хості запускає службу сам.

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

**Debian 12, Debian 13, Ubuntu 24.04 LTS і Ubuntu 26.04 LTS.** Пакет додає користувача `olivares` без можливості входу та захищену службу, а на працюючому systemd-хості запускає її сам. Блок спершу виконує `apt-get update`: пакет залежить від `git`, якого у списках пакетів нової машини може ще не бути. В Ubuntu 24.04 і новіших пакет також завантажує профіль AppArmor, який дає сесіям змогу створювати власні простори імен користувачів; більше нічого не потрібно.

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

На хості з firewalld, за замовчуванням у встановленні Server для AlmaLinux, інші машини потрапляють до консолі лише після того, як ви відкриєте її порти: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. В Ubuntu з ufw: `sudo ufw allow 'Olivares AI'`. Повідомлення про встановлення пакета друкує відповідну команду.

Усі файли релізу: <!-- release -->[сторінка релізу](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Кілька архітектур. Образ ґрунтується на AlmaLinux 10, системі Olivares AI Server (з Node.js 24 для інструментів агентів), і працює від імені користувача без прав root. На amd64 йому потрібен процесор з x86-64-v2: він є в усіх 64-бітних процесорах Intel і AMD приблизно з 2009 року; старіші процесори та моделі процесора qemu64 і kvm64 віртуальних машин не підтримуються, тож дайте віртуальній машині модель процесора хоста або x86-64-v2. Він слухає на всіх інтерфейсах хоста; щоб залишити його лише локальним, поставте `127.0.0.1:` перед кожним `-p`. Спочатку завантажте образ:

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

`OLIVARES_PUBLIC_URL` — адреса, яку відкривають з інших машин. Усередині контейнера сервер бачить лише ім'я та адреси самого контейнера, тому його сертифікат, адреса, яку він виводить, і ключі доступу (passkeys) слідують цьому параметру: `hostname -f` дає повне ім'я цього хоста, те саме, що виводять пакети. Якщо до сервера звертаються за іншим ім'ям, вкажіть це ім'я з портом, який публікує перший `-p`.

Кожен образ підписано без ключів за допомогою Sigstore. Блок перевіряє за допомогою cosign (він має бути встановлений) підпис щойно завантаженого дайджесту й зупиняється, якщо перевірка не пройшла. Перед запуском контейнера він витягує профілі з образу, тому що сесіям потрібен профіль seccomp, який постачає образ, а на хостах, де AppArmor обмежує простори імен користувачів (Debian 13, Ubuntu 24.04 і новіші), ще й профіль AppArmor, який блок завантажує через `sudo`. Опція `--security-opt systempaths=unconfined` дозволяє ізольованим сесіям на багатокористувацькому сервері монтувати власний `/proc`, а профіль AppArmor сесій блокує шляхи хоста, які Docker перестає приховувати. Він запускає образ за дайджестом, який перевірив, а не за тегом: див. [Docker](INSTALL.md#docker) для Docker Compose (`deploy/compose/docker-compose.yml`) та [Windows](https://docs.olivares.ai/how-to/install-on-windows/) для `OlivaresAI-Setup-<version>-x64.exe` (з перевіркою через `checksums.txt` і `cosign`), `install.ps1` (WSL 2), Docker Desktop і серверного ISO.
<!-- /install-blocks -->

## Перша година

1. **Прочитайте одноразовий токен налаштування.** Він виводиться один раз і зберігається лише у вигляді гешу. Використайте рядок для вашого способу встановлення:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   Перший рядок для пакета: журнал, який можуть читати й інші облікові записи, крім root, ніколи не показує токен, тож ця команда випускає токен і один раз виводить його у вашому терміналі. Другий рядок для Docker.
2. **Відкрийте консоль з іншої машини:** `https://<name>:8443`, де `<name>` означає ім'я хоста або адресу сервера. Браузер приймає сертифікат лише для імені, яке в ньому вказано. Якщо люди вводитимуть інше ім'я, оголосіть його через `OLIVARES_PUBLIC_URL` до першого запуску або пізніше в розділі **Налаштування**, **Адреса сервера**: [встановлення у вашій мережі](https://docs.olivares.ai/how-to/install-on-your-network/).
3. **Довірте центру сертифікації сервера.** Сервер створив власний центр сертифікації й підписав ним свій сертифікат, тому браузер попереджає. Завантажте центр сертифікації за адресою `https://<name>:8443/v1/server/ca.crt` або відкрийте `https://<name>:8443/trust`, звірте його відбитки з відбитками на панелі налаштування й один раз додайте його до браузера або системи кожної машини. Якщо у вашої компанії вже є центр сертифікації, натомість завантажте сертифікат компанії в розділі **Налаштування**, **Сертифікат**.
4. **Створіть першого адміністратора** за допомогою токена налаштування, своєї електронної пошти та пароля.
5. **Увійдіть в інструмент або додайте модель.** Відкрийте **Інструменти ШІ**, встановіть потрібний інструмент і завершіть його власний вхід або додайте API-ключ чи локальну модель у розділі **Інструменти ШІ**.
6. **Запустіть сесію.** Відкрийте **Сесії**, виберіть **Нова сесія**, готовий інструмент і теку та натисніть **Запустити**.
7. **Додайте людей, які ним користуватимуться.** Відкрийте **Люди**, запросіть кожну людину й задайте початковий пароль. Кожен обирає власний пароль під час першого входу, а його сесії, облікові записи та сховище лишаються його власними.

Ті самі кроки з кожним екраном (англійською): [Швидкий старт](https://docs.olivares.ai/start/quickstart/) · [Ваша перша година](https://docs.olivares.ai/how-to/first-hour/).

## Документація

Уся документація на [docs.olivares.ai](https://docs.olivares.ai) (англійською):

- **Початок:** [Що таке Olivares AI](https://docs.olivares.ai/start/what-is-olivares-ai/) · [Швидкий старт](https://docs.olivares.ai/start/quickstart/) · [Ваша перша година](https://docs.olivares.ai/how-to/first-hour/)
- **Експлуатація:** [Встановлення у вашій мережі](https://docs.olivares.ai/how-to/install-on-your-network/) · [Резервне копіювання та відновлення](https://docs.olivares.ai/how-to/backup-and-restore/) · [Оновлення та відкат](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Захист встановлення](https://docs.olivares.ai/how-to/security-hardening/)
- **Довідка:** [Підтримувані інструменти](https://docs.olivares.ai/reference/supported-tools/) · [Мережеві адреси призначення](https://docs.olivares.ai/reference/network-destinations/) · В Olivares AI 33 модулі та 136 інтеграцій: [усі модулі](https://docs.olivares.ai/reference/modules/overview/) · [усі конектори](connectors/README.md) · Як усе влаштовано: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Релізи:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Безпека

Знайшли вразливість? Повідомте про неї конфіденційно за інструкцією в [`SECURITY.md`](SECURITY.md). В Olivares AI немає обов'язкової телеметрії. Olivares AI Community ніколи не звертається до Olivares AI. Сервер, активований ліцензією Olivares AI Engineer або Olivares AI Business, подовжує свою оренду в сервісі ліцензій; сервер, ліцензований файлом, не робить жодних звернень. Дії перевіряють чотири deny-closed точки застосування: коли перевірка в одній із них не може ухвалити рішення, дія не виконується. [Модель безпеки](https://docs.olivares.ai/explanation/security/security-model/) · [Захист встановлення](https://docs.olivares.ai/how-to/security-hardening/).

## Участь

Внески вітаються. [`CONTRIBUTING.md`](CONTRIBUTING.md) описує налаштування середовища, sign-off і влаштування конекторів. [Кодекс поведінки](CODE_OF_CONDUCT.md) · [Керування проєктом](GOVERNANCE.md).

## Підтримка

Про помилки та запитання пишіть в issues і обговорення GitHub: у [`SUPPORT.md`](SUPPORT.md) сказано, куди що. Olivares AI розробляється відкрито. Якщо він вам допомагає, підтримайте розробку через GitHub Sponsors або пригостіть нас кавою на Ko-fi. Спонсори, які хочуть, щоб їх назвали, перелічені в [`SUPPORTERS.md`](SUPPORTERS.md). Спонсорство не є договором підтримки.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Ліцензія

Рушій, модулі та консоль поширюються під **AGPL-3.0-only**, а SDK, конектори та клієнти під **Apache-2.0**. Комерційний код збирається окремо й не входить до цього репозиторію; комерційне ліцензування: `enterprise@olivares.ai`. Внески потребують підтвердження DCO (`git commit -s`) і [CLA](CLA.md).

> Надається **«як є»**, без жодних гарантій і без відповідальності за втрату даних, переривання діяльності чи втрачений прибуток. Дивіться [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Кожен ШІ-інструмент. Один сервер. Будь-який браузер.</strong> · Ground truth для корпоративного ШІ · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
