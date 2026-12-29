<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Todas as ferramentas de IA. Um servidor. Qualquer navegador. A vista geral da consola mostra um pedido que precisa de aprovação, seis sessões a trabalhar com Claude Code, Antigravity, OpenCode, Kimi Code, Codex e um modelo local, as ferramentas prontas e o registo assinado verificado.">
</picture></a><br><sub>Desenhado com dados de exemplo.</sub>

**O seu próprio servidor de IA.** Instale-o uma vez em Linux e todos trabalham com as ferramentas oficiais de IA e os seus modelos locais a partir do navegador: uma pessoa, uma equipa ou uma empresa inteira.

[**Instalar**](#instalar) · [Primeira sessão](#primeira-sessão) · [O que inclui](#o-que-inclui) · [Edições](#edições) · [Demonstração ao vivo](https://demo.olivares.ai) · [Documentação](https://docs.olivares.ai/)

[![Última versão](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · **Português**

</div>

## Instalar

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

**Num servidor Linux, um só comando.** Reconhece o seu sistema, instala o pacote assinado e inicia o serviço:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Os pacotes estão testados em AlmaLinux, Rocky Linux e RHEL 10, Fedora 44 e 45, Debian 12 e 13, Ubuntu 24.04 e 26.04, e openSUSE Leap 16. Os comandos são para `bash`, `sh` e `zsh`. No `fish`, execute primeiro `bash`.

Depois abra `https://<servidor>:8443` em qualquer computador e siga [Primeira sessão](#primeira-sessão). Para usar o gestor de pacotes do seu sistema, ou outra plataforma, abra o respetivo bloco:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL e Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 e Fedora 45. Inclui a política de SELinux.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian e Ubuntu</b></summary>

Debian 12 e 13, Ubuntu 24.04 e 26.04. Inclui o perfil de AppArmor.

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

Como root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

Em qualquer máquina com Docker Engine. O bloco usa a última versão, lê da imagem os perfis de segurança das sessões e inicia o servidor:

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

O token de configuração está no registo do contentor:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

A mesma imagem está em `ghcr.io/olivaresai/olivares:$tag`, para amd64 e arm64. Com um ficheiro que pode guardar no Git, PostgreSQL e cópias de segurança: [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

No PowerShell, como administrador. Instala a versão Linux no seu próprio ambiente WSL 2, inicia-a com o Windows e abre a consola:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Há também um programa de instalação, `OlivaresAI-Setup-<version>-x64.exe`, na [última versão](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 ou posterior: [todos os passos](https://docs.olivares.ai/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

A linha de comandos e a consola, com Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Para executar sessões no Mac, use o [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 e OVA</b></summary>

O sistema operativo e o Olivares AI numa só imagem, para uma máquina vazia. Fica pronto no primeiro arranque. Descarregue-o da [última versão do Server](https://github.com/olivaresai/olivares-server/releases/latest).

| Onde | Imagem |
|---|---|
| Um servidor físico ou qualquer máquina virtual | `olivares-appliance-server-amd64.iso` |
| O mesmo, com ambiente de trabalho GNOME | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM e libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware e VirtualBox | `olivares-appliance-server-amd64.ova` |

A partir de 2 vCPU (x86-64-v3), 4 GB de memória e 12 GB de disco: [Proxmox e vSphere, passo a passo](https://docs.olivares.ai/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

Com um pacote, as novas versões chegam com as atualizações do sistema. A impressão digital da chave do repositório é `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

Mais formas, cada uma com os seus comandos: [Arch Linux, um `.rpm`, `.deb` ou `.apk` descarregado, só o binário, a partir do código-fonte](../INSTALL-OTHER-WAYS.md). Para confirmar o que descarrega: [verificar uma versão](../../INSTALL.md#verifying-a-release).

## Primeira sessão

1. **Mostre o token de configuração** no servidor:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Abra `https://<servidor>:8443`** em qualquer navegador, num computador ou telemóvel. O servidor assina o seu próprio certificado: confie nele uma vez em `https://<servidor>:8443/trust`.

   <details>
   <summary>Se houver uma firewall ativa, abra as suas portas</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Crie o administrador** com o token.
4. Em **Ferramentas de IA**, instale uma ferramenta e inicie sessão nela. Uma chave de API ou um modelo local adiciona-se em **Fornecedores**.
5. Em **Sessões**, escolha uma pasta e comece.

Ecrã a ecrã: [A sua primeira hora](https://docs.olivares.ai/how-to/first-hour/).

## O que inclui

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Uma sessão do Claude Code na consola: a conversa com um push à espera de aprovação, um agente principal com três subagentes, o diff de um ficheiro Go com os botões Commit e Create PR, e dois terminais que executam go test e git diff.">
</picture><br><sub>Uma sessão: a conversa, os seus subagentes, o diff, o pull request e os terminais. Desenhado com dados de exemplo.</sub>
</p>

- **Todas as ferramentas oficiais, lado a lado.** Cada uma é instalada sem modificações, e cada pessoa usa a sua própria conta. O GLM Agent é um projeto da comunidade, não um produto da Z.ai.
- **As suas chaves e os seus modelos.** Uma chave de API fica no servidor e cada sessão recebe um token próprio. Os modelos locais correm com Ollama, vLLM, llama.cpp ou LM Studio.
- **Trabalho que continua.** Feche o portátil e a sessão continua no servidor. Retome-a no telemóvel.
- **Terminal, ficheiros e Git.** Vários terminais, o diff de cada alteração e Git até ao pull request.
- **Sessões confinadas pelo Linux.** Namespaces, seccomp e Landlock à volta de cada uma. As sessões e as contas de cada pessoa são só suas.
- **Quem decide é você.** Aprove o que importa no navegador, pare todas as sessões com um interruptor e verifique o registo assinado com `olivares audit verify`.
- **Sem limite de pessoas,** em nenhuma edição.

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

O que cada ferramenta pode fazer numa sessão: [ferramentas suportadas](https://docs.olivares.ai/reference/supported-tools/).

## Edições

O preço é por servidor, sem limite de pessoas. Cada edição inclui a anterior, e uma licença ativa-a no servidor que já tem.

| | Para | Acrescenta |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Grátis,&nbsp;AGPL-3.0 | Uma pessoa, uma família, uma primeira equipa | Sessões, chat, os seus próprios fornecedores, terminal, ficheiros, Git, aprovações e o registo assinado |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;US$&nbsp;por&nbsp;mês | Uma pessoa avançada ou uma equipa pequena | Muitas sessões num ecrã, o mapa de acessos, regras, skills, conhecimento, memória, servidores MCP, utilização e limites, fornecedores partilhados, pastas concedidas a pessoas e segredos que os agentes usam e ninguém lê |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;US$&nbsp;por&nbsp;mês | Uma empresa | Início de sessão com o seu diretório (LDAP, SAML, OIDC, SCIM), grupos e departamentos, ligações aos seus servidores, bases de dados e API, um portal para quem não programa, custo por pessoa e departamento, e provas para auditorias |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>Por&nbsp;contrato | Várias organizações, ou um local sem internet | Muitas organizações numa só implementação e instalações isoladas da rede |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: seis sessões a trabalhar num ecrã com Claude Code, Antigravity, Kimi Code, Codex, OpenCode e Grok Build, com testes, um diff, um push à espera de aprovação e um modelo local. Em baixo, as tarefas, as passagens de trabalho entre agentes e um mapa do que cada sessão leu, escreveu e chamou.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: um servidor para engenharia, finanças, operações e jurídico, com as pessoas do diretório da empresa. Uma implementação espera uma segunda aprovação, as finanças cruzam faturas com encomendas sem terminal, um evento assinado inicia um agente e um fluxo compara contratos. O servidor guarda as chaves do GitHub, de servidores SSH, do PostgreSQL, de API HTTP e de servidores MCP, e mantém o registo assinado.">
</picture>
</p>

### Olivares AI Server

O sistema, o motor e as ferramentas numa só imagem, para uma máquina vazia. [Instale-o](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="O que contém o Olivares AI Server: as pessoas, os programas, o SSH e o administrador entram pelas portas que o firewalld abre. O motor guarda o início de sessão, as funções, as aprovações, a paragem de emergência, as chaves, o proxy de cada sessão, o registo assinado e os certificados. Cada ferramenta corre atrás de namespaces, seccomp e Landlock, sobre AlmaLinux 10 com SELinux, firewalld e Cockpit.">
</picture>
</p>

[Comparar as edições](https://olivares.ai/pricing) · [Ativar uma licença](https://docs.olivares.ai/how-to/install-a-license/) · [Experimentar a demonstração](https://demo.olivares.ai)

## Documentação

[Início rápido](https://docs.olivares.ai/start/quickstart/) · [A sua primeira hora](https://docs.olivares.ai/how-to/first-hour/) · [Na sua rede](https://docs.olivares.ai/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/how-to/docker-deployment/) · [Cópia e restauro](https://docs.olivares.ai/how-to/backup-and-restore/) · [Atualizar](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Reforçar a segurança](https://docs.olivares.ai/how-to/security-hardening/) · [Modelo de segurança](https://docs.olivares.ai/explanation/security/security-model/) · [Arquitetura](../ARCHITECTURE.md) · [Roteiro](../ROADMAP.md) · [Alterações](../../CHANGELOG.md)

O Olivares AI Community não precisa de chave de licença, não envia telemetria e nunca nos contacta.

## Comunidade

- Uma pergunta, ou uma instalação que encravou: [Discussions](https://github.com/olivaresai/olivares/discussions).
- Um erro: [abra uma issue](https://github.com/olivaresai/olivares/issues/new/choose). Uma vulnerabilidade: em privado, como indica [`SECURITY.md`](../../SECURITY.md).
- Uma alteração: [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) explica a preparação e a assinatura.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Todas as ferramentas de IA. Um servidor. Qualquer navegador.</strong><br>
Servidor e consola: AGPL-3.0. SDK, conectores e clientes: Apache-2.0. <a href="../../LICENSING.md">Licenças</a> · <a href="../../DISCLAIMER.md">Aviso legal</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
