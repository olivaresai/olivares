---
title: "实时接入"
description: >-
  服务器中把运行中会话的事实传给其他模块的部分。它从不传递提示词、回答或文件的内容。
---

**版本：** 所有版本，从 Olivares AI Community 起。

实时接入把运行中会话的事实传给其他模块。它没有自己的页面，也没有自己的 API，会话并不需要它。
管理员可以在**设置 > 模块**中打开或关闭它。

| 传递的内容 | 谁使用 | 何时 |
|---|---|---|
| 会话所用事物的名称：文件路径、去掉查询部分的网址、程序名称、MCP 工具 | Olivares AI Engineer 的护栏，它们在这些名称中查找机密和个人数据 | 仅在你打开它时 |
| 服务器自己发起的模型调用的成本 | 控制台中的成本数字 | 始终 |

它只传递名称和数字。提示词、回答、文件和命令的内容留在原处。

## 在名称中查找机密

如果 Olivares AI Engineer 是从软件包安装的，请在服务器上设置该变量并重启服务器：

```bash
echo 'OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

之后，护栏可以发现文件路径中的机密。它们无法发现文件、提示词或回答内部的机密，因为实时接入不传递这些内容。

## 相关页面

- [所有模块](/zh/reference/modules/overview/)
- [环境变量](/zh/reference/configuration/)
