<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI는 가족, 작은 팀, 회사처럼 여러 사람이 함께 쓰는 하나의 AI 서버입니다.** Linux 머신에 한 번 설치하면 각자 브라우저에서 Claude Code, Antigravity, OpenCode, Codex 또는 로컬 모델로 작업합니다.

로그인, 계정, 세션은 사람마다 따로 있습니다. 노트북을 닫아도 작업은 계속되고, 휴대폰에서 이어서 할 수 있습니다.

[![릴리스](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=%EB%A6%B4%EB%A6%AC%EC%8A%A4)](https://github.com/olivaresai/olivares/releases/latest)
[![라이선스: AGPL-3.0](https://img.shields.io/badge/%EB%9D%BC%EC%9D%B4%EC%84%A0%EC%8A%A4-AGPL--3.0-28282B)](../../LICENSING.md)
[![질문: Discussions](https://img.shields.io/badge/%EC%A7%88%EB%AC%B8-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · **한국어** · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Olivares AI 콘솔의 Claude Code 세션. 늦게 도착하던 인증서 경고를 고치고, Go 파일 두 개를 편집하고, 테스트를 실행했습니다. 오른쪽 패널에는 서브에이전트 두 개가, 사이드바에는 다른 세션 세 개가 표시됩니다.">
</picture>

<sub>Olivares AI의 Claude Code 세션. 도구, 편집, 테스트는 실제이며 모델의 말은 대본에 따른 것입니다.</sub>

</div>

## 설치

Linux 서버에서:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

첫 번째 명령은 서명된 패키지를 설치하고 서비스를 시작합니다. 두 번째 명령은 한 번만 쓸 수 있는 설정 토큰을 보여 줍니다.

1. 아무 컴퓨터에서나 `https://<서버>:8443`을 엽니다. 서버가 자체 인증서에 직접 서명하므로 브라우저가 한 번 경고합니다. 신뢰하는 방법은 `https://<서버>:8443/trust`에 있습니다. 서버에 방화벽이 있으면 8443 포트를 여세요.
2. 토큰을 붙여 넣고 관리자를 만듭니다.
3. **AI 도구**에서 도구를 설치하고 로그인합니다. API 키나 로컬 모델은 **프로바이더**에서 추가합니다.
4. **세션**에서 폴더를 고르고 시작합니다.

AlmaLinux, Rocky Linux, RHEL 10, Fedora 44와 45, Debian 12와 13, Ubuntu 24.04와 26.04, openSUSE Leap 16([별도 절차](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160))에서 테스트했습니다.

**다른 방법:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [apt, dnf, apk 저장소](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [바로 쓰는 서버 이미지](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [소스에서 빌드](../INSTALL-OTHER-WAYS.md#from-source) · [모든 방법](../INSTALL-OTHER-WAYS.md)

## `npx`로 실행하는 도구와 다른 점

- **모든 세션을 Linux가 격리합니다.** 세션마다 사용자, 네트워크, 프로세스 네임스페이스가 따로 있고 그 위에 Landlock과 seccomp가 적용됩니다. 서버가 이를 준비하지 못하면 세션은 시작되지 않습니다.
- **API 키는 에이전트에 전달되지 않습니다.** 키는 서버에 남습니다. 에이전트는 자기 세션에서만 쓸 수 있는 토큰을 받습니다.
- **서버 하나로 여러 사람이 여러 회사의 도구를 씁니다.** 인원 제한은 없습니다. Claude Code에서 시작해 OpenCode나 Codex에서 이어 갈 수 있습니다. 첫 세션의 요약으로 새 세션이 시작되며, 요약은 편집할 수 있습니다.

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

모든 도구는 배포자 또는 ACP Registry에서 수정 없이 설치합니다. GLM Agent는 커뮤니티 프로젝트이며 Z.ai 제품이 아닙니다. 로컬 모델은 Ollama, vLLM, llama.cpp, LM Studio로 실행합니다. 에이전트 옆에는 서버의 터미널, 파일, 변경마다의 diff, 풀 리퀘스트까지 이어지는 Git이 있습니다. 에이전트의 질문에는 브라우저에서 답하고, 스위치 하나로 모든 세션을 멈출 수 있으며, 실행된 내용은 서명된 기록에 남습니다. [도구별로 할 수 있는 일](https://docs.olivares.ai/reference/supported-tools/).

## 하지 않는 일

- **자체 AI는 없습니다.** 가지고 있는 구독, API 키 또는 자체 모델을 쓰고, 비용은 해당 회사에 직접 냅니다.
- **macOS나 Windows만으로는 세션을 실행하지 않습니다.** Docker Desktop이나 WSL 2가 필요합니다.
- **방화벽이 아닙니다.** 세션은 서버 자체를 제외하고 네트워크가 허용하는 곳에 접속할 수 있습니다.
- **개인 로그인 정보를 해당 도구에게까지 숨기지는 않습니다.** 구독으로 Claude Code에 로그인하면 그 정보는 노트북에서처럼 서버에 있는 본인의 비공개 폴더에 저장됩니다.
- **한 사람이 노트북 한 대로 쓴다면 가장 빠른 방법은 아닙니다.** 그럴 때는 제조사의 도구를 바로 쓰세요.

## 에디션

- **Olivares AI Community**, 무료 오픈 소스: 이 페이지에 있는 모든 것.
- **Olivares AI Engineer**, 월 19달러(US$): 한 화면의 여러 세션, 프로바이더와 폴더 공유, 규칙, skills, 지식, 사용량 한도.
- **Olivares AI Business**, 월 99달러(US$): 회사 계정으로 로그인, 부서, 사람별 비용, 감사용 증빙.

가격은 서버 단위이며 사람 수와 관계없습니다. [비교하기](https://olivares.ai/ko/pricing). 여러 조직이나 인터넷이 없는 곳에는 계약으로 제공하는 Olivares AI Enterprise가 있습니다.

## 질문하거나, 어디서 막혔는지 알려 주세요

- 질문 또는 막힌 설치: [Discussions](https://github.com/olivaresai/olivares/discussions)
- 버그: [이슈 열기](https://github.com/olivaresai/olivares/issues/new/choose)
- 취약점: 비공개로 알려 주세요. 방법: [`SECURITY.md`](../../SECURITY.md)

## 더 보기

[빠른 시작](https://docs.olivares.ai/start/quickstart/) · [문서](https://docs.olivares.ai/) · [보안 모델](https://docs.olivares.ai/explanation/security/security-model/) · [아키텍처](../ARCHITECTURE.md) · [로드맵](../ROADMAP.md) · [변경 기록](../../CHANGELOG.md) · [기여하기](../../.github/CONTRIBUTING.md) · [후원하기](https://github.com/sponsors/olivaresai)

Olivares AI Community는 라이선스 키가 필요 없고 텔레메트리를 보내지 않습니다. 서버와 콘솔은 AGPL-3.0, SDK와 커넥터, 클라이언트는 Apache-2.0입니다([라이선스](../../LICENSING.md)). 보증 없이 제공됩니다([면책 조항](../../DISCLAIMER.md)).
