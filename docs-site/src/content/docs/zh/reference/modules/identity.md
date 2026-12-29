---
title: 身份
description: 只读的身份态势和工作负载身份联合（WIF），可与治理模块分别选择。
---

**版本：** 所有版本，从 Olivares AI Community 起。

`identity` 是只读的身份态势模块。全新安装时它**默认选中**，并且需要
[治理](/zh/reference/modules/vi-governance/)模块。它的描述符是 `olivares.identity-console`；
可选择的名称和 API 命名空间都是 `identity`。与治理模块共用同一个软件包，并不意味着它与治理
是同一个模块。

控制台的**人员**页面显示每个人、其角色和最近活动：

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="人员：每个人的角色、AI 工具账户和最近活动，旁边是每个角色可以执行的操作。">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="人员：每个人的角色、AI 工具账户和最近活动，旁边是每个角色可以执行的操作。">

所有版本都在 `/v1/m/identity/sso` 提供使用组织身份提供商登录的连接状态；配置该提供商属于 Olivares AI Business。工作负载身份联合（WIF）、外部密钥态势和工作区驻留需要 Olivares AI Business：低于 Olivares AI Business 时，它们的路由（`/v1/m/identity/wif`、`/v1/m/identity/external-keys` 和 `/v1/m/identity/residency`）返回 `403 edition_required` 并指明 Olivares AI Business，控制台会隐藏对应的视图。由治理模块提供的托管身份生命周期同样属于 Olivares AI Business，见本页末尾。选择 `identity` 不会给 Olivares AI Community 构建增加 Olivares AI Business 能力。

在 Olivares AI Business 中，当有实时来源可用时，WIF 图会区分声明的配置和观测到的配置。
证书是否存在以布尔值表示；响应不会暴露证书正文、提供商密钥或身份令牌。

这些是只读视图。它们不会创建或编辑提供商的联合对象。未配置的态势提供方会报告其可用性和
原因；声明图为空，并不能证明已经配置了实时联合。这些路由需要 `governance:idposture:read`。

使用控制台中的 **设置 > 模块**，或使用 CLI：

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

托管身份生命周期和目录授权是 Olivares AI Business 的治理能力。态势命令见
[CLI 参考](/zh/reference/cli/#command-olivares-identity)。

使用 Olivares AI Business 时，`olivares identity wif` 会读取联合图。
