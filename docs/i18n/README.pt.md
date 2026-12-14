<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Todas as ferramentas de IA. Um só servidor. Qualquer navegador.**

[Instalar](#instalar) · [Documentação](https://docs.olivares.ai) · [Versões](https://github.com/olivaresai/olivares/releases) · [Arquitetura](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · **Português**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="O ecrã Visão geral da consola do Olivares AI Community para a organização Larkspur Freight: as sessões e as aprovações de hoje, os pedidos que precisam de si e as sessões em trabalho nas ferramentas de IA oficiais">
</picture>

</div>

O Olivares AI executa os agentes oficiais de programação com IA e os seus modelos locais num servidor Linux seu, e toda a gente trabalha com eles a partir de um navegador. Inicia o Claude Code, o Codex, o Antigravity, o Grok Build, o OpenCode, o Cursor CLI e as ferramentas do ACP Registry tal como os fabricantes as entregam, ao lado de modelos no Ollama, no vLLM ou no llama.cpp, confina cada sessão com o kernel do Linux e regista o que foi executado num livro de registo assinado. Este repositório é o Olivares AI Community: o servidor, o motor e a consola web de código aberto.

## O que inclui

- **Sessões no navegador.** Inicie, acompanhe, oriente, pare e retome sessões das ferramentas oficiais, e acompanhe cada chamada de ferramenta e cada subagente enquanto são executados. Uma sessão continua quando um portátil se fecha.
- **Os seus próprios fornecedores e modelos locais.** Um início de sessão num fornecedor, uma chave de API, um endpoint compatível com OpenAI, ou o Ollama, o vLLM e o llama.cpp. Uma chave guardada fica no servidor: cada sessão recebe um token próprio, nunca a chave.
- **Um terminal, ficheiros e Git.** Terminais no anfitrião Linux ao lado do agente, um explorador de ficheiros, o diff de cada alteração e o Git até ao pull request.
- **Sessões confinadas pelo kernel.** No Linux, cada sessão é executada confinada, e as sessões, as transcrições e as contas de cada pessoa são suas, incluindo as do administrador. O alcance do confinamento depende da ferramenta: [ferramentas suportadas](https://docs.olivares.ai/reference/supported-tools/) (em inglês).
- **Aprovações, paragem de emergência e registo assinado.** Responde às perguntas que o seu agente coloca, um só interruptor trava todas as sessões, e [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) verifica o registo do que foi executado, encadeado por hash e assinado com Ed25519.
- **Verificações deny-closed.** O Olivares AI tem quatro pontos de aplicação deny-closed que verificam uma ação antes de ela ser executada. O Olivares AI Community inclui dois: o hook do Claude Code e a porta das chamadas de ferramentas MCP.
- **Sem limite de pessoas.** Utilizadores locais sem contagem de lugares. Cada instalação faz uma cópia de segurança diária e testa uma restauração todas as semanas.
- **Um só binário Go.** 33 módulos e 136 integrações por trás de uma API REST, de um subconjunto gRPC e de uma CLI, sobre SQLite ou sobre PostgreSQL com segurança ao nível da linha.

## Instalar

O servidor é executado em Linux (ou no Docker Desktop no macOS e no Windows); as pessoas usam a consola a partir de um navegador em qualquer sistema. Cada versão é assinada com Sigstore.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 e Fedora 45.** O pacote `.rpm` acrescenta um serviço `olivares` reforçado com a sua política SELinux, traz `git` e, num anfitrião com systemd em execução, inicia o serviço.

**openSUSE Leap 16.0.** O mesmo `.rpm`, instalado com `zypper` juntamente com a sua política SELinux, acrescenta o mesmo serviço `olivares` reforçado e, num anfitrião com systemd em execução, inicia-o.

**Debian 12, Debian 13, Ubuntu 24.04 LTS e Ubuntu 26.04 LTS.** O pacote `.deb` acrescenta um serviço `olivares` reforçado e, num anfitrião com systemd em execução, inicia-o. No Ubuntu 24.04 e posteriores também carrega o perfil AppArmor de que as sessões precisam.

Os passos dos pacotes em `INSTALL.md` verificam as somas de controlo assinadas com `cosign` e o pacote com `sha256sum` antes de o instalar, e mostram como abrir a firewall. Todos os ficheiros da versão: a [página da versão](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Uma imagem multiarquitetura baseada no AlmaLinux 10 que é executada como utilizador sem privilégios. Os [passos do Docker](../../INSTALL.md#docker) verificam a assinatura da imagem com `cosign`, carregam os perfis das sessões e executam o digest verificado. No Windows: o instalador `OlivaresAI-Setup-<version>-x64.exe`, o `install.ps1` (WSL 2) ou o Docker Desktop, em [instalar no Windows](https://docs.olivares.ai/how-to/install-on-windows/).

O primeiro arranque, o token de configuração de utilização única e o certificado do servidor: [`INSTALL.md`](../../INSTALL.md) e [instalar na sua rede](https://docs.olivares.ai/how-to/install-on-your-network/) (em inglês).

## Documentação

Está tudo em [docs.olivares.ai](https://docs.olivares.ai) (em inglês): [Quickstart](https://docs.olivares.ai/start/quickstart/) · [A sua primeira hora](https://docs.olivares.ai/how-to/first-hour/) · [Cópia de segurança e restauro](https://docs.olivares.ai/how-to/backup-and-restore/) · [Atualizar e reverter](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Destinos de rede](https://docs.olivares.ai/reference/network-destinations/) · [Todos os módulos](https://docs.olivares.ai/reference/modules/overview/).

Como tudo se encaixa: [`ARCHITECTURE.md`](../ARCHITECTURE.md). Todos os conectores: [`connectors/README.md`](../../connectors/README.md). O que mudou: [`CHANGELOG.md`](../../CHANGELOG.md).

## Segurança

Encontrou uma vulnerabilidade? Comunique-a em privado através de [`SECURITY.md`](../../SECURITY.md). O Olivares AI não tem telemetria obrigatória. O Olivares AI Community nunca contacta o Olivares AI. Uma licença self-service do Olivares AI Engineer ou do Olivares AI Business requer uma ativação online junto do serviço de licenças (`licenses.olivares.ai`) e renova um arrendamento de 72 horas a cada 12 horas enquanto o serviço estiver acessível; os comandos de atualização e de canal de pacotes também contactam o serviço quando executados. Para operar sem chamadas de saída para o Olivares AI, utilize o Olivares AI Community ou uma licença offline por contrato do Olivares AI Enterprise. Quando uma verificação num dos quatro pontos de aplicação deny-closed não consegue decidir, a ação não é executada. [Modelo de segurança](https://docs.olivares.ai/explanation/security/security-model/) · [Reforçar uma instalação](https://docs.olivares.ai/how-to/security-hardening/) (em inglês).

## Contribuir

As contribuições são bem-vindas. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) explica a preparação do ambiente, o sign-off e como os conectores se encaixam. [Código de conduta](../../.github/CODE_OF_CONDUCT.md) · [Governação](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) diz para onde vão as perguntas e os erros.

## Licença

O motor, os módulos e a consola são **AGPL-3.0-only**; o SDK, os conectores e os clientes são **Apache-2.0**: [`LICENSING.md`](../../LICENSING.md). As contribuições exigem um sign-off DCO (`git commit -s`) e o [CLA](../../.github/CLA.md). Fornecido **no estado em que se encontra**, sem garantia de qualquer tipo e sem responsabilidade por perda de dados, interrupção da atividade ou lucros cessantes: [`DISCLAIMER.md`](../../DISCLAIMER.md).
