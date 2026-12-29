<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. 모든 AI 도구, 하나의 서버, 어떤 브라우저에서나. 콘솔의 개요 화면에 승인이 필요한 요청, Claude Code, Antigravity, OpenCode, Kimi Code, Codex와 로컬 모델에서 작업 중인 세션 6개, 준비된 도구, 검증된 서명 기록이 보입니다.">
</picture></a><br><sub>예시 데이터로 그린 그림입니다.</sub>

**나만의 AI 서버.** Linux에 한 번 설치하면 모두가 브라우저에서 공식 AI 도구와 로컬 모델로 작업합니다. 한 사람, 한 팀, 회사 전체까지.

[**설치**](#설치) · [첫 세션](#첫-세션) · [제공 기능](#제공-기능) · [에디션](#에디션) · [라이브 데모](https://demo.olivares.ai) · [문서](https://docs.olivares.ai/)

[![최신 릴리스](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · **한국어** · [Português](./README.pt.md)

</div>

## 설치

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

**Linux 서버에서는 명령 하나면 됩니다.** 시스템을 확인하고, 서명된 패키지를 설치하고, 서비스를 시작합니다.

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

패키지는 AlmaLinux, Rocky Linux, RHEL 10, Fedora 44와 45, Debian 12와 13, Ubuntu 24.04와 26.04, openSUSE Leap 16에서 테스트했습니다. 명령은 `bash`, `sh`, `zsh`용입니다. `fish`에서는 먼저 `bash`를 실행하세요.

그런 다음 아무 컴퓨터에서나 `https://<server>:8443`을 열고 [첫 세션](#첫-세션)을 따라 하세요. 시스템의 패키지 관리자나 다른 플랫폼을 쓰려면 해당 항목을 펼치세요.

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL, Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44, Fedora 45. SELinux 정책이 포함되어 있습니다.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian과 Ubuntu</b></summary>

Debian 12와 13, Ubuntu 24.04와 26.04. AppArmor 프로필이 포함되어 있습니다.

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

root로 실행합니다.

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

Docker Engine이 있는 모든 호스트에서 사용할 수 있습니다. 최신 릴리스를 받고, 이미지에서 세션의 보안 프로필을 읽고, 서버를 시작합니다.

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

설정 토큰은 컨테이너 로그에 있습니다.

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

같은 이미지가 `ghcr.io/olivaresai/olivares:$tag`에도 있으며 amd64와 arm64를 지원합니다. Git에 보관할 수 있는 파일, PostgreSQL, 백업이 필요하면 [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose)를 사용하세요.

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

관리자 권한 PowerShell에서 실행합니다. 전용 WSL 2 환경에 Linux 빌드를 설치하고, Windows와 함께 시작하며, 콘솔을 엽니다.

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

[최신 릴리스](https://github.com/olivaresai/olivares/releases/latest)에는 설치 프로그램 `OlivaresAI-Setup-<version>-x64.exe`도 있습니다. Windows 11 22H2 이상: [전체 단계](https://docs.olivares.ai/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

Homebrew로 명령줄과 콘솔을 설치합니다.

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Mac에서 세션을 실행하려면 [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop)을 사용하세요.

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2, OVA</b></summary>

운영체제와 Olivares AI가 하나의 이미지에 들어 있어 빈 머신에 바로 설치할 수 있습니다. 첫 부팅 후 바로 사용할 수 있습니다. [Server 최신 릴리스](https://github.com/olivaresai/olivares-server/releases/latest)에서 내려받으세요.

| 설치 위치 | 이미지 |
|---|---|
| 물리 서버 또는 모든 가상 머신 | `olivares-appliance-server-amd64.iso` |
| 위와 같음, GNOME 데스크톱 포함 | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM, libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware와 VirtualBox | `olivares-appliance-server-amd64.ova` |

vCPU 2개(x86-64-v3), 메모리 4 GB, 디스크 12 GB부터: [Proxmox와 vSphere 단계별 안내](https://docs.olivares.ai/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

패키지로 설치하면 새 릴리스가 시스템 업데이트와 함께 도착합니다. 저장소 키의 지문은 `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`입니다.

명령이 함께 있는 다른 방법: [Arch Linux, 내려받은 `.rpm`, `.deb`, `.apk`, 바이너리 단독, 소스 빌드](../INSTALL-OTHER-WAYS.md). 내려받은 파일 확인: [릴리스 검증](../../INSTALL.md#verifying-a-release).

## 첫 세션

1. 서버에서 **설정 토큰을 표시**합니다.

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. 컴퓨터나 휴대폰의 브라우저에서 **`https://<server>:8443`을 엽니다**. 서버는 자체 인증서에 직접 서명합니다. `https://<server>:8443/trust`에서 한 번만 신뢰하면 됩니다.

   <details>
   <summary>방화벽이 켜져 있으면 포트를 여세요</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. 토큰으로 **관리자를 만듭니다**.
4. **AI 도구**에서 도구를 설치하고 로그인합니다. API 키나 로컬 모델은 **프로바이더**에서 추가합니다.
5. **세션**에서 폴더를 고르고 시작합니다.

화면별 안내: [첫 한 시간](https://docs.olivares.ai/how-to/first-hour/).

## 제공 기능

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="콘솔의 Claude Code 세션: 승인을 기다리는 push가 있는 대화, 메인 에이전트와 하위 에이전트 3개, Go 파일의 diff와 Commit, Create PR 버튼, go test와 git diff를 실행하는 터미널 2개.">
</picture><br><sub>하나의 세션: 대화, 하위 에이전트, diff, 풀 리퀘스트, 터미널. 예시 데이터로 그린 그림입니다.</sub>
</p>

- **모든 공식 도구를 나란히.** 각 도구는 수정 없이 설치되며, 각자 자신의 계정을 사용합니다. GLM Agent는 커뮤니티 프로젝트이며 Z.ai 제품이 아닙니다.
- **내 키, 내 모델.** API 키는 서버에 남고 세션마다 고유한 토큰을 받습니다. 로컬 모델은 Ollama, vLLM, llama.cpp, LM Studio로 실행합니다.
- **계속되는 작업.** 노트북을 닫아도 세션은 서버에서 계속됩니다. 휴대폰에서 이어서 하세요.
- **터미널, 파일, Git.** 여러 터미널, 모든 변경의 diff, 풀 리퀘스트까지 이어지는 Git.
- **Linux가 격리하는 세션.** 세션마다 namespaces, seccomp, Landlock이 감쌉니다. 각자의 세션과 계정은 본인 것입니다.
- **결정은 내가 합니다.** 중요한 작업은 브라우저에서 승인하고, 스위치 하나로 모든 세션을 멈추고, `olivares audit verify`로 서명 기록을 확인하세요.
- **인원 제한 없음.** 모든 에디션에서 같습니다.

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

각 도구가 세션에서 할 수 있는 일: [지원 도구](https://docs.olivares.ai/reference/supported-tools/).

## 에디션

가격은 서버 단위이며 인원 제한이 없습니다. 각 에디션은 이전 에디션을 모두 포함하고, 라이선스를 넣으면 지금 쓰는 서버에서 바로 켜집니다.

| | 대상 | 추가 기능 |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>무료,&nbsp;AGPL-3.0 | 한 사람, 가족, 첫 팀 | 세션, 채팅, 직접 연결한 프로바이더, 터미널, 파일, Git, 승인, 서명된 기록 |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>월&nbsp;US$19 | 고급 사용자 또는 작은 팀 | 한 화면에서 보는 여러 세션, 접근 지도, 규칙, 스킬, 지식, 메모리, MCP 서버, 사용량과 한도, 공유 프로바이더, 사람별 폴더 권한, 에이전트는 쓰지만 아무도 읽지 못하는 시크릿 |
| **Olivares&nbsp;AI&nbsp;Business**<br>월&nbsp;US$99 | 회사 | 회사 디렉터리 로그인(LDAP, SAML, OIDC, SCIM), 그룹과 부서, 서버, 데이터베이스, API 연결, 코딩하지 않는 사람을 위한 포털, 사람별·부서별 비용, 감사 증빙 |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>계약 | 여러 조직 또는 인터넷이 없는 곳 | 하나의 배포에서 여러 조직 운영, 네트워크와 분리된 설치 |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: Claude Code, Antigravity, Kimi Code, Codex, OpenCode, Grok Build의 세션 6개가 한 화면에서 작업하며 테스트, diff, 승인을 기다리는 push, 로컬 모델이 보입니다. 아래에는 작업 항목, 에이전트 간 인계, 각 세션이 읽고 쓰고 호출한 것의 지도가 있습니다.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: 엔지니어링, 재무, 운영, 법무가 서버 하나를 쓰고 사람은 회사 디렉터리에서 옵니다. 배포는 두 번째 승인을 기다리고, 재무는 터미널 없이 송장과 주문을 대조하며, 서명된 이벤트가 에이전트를 시작하고, 워크플로가 계약을 비교합니다. 서버는 GitHub, SSH 서버, PostgreSQL, HTTP API, MCP 서버의 키를 보관하고 서명 기록을 남깁니다.">
</picture>
</p>

### Olivares AI Server

시스템, 엔진, 도구가 하나의 이미지에 들어 있어 빈 머신에 바로 설치할 수 있습니다. [설치하기](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Olivares AI Server의 구성: 사람, 프로그램, SSH, 관리자가 firewalld가 연 포트로 들어옵니다. 엔진에는 로그인, 역할, 승인, 긴급 정지, 저장된 키, 세션별 프록시, 서명 기록, 인증서가 있습니다. 각 도구는 namespaces, seccomp, Landlock 안에서 실행되며, 바탕은 SELinux, firewalld, Cockpit을 갖춘 AlmaLinux 10입니다.">
</picture>
</p>

[에디션 비교](https://olivares.ai/pricing) · [라이선스 켜기](https://docs.olivares.ai/how-to/install-a-license/) · [데모 사용해 보기](https://demo.olivares.ai)

## 문서

[빠른 시작](https://docs.olivares.ai/start/quickstart/) · [첫 한 시간](https://docs.olivares.ai/how-to/first-hour/) · [내 네트워크에서](https://docs.olivares.ai/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/how-to/docker-deployment/) · [백업과 복원](https://docs.olivares.ai/how-to/backup-and-restore/) · [업그레이드](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [보안 강화](https://docs.olivares.ai/how-to/security-hardening/) · [보안 모델](https://docs.olivares.ai/explanation/security/security-model/) · [아키텍처](../ARCHITECTURE.md) · [로드맵](../ROADMAP.md) · [변경 기록](../../CHANGELOG.md)

Olivares AI Community는 라이선스 키가 필요 없고, 원격 측정 데이터를 보내지 않으며, 저희에게 연결하지 않습니다.

## 커뮤니티

- 질문이 있거나 설치가 막혔을 때: [Discussions](https://github.com/olivaresai/olivares/discussions).
- 버그: [이슈 열기](https://github.com/olivaresai/olivares/issues/new/choose). 취약점: [`SECURITY.md`](../../SECURITY.md)에 따라 비공개로 알려 주세요.
- 변경 제안: [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md)에 준비 방법과 서명 방법이 있습니다.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>모든 AI 도구, 하나의 서버, 어떤 브라우저에서나.</strong><br>
서버와 콘솔: AGPL-3.0. SDK, 커넥터, 클라이언트: Apache-2.0. <a href="../../LICENSING.md">라이선스</a> · <a href="../../DISCLAIMER.md">면책 조항</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
