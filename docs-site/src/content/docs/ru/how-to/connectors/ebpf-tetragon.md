---
title: "eBPF / Tetragon (ядерный резерв)"
description: >-
  Подключите некооперативную половину карты доступа: Tetragon захватывает события
  файлов и сети ядра вне контроля агента, а коннектор превращает его экспорт JSON
  в приблизительные рёбра доступа — плюс опциональный детектор
  противодействия уклонению.
sidebar:
  order: 3
---

Источник `ebpf` — это **половина противодействия уклонению** карты R/RW (Olivares AI Engineer). Там, где
кооперативный путь видит то, что агент *сообщает*, этот видит то, что ядро
*сделало* — чтения/записи файлов и исходящие соединения — даже когда агент
отключает собственную телеметрию, потому что он работает **вне контроля агента**.

Его определяют два проектных решения, и оба они и есть его поза безопасности:

- **Он не загружает программы eBPF сам.** [Tetragon](https://tetragon.io)
  выполняет захват в ядре, развёрнутый как отдельный укреплённый сервис,
  держащий `CAP_BPF` + `CAP_PERFMON`. Коннектор — это **потребитель с нулевыми
  возможностями, только для чтения** экспорта событий JSON Tetragon (общий
  файл, FIFO или stdin).
- **Он слеп к телам TLS и полезным нагрузкам.** Он наблюдает отношения доступа —
  никогда содержимое.

Репозиторий поставляет эталонное развёртывание в `connectors/ebpf/deploy/`:
укреплённый DaemonSet Tetragon, две TracingPolicy (доступ к файлам, сеть) и
вариант Compose для одиночных хостов.

## Что он эмитирует

| Поле | Значение |
|---|---|
| Источник сигнала | `ebpf` |
| Режим | файл `read` / `write`, рёбра сетевых соединений (connect) |
| Инициатор | **идентичность времени выполнения** (процесс/контейнер) — вид `identity`, никогда не разрешённый агент |
| Достоверность | **всегда `approximate`** — см. ниже |
| Уровень охвата | ядерный резерв |

Слово `approximate` здесь точное, а не скромное: *доступ* — это достоверность
ядра (системный вызов произошёл); то, что ядро не может дать, — это *агент*: оно
знает процесс и cgroup, но не то, каким управляемым агентом это было. Модуль карты
доступа (Olivares AI Engineer) повышает атрибуцию, когда источник идентичности привязывает идентичность
времени выполнения к агенту.

## 1. Разверните Tetragon (сенсор)

В Kubernetes примените поставляемый DaemonSet и TracingPolicy:

```bash
kubectl apply -f connectors/ebpf/deploy/tetragon-daemonset.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-file-access.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-network.yaml
```

Tetragon пишет свой экспорт JSON в общий том
(`/var/run/olivares/tetragon.log`); коннектор читает его с другой стороны. На
одиночном хосте `connectors/ebpf/deploy/docker-compose.yaml` — это то же
разделение без Kubernetes. Полная архитектура и заметки об укреплении находятся в
`connectors/ebpf/deploy/README.md`.

Tetragon создаёт свой журнал с правами `0600`, а оба примера запускают коннектор от имени
другого пользователя. Добавьте `--export-file-perm=640` в параметры Tetragon. В Kubernetes
укажите `fsGroup: 65532` в `securityContext` пода. В Compose задайте папке тома группу 65532 и
права `2750`, чтобы и журнал получил эту группу.

### На хосте с пакетом Olivares AI

Здесь журнал читает сам сервер от имени пользователя `olivares`. Выделите журналу отдельную
папку. Не используйте `/run/olivares` (это та же папка, что и `/var/run/olivares`): systemd
удаляет её при каждой остановке сервера. Не используйте и `/var/lib/olivares`: открывать там
файлы должен только сервер.

```bash
sudo install -d -o root -g olivares -m 2750 /srv/tetragon-export
sudo install -d /etc/tetragon/tetragon.conf.d
echo /srv/tetragon-export/tetragon.log | sudo tee /etc/tetragon/tetragon.conf.d/export-filename
echo 640 | sudo tee /etc/tetragon/tetragon.conf.d/export-file-perm
```

Скопируйте две TracingPolicy из `connectors/ebpf/deploy/` в `/etc/tetragon/tetragon.tp.d/`.

Если SELinux работает в режиме enforcing, задайте папке метку, которую серверу разрешено
читать. Команда `semanage` входит в пакет `policycoreutils-python-utils`.

```bash
sudo stat -c %C /srv/tetragon-export | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_(tool_home|var_lib|workspace)_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -t olivares_var_lib_t '/srv/tetragon-export(/.*)?' && sudo restorecon -RF /srv/tetragon-export
```

Если команда выводит метку, папка принадлежит другой службе или системе, и ничего не
меняется: используйте другую папку.

Перезапустите Tetragon и дождитесь журнала: Tetragon создаёт его при первом событии, а не при
запуске. Проверьте, что пользователь `olivares` может его прочитать, и перезапустите сервер.

```bash
sudo systemctl restart tetragon
until sudo test -s /srv/tetragon-export/tetragon.log; do sleep 1; done
sudo -u olivares head -n 1 /srv/tetragon-export/tetragon.log && sudo systemctl restart olivares
```

Так проверяются права файла, но не SELinux: `head` работает вне домена сервера.

## 2. Объявление источника

Это путь на хосте с пакетом. Для примеров с Kubernetes и Compose укажите вместо него
`/var/run/olivares/tetragon.log`.

```json
{
  "sources": [{
    "name": "node-kernel-backstop",
    "kind": "ebpf",
    "tenant": "<tenant-id>",
    "config": {
      "events_path": "/srv/tetragon-export/tetragon.log",
      "detect_evasion": "true"
    }
  }]
}
```

| Ключ | По умолчанию | Значение |
|---|---|---|
| `events_path` | `-` (stdin) | поток событий JSON Tetragon — файл, FIFO или stdin |
| `follow` | `true` | продолжать чтение по мере роста потока |
| `detect_evasion` | `false` | opt-in: помечать известный процесс агента, чья кооперативная телеметрия замолкает, пока ядро всё ещё видит его действия |
| `evasion_window` | `5m` | льготный период до того, как пропавшее кооперативное соединение будет помечено |
| `agent_signatures` | `claude,claude-code` | имена исполняемых файлов, классифицируемые детектором как кооперативные агенты |
| `otlp_endpoints` | `127.0.0.1:4317,127.0.0.1:4318` | конечные точки кооперативной телеметрии, чьи соединения детектор коррелирует |

Коннектор потребляет события Tetragon `ProcessKprobe` (файловые операции и
сетевые соединения) и `ProcessExit` (состояние детектора); `ProcessExec`
используется для контекста атрибуции и никогда не эмитируется как ребро.

## 3. Что вы увидите в консоли

Ядерные рёбра присоединяются к карте доступа (Olivares AI Engineer) с атрибуцией к идентичностям времени
выполнения, всегда помеченные `approximate`. Вывод детектора оседает в
**Безопасность** как findings — сессия, которая перестаёт эмитировать, пока ядро всё
ещё видит активность, — это в точности тот случай, ради которого существует этот
источник:

<img class="light:sl-hidden" src="/console/security-dark.png" alt="Безопасность: что ограничивает каждую сессию, действующие остановки и проверки во время работы агентов." />
<img class="dark:sl-hidden" src="/console/security-light.png" alt="Безопасность: что ограничивает каждую сессию, действующие остановки и проверки во время работы агентов." />

## Ограничения

- **Его сквозная глубина атрибуции всё ещё подтверждается.** Кооперативный путь и
  собственный аудит хранилища — это проверенные сигналы высокой точности;
  относитесь к ядерному резерву как к подъёмнику нижней границы, а не как к
  завершённому первичному источнику ([Ограничения](/ru/start/honesty-and-limits/)).
- **Область охвата Tetragon — это его TracingPolicy.** Поставляемые политики
  покрывают доступ к файлам и сетевые соединения; то, что они не трассируют, не
  существует в экспорте.
- **Процесс ≠ агент.** Без привязки идентичности каждое ядерное ребро остаётся
  `approximate` — по замыслу, а не по случайности.

## Связанное

- [Подключение Claude Code](/ru/how-to/connect-claude-code/) — кооперативная
  половина, которую это резервирует.
- SSO/SCIM и источники идентичности (Olivares AI Business) —
  как повышается атрибуция.
- [Укрепление безопасности](/ru/how-to/security-hardening/) — где резерв вписывается
  в оборонительную позу.
