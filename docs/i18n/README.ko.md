<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**모든 AI 도구. 하나의 서버. 어떤 브라우저에서나.**

[설치](#설치) · [문서](https://docs.olivares.ai) · [릴리스](https://github.com/olivaresai/olivares/releases) · [아키텍처](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · **한국어** · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Larkspur Freight 조직의 Olivares AI Community 콘솔 개요 화면: 오늘의 세션과 승인, 내 응답이 필요한 요청, 공식 AI 도구 전반에서 작업 중인 세션">
</picture>

</div>

Olivares AI는 공식 AI 코딩 에이전트와 로컬 모델을 직접 소유한 Linux 서버에서 실행하고, 모두가 브라우저에서 함께 사용하게 합니다. Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI, ACP Registry의 도구를 벤더가 배포한 그대로 시작하고, Ollama, vLLM, llama.cpp의 모델과 나란히 씁니다. 각 세션은 Linux 커널로 격리되고, 실행된 내용은 서명된 원장에 기록됩니다. 이 저장소는 오픈 소스 서버, 엔진, 웹 콘솔인 Olivares AI Community입니다.

## 제공 기능

- **브라우저 속 세션.** 공식 도구의 세션을 시작하고, 확인하고, 방향을 잡고, 중지하고, 재개하며, 모든 도구 호출과 서브에이전트를 실행되는 그대로 따라갑니다. 노트북을 닫아도 세션은 계속 실행됩니다.
- **직접 선택한 프로바이더와 로컬 모델.** 벤더 로그인, API 키, OpenAI 호환 엔드포인트, 또는 Ollama, vLLM, llama.cpp를 쓸 수 있습니다. 저장된 키는 서버에 그대로 남고, 각 세션은 자신만의 토큰을 받으며 키는 받지 않습니다.
- **터미널, 파일, Git.** 에이전트와 같은 Linux 호스트의 터미널, 파일 브라우저, 모든 변경 사항의 diff, 풀 리퀘스트까지 이어지는 Git.
- **커널이 격리하는 세션.** Linux에서는 각 세션이 격리된 상태로 실행되고, 각 사람의 세션, 대화 기록, 계정은 관리자를 포함해 본인의 것입니다. 격리 범위는 도구에 따라 다릅니다: [지원 도구](https://docs.olivares.ai/reference/supported-tools/) (영어).
- **승인, 긴급 중지, 서명된 기록.** 에이전트의 질문에 직접 답하고, 스위치 하나로 모든 세션을 멈추며, 실행된 내용을 해시 체인으로 잇고 Ed25519로 서명한 기록은 [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record)로 검증합니다.
- **Deny-closed 검사.** Olivares AI에는 동작을 실행하기 전에 검사하는 4개의 deny-closed 시행 지점이 있습니다. Olivares AI Community에는 그중 두 곳이 들어 있습니다: Claude Code 훅과 MCP 도구 호출 게이트.
- **인원 제한 없음.** 로컬 사용자의 좌석 수를 세지 않습니다. 모든 설치는 매일 스스로 백업하고 매주 복원을 테스트합니다.
- **하나의 Go 바이너리.** REST API, gRPC 하위 집합, CLI 뒤에 33개 모듈과 136개 통합이 있으며, SQLite 또는 행 수준 보안을 갖춘 PostgreSQL에서 실행됩니다.

## 설치

서버는 Linux(또는 macOS와 Windows의 Docker Desktop)에서 실행되며, 사람들은 어떤 시스템에서든 브라우저로 콘솔을 사용합니다. 모든 릴리스는 Sigstore로 서명됩니다.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 및 Fedora 45.** `.rpm` 패키지는 SELinux 정책과 함께 보안이 강화된 `olivares` 서비스를 추가하고 `git`도 함께 설치하며, 실행 중인 systemd 호스트에서는 서비스를 자동으로 시작합니다.

**openSUSE Leap 16.0.** 같은 `.rpm`을 SELinux 정책과 함께 `zypper`로 설치하면 같은 보안 강화 `olivares` 서비스가 추가되며, 실행 중인 systemd 호스트에서는 서비스가 시작됩니다.

**Debian 12, Debian 13, Ubuntu 24.04 LTS 및 Ubuntu 26.04 LTS.** `.deb` 패키지는 보안이 강화된 `olivares` 서비스를 추가하며, 실행 중인 systemd 호스트에서는 서비스를 자동으로 시작합니다. Ubuntu 24.04 이상에서는 세션에 필요한 AppArmor 프로파일도 불러옵니다.

`INSTALL.md`의 패키지 단계는 설치 전에 서명된 체크섬을 `cosign`으로, 패키지를 `sha256sum`으로 검증하고, 방화벽을 여는 방법도 보여 줍니다. 릴리스의 모든 파일: [릴리스 페이지](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** AlmaLinux 10 기반의 멀티 아키텍처 이미지로, 비루트 사용자로 실행됩니다. [Docker 단계](../../INSTALL.md#docker)는 `cosign`으로 이미지 서명을 검증하고, 세션 프로파일을 불러오고, 검증된 다이제스트로 실행합니다. Windows에서는 `OlivaresAI-Setup-<version>-x64.exe` 설치 프로그램, `install.ps1`(WSL 2), Docker Desktop을 쓸 수 있습니다: [Windows에 설치](https://docs.olivares.ai/how-to/install-on-windows/).

첫 시작, 일회용 설정 토큰, 서버 인증서: [`INSTALL.md`](../../INSTALL.md)와 [네트워크에 설치](https://docs.olivares.ai/how-to/install-on-your-network/) (영어).

## 문서

모든 문서는 [docs.olivares.ai](https://docs.olivares.ai)에 있습니다(영어): [Quickstart](https://docs.olivares.ai/start/quickstart/) · [첫 한 시간](https://docs.olivares.ai/how-to/first-hour/) · [백업과 복원](https://docs.olivares.ai/how-to/backup-and-restore/) · [업그레이드와 롤백](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [네트워크 대상](https://docs.olivares.ai/reference/network-destinations/) · [모든 모듈](https://docs.olivares.ai/reference/modules/overview/).

전체 구성: [`ARCHITECTURE.md`](../ARCHITECTURE.md). 모든 커넥터: [`connectors/README.md`](../../connectors/README.md). 변경 사항: [`CHANGELOG.md`](../../CHANGELOG.md).

## 보안

취약점을 발견했나요? [`SECURITY.md`](../../SECURITY.md)에 따라 비공개로 신고해 주세요. Olivares AI에는 필수 텔레메트리가 없습니다. Olivares AI Community는 Olivares AI에 연결하지 않습니다. 셀프 서비스 Olivares AI Engineer 또는 Olivares AI Business 라이선스는 라이선스 서비스(`licenses.olivares.ai`)에서 온라인 활성화가 1회 필요하며, 연결 가능한 동안 12시간마다 72시간 리스를 갱신합니다. 업데이트 및 패키지 채널 명령도 실행 시 서비스에 연결합니다. Olivares AI로의 외부 호출 없이 운영하려면 Olivares AI Community 또는 오프라인 Olivares AI Enterprise 계약 라이선스를 사용하세요. 4개의 deny-closed 시행 지점 중 어느 곳에서든 검사가 결정을 내리지 못하면 동작은 실행되지 않습니다. [보안 모델](https://docs.olivares.ai/explanation/security/security-model/) · [설치 강화](https://docs.olivares.ai/how-to/security-hardening/) (영어).

## 기여하기

기여를 환영합니다. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md)에서 환경 설정, 서명(sign-off), 커넥터가 들어맞는 방식을 설명합니다. [행동 강령](../../.github/CODE_OF_CONDUCT.md) · [거버넌스](../../.github/GOVERNANCE.md) · 질문과 버그를 어디에 올릴지는 [`SUPPORT.md`](../../.github/SUPPORT.md)에 있습니다.

## 라이선스

엔진, 모듈, 콘솔은 **AGPL-3.0-only**이고, SDK, 커넥터, 클라이언트는 **Apache-2.0**입니다: [`LICENSING.md`](../../LICENSING.md). 기여에는 DCO sign-off(`git commit -s`)와 [CLA](../../.github/CLA.md)가 필요합니다. **있는 그대로** 제공되며, 어떠한 종류의 보증도 없고 데이터 손실, 영업 중단, 이익 손실에 대한 책임도 지지 않습니다: [`DISCLAIMER.md`](../../DISCLAIMER.md).
