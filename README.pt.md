<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: Todas as ferramentas de IA. Um só servidor. Qualquer navegador." width="720">
</picture></a>

### Todas as ferramentas de IA. Um só servidor. Qualquer navegador.

Execute os agentes de programação de IA oficiais e modelos locais num servidor Linux que é seu, para quem programa sozinho, para uma equipa de engenharia ou para todos os departamentos, sem instalar nada no computador de ninguém.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: todas as ferramentas de IA, um só servidor, qualquer navegador. Uma sessão do Claude Code na consola do Olivares AI, com separadores para Antigravity, OpenCode, Kimi Code, Codex e Ollama, em execução num servidor da sua própria rede" width="840">
</picture></a>

**Idiomas:** [English](./README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · **Português**

[Porquê o Olivares AI](#porquê-o-olivares-ai) · [O que inclui](#o-que-o-olivares-ai-community-inclui) · [Ferramentas](#as-ferramentas-que-o-olivares-ai-executa) · [Arquitetura](#arquitetura) · [Edições](#edições) · [Instalar](#instalar-no-linux) · [Primeira hora](#a-primeira-hora) · [Documentação](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Porquê o Olivares AI

A maioria das equipas adota as ferramentas de IA um portátil de cada vez: uma CLI diferente em cada máquina, chaves de API copiadas para dotfiles, sessões que morrem quando se fecha a tampa e nenhuma forma de a TI ou os departamentos não técnicos participarem em segurança.

O Olivares AI é o servidor de IA de uma organização. A TI instala-o uma vez numa máquina da rede e gere-o aí. Todos os outros abrem `https://<host>:8443` em qualquer navegador, e não se instala nada nos seus computadores. Serve uma pessoa, uma equipa de dez ou uma empresa de centenas.

Executa as ferramentas de IA oficiais tal como os fabricantes as entregam, o Claude Code em primeiro lugar, e não as reimplementa. O Olivares AI inicia cada ferramenta, liga-a a pessoas, pastas, contas e modelos locais, guarda os segredos de que ela precisa, confina-a com o kernel Linux e grava o que foi executado num registo assinado.

| Princípio | O que significa na prática |
|---|---|
| **Ferramentas oficiais, sem modificações** | O programa de cada fabricante, tal como é entregue, ao lado dos runtimes de modelos locais que executa. |
| **Sessões no servidor** | O trabalho é executado onde estão os seus repositórios, GPUs, anfitriões e bases de dados. Uma sessão continua em execução quando se fecha um portátil e volta a abrir-se em qualquer navegador. |
| **Privado pelo kernel** | As sessões, as transcrições e as contas de cada pessoa são suas, incluindo as do administrador, e cada sessão é executada confinada no Linux. |
| **Chaves que os agentes usam e ninguém lê** | Uma chave de fornecedor guardada fica no servidor: cada sessão recebe um token próprio, nunca a chave. |
| **Pessoas ilimitadas em todas as edições** | Comece grátis com o Olivares AI Community (AGPL-3.0), para uma pessoa ou para uma empresa inteira. Nenhuma edição conta lugares. |

Este repositório é o **Olivares AI Community**: o servidor, o motor e a consola web integrada, em código aberto. Execute as ferramentas de IA oficiais no seu próprio servidor e trabalhe com elas a partir do navegador: sessões, chat, os seus próprios fornecedores, um terminal, ficheiros, alterações e Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="O ecrã Visão geral da consola do Olivares AI Community para a organização Larkspur Freight: as sessões e as aprovações de hoje, os pedidos que precisam de si e as sessões em trabalho nas ferramentas de IA oficiais">
</picture>
<br><sub><b>Visão geral</b>: o que precisa de si, segundo as suas regras, e cada sessão em trabalho com a sua ferramenta, modelo e custo.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Uma sessão do Claude Code na consola do Olivares AI Community: a conversa, o diff da edição que fez no componente de checkout e o painel Alterações com os ficheiros que alterou">
</picture>
<br><sub><b>Sessão</b>: a conversa, o diff de cada edição e os ficheiros que a sessão alterou, prontos para o Git e para um pull request.</sub>
</div>

## O que o Olivares AI Community inclui

- **Sessões, chat e subagentes.** Inicie, acompanhe, oriente, pare e retome sessões das ferramentas oficiais a partir do navegador, e acompanhe cada chamada de ferramenta e cada subagente enquanto são executados. [As ferramentas](#as-ferramentas-que-o-olivares-ai-executa) lista as que esta versão executa.
- **Os seus próprios fornecedores e modelos locais.** Um início de sessão num fornecedor, uma chave de API, um endpoint ou um modelo local (Ollama, vLLM, llama.cpp). Uma chave guardada fica no servidor: a ferramenta recebe um token para a sua sessão, nunca a chave.
- **Um terminal real** em cada sessão, no anfitrião Linux ao lado do agente, com vários terminais, separadores e vista dividida.
- **Ficheiros, alterações e Git.** Navegue, carregue e descarregue ficheiros, leia o que a sessão alterou como um diff e leve-o com o Git até ao pull request.
- **Utilizadores locais, cópia de segurança e atualização.** Sem limite de pessoas. Cada instalação faz uma cópia de segurança diária e testa uma restauração todas as semanas.
- **Sessões confinadas pelo sistema operativo.** No Linux, cada sessão é executada confinada, e as sessões, as transcrições e as contas de cada pessoa são suas, incluindo as do administrador. O confinamento depende da ferramenta e da ligação: consulte as [ferramentas suportadas](https://docs.olivares.ai/reference/supported-tools/#confinement-depends-on-the-connection) (em inglês). A rede é da sua organização: o router, a firewall, o DNS e o Linux da sua organização, não o Olivares AI, decidem a que endereços uma sessão chega ([destinos de rede por ferramenta](https://docs.olivares.ai/reference/network-destinations/), em inglês).
- **As suas próprias aprovações, a paragem de emergência e o registo assinado.** Responde às confirmações e às perguntas que o seu agente coloca, um só interruptor trava todas as sessões, e um registo do que foi executado, encadeado por hash e assinado com Ed25519, pode ser verificado com `olivares audit verify`.
- **Verificações deny-closed.** O Olivares AI tem quatro pontos de aplicação deny-closed que verificam uma ação antes de ela ser executada. O Olivares AI Community inclui dois: o hook do Claude Code e a porta das chamadas de ferramentas MCP. O proxy de modelos faz parte do Olivares AI Engineer e a delegação entre agentes, do Olivares AI Business.

## As ferramentas que o Olivares AI executa

O Olivares AI executa cada ferramenta sem a modificar, o programa do próprio fabricante, e os modelos que escolher, num só espaço de trabalho e com um só conjunto de regras:

| Tipo | Nesta versão | Como se liga |
|---|---|---|
| **Ferramentas de IA oficiais** | **Claude Code** em primeiro lugar; **Codex**, **Antigravity** (a ferramenta da Google), **Grok Build**, **OpenCode** e **Cursor CLI** | O início de sessão do próprio fabricante, uma chave de API ou um fornecedor que adiciona no Olivares AI. |
| **A partir do ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** e **GitHub Copilot** | O Qwen Code, o Mistral Vibe, o Kimi Code e o GLM Agent também são executados com um fornecedor que adiciona no Olivares AI, e o GitHub Copilot inicia sessão através do Olivares AI com um código de dispositivo. O Muse Code é executado com o início de sessão que a pasta pessoal do seu perfil já guarda: iniciar a sua sessão através do Olivares AI ainda não está nesta versão. |
| **Fornecedores e modelos locais** | Chaves da Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi e Z.ai; endpoints compatíveis com OpenAI; **Ollama**, **vLLM** e **llama.cpp** | Adicionados uma vez no servidor, para que as contas na nuvem e os modelos nas suas próprias GPUs fiquem lado a lado num só seletor. |

Cada sessão é executada confinada pelo sistema operativo; até onde chega o confinamento depende da ferramenta e da forma como inicia sessão ou se liga. O que cada ferramenta pode fazer numa sessão e o confinamento conforme o tipo de início de sessão: [ferramentas suportadas](https://docs.olivares.ai/reference/supported-tools/).

## Arquitetura

O Olivares AI é um só binário Go autoalojado para Linux, com a consola web integrada: **33 módulos** e **136 integrações** por trás de uma API REST, de um subconjunto gRPC delimitado, de uma CLI e de um provider de Terraform. Guarda os seus dados em SQLite por predefinição, ou em PostgreSQL com segurança ao nível da linha forçada.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Arquitetura do Olivares AI: ferramentas de IA oficiais, modelos locais, servidores MCP, skills e memória, e 136 integrações ligam-se a um só servidor Linux autoalojado; lá dentro, um binário Go com uma consola web integrada, 33 módulos confinados, políticas em quatro pontos de aplicação deny-closed e um registo de auditoria assinado sobre SQLite ou PostgreSQL; serve a consola web, as APIs REST e gRPC, terminais do anfitrião e Git, e a CLI">
</picture>
</div>

Como tudo se encaixa, as suas fronteiras de confiança e o seu mapa de pacotes: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Edições

Nenhuma edição limita o número de pessoas. Uma licença está ativa num só servidor de cada vez.

| Edição | Preço | O que é |
|---|---|---|
| **Olivares AI Community** | Grátis, AGPL-3.0 | Execute as ferramentas de IA oficiais no seu próprio servidor e trabalhe com elas a partir do navegador: tudo o que está listado acima. |
| **Olivares AI Engineer** | US$19 por mês ou US$190 por ano | Tudo o que há no Olivares AI Community, mais o que uma pessoa avançada ou uma equipa pequena gere: o **cockpit** de muitas sessões, o **mapa de acessos**, **regras**, **skills**, **conhecimento**, **memória** dos agentes, **servidores MCP**, o ponto de aplicação do proxy de modelos, utilização e limites (a sua e, para os administradores, a de cada pessoa e o total), pastas concedidas a pessoas, fornecedores partilhados e os segredos que os seus agentes usam. |
| **Olivares AI Business** | US$99 por mês ou US$990 por ano | Tudo o que há no Olivares AI Engineer, mais aquilo de que uma empresa precisa: cada pessoa inicia sessão com a identidade da organização (utilizadores internos, LDAP/AD, Keycloak ou qualquer SSO), **grupos e departamentos**, pastas, fornecedores, ligações e segredos concedidos a pessoas, grupos e departamentos, o **portal do membro** para as pessoas que nunca abrem um terminal, a utilização por departamento, o custo por pessoa e por departamento, a supervisão, a exportação e a retenção do registo, e a frota. Os seus Compliance Packs associam as evidências a **26 catálogos de frameworks** e produzem relatórios para a sua equipa de segurança e para os auditores. |
| **Olivares AI Enterprise** | Por contrato | Várias organizações numa só implementação e instalações isoladas da rede (air-gapped). |
| **Olivares AI Server** | Olivares AI Community; uma licença acrescenta o Olivares AI Engineer ou o Olivares AI Business | O sistema instalável sobre AlmaLinux 10 com SELinux em modo enforcing (uma ISO, um disco qcow2 e um OVA) que arranca com as edições acima. |

Uma licença no servidor ativa o Olivares AI Engineer ou o Olivares AI Business na compilação com licença ([instalar uma licença](https://docs.olivares.ai/how-to/install-a-license/), em inglês). [Compare as edições e compre](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [O que é aberto e o que é comercial](LICENSING.md)

## Instalar no Linux

O Linux é a plataforma do servidor: as sessões precisam de um anfitrião Linux, e todos os outros ligam-se a partir de um navegador em qualquer sistema. Escolha um método e copie o seu bloco. Cada versão é assinada. Os blocos dos pacotes verificam o que descarregam antes de o instalar, e a imagem Docker tem o seu próprio passo de verificação ([verifique por si mesmo uma transferência](INSTALL.md#verifying-a-release)). A verificação de instalação da versão cobre o pacote `.rpm` no AlmaLinux 10, o pacote `.deb` no Debian 12 e 13 e no Ubuntu 24.04 e 26.04 LTS, e a imagem de contentor: consulte [o que está qualificado](INSTALL.md#installation-qualification).

**Antes de copiar um bloco de pacotes:** ele verifica a assinatura da versão com o `cosign` (Sigstore), que uma máquina AlmaLinux, Debian ou Ubuntu acabada de instalar não tem; instale primeiro o cosign ([verificar uma versão](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** O pacote acrescenta um utilizador `olivares` sem início de sessão e um serviço reforçado, traz `git` e, num anfitrião com systemd em execução, inicia o serviço.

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

**Debian 12, Debian 13, Ubuntu 24.04 LTS e Ubuntu 26.04 LTS.** O pacote acrescenta um utilizador `olivares` sem início de sessão e um serviço reforçado, e num anfitrião com systemd em execução inicia-o. O bloco executa primeiro `apt-get update`: o pacote depende de `git`, que as listas de pacotes de uma máquina nova podem ainda não oferecer. No Ubuntu 24.04 e posteriores, o pacote também carrega o perfil AppArmor que permite às sessões criar os seus espaços de nomes de utilizador; não é preciso mais nada.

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

Num anfitrião com firewalld, a predefinição de uma instalação Server de AlmaLinux, as outras máquinas só chegam à consola depois de abrir as suas portas: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. No Ubuntu com ufw: `sudo ufw allow 'Olivares AI'`. A mensagem de instalação do pacote imprime o comando correspondente.

Todos os ficheiros da versão: a <!-- release -->[página da versão](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Multiarquitetura. A imagem baseia-se no AlmaLinux 10, o sistema do Olivares AI Server (com Node.js 24 para as ferramentas dos agentes), e é executada como utilizador sem privilégios. Em amd64 precisa de um CPU com x86-64-v2, que todos os processadores de 64 bits da Intel e da AMD têm desde cerca de 2009; os processadores mais antigos e os modelos de CPU qemu64 e kvm64 das máquinas virtuais não são suportados, por isso dê a uma máquina virtual o modelo de CPU do anfitrião ou x86-64-v2. Escuta em todas as interfaces do anfitrião; ponha `127.0.0.1:` antes de cada `-p` para a manter apenas local. Descarregue a imagem:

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

`OLIVARES_PUBLIC_URL` é o endereço que se abre a partir de outras máquinas. Dentro do contêiner, o servidor só vê o nome e os endereços do próprio contêiner, por isso o certificado, o endereço que ele mostra e as passkeys seguem esta definição: `hostname -f` dá o nome completo deste host, o mesmo que os pacotes mostram. Se o servidor for acessado por outro nome, coloque esse nome, com a porta que o primeiro `-p` publica.

Cada imagem é assinada sem chaves com o Sigstore. O bloco verifica com o cosign (que tem de estar instalado) a assinatura do digest que acabou de descarregar e para se a verificação falhar. Antes de executar o contentor, extrai os perfis da imagem, porque as sessões precisam do perfil seccomp que a imagem inclui e, nos anfitriões cujo AppArmor restringe os espaços de nomes de utilizador (Debian 13, Ubuntu 24.04 e posteriores), do perfil AppArmor, que o bloco carrega com `sudo`. `--security-opt systempaths=unconfined` permite que sessões confinadas em servidores partilhados montem o seu próprio `/proc`, enquanto o perfil AppArmor da sessão bloqueia os caminhos que o Docker deixa de ocultar. Executa a imagem pelo digest que verificou, não pela etiqueta: consulte [Docker](INSTALL.md#docker) para o Docker Compose (`deploy/compose/docker-compose.yml`) e [Windows](https://docs.olivares.ai/how-to/install-on-windows/) para `OlivaresAI-Setup-<version>-x64.exe` (verificado com `checksums.txt` e `cosign`), `install.ps1` (WSL 2), Docker Desktop e a ISO de servidor.
<!-- /install-blocks -->

## A primeira hora

1. **Leia o token de configuração de utilização única.** É impresso uma só vez e guardado apenas como hash. Use a linha do seu método de instalação:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   A primeira linha serve para um pacote: o journal, que outras contas além de root podem ler, nunca mostra o token, por isso este comando cria um e imprime-o uma vez no seu terminal. A segunda linha serve para o Docker.
2. **Abra a consola a partir de outra máquina:** `https://<name>:8443`, em que `<name>` é o nome de anfitrião ou o endereço do servidor. Um navegador só aceita o certificado para um nome que ele contenha. Se as pessoas forem escrever outro nome, declare-o com `OLIVARES_PUBLIC_URL` antes do primeiro arranque, ou mais tarde em **Definições**, **Endereço do servidor**: [instalar na sua rede](https://docs.olivares.ai/how-to/install-on-your-network/).
3. **Confie na autoridade de certificação do servidor.** O servidor criou a sua própria autoridade de certificação e assinou o seu certificado com ela, por isso o navegador avisa. Transfira a autoridade a partir de `https://<name>:8443/v1/server/ca.crt` ou abra `https://<name>:8443/trust`, compare as suas impressões digitais com as do painel de configuração e adicione-a uma vez ao navegador ou ao sistema de cada máquina. Se a sua empresa já tem uma autoridade de certificação, carregue antes o certificado da empresa em **Definições**, **Certificado**.
4. **Crie o primeiro administrador** com o token de configuração, o seu e-mail e uma palavra-passe.
5. **Inicie sessão numa ferramenta ou adicione um modelo.** Abra **Ferramentas de IA**, instale a ferramenta que quiser e conclua o respetivo início de sessão, ou adicione uma chave de API ou um modelo local em **Ferramentas de IA**.
6. **Inicie uma sessão.** Abra **Sessões**, escolha **Nova sessão**, uma ferramenta pronta e uma pasta, e prima **Iniciar**.
7. **Adicione as pessoas que o vão usar.** Abra **Pessoas**, convide cada pessoa e defina uma palavra-passe inicial. Cada pessoa escolhe a sua própria palavra-passe no primeiro início de sessão, e as suas sessões, contas e cofre continuam a ser seus.

Os mesmos passos, ecrã a ecrã (em inglês): [Quickstart](https://docs.olivares.ai/start/quickstart/) · [A sua primeira hora](https://docs.olivares.ai/how-to/first-hour/).

## Documentação

Está tudo em [docs.olivares.ai](https://docs.olivares.ai) (em inglês):

- **Começar:** [O que é o Olivares AI](https://docs.olivares.ai/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/start/quickstart/) · [A sua primeira hora](https://docs.olivares.ai/how-to/first-hour/)
- **Operar:** [Instalar na sua rede](https://docs.olivares.ai/how-to/install-on-your-network/) · [Cópia de segurança e restauro](https://docs.olivares.ai/how-to/backup-and-restore/) · [Atualizar e reverter](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Reforçar uma instalação](https://docs.olivares.ai/how-to/security-hardening/)
- **Referência:** [Ferramentas suportadas](https://docs.olivares.ai/reference/supported-tools/) · [Destinos de rede](https://docs.olivares.ai/reference/network-destinations/) · O Olivares AI tem 33 módulos e 136 integrações: [todos os módulos](https://docs.olivares.ai/reference/modules/overview/) · [todos os conectores](connectors/README.md) · Como tudo se encaixa: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Versões:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Segurança

Encontrou uma vulnerabilidade? Comunique-a em privado através de [`SECURITY.md`](SECURITY.md). O Olivares AI não tem telemetria obrigatória. O Olivares AI Community nunca contacta o Olivares AI. Um servidor ativado com uma licença do Olivares AI Engineer ou do Olivares AI Business renova o seu arrendamento junto do serviço de licenças; um servidor licenciado por ficheiro não faz nenhuma chamada. Quando uma verificação num dos quatro pontos de aplicação deny-closed não consegue decidir, a ação não é executada. [Modelo de segurança](https://docs.olivares.ai/explanation/security/security-model/) · [Reforçar uma instalação](https://docs.olivares.ai/how-to/security-hardening/) (em inglês).

## Contribuir

As contribuições são bem-vindas. [`CONTRIBUTING.md`](CONTRIBUTING.md) explica a preparação do ambiente, o sign-off e como os conectores se encaixam. [Código de conduta](CODE_OF_CONDUCT.md) · [Governação](GOVERNANCE.md).

## Suporte

Os erros e as perguntas vão para os issues e as discussões do GitHub: [`SUPPORT.md`](SUPPORT.md) diz quais. O Olivares AI é desenvolvido de forma aberta. Se lhe for útil, apoie o seu desenvolvimento no GitHub Sponsors ou ofereça-nos um café no Ko-fi. Os patrocinadores que quiserem ser nomeados constam de [`SUPPORTERS.md`](SUPPORTERS.md). O patrocínio não é um contrato de suporte.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Licença

O motor, os módulos e a consola são **AGPL-3.0-only**; o SDK, os conectores e os clientes são **Apache-2.0**. O código comercial é compilado em separado e não está neste repositório; licenciamento comercial: `enterprise@olivares.ai`. As contribuições exigem um sign-off DCO (`git commit -s`) e o [CLA](CLA.md).

> Fornecido **no estado em que se encontra**, sem garantia de qualquer tipo e sem responsabilidade por perda de dados, interrupção da atividade ou lucros cessantes. Consulte [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Todas as ferramentas de IA. Um só servidor. Qualquer navegador.</strong> · Ground truth para a IA empresarial · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
