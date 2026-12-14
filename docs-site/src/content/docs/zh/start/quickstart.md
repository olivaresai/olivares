---
title: 快速上手
description: >-
  安装 Olivares AI Community，从另一台机器打开控制台，创建第一个管理员，
  添加提供商，在文件夹中工作，并检查签名记录。
---

本页带你走完 Olivares AI Community 的第一个小时。每一步只用到免费版本包含的功能。
需要 Olivares AI Engineer 的步骤放在末尾的[单独一节](#olivares-ai-engineer-的访问图)。

本页是在一台服务器上的学习路径。完整的安装选项见[自托管](/zh/how-to/self-hosting/)，
Docker Compose 路径的详细说明见[你的第一个小时](/zh/how-to/first-hour/)。

:::note[运行会话需要 Linux 主机或 Docker Desktop]
会话（步骤 5 和 6）需要 Linux 主机提供操作系统级隔离。原生 macOS 服务器会拒绝启动会话：它返回 HTTP 502 和 `this server cannot confine sessions`。在 Mac（或 Windows）上，请跳过下方的原生安装，改为在 Docker Desktop 中运行服务器——参见 [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop)。
:::

## 1. 安装

在 Linux 服务器上，请通过已签名的软件包仓库（`https://packages.olivares.ai`，OpenPGP 指纹
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）安装。

**AlmaLinux 10（dnf）：**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 与 13、Ubuntu 24.04 与 26.04（apt）：**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行。

通过软件包安装后，以 root 身份在服务器终端生成一次性设置令牌：
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`（参见
[从软件包安装](/zh/how-to/install-from-packages/)）。软件包已经启动了服务器（`systemctl status olivares`）：请使用此服务器的名称或地址直接进入步骤 2。

如果要在 Linux 上单个终端中免 root 试用（在 macOS 上请改用上方的 Docker Desktop），请下载安装脚本，先阅读，再运行。在 Alpine 上，请先以 root 身份运行 `apk add curl`。

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

安装程序将 `olivares` 放在 `~/.local/bin`，若能写入 `/usr/local/bin` 则放在那里。如果 `~/.local/bin` 不在 `PATH` 中（例如 Debian、Arch 和 Alpine），请在第二个终端中也运行 `export` 这一行。在内核通过 AppArmor 限制非特权用户命名空间的主机上（Ubuntu 24.04 和 26.04 主机的默认配置），安装程序不会安装任何内容并说明原因：请改用 [APT 仓库](/zh/how-to/install-from-packages/)安装。

运行安装脚本后，启动服务器并让它保持运行。在第二个终端中运行后面各步骤的命令：

```bash
olivares quickstart
```

`olivares quickstart` 使用安全的默认值启动服务器：TLS 使用服务器自己生成的证书，没有默认
凭据，存储为 SQLite。它监听所有网络接口，控制台使用 8443 端口，gRPC 使用 8444 端口。
它会打印控制台地址和一个一次性设置令牌。

如果只想在本机访问控制台，请加上回环地址：

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

其他安装方式见 [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md)。
发布版本的第一小时检查在 Docker Compose 路径上运行。

## 2. 从另一台机器打开控制台

在同一网络的第二台机器上，用浏览器打开 `https://<host>:8443`。`<host>` 是
`olivares quickstart` 作为 `Console (LAN)` 打印的名称或地址，或者在通过软件包安装后，为此服务器的名称或地址。

浏览器会对证书发出警告，因为证书是服务器自己生成的。若要一次性信任它，请下载服务器自己的
证书颁发机构，并把它添加到浏览器或系统中：

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

下载不需要登录。它经过一条你还不信任的通道，所以在添加之前，请先确认你打开的是自己的服务器。

每个使用控制台的人都在自己的电脑上信任服务器一次，无需命令行：页面 `https://<host>:8443/trust`
提供同一个文件，以及适用于 Windows、macOS、Linux、Firefox、Android 和 iPhone 的步骤。如果你的公司
有自己的证书，IT 会在 **设置**、**服务器地址**、**证书** 中上传它，任何人都不需要安装任何东西。参见
[在你的网络中安装](/zh/how-to/install-on-your-network/)。

## 3. 创建第一个管理员

在控制台中，输入步骤 1 的一次性令牌、你的邮箱和密码。控制台会为你登录并打开 **会话**。
请妥善保管令牌和密码。

本地用户免费，没有数量限制。准备好后，可以在控制台邀请更多人。

## 4. 添加提供商

打开 **AI 工具**（`/agent-tools`）。每个官方工具都会显示是否已安装以及是否已登录。安装你需要的
工具，并完成它自己的登录。

若要改用 API 密钥或本地模型，请打开 **工具**，选择 **提供商**，然后按 **添加 API 密钥**。
参见[添加提供商](/zh/how-to/add-a-provider/)。

## 5. 在文件夹上启动会话

1. 打开 **会话**，选择 **新建会话**。
2. 选择一个就绪的工具和服务器上的一个文件夹。
3. 按 **启动**，在对话中发送你的第一条消息。

在 Linux 上，会话在操作系统的隔离之内运行。每个人的会话和账户都归其本人所有，管理员也一样。

## 6. 使用终端、diff 和 Git

每个会话在其文件夹中都有一个真正的终端。在会话中选择 **打开终端**。**新建终端** 会再打开一个。

**变更** 标签页以 diff 形式显示会话在文件夹中改了什么。**文件** 标签页可以浏览、查看、上传和
下载会话的文件。**Git** 部分可以暂存、提交和切换分支。推送或拉取请求会对整次发布请求一次批准。

终端中的 Git 只在配置无法运行程序或把凭据发往别处的仓库中运行，或在你已按当前状态接受的仓库中运行；其他仓库会被拒绝，并给出接受它的命令 `olivares git trust <path>`，或终端菜单中的 **接受 Git 仓库…**。接受后配置一旦更改，接受即失效，代理永远不能接受。参见[个人终端中的 Git](/zh/reference/session-runtime-api/)。

## 7. 检查签名记录

Olivares AI 会写下一份已运行内容的签名记录。在控制台中打开 **审计账本** 即可阅读。要检查记录
是否完好，请在命令行中验证。

命令行需要 `curl`、`python3` 以及你在步骤 2 中保存的 `olivares-ca.crt` 文件。先从服务器读取你的
租户 ID。输入你自己的邮箱，然后在提示处输入密码。这些命令在 bash 和 zsh 中都能运行：

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

然后，在服务器上，以运行它的用户身份：

```bash
olivares audit verify --tenant "$TENANT"
```

两条审计命令都会读取 `olivares quickstart` 使用的数据目录。通过打包的 systemd 单元启动的服务器
把数据保存在 `/var/lib/olivares`，只有 `olivares` 用户能读取：请以该用户身份运行，并加上
`--data-dir /var/lib/olivares`，例如
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`。

报告是 JSON。`chain` 和 `event_sigs` 覆盖每一个事件。当有已签名的检查点覆盖整条链时，`status`
为 `ok`，`latest_attested_at` 说明该检查点的签名时间。服务器在初始设置完成时、每次启动时以及按计划
签署检查点，所以新服务器已经显示 `ok`。`unattested` 表示还没有已签名的检查点，这不是篡改。最新检查点
之后写入的条目由下一个检查点覆盖。要现在就覆盖它们，写一个检查点，再验证一次。加上 `--strict` 后，
只有 status 为 `ok` 时命令才以状态码 0 退出：

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer 的访问图

访问图需要 Olivares AI Engineer。上面的步骤都没有用到它。

Olivares AI Community 服务器会拒绝所有访问图请求，包括读取。它返回 `403`，错误码为
`edition_required`，并指明 Olivares AI Engineer。

在持有 Olivares AI Engineer 许可证的服务器上（[安装许可证](/zh/how-to/install-a-license/)），
全新服务器的访问图是关闭的。管理员在 **设置 > 模块** 中打开 **访问图**，然后选择 **应用**。
更改立即生效，运行中的会话不会停止。接着，两个请求读取图及其 Permitted-vs-Observed 漂移：

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

在 Olivares AI Community 服务器上，和本检查一样，这两个请求会打印 `403`。

`$BASE`、`$TOKEN` 和 `$TENANT` 就是步骤 7 中的那几个。图的完整程度取决于你接入的数据源：参见
[接入数据源](/zh/how-to/connect-a-source/)和访问图参考 (Olivares AI Engineer)。
本页的检查证明的是 Olivares AI Community 上的拒绝，它不衡量 Olivares AI Engineer 服务器的响应。

`/v1/m/accessmap/*` 路由不属于包含 {{core-paths}} 条路径的稳定核心契约。它们作为单独的 beta
文档发布，即[模块路由参考](/reference/api-beta/)。

## 自己检查本页

本页的命令就是测试。在仓库的检出目录中，`scripts/check-docs-commands.py` 会读取本页和两个教程的
每个 `bash` 块，并在由源码树构建的二进制的全新安装上，按顺序原样运行这些字符。不能运行的块会在
页面源码中标明原因。创建第一个管理员的浏览器步骤，由检查用设置请求代替完成；它不启动任何会话，
所以步骤 4 到 6 不在检查范围内。第二个测试 `TestFirstHourPagesMatchThePlacement`，会把这些页面的
版本标记和 API 命令块与服务器的版本归属核对，并把点名的付费版本与其段落的标记核对。

```bash
task smoke:quickstart
```

## 下一步

- [你的第一个小时](/zh/how-to/first-hour/)：Docker Compose 安装，一步一步来。
- [单节点（systemd）](/zh/tutorials/getting-started/single-node/)：一台 Linux 机器上的服务。
- [备份与恢复](/zh/how-to/backup-and-restore/)：备份服务器，并在第二台机器上恢复它。
- [安全加固](/zh/how-to/security-hardening/)：安全的默认值，以及验证发布版本。
- [局限](/zh/start/honesty-and-limits/)：今天能运行什么，不能运行什么。
