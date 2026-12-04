---
title: Claude 智能体确认
description: 受管智能体的线程事件，以及由人批准或拒绝待处理的工具确认。
---

**版本：** 所有版本，从 Olivares AI Community 起。

`claude-agents` 提供受管智能体的工具确认后端。全新安装时它**默认关闭**，并且需要
[治理](/zh/reference/modules/vi-governance/)模块。它的描述符是 `olivares.claude-agents`，
API 路由位于 `/v1/m/claude-agents/` 之下。

该模块读取会话的线程事件，并允许人批准或拒绝待处理的工具确认。它使用治理模块的审批状态机；
启用此模块不会启动任何智能体，也不会自动批准其工具。决定会针对会话和工具调用的脱敏指纹进行
审计，决定记录中不会保存原始的工具负载。

读取事件需要 `governance:approval:read`。确认需要 `governance:approval:admin` 和稳定的人类
用户身份；系统令牌不能确认工具。没有线程事件来源时，事件列表为空；已接入的来源出错时，会作为
上游（upstream）故障报告。

使用控制台中的 **设置 > 模块**，或使用 CLI：

```sh
olivares modules ls
olivares modules on claude-agents
olivares modules off claude-agents
```

审批模型见[治理](/zh/reference/modules/vi-governance/)，会话运行时见
[实时运行与会话](/zh/reference/modules/ii-sessions/)。
