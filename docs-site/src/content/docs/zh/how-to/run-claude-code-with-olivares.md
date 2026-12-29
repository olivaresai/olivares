---
title: "在 Olivares AI 下运行 Claude Code（联合部署）"
description: "在一台 Linux 主机上联合部署 Olivares AI 与 Claude Code 运行时，默认安全，使引擎能够启动、治理并拆除共享同一工作区的 Claude Code 会话——共四种拓扑。"
---

这是 Anthropic 优先这一叙事中的 **Operate（操作）** 那一半：不仅*观察*和*治理* Claude Code，
还要**指挥**它。Olivares AI 启动一个真实的 `claude` 进程，将其 I/O 桥接为受治理的流，将每一次生命周期
转换锚定在审计账本中，并将其拆除——在一个共享工作区之上，从 API/CLI（以及后续的门户）进行，
**无需 SSH**。本页在一台 Linux 主机上以四种拓扑联合部署这两半，默认安全。

关于*协作式观察*路径（OTLP 遥测 → access map），见
[连接 Claude Code](/zh/how-to/connect-claude-code/)；关于*治理*路径（将 PreToolUse 钩子用作 PEP），
见 [govern-claude-code 示例](https://github.com/olivaresai/olivares/tree/main/examples/govern-claude-code)。
本页讲的是**联合部署**：让两个运行时一起跑起来。
运行时已存在后，要在提供商配置文件下启动 Claude、Codex 或 Grok，见
[运行提供商会话](/zh/how-to/operate-provider-sessions/)。

:::note[治理究竟如何抵达会话]
一个会话之所以受治理，是因为**引擎掌握着 `claude` 的 stdin/stdout**——即 `stream-json` 无头传输。
引擎将 `claude` 作为子进程派生（原生 procRunner），并桥接每一帧 NDJSON。这只有在引擎与 `claude`
共享同一执行上下文（同一主机，或同一容器）时才成立。推荐的拓扑正是出于这个原因将二者放在一起；
混合拓扑及其诚实的约束见下文。
:::

## 开始前的两条原则

1. **可选启用（Opt-in）。** Olivares AI 镜像**不携带 `claude`**。在 Docker 中，当你需要时，Olivares AI
   会把智能体工具安装到其数据卷，并通过产品完成登录；原生安装时由下文的安装附加项完成。如果你不运行
   受治理的 Claude Code，就不会安装任何东西。
2. **官方来源，绝不二次分发。** Anthropic 的条款不允许二次分发 `claude` 二进制文件，因此我们
   **从 Anthropic 官方的、经 GPG 签名的来源**在安装时安装它（原生安装时为签名的 apt/dnf/apk 仓库；
   镜像中为用同一把密钥校验的 Anthropic 签名发布），
   做了固定（pin）并禁用了自动更新器。我们不附带任何第三方二进制文件。你也可以
   **自带（BYO）** `claude` 并让引擎指向它。

## 四种拓扑一览

| # | Olivares AI | Claude Code | 引擎如何指挥它 | 状态 |
|---|----------|-------------|----------------------------|--------|
| 1 | Docker | Docker | **同一容器**（标准镜像），procRunner 子进程 | **推荐**（与 2 相同的受治理路径） |
| 2 | 原生 | 原生 | 同一主机（systemd），procRunner 子进程 | **推荐**，已做端到端冒烟测试 |
| 3 | Docker | 原生（主机） | 跨命名空间——按现状无法治理 | 改为同址部署（见下文） |
| 4 | 原生 | 每会话容器（podman 或 Docker） | 通过容器 CLI 的每会话容器 | 主机有 podman 或 Docker 时可用 |

两种**同址（co-located）**拓扑（1、2）是安全的默认选项。拓扑 2（原生）由
[`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh)
做了端到端测试；拓扑 1 复用**同一条**受治理的 procRunner 路径，CI 会运行镜像的智能体运行时检查（`scripts/qualify-container-agent-runtime.sh`）。
拓扑 3 要求治理者与被治理者位于*不同*的命名空间，引擎无法桥接。拓扑 4 用主机自己的容器 CLI 启动会话容器，
因此不需要 Docker API 访问权限。两者都在 [混合拓扑](#混合拓扑3-和-4) 中阐明。

---

## 拓扑 1 — 两者都在 Docker 中（推荐）

标准引擎容器同样运行 `claude`：Olivares AI 把智能体工具安装到其数据卷，并通过产品完成登录。非 root、只读根文件系统——与基础 compose 相同的姿态，没有第二个镜像，也没有 override 文件。

### 启动它

先按 digest 固定引擎并校验它：

```sh
# resolve the latest release, verify its image by digest, and start Compose with that digest
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
export OLIVARES_IMAGE="$img" &&
export OLIVARES_BIND=127.0.0.1 &&
docker compose -f deploy/compose/docker-compose.yml up -d
```

### 安装并登录 Claude Code

在控制台的 **AI 工具** 中，或使用 CLI：

```sh
olivares tool install claude
olivares tool login claude
```

该命令使用 Claude 订阅登录。如果使用按用量计费的 Anthropic Console 账户，请运行 `olivares tool login claude --method console`。在 **AI 工具** 中，**登录** 会询问你要使用哪一种。

该工具位于数据卷中，登录归属于你的组织；会话绝不会使用保存在服务器账户 home 中的登录。

---

## 拓扑 2 — 两者都原生（无 Docker）

引擎与 `claude` 都在主机上；systemd 运行引擎，由引擎指挥 `claude`。工作区位于
`/var/lib/olivares/workspaces`。

### 下载、验证，然后运行

不要把安装脚本通过管道交给 shell。先验证该版本的签名校验和列表，检出其中指明的那个提交，
再从该检出目录运行安装脚本。这样 `install.sh` 及其打包文件都来自该检出，而不是某个分支。
该代码块在带 `set -eu` 的子 shell 中运行：任一步骤失败即停止，校验失败后绝不会运行安装脚本。

```sh
(
set -eu
cd "$(mktemp -d)"
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}"
base="https://github.com/olivaresai/olivares/releases/download/$tag"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
curl -fsSLO "$base/release-commit.txt"
cosign verify-blob \
  --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep ' release-commit.txt$' checksums.txt | sha256sum --check
git clone https://github.com/olivaresai/olivares.git
cd olivares && git checkout --detach "$(cat ../release-commit.txt)"
OLIVARES_TOPOLOGY=native OLIVARES_VERSION="$tag" sh scripts/install-agentops.sh
)
```

它会自动检测原生拓扑，安装**经过验证的**引擎二进制文件（受 cosign 关卡控制的 `install.sh`），
从签名的 apt/dnf/apk 仓库安装 `claude`（带密钥指纹验证——或用 `OLIVARES_CLAUDE_INSTALL=byo` 跳过），
创建无登录权限的 `olivares` 服务用户和工作区目录，并放入经过加固的 systemd override + 环境变量示例。
它**不会**自动启动治理平面——是否运行由你明确决定。

### 安装程序接入了什么（以及为什么）

- `packaging/systemd/olivares.service.d/agentops.conf` —— 一个 drop-in，为被指挥的 `claude`
  提供一个可写的 `HOME` 用于 `~/.claude`（保留在 `/var/lib/olivares` 之下），确保工作区目录存在，
  并重申基础单元的文件系统策略：`ProtectSystem=full`、`ProtectHome=false`、`PrivateTmp=false`
  和 `MemoryDenyWriteExecute=false`（`claude` 运行时会做 JIT 编译，需要 W→X 内存）。主目录和
  `/tmp` 对引擎保持可见，所选文件夹仍可访问；每个会话的 `claude` 及其 stdio MCP 服务器改由
  产品按文件夹施加的 Landlock 隔离约束。基础单元中的所有其他加固指令依然有效。
- `/etc/olivares/agentops.env` —— 会话运行时配置（令牌文件、TTL、可选的网关基础 URL、
  可选的自带 `claude` 路径）。

随后，刻意地：

```sh
sudo nano /etc/olivares/agentops.env     # wire the short-lived inference token (refresher)
sudo systemctl enable --now olivares     # listens on every interface by default
```

:::note[为什么没有单独的 `claude` 服务]
一个长时间运行的 `claude` 守护进程会让它的 stdin/stdout 脱离引擎的掌控——而受治理的传输*正是* stdio。
因此引擎亲自启动并掌握 `claude` 进程；那个"运行时单元"就是引擎自身的服务，由 drop-in 为 Operate
角色而配置。
:::

---

## 启动首个受治理会话

在任一同址拓扑中步骤相同。对 CLI 进行认证，注册共享工作区，启动：

```sh
export OLIVARES_SERVER_URL=https://127.0.0.1:8443
export OLIVARES_TOKEN=<your-api-token>
export OLIVARES_TENANT=<your-tenant-id>

# 1) register the shared workspace (the session's working dir; jailed file API on top)
olivares agent workspace add /var/lib/olivares/workspaces/project-x --name project-x --mode rw --dlp off

# 2) launch a governed session over the stream-json transport
olivares agent session create --transport stream-json \
  --permission-mode acceptEdits --model opus \
  --workspace <workspace-ref> --isolation native

# 3) attach to its live, bridged I/O (lossless replay from a cursor); send input; stop
olivares agent session attach <run-ref>
olivares agent session input  <run-ref> --line '{"type":"user","message":{"role":"user","content":"…"}}'
olivares agent session stop   <run-ref>
```

`--dlp off` 注册文件夹时不做内容分类，Olivares AI Community 不包含该功能。在 Olivares AI Engineer 及更高版本中可以省略此选项，读取的内容会被打上标签。

每一次转换（`created → launched → … → stopped`）都被**锚定在签名的审计账本中**
（`olivares agent session events <run-ref>`）；工作区文件 API
（`olivares agent workspace files|get|put|…`）受 jail 限制并被审计。这一切的可复现性契约是
[`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh)，
它对一个隔离的伪造 `claude` 拉起原生联合部署，并断言会话端到端可被治理。

:::note[`--isolation container` 需要引擎主机上有 podman 或 Docker]
`native` 是默认值。`container` 在主机有 podman 或 Docker 时，把会话运行在它自己的容器中（见
[拓扑 4](#拓扑-4--olivares-ai-原生claude-在每会话容器中)）；两者都没有时，以及对目前没有任何 runner 提供的 `sandbox`，引擎会在创建运行、工作区目录或
凭据之前，以 HTTP 422（`isolation_unsupported`）**拒绝**启动。运行 `olivares doctor` 可以查看引擎找到了哪个
运行时。
:::

:::caution[`bypassPermissions` 应处于治理之后]
以宽松的 `--permission-mode`（`bypassPermissions`、`dontAsk`）无头运行 `claude`，正是你需要治理平面的时刻。
引擎的白名单环境绝不会向智能体泄露 `OLIVARES_*`/`ANTHROPIC_*` 密钥，而 PreToolUse PEP / 预算 / kill-switch
决定会话实际可以做什么。
:::

---

## 混合拓扑（3 和 4）

这两种拓扑将治理者与被治理者跨容器边界拆分开。要清醒地认识其代价。

### 拓扑 3 — Olivares AI 在 Docker 中，Claude 在主机上

**不存在干净的受治理路径**：容器化的引擎无法掌握主机命名空间中某个进程的 stdio，而受治理的传输是 stdio。
要触及主机上的 `claude` 就得共享主机 PID 命名空间并把挂载映射进引擎容器——这是一次范围很大、刻意为之的
去隔离，违背了把引擎封装起来的初衷。**请改为同址部署**：把两者都放进标准镜像（那*就是*拓扑 1），
或都原生运行（拓扑 2）。这是一个真实的限制，是被明说出来而非被掩盖的。

### 拓扑 4 — Olivares AI 原生，Claude 在每会话容器中

每个会话都运行在它自己的全新容器中：根文件系统只读，不保留任何 capability，无法获得任何特权，会话只能看到它的
工作区、工具的账户主目录和工具自身的程序，这些都从主机挂载。引擎用主机的容器 CLI（`podman run` 或
`docker run`）启动它，并像对原生子进程那样桥接它的 stdio。引擎不需要 Docker socket，也不需要额外特权：它以自己的
用户身份运行 CLI，在 podman 下就是 rootless。

```bash
olivares session start . --isolation container
```

**运行时。** 安装了 podman 时，引擎使用 podman，否则使用 Docker；AlmaLinux 和 RHEL 10 自带 podman。
`OLIVARES_SESSION_CONTAINER_RUNTIME` 可以固定为 `podman` 或 `docker`，也可以把容器隔离设为 `off`。要在
Olivares AI Server 上使用 Docker CE，请从 Docker 官方仓库为你的发行版安装它，移除 `podman-docker`（它占用了
`docker` 命令），并设置 `OLIVARES_SESSION_CONTAINER_RUNTIME=docker`。重启引擎；`olivares doctor` 会显示它找到的
运行时。

**软件包安装中的 rootless podman。** 软件包中的服务设置了 `NoNewPrivileges=true`，因此 rootless podman 无法在服务内部
建立自己的用户命名空间。请保留这项设置，它保护服务器；并为 `olivares` 账户启用一次 podman 服务。引擎会找到该服务，
并以同一账户通过它启动容器：

```bash
sudo systemctl --user -M olivares@ enable --now podman.socket
```

该服务未启用时，podman 返回 `cannot set user namespace`，容器会话不会启动。原生会话不受影响。Olivares AI Server
自带已配置好的 podman。

**容器会话从哪里启动。** 容器的第一个进程是引擎自己的程序：它检查挂载进容器的每个文件夹，是否就是引擎检查过的
那个文件夹（同一设备、同一 inode），然后才启动工具。这需要一个运行时，在引擎自己的 Linux 内核上、以引擎的用户
身份运行容器：podman（rootless 或 rootful 均可）或 Docker Engine。无法做这项检查时，引擎会拒绝会话并指出运行时：
虚拟机中的运行时（Docker Desktop、podman machine）、不在 Linux 上运行的引擎，或与引擎用户不同的容器用户
（rootless Docker、带 `userns-remap` 的 Docker）。创建容器时名字指向别处的文件夹，会以 HTTP 409 被拒绝，并记入
审计账本。

**镜像。** `OLIVARES_SESSION_CONTAINER_IMAGE` 指定镜像。默认的 `localhost/olivares-session:latest` 由
`packaging/container/session/Containerfile` 构建：Debian 13 上的 shell、`git`、`ssh`、`curl`、`jq` 和 `rg`，不含
工具本身及其设置，这些由主机挂载。软件包会安装这份配方；请从软件包或源码检出构建一次镜像（`docker build`
接受相同的参数）。从软件包构建：

```bash
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

**如果您在安装 Olivares AI 之后才安装 podman，** 请在构建前重启一次 `olivares` 账号的用户管理器。否则构建会在第一个 `RUN` 步骤停止，podman 会给出警告 `couldn't determine address of session bus`。会话在该管理器下运行，因此请在没有会话运行时执行。重启服务器效果相同。

```bash
sudo systemctl restart "user@$(id -u olivares).service"
```

从源码检出构建：

```bash
podman build -f packaging/container/session/Containerfile -t localhost/olivares-session:latest packaging/container/session
```

镜像存储属于某个用户：请以运行引擎的用户身份构建，并以该用户身份运行 `olivares doctor` 来检查。镜像缺失时，
`olivares doctor` 会说明，会话启动就绪状态会报告 `container_image_missing`，容器启动会在任何东西开始之前以
HTTP 422 被拒绝。要让自己的镜像被检查，请用 `localhost/` 前缀命名；以其他方式命名的镜像由运行时在首次使用时拉取，
不会被检查。你自己的镜像必须与被挂载进来的主机工具程序兼容，并包含工具会调用的东西：一个 shell 和 `git`。

**Rootless 与标签。** 当引擎以非 root 用户运行时，podman 以 rootless 方式运行，服务器的服务用户就是这样运行它的。
以 root 运行的引擎得到 rootful 容器，就像它得到 root 会话一样。在强制执行 SELinux 的主机上，会话的挂载带有 `z`
标签，它会永久更改文件夹和账户主目录的标签，较大的文件夹需要一些时间重新打标签。

**治理与网络。** 用 hook 治理工具调用的服务器（默认）把 hook 保留在容器中。hook 程序和这次运行的设置以只读方式
挂载，主机的 Claude Code managed settings 挂载到容器读取它们的位置（`/etc/claude-code`），在镜像中无法运行的
hook（其他架构、没有 `/bin/sh`）会阻止该工具调用，而不是放行。hook 通过引擎的回环地址调用引擎。绑定到提供商页面
中某个提供商的会话（包括本地 Ollama 端点），通过引擎侧的代理访问该提供商；代理保管组织的密钥，只把它加到发往
绑定端点的请求上；回环中继承载提供商请求和 hook 请求。如果无法建立它们，会话不会启动。无论是否绑定，容器都保持
其运行时的自有网络，在 SELinux 主机上也是如此：会话中的程序可以不经过该代理，直接连接你的组织网络和互联网，但
绝不能连接这台服务器的回环地址。请在服务器防火墙中限制它的其他目的地，包括所用云的元数据地址；如果服务器也把
某个地址用作 DNS 解析器，请保持该地址的 53 端口开放。

**镜像要求。** 单个程序文件的工具可以工作；需要旁边有自己目录的工具，或需要 Node 这类运行时的工具，需要包含它们
的镜像。镜像需要 `/bin/sh`、`git` 以及工具会调用的东西。被分配的 skill 和 git worktree 需要原生隔离。同址部署，
即标准镜像，仍然是默认选项。

---

## 安全姿态（所有拓扑）

- **公开端口。** Docker Compose 默认在主机的所有接口 (`0.0.0.0`) 上公开 HTTPS 和 gRPC。
  按上面的命令设置 `OLIVARES_BIND=127.0.0.1`，可将访问限制为本机。引擎在容器内监听
  `0.0.0.0`；主机端口映射控制公开范围。原生/systemd 监听器也默认使用所有接口；
  请配置其监听地址以限制访问。
- **非 root，最小权限。** uid/gid 65532、只读根文件系统、`cap_drop: ALL`、`no-new-privileges`（Docker）/
  内核与命名空间的 `Protect*`/`Restrict*` 指令；主目录和 `/tmp` 保持可见，允许 W^X，每个会话由
  Landlock 限制在自己的文件夹内（systemd）。
- **最小数据、白名单环境。** 子进程 `claude` 仅继承一个明确的白名单（PATH、HOME、locale……）外加内存中的
  推理令牌——**没有** `OLIVARES_*` 签名密钥，**没有**可能遮蔽所铸造凭据的环境态 `ANTHROPIC_*`/`CLAUDE_CODE_*`。
- **经过验证的供应链。** 引擎经 cosign 签名（验证它 / 按摘要固定）；`claude` 从 Anthropic 的签名仓库安装，
  密钥指纹被固定。安装程序**拒绝运行未经验证的引擎**，且没有绕过校验的开关。
- **锚定的审计。** 每一次生命周期转换和每一次工作区变更都通过 `PayloadHash` 被封存在哈希链式（hash-chained）、
  签名的账本中——文件的字节与帧的内容从不被持久化。

## 另见

- [连接 Claude Code](/zh/how-to/connect-claude-code/) — 协作式观察路径。
- [安全与加固](/zh/how-to/security-hardening/) — 引擎的基线姿态。
- [验证一次发布](/zh/how-to/verify-a-release/) — cosign / SBOM / SLSA 验证。
- [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification) — 安装矩阵。
