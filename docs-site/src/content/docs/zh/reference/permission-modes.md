---
title: 会话权限
description: 会话可以使用的权限，每种权限交给 Claude Code、Codex、OpenCode、Grok Build 和 Antigravity 什么，以及工具会改为询问的场合。
---

每个会话都在一种权限下运行。你可以在新建会话的表单中按名称选择，也可以在**设置 → 权限**中选择，
或者使用 `olivares session start --permission <name>`。这些名称在各处都一样。

## 默认值

会话默认使用**编辑文件并运行命令**：智能体在会话文件夹中读取、编辑文件并运行命令，无需询问，
其他任何工具都会被拒绝。默认值永远不会是**完全访问**。完全访问必须有意选择，只针对一个会话，
并且只有管理会话的人才能选择。

## 文件夹的默认值

文件夹可以保存其会话启动时使用的权限。在**工作区**中打开该文件夹，选择**默认权限**并保存。当你
没有指定权限时，新建会话表单和 `olivares session start` 会使用它，并说明这一点。你自己指定权限，
或用 `--template` 指定模板，则以你的指定为准。把**完全访问**设为某个文件夹的默认值，所需的权限与
以完全访问运行相同，并且每次更改都会记录到审计台账中。新建会话表单会以警告样式提供完全访问
默认值；命令行没有屏幕来显示警告，所以 `olivares session start` 只有在使用 `--permission full`
时，才会从文件夹以完全访问启动。

## 每种权限的作用

下表列出会话启动时交给每个工具的内容，使用的是工具自己的说法。它是根据构建启动命令的代码写出的，
所以它就是实际的启动方式。

<!-- permission-table:start -->
| 权限 | 作用 | Claude Code | Codex | OpenCode | Grok Build | Antigravity |
|---|---|---|---|---|---|---|
| **只读**<br>`read-only` | 读取和规划。拒绝一切更改。 | `--permission-mode plan` | `sandbox read-only`, `approval on-request` | `permission deny` | `sandbox read-only`, `mode plan` | `mode default` |
| **受监督**<br>`supervised` | 在每个非读取操作之前询问。 | `--permission-mode default` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **自动接受编辑**<br>`auto-accept-edits` | 无需询问即可读取和编辑文件。其他一切都会询问。 | `--permission-mode acceptEdits` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **编辑文件并运行命令**（默认）<br>`edits-and-commands` | 无需询问即可读取、编辑文件并运行命令。其他工具被拒绝。 | `--permission-mode dontAsk`, `--allowedTools Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **自动**<br>`auto` | 由工具自己经过审查的自动模式决定。没有自动模式的工具会询问，与“受监督”相同。需要运行管理权限。 | `--permission-mode auto` | 没有自动模式：询问，与“受监督”相同 (`sandbox workspace-write`, `approval untrusted`) | 没有自动模式：询问，与“受监督”相同 (`permission ask`) | 没有自动模式：询问，与“受监督”相同 (`sandbox workspace`, `mode default`) | 没有自动模式：询问，与“受监督”相同 (`mode default`) |
| **完全访问**<br>`full` | 没有任何询问。Olivares AI 仍会限制该会话，并记录每一个操作。需要运行管理权限。 | `--permission-mode bypassPermissions` | `sandbox danger-full-access`, `approval untrusted` | `permission ask` | `mode default` | `mode default` |
<!-- permission-table:end -->

## 如何阅读这张表

- **旧名称仍然有效。** `ask` 就是 `supervised`，`edits-only` 就是 `auto-accept-edits`。
- **自动**是工具自己经过审查的自动模式。只有 Claude Code 有这种模式。使用其他工具的会话会在每个
  操作之前询问，与“受监督”相同，表中对应的单元格也这样写明。自动与除完全访问之外的所有权限一样，
  启动时没有自己的审批：工具的审查、你的实时策略、紧急停止开关和审计台账都适用于它的行为。
- **完全访问**会去掉所有提示。Olivares AI 仍然会限制该会话、应用你的策略，并记录每一个操作。
  自带沙箱的工具在完全访问下会不使用沙箱运行，因为 Olivares AI 会从外部限制它们。
- **Claude Code 以外的工具**从 Olivares AI 获得审批。当其中某个工具请求执行操作时，Olivares AI
  按权限作答：在“只读”下拒绝；在“编辑文件并运行命令”下，对任何不是读取、文件编辑或命令的操作
  拒绝；权限规定要询问时，向人询问；其余情况则由你的实时策略决定。因此，单元格里的原生 `ask`，
  比如 Codex 上的“自动接受编辑”或完全访问，并不表示会询问你：由 Olivares AI 作答。
- **Codex 的沙箱**，是表中在 Codex 能够运行它的主机上显示的那个。在无法运行的主机上，Olivares AI
  会自己限制会话，并在不带 Codex 自有沙箱的情况下启动 Codex；表中不会显示这一点。
- **Antigravity** 没有自己的只读模式，因此在“只读”下它的单元格也是 `mode default`。Olivares AI 会拒绝它
  请求的更改，会话也无法写入自己的文件夹。
