<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Roadmap

What we are working on. There are no dates here, and the list can change. Something has shipped when it is in the
[changelog](../CHANGELOG.md).

## 1.0.6: repairs

No new features, and nothing you use changes.

- **Restarts.** Sessions come back after the machine reboots ([issue 364](https://github.com/olivaresai/olivares/issues/364)),
  and a command that was waiting for your approval says what happened to it
  ([issue 365](https://github.com/olivaresai/olivares/issues/365)).
- **Files.** The editor keeps a file's line endings ([issue 351](https://github.com/olivaresai/olivares/issues/351)) and the
  text you had not saved ([issue 337](https://github.com/olivaresai/olivares/issues/337)). Renaming or deleting a symbolic link
  acts on that link ([issue 341](https://github.com/olivaresai/olivares/issues/341)).
- **Backup.** A backup carries the SFTP host key ([issue 356](https://github.com/olivaresai/olivares/issues/356)) and the
  certificate settings ([issue 358](https://github.com/olivaresai/olivares/issues/358)). Folders work again after a restore on
  another server ([issue 335](https://github.com/olivaresai/olivares/issues/335)).
- **Installing and upgrading.** Every install ends with the address to open and the command for the setup token
  ([issue 346](https://github.com/olivaresai/olivares/issues/346)). The package repositories keep the previous release
  ([issue 384](https://github.com/olivaresai/olivares/issues/384)), and Alpine hosts upgrade
  ([issue 378](https://github.com/olivaresai/olivares/issues/378)).
- **SELinux.** Fewer denials with Claude Code, OpenCode and Codex
  ([issue 382](https://github.com/olivaresai/olivares/issues/382), [issue 321](https://github.com/olivaresai/olivares/issues/321)).
- **Speed.** Several Claude Code sessions of one person start at the same time
  ([issue 374](https://github.com/olivaresai/olivares/issues/374)), and typing in a very long session stays quick
  ([issue 375](https://github.com/olivaresai/olivares/issues/375)).

[All open issues](https://github.com/olivaresai/olivares/issues)

## 1.1.0: new things

These come first; part of the work is already written:

- **Files:** move them, see earlier versions, and compare two side by side.
- **Network:** a session asks you before it reaches an address that is blocked.
- **Console:** manage network folders and schedules from the browser.
- **Olivares AI Server:** turn speech into text on the machine itself.

These follow, in this release or in a later one:

- Restore one folder from a backup, without restoring the whole server.
- Save the prompts you repeat, and pick a skill by typing `/`.
- Have an agent watch a pull request and continue when a check or a review needs it. Publish to Forgejo and Gitea.
- Open a session of the server from Zed, JetBrains or VS Code.
- Use the console in Dutch or Polish, or with your own VS Code theme.

## The next twelve months

We keep up with the official AI tools as their vendors change them, with new Linux releases, and with security updates.
We make PostgreSQL faster when many people work at once. Olivares AI has no SOC 2 or ISO 27001 certificate today; we
plan to work toward both.

## What we do not plan to do

- Ask people to install a program on their computers. A browser is enough.
- Write our own version of a vendor's AI tool, or change the official one.
- Count people. No edition has a limit on them.
- Sell or bill AI usage. You use your own accounts, keys and models.
- Add required telemetry to Community.
- Replace your firewall. Your network decides which addresses a session can reach.

## Ask for something

Tell us in [Ideas](https://github.com/olivaresai/olivares/discussions/categories/ideas), or
[open an issue](https://github.com/olivaresai/olivares/issues/new/choose). [How decisions are made](../.github/GOVERNANCE.md).
