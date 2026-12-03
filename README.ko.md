<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: 모든 AI 도구. 하나의 서버. 어떤 브라우저에서나." width="720">
</picture></a>

### 모든 AI 도구. 하나의 서버. 어떤 브라우저에서나.

공식 AI 코딩 에이전트와 로컬 모델을 직접 소유한 Linux 서버에서 실행하세요. 개발자 한 명부터 엔지니어링 팀, 모든 부서까지 쓸 수 있으며, 누구의 데스크톱에도 아무것도 설치하지 않습니다.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: 모든 AI 도구, 하나의 서버, 어떤 브라우저에서나. Olivares AI 콘솔의 Claude Code 세션과 Antigravity, OpenCode, Kimi Code, Codex, Ollama 탭이 자체 네트워크의 서버에서 실행되는 모습" width="840">
</picture></a>

**언어:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · **한국어** · [Português](./README.pt.md)

[왜 Olivares AI인가](#왜-olivares-ai인가) · [제공 기능](#olivares-ai-community가-제공하는-것) · [도구](#olivares-ai가-실행하는-도구) · [아키텍처](#아키텍처) · [에디션](#에디션) · [설치](#linux에-설치) · [첫 한 시간](#첫-한-시간) · [문서](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## 왜 Olivares AI인가

대부분의 팀은 AI 도구를 노트북 한 대씩 도입합니다. 머신마다 다른 CLI, dotfile에 복사해 둔 API 키, 노트북 덮개를 닫으면 끊기는 세션, 그리고 IT나 비기술 부서가 안전하게 참여할 방법이 없는 상태입니다.

Olivares AI는 조직의 AI 서버입니다. IT 담당자가 네트워크의 한 머신에 한 번 설치하고 거기서 관리합니다. 나머지 사람들은 어떤 브라우저에서든 `https://<host>:8443`을 열며, 각자의 데스크톱에는 아무것도 설치하지 않습니다. 한 사람, 열 명의 팀, 수백 명의 회사까지 모두 지원합니다.

공식 AI 도구를 각 벤더가 배포한 그대로 실행하며, 가장 먼저 Claude Code를 실행합니다. 도구를 다시 구현하지 않습니다. Olivares AI는 각 도구를 시작하고, 사람·폴더·계정·로컬 모델에 연결하고, 도구에 필요한 시크릿을 보관하고, Linux 커널로 도구를 격리하고, 실행된 내용을 서명된 원장에 기록합니다.

| 원칙 | 실제로 의미하는 것 |
|---|---|
| **수정하지 않은 공식 도구** | 각 벤더의 자체 프로그램을 배포된 그대로, 직접 운영하는 로컬 모델 런타임과 나란히 실행합니다. |
| **서버에서 실행되는 세션** | 작업은 저장소, GPU, 호스트, 데이터베이스가 있는 곳에서 실행됩니다. 노트북을 닫아도 세션은 계속 실행되며, 어떤 브라우저에서든 다시 열 수 있습니다. |
| **커널이 지키는 프라이버시** | 각 사람의 세션, 대화 기록, 계정은 관리자를 포함해 본인의 것이며, 각 세션은 Linux에서 격리되어 실행됩니다. |
| **에이전트는 쓰지만 아무도 읽지 못하는 키** | 저장된 프로바이더 키는 서버에 남습니다. 각 세션은 키가 아니라 세션 전용 토큰을 받습니다. |
| **모든 에디션에서 인원 무제한** | 한 사람이든 회사 전체든 Olivares AI Community(AGPL-3.0)로 무료로 시작하세요. 어떤 에디션도 사용자 수를 세지 않습니다. |

이 저장소는 **Olivares AI Community**입니다. 오픈 소스 서버, 엔진, 내장 웹 콘솔로 이루어져 있습니다. 공식 AI 도구를 자체 서버에서 실행하고 브라우저에서 함께 작업하세요. 세션, 채팅, 직접 선택한 프로바이더, 터미널, 파일, 변경 사항, Git을 지원합니다.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Larkspur Freight 조직의 Olivares AI Community 콘솔 개요 화면: 오늘의 세션과 승인, 내 응답이 필요한 요청, 공식 AI 도구 전반에서 작업 중인 세션">
</picture>
<br><sub><b>개요</b>: 규칙에 맞춰 정리된, 내 응답이 필요한 항목, 그리고 도구·모델·비용과 함께 보이는 작업 중인 모든 세션.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Olivares AI Community 콘솔의 Claude Code 세션: 대화, 세션이 checkout 컴포넌트에 한 수정의 diff, 그리고 변경한 파일이 표시된 변경 패널">
</picture>
<br><sub><b>세션</b>: 대화, 각 수정의 diff, 그리고 세션이 변경한 파일. Git과 풀 리퀘스트로 바로 넘길 수 있습니다.</sub>
</div>

## Olivares AI Community가 제공하는 것

- **세션, 채팅, 서브에이전트.** 브라우저에서 공식 도구의 세션을 시작하고, 확인하고, 방향을 잡고, 중지하고, 재개하며, 모든 도구 호출과 서브에이전트를 실행되는 그대로 따라갑니다. 이 빌드가 실행하는 도구는 [도구](#olivares-ai가-실행하는-도구)에 나와 있습니다.
- **직접 선택한 프로바이더와 로컬 모델.** 벤더 로그인, API 키, 엔드포인트, 로컬 모델(Ollama, vLLM, llama.cpp)을 쓸 수 있습니다. 저장된 키는 서버에 그대로 남고, 도구는 해당 세션용 토큰만 받으며 키는 받지 않습니다.
- 각 세션에 **실제 터미널**이 있습니다. 에이전트와 같은 Linux 호스트에서 실행되며, 여러 터미널, 탭, 분할 보기를 지원합니다.
- **파일, 변경 사항, Git.** 파일을 탐색하고 업로드하고 다운로드하며, 세션이 바꾼 내용을 diff로 읽고, Git으로 풀 리퀘스트까지 진행합니다.
- **로컬 사용자, 백업, 업데이트.** 인원 제한이 없습니다. 모든 설치는 매일 스스로 백업하고 매주 복원을 테스트합니다.
- **운영 체제가 격리하는 세션.** Linux에서는 각 세션이 격리된 상태로 실행되고, 각 사람의 세션, 대화 기록, 계정은 관리자를 포함해 본인의 것입니다. 격리는 도구와 연결 방식에 따라 다릅니다. [지원 도구](https://docs.olivares.ai/reference/supported-tools/#confinement-depends-on-the-connection) (영어)를 참고하세요. 네트워크는 조직의 것입니다. 세션이 어떤 주소에 닿는지는 Olivares AI가 아니라 조직의 라우터, 방화벽, DNS, Linux가 결정합니다([도구별 네트워크 대상](https://docs.olivares.ai/reference/network-destinations/), 영어).
- **직접 하는 승인, 긴급 중지, 서명된 기록.** 에이전트가 요청하는 확인과 질문에 직접 답하고, 스위치 하나로 모든 세션을 멈추며, 실행된 내용을 해시 체인으로 잇고 Ed25519로 서명한 기록은 `olivares audit verify`로 검증할 수 있습니다.
- **Deny-closed 검사.** Olivares AI에는 동작을 실행하기 전에 검사하는 4개의 deny-closed 시행 지점이 있습니다. Olivares AI Community에는 그중 두 곳이 들어 있습니다: Claude Code 훅과 MCP 도구 호출 게이트. 모델 프록시는 Olivares AI Engineer에, 에이전트 간 위임은 Olivares AI Business에 포함됩니다.

## Olivares AI가 실행하는 도구

Olivares AI는 수정하지 않은 각 도구, 즉 벤더 자신의 프로그램과 사용자가 고른 모델을 하나의 작업 공간과 하나의 규칙 아래에서 실행합니다.

| 종류 | 이 빌드에 포함된 것 | 연결 방식 |
|---|---|---|
| **공식 AI 도구** | 가장 먼저 **Claude Code**, 그리고 **Codex**, **Antigravity**(Google의 도구), **Grok Build**, **OpenCode**, **Cursor CLI** | 벤더 자체 로그인, API 키, 또는 Olivares AI에 추가한 프로바이더. |
| **ACP Registry에서 설치** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent**, **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code, GLM Agent는 Olivares AI에 추가한 프로바이더로도 실행되고, GitHub Copilot은 기기 코드로 Olivares AI를 통해 로그인합니다. Muse Code는 프로필 홈에 이미 있는 로그인으로 실행되며, Olivares AI를 통한 Muse Code 로그인은 이 빌드에 아직 없습니다. |
| **프로바이더와 로컬 모델** | Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi, Z.ai 키; OpenAI 호환 엔드포인트; **Ollama**, **vLLM**, **llama.cpp** | 서버에 한 번 추가하면 클라우드 계정과 자체 GPU의 모델이 하나의 선택기에 나란히 표시됩니다. |

모든 세션은 운영 체제로 격리되어 실행되며, 격리가 어디까지 미치는지는 도구와 로그인 또는 연결 방식에 따라 다릅니다. 각 도구가 세션에서 할 수 있는 일과 로그인 방식별 격리 범위: [지원 도구](https://docs.olivares.ai/reference/supported-tools/).

## 아키텍처

Olivares AI는 웹 콘솔이 내장된 Linux용 자체 호스팅 Go 바이너리 하나입니다. REST API, 핵심 기능만 담은 gRPC 하위 집합, CLI, Terraform 프로바이더 뒤에 **33개 모듈**과 **136개 통합**이 있습니다. 데이터는 기본적으로 SQLite에 저장하며, 행 수준 보안(row-level security)을 강제한 PostgreSQL에 저장할 수도 있습니다.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Olivares AI 아키텍처: 공식 AI 도구, 로컬 모델, MCP 서버, 스킬과 메모리, 136개 통합이 하나의 자체 호스팅 Linux 서버에 연결됩니다. 서버 안에는 웹 콘솔이 내장된 Go 바이너리 하나, 격리된 33개 모듈, 4개의 deny-closed 시행 지점에서 적용되는 정책, SQLite 또는 PostgreSQL 위의 서명된 감사 원장이 있습니다. 서버는 웹 콘솔, REST 및 gRPC API, 호스트 터미널과 Git, CLI를 제공합니다">
</picture>
</div>

전체 구성, 신뢰 경계, 패키지 맵: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## 에디션

어떤 에디션도 사용자 수를 제한하지 않습니다. 라이선스는 한 번에 서버 한 대에서만 활성화됩니다.

| 에디션 | 가격 | 내용 |
|---|---|---|
| **Olivares AI Community** | 무료, AGPL-3.0 | 공식 AI 도구를 자체 서버에서 실행하고 브라우저에서 사용합니다. 위에 나열한 모든 기능입니다. |
| **Olivares AI Engineer** | 월 US$19 또는 연 US$190 | Olivares AI Community의 모든 기능에, 숙련된 사용자나 소규모 팀이 관리하는 기능을 더합니다. 여러 세션을 다루는 **콕핏**, **액세스 맵**, **규칙**, **스킬**, **지식**, 에이전트 **메모리**, **MCP 서버**, 모델 프록시 시행 지점, 사용량과 한도(본인 것, 관리자에게는 각 사람의 것과 전체), 사람에게 부여한 폴더, 공유 프로바이더, 에이전트가 쓰는 시크릿입니다. |
| **Olivares AI Business** | 월 US$99 또는 연 US$990 | Olivares AI Engineer의 모든 기능에, 기업에 필요한 기능을 더합니다. 각 사람이 조직의 ID(내부 사용자, LDAP/AD, Keycloak 또는 모든 SSO)로 로그인하고, **그룹과 부서**, 사람·그룹·부서에 부여한 폴더, 프로바이더, 연결, 시크릿, 터미널을 열지 않는 사람을 위한 **구성원 포털**, 부서별 사용량, 사람별·부서별 비용, 감독, 기록의 내보내기와 보존, 플릿을 사용할 수 있습니다. Compliance Packs는 증거를 **26개 프레임워크 카탈로그**에 매핑하고 보안 팀과 감사인을 위한 보고서를 만듭니다. |
| **Olivares AI Enterprise** | 계약에 따름 | 하나의 배포에서 여러 조직을 운영하는 경우와 에어갭(air-gapped) 사이트. |
| **Olivares AI Server** | Olivares AI Community. 라이선스로 Olivares AI Engineer 또는 Olivares AI Business 추가 | SELinux가 enforcing 모드인 AlmaLinux 10 기반의 설치 가능한 시스템(ISO, qcow2 디스크, OVA)으로, 부팅하면 위의 에디션이 실행됩니다. |

서버에 라이선스를 설치하면 라이선스 빌드에서 Olivares AI Engineer 또는 Olivares AI Business가 활성화됩니다([라이선스 설치](https://docs.olivares.ai/how-to/install-a-license/), 영어). [에디션 비교 및 구매](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [오픈 소스인 부분과 상용인 부분](LICENSING.md)

## Linux에 설치

Linux가 서버 플랫폼입니다. 세션에는 Linux 호스트가 필요하며, 나머지 사람들은 어떤 시스템에서든 브라우저로 접속합니다. 방법 하나를 골라 해당 블록을 복사하세요. 모든 릴리스는 서명되어 있습니다. 패키지 블록은 설치하기 전에 내려받은 내용을 검증하고, Docker 이미지에는 별도의 검증 단계가 있습니다([다운로드를 직접 검증하기](INSTALL.md#verifying-a-release)). 릴리스 설치 검사는 AlmaLinux 10의 `.rpm` 패키지, Debian 12와 13, Ubuntu 24.04와 26.04 LTS의 `.deb` 패키지, 그리고 컨테이너 이미지를 대상으로 합니다. [인증된 범위](INSTALL.md#installation-qualification)를 참고하세요.

**패키지 블록을 복사하기 전에:** 블록은 `cosign`(Sigstore)으로 릴리스 서명을 확인하는데, 새로 설치한 AlmaLinux, Debian, Ubuntu에는 cosign이 없습니다. 먼저 cosign을 설치하세요([릴리스 검증](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** 패키지는 로그인할 수 없는 `olivares` 사용자와 보안이 강화된 서비스를 추가하고 `git`도 함께 설치하며, 실행 중인 systemd 호스트에서는 서비스를 자동으로 시작합니다.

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

**Debian 12, Debian 13, Ubuntu 24.04 LTS 및 Ubuntu 26.04 LTS.** 패키지는 로그인할 수 없는 `olivares` 사용자와 보안이 강화된 서비스를 추가하며, 실행 중인 systemd 호스트에서는 서비스를 자동으로 시작합니다. 블록은 먼저 `apt-get update`를 실행합니다. 패키지는 `git`에 의존하는데, 새 머신의 패키지 목록에는 아직 없을 수 있습니다. Ubuntu 24.04 이상에서는 세션이 자체 사용자 네임스페이스를 만들 수 있게 하는 AppArmor 프로파일도 패키지가 불러옵니다. 그 외에 필요한 작업은 없습니다.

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

firewalld가 실행 중인 호스트(AlmaLinux Server 설치의 기본값)에서는 포트를 열어야 다른 머신이 콘솔에 접근할 수 있습니다: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. ufw를 쓰는 Ubuntu에서는: `sudo ufw allow 'Olivares AI'`. 패키지의 설치 메시지가 해당 명령을 출력합니다.

릴리스의 모든 파일: <!-- release -->[릴리스 페이지](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** 멀티 아키텍처입니다. 이미지는 Olivares AI Server의 시스템인 AlmaLinux 10(에이전트 도구용 Node.js 24 포함)을 기반으로 하며 비루트 사용자로 실행됩니다. amd64에서는 x86-64-v2를 지원하는 CPU가 필요하며, 2009년경 이후의 모든 64비트 Intel·AMD 프로세서가 이를 지원합니다. 그보다 오래된 프로세서와 가상 머신의 qemu64·kvm64 CPU 모델은 지원하지 않으므로 가상 머신에는 호스트의 CPU 모델이나 x86-64-v2를 지정하세요. 호스트의 모든 인터페이스에서 수신합니다. 로컬에서만 쓰려면 각 `-p` 앞에 `127.0.0.1:`을 붙이세요. 먼저 이미지를 가져옵니다:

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

`OLIVARES_PUBLIC_URL`은 다른 컴퓨터에서 여는 주소입니다. 컨테이너 안의 서버는 컨테이너 자신의 이름과 주소만 보므로, 인증서와 서버가 출력하는 주소, 패스키가 이 설정을 따릅니다. `hostname -f`는 이 호스트의 전체 이름, 곧 패키지가 출력하는 이름을 돌려줍니다. 다른 이름으로 서버에 접속한다면 그 이름을, 첫 번째 `-p`가 공개하는 포트와 함께 넣으세요.

모든 이미지는 Sigstore로 키 없이 서명되어 있습니다. 이 블록은 cosign(설치되어 있어야 합니다)으로 방금 가져온 다이제스트의 서명을 검증하고, 검증에 실패하면 중단됩니다. 컨테이너를 실행하기 전에 이미지에서 프로필을 꺼냅니다. 세션에는 이미지가 제공하는 seccomp 프로필이 필요하고, AppArmor가 사용자 네임스페이스를 제한하는 호스트(Debian 13, Ubuntu 24.04 이후)에서는 AppArmor 프로필도 필요하며, 블록이 이를 `sudo`로 불러오기 때문입니다. `--security-opt systempaths=unconfined`는 다중 사용자 서버의 격리 세션이 자체 `/proc`을 마운트할 수 있게 하며, Docker가 더 이상 가리지 않는 호스트 경로는 세션 AppArmor 프로필이 차단합니다. 블록은 태그가 아니라 검증한 다이제스트로 이미지를 실행합니다. Docker Compose(`deploy/compose/docker-compose.yml`)는 [Docker](INSTALL.md#docker)를, `OlivaresAI-Setup-<version>-x64.exe`(`checksums.txt` 및 `cosign`으로 검증), `install.ps1`(WSL 2), Docker Desktop, Server ISO는 [Windows](https://docs.olivares.ai/how-to/install-on-windows/)를 참고하세요.
<!-- /install-blocks -->

## 첫 한 시간

1. **일회용 설정 토큰을 읽습니다.** 한 번만 출력되고 해시로만 저장됩니다. 설치 방법에 맞는 줄을 사용하세요.

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   첫 번째 줄은 패키지용입니다. root 외의 계정도 읽을 수 있는 저널에는 토큰이 표시되지 않으므로, 이 명령이 토큰을 발급해 터미널에 한 번 출력합니다. 두 번째 줄은 Docker용입니다.
2. **다른 머신에서 콘솔을 엽니다:** `https://<name>:8443`. `<name>`은 서버의 호스트 이름 또는 주소입니다. 브라우저는 인증서에 들어 있는 이름에 대해서만 인증서를 받아들입니다. 사람들이 다른 이름을 입력하게 된다면 첫 시작 전에 `OLIVARES_PUBLIC_URL`로 선언하거나 나중에 **설정**의 **서버 주소**에서 설정하세요: [네트워크에 설치](https://docs.olivares.ai/how-to/install-on-your-network/).
3. **서버의 인증 기관을 신뢰합니다.** 서버가 자체 인증 기관을 만들어 그것으로 인증서에 서명했기 때문에 브라우저가 경고합니다. `https://<name>:8443/v1/server/ca.crt`에서 인증 기관을 내려받거나 `https://<name>:8443/trust`를 열고, 지문을 설정 패널의 지문과 비교한 뒤 각 머신의 브라우저나 시스템에 한 번 추가합니다. 회사에 이미 인증 기관이 있으면 대신 **설정**의 **인증서**에서 회사 인증서를 업로드하세요.
4. **첫 번째 관리자를 만듭니다.** 설정 토큰, 이메일, 비밀번호를 사용합니다.
5. **도구에 로그인하거나 모델을 추가합니다.** **AI 도구**를 열어 원하는 도구를 설치하고 해당 도구 자체의 로그인을 완료하거나, **AI 도구**에서 API 키 또는 로컬 모델을 추가합니다.
6. **세션을 시작합니다.** **세션**을 열고 **새 세션**, 준비된 도구, 폴더를 선택한 다음 **시작**을 누릅니다.
7. **사용할 사람을 추가합니다.** **사용자**를 열고 각 사람을 초대한 다음 초기 비밀번호를 설정합니다. 각 사람은 첫 로그인 때 자신의 비밀번호를 정하며, 그 사람의 세션, 계정, 보관함은 본인의 것으로 유지됩니다.

같은 단계를 화면별로 보여 줍니다(영어): [Quickstart](https://docs.olivares.ai/start/quickstart/) · [첫 한 시간](https://docs.olivares.ai/how-to/first-hour/).

## 문서

모든 문서는 [docs.olivares.ai](https://docs.olivares.ai)에 있습니다(영어).

- **시작하기:** [Olivares AI란](https://docs.olivares.ai/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/start/quickstart/) · [첫 한 시간](https://docs.olivares.ai/how-to/first-hour/)
- **운영하기:** [네트워크에 설치](https://docs.olivares.ai/how-to/install-on-your-network/) · [백업과 복원](https://docs.olivares.ai/how-to/backup-and-restore/) · [업그레이드와 롤백](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [설치 강화](https://docs.olivares.ai/how-to/security-hardening/)
- **참조:** [지원 도구](https://docs.olivares.ai/reference/supported-tools/) · [네트워크 대상](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI에는 33개 모듈과 136개 통합이 있습니다: [모든 모듈](https://docs.olivares.ai/reference/modules/overview/) · [모든 커넥터](connectors/README.md) · 전체 구성: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **릴리스:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## 보안

취약점을 발견했나요? [`SECURITY.md`](SECURITY.md)에 따라 비공개로 신고해 주세요. Olivares AI에는 필수 텔레메트리가 없습니다. Olivares AI Community는 Olivares AI에 연결하지 않습니다. Olivares AI Engineer 또는 Olivares AI Business 라이선스로 활성화한 서버는 라이선스 서비스에서 리스를 갱신하며, 파일로 라이선스를 적용한 서버는 어떤 호출도 하지 않습니다. 4개의 deny-closed 시행 지점 중 어느 곳에서든 검사가 결정을 내리지 못하면 동작은 실행되지 않습니다. [보안 모델](https://docs.olivares.ai/explanation/security/security-model/) · [설치 강화](https://docs.olivares.ai/how-to/security-hardening/) (영어).

## 기여하기

기여를 환영합니다. [`CONTRIBUTING.md`](CONTRIBUTING.md)에서 환경 설정, 서명(sign-off), 커넥터가 들어맞는 방식을 설명합니다. [행동 강령](CODE_OF_CONDUCT.md) · [거버넌스](GOVERNANCE.md).

## 지원

버그와 질문은 GitHub 이슈와 토론으로 보내 주세요. 어느 쪽을 쓸지는 [`SUPPORT.md`](SUPPORT.md)에 있습니다. Olivares AI는 공개적으로 개발됩니다. 도움이 되었다면 GitHub Sponsors로 개발을 후원하거나 Ko-fi에서 커피를 사 주세요. 이름을 밝히고 싶은 후원자는 [`SUPPORTERS.md`](SUPPORTERS.md)에 실립니다. 후원은 지원 계약이 아닙니다.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## 라이선스

엔진, 모듈, 콘솔은 **AGPL-3.0-only**이고, SDK, 커넥터, 클라이언트는 **Apache-2.0**입니다. 상용 코드는 따로 빌드되며 이 저장소에 없습니다. 상용 라이선스 문의: `enterprise@olivares.ai`. 기여에는 DCO sign-off(`git commit -s`)와 [CLA](CLA.md)가 필요합니다.

> **있는 그대로** 제공되며, 어떠한 종류의 보증도 없고 데이터 손실, 영업 중단, 이익 손실에 대한 책임도 지지 않습니다. [`DISCLAIMER.md`](DISCLAIMER.md)를 참조하세요.

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>모든 AI 도구. 하나의 서버. 어떤 브라우저에서나.</strong> · 기업 AI를 위한 그라운드 트루스 · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
