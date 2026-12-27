<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI est un serveur d’IA pour plusieurs personnes : une famille, une petite équipe ou une entreprise.** Installez-le une fois sur une machine Linux : chacun travaille avec Claude Code, Antigravity, OpenCode, Codex ou un modèle local depuis le navigateur.

Chaque personne a son identifiant, ses comptes et ses sessions. Le travail continue quand vous fermez l’ordinateur portable, et vous pouvez le reprendre sur votre téléphone.

[![version](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=version)](https://github.com/olivaresai/olivares/releases/latest)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-28282B)](../../LICENSING.md)
[![questions: Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · **Français** · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Une session Claude Code dans la console d’Olivares AI. Elle a corrigé une alerte de certificat qui arrivait en retard, modifié deux fichiers Go et lancé les tests. Un panneau à droite montre ses deux sous-agents, et la barre latérale trois autres sessions.">
</picture>

<sub>Une session Claude Code sur Olivares AI. L’outil, les modifications et les tests sont réels ; les paroles du modèle suivent un script.</sub>

</div>

## Installer

Sur le serveur Linux :

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

La première commande installe le paquet signé et démarre le service. La seconde affiche un jeton de configuration à usage unique.

1. Ouvrez `https://<serveur>:8443` sur n’importe quel ordinateur. Le navigateur affiche un avertissement une fois, car le serveur signe son propre certificat : `https://<serveur>:8443/trust` montre comment lui faire confiance. Si le serveur a un pare-feu, ouvrez le port 8443.
2. Collez le jeton et créez l’administrateur.
3. Dans **Outils d’IA**, installez un outil et connectez-vous. Une clé d’API ou un modèle local s’ajoute dans **Fournisseurs**.
4. Dans **Sessions**, choisissez un dossier et démarrez.

Testé sur AlmaLinux, Rocky Linux et RHEL 10, Fedora 44 et 45, Debian 12 et 13, Ubuntu 24.04 et 26.04, et openSUSE Leap 16 (avec [ses propres étapes](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**Autrement :** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/fr/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [dépôts apt, dnf et apk](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [une image de serveur prête à l’emploi](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [depuis les sources](../INSTALL-OTHER-WAYS.md#from-source) · [toutes les méthodes](../INSTALL-OTHER-WAYS.md)

## Ce qui change par rapport à un outil lancé avec `npx`

- **Linux confine chaque session.** Chacune a ses propres espaces de noms utilisateur, réseau et processus, avec Landlock et seccomp par-dessus. Si le serveur ne peut pas les mettre en place, la session ne démarre pas.
- **Vos clés d’API n’arrivent jamais à l’agent.** La clé reste sur le serveur. L’agent reçoit un jeton valable pour sa seule session.
- **Un serveur pour plusieurs personnes et les outils de plusieurs éditeurs.** Le nombre de personnes n’est pas limité. Commencez dans Claude Code et continuez dans OpenCode ou Codex : une nouvelle session démarre avec un résumé de la première, que vous pouvez modifier.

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

Nous installons chaque outil sans le modifier, depuis son éditeur ou l’ACP Registry. GLM Agent est un projet communautaire, pas un produit de Z.ai. Les modèles locaux passent par Ollama, vLLM, llama.cpp ou LM Studio. À côté de l’agent, vous avez des terminaux sur le serveur, les fichiers, le diff de chaque modification et Git jusqu’à la pull request. Vous répondez à ses questions depuis le navigateur, un seul interrupteur arrête toutes les sessions, et un registre signé garde ce qui a été exécuté. [Ce que chaque outil sait faire](https://docs.olivares.ai/fr/reference/supported-tools/).

## Ce qu’il ne fait pas

- **Il n’apporte pas d’IA à lui.** Vous utilisez vos abonnements, vos clés d’API ou vos propres modèles, et vous payez directement leurs éditeurs.
- **Il n’exécute pas de sessions sur macOS ou Windows tout seul.** Il lui faut alors Docker Desktop ou WSL 2.
- **Ce n’est pas un pare-feu.** Une session atteint ce que votre réseau la laisse atteindre, sauf le serveur lui-même.
- **Il ne cache pas une connexion personnelle à son propre outil.** Quand vous vous connectez à Claude Code avec votre abonnement, cette connexion est conservée dans votre dossier privé sur le serveur, comme sur votre ordinateur.
- **Ce n’est pas le plus rapide pour une personne seule sur un portable.** Dans ce cas, utilisez directement l’outil de l’éditeur.

## Éditions

- **Olivares AI Community**, gratuite et open source : tout ce qui est sur cette page.
- **Olivares AI Engineer**, 19 $US par mois : plusieurs sessions sur un écran, fournisseurs et dossiers partagés, règles, skills, connaissances et limites d’utilisation.
- **Olivares AI Business**, 99 $US par mois : connexion avec l’identité de votre entreprise, départements, coût par personne et preuves pour les audits.

Le prix est par serveur, jamais par personne. [Comparer](https://olivares.ai/fr/pricing). Pour plusieurs organisations, ou un site sans internet, il y a Olivares AI Enterprise, sur contrat.

## Posez une question, ou dites-nous où ça s’est arrêté

- Une question, ou une installation bloquée : [Discussions](https://github.com/olivaresai/olivares/discussions)
- Un bug : [ouvrez une issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Une vulnérabilité : en privé, comme l’indique [`SECURITY.md`](../../SECURITY.md)

## Plus

[Démarrage rapide](https://docs.olivares.ai/fr/start/quickstart/) · [Documentation](https://docs.olivares.ai/fr/) · [Modèle de sécurité](https://docs.olivares.ai/fr/explanation/security/security-model/) · [Architecture](../ARCHITECTURE.md) · [Feuille de route](../ROADMAP.md) · [Changements](../../CHANGELOG.md) · [Contribuer](../../.github/CONTRIBUTING.md) · [Soutenir](https://github.com/sponsors/olivaresai)

Olivares AI Community n’a pas besoin de clé de licence et n’envoie pas de télémétrie. Le serveur et la console sont sous AGPL-3.0 ; le SDK, les connecteurs et les clients sont sous Apache-2.0 ([licences](../../LICENSING.md)). Il est fourni sans garantie ([avertissement](../../DISCLAIMER.md)).
