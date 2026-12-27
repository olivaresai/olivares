<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**O Olivares AI é um servidor de IA para várias pessoas: uma família, uma equipa pequena ou uma empresa.** Instale-o uma vez numa máquina Linux e cada pessoa trabalha com Claude Code, Antigravity, OpenCode, Codex ou um modelo local a partir do navegador.

Cada pessoa tem o seu início de sessão, as suas contas e as suas sessões. O trabalho continua quando fecha o portátil, e pode retomá-lo no telemóvel.

[![versão](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=vers%C3%A3o)](https://github.com/olivaresai/olivares/releases/latest)
[![licença: AGPL-3.0](https://img.shields.io/badge/licen%C3%A7a-AGPL--3.0-28282B)](../../LICENSING.md)
[![perguntas: Discussions](https://img.shields.io/badge/perguntas-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · **Português**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Uma sessão do Claude Code na consola do Olivares AI. Corrigiu um alerta de certificado que chegava tarde, editou dois ficheiros Go e executou os testes. Um painel à direita mostra os seus dois subagentes e a barra lateral, outras três sessões.">
</picture>

<sub>Uma sessão do Claude Code no Olivares AI. A ferramenta, as alterações e os testes são reais; as palavras do modelo seguem um guião.</sub>

</div>

## Instalar

No servidor Linux:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

O primeiro comando instala o pacote assinado e inicia o serviço. O segundo mostra um token de configuração de uso único.

1. Abra `https://<servidor>:8443` em qualquer computador. O navegador avisa uma vez, porque o servidor assina o seu próprio certificado: `https://<servidor>:8443/trust` mostra como confiar nele. Se o servidor tiver firewall, abra a porta 8443.
2. Cole o token e crie o administrador.
3. Em **Ferramentas de IA**, instale uma ferramenta e inicie sessão nela. Uma chave de API ou um modelo local adiciona-se em **Fornecedores**.
4. Em **Sessões**, escolha uma pasta e comece.

Está testado em AlmaLinux, Rocky Linux e RHEL 10, Fedora 44 e 45, Debian 12 e 13, Ubuntu 24.04 e 26.04, e openSUSE Leap 16 (com [os seus próprios passos](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**De outra forma:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [repositórios apt, dnf e apk](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [uma imagem de servidor pronta a usar](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [a partir do código-fonte](../INSTALL-OTHER-WAYS.md#from-source) · [todas](../INSTALL-OTHER-WAYS.md)

## O que muda face a uma ferramenta iniciada com `npx`

- **O Linux confina cada sessão.** Cada uma tem os seus próprios espaços de nomes de utilizador, rede e processos, com Landlock e seccomp por cima. Se o servidor não conseguir prepará-los, a sessão não arranca.
- **As suas chaves de API nunca chegam ao agente.** A chave fica no servidor. O agente recebe um token que só serve para a sua própria sessão.
- **Um servidor para várias pessoas e ferramentas de vários fabricantes.** Não há limite de pessoas. Comece no Claude Code e continue no OpenCode ou no Codex: uma nova sessão arranca com um resumo da primeira, que pode editar.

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

Instalamos cada ferramenta sem modificações, a partir do seu editor ou do ACP Registry. O GLM Agent é um projeto da comunidade, não um produto da Z.ai. Os modelos locais funcionam com Ollama, vLLM, llama.cpp ou LM Studio. Ao lado do agente tem terminais no servidor, os ficheiros, o diff de cada alteração e o Git até à pull request. Responde às perguntas dele a partir do navegador, um único interruptor para todas as sessões, e um registo assinado guarda o que foi executado. [O que cada ferramenta faz](https://docs.olivares.ai/reference/supported-tools/).

## O que não faz

- **Não traz uma IA própria.** Usa as suas subscrições, as suas chaves de API ou os seus modelos, e paga diretamente aos fabricantes.
- **Não executa sessões em macOS ou Windows sozinho.** Aí precisa do Docker Desktop ou do WSL 2.
- **Não é uma firewall.** Uma sessão chega onde a sua rede deixar, exceto ao próprio servidor.
- **Não esconde um início de sessão pessoal da própria ferramenta.** Quando entra no Claude Code com a sua subscrição, esse acesso fica na sua pasta privada no servidor, tal como ficaria no seu portátil.
- **Não é o mais rápido para uma pessoa com um portátil.** Para isso, use diretamente a ferramenta do fabricante.

## Edições

- **Olivares AI Community**, gratuita e de código aberto: tudo o que está nesta página.
- **Olivares AI Engineer**, 19 US$ por mês: muitas sessões num ecrã, fornecedores e pastas partilhados, regras, skills, conhecimento e limites de utilização.
- **Olivares AI Business**, 99 US$ por mês: início de sessão com a identidade da sua empresa, departamentos, custo por pessoa e provas para auditorias.

O preço é por servidor, nunca por pessoa. [Comparar](https://olivares.ai/pt/pricing). Para várias organizações, ou um local sem internet, existe o Olivares AI Enterprise, por contrato.

## Pergunte, ou diga-nos onde parou

- Uma pergunta, ou uma instalação que encravou: [Discussions](https://github.com/olivaresai/olivares/discussions)
- Um erro: [abra uma issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Uma vulnerabilidade: em privado, como diz [`SECURITY.md`](../../SECURITY.md)

## Mais

[Início rápido](https://docs.olivares.ai/start/quickstart/) · [Documentação](https://docs.olivares.ai/) · [Modelo de segurança](https://docs.olivares.ai/explanation/security/security-model/) · [Arquitetura](../ARCHITECTURE.md) · [Roteiro](../ROADMAP.md) · [Alterações](../../CHANGELOG.md) · [Contribuir](../../.github/CONTRIBUTING.md) · [Patrocinar](https://github.com/sponsors/olivaresai)

O Olivares AI Community não precisa de chave de licença e não envia telemetria. O servidor e a consola são AGPL-3.0; o SDK, os conectores e os clientes são Apache-2.0 ([licenças](../../LICENSING.md)). É fornecido sem garantia ([aviso legal](../../DISCLAIMER.md)).
