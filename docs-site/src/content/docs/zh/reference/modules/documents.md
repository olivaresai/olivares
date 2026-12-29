---
title: 文档
description: 使用 MarkItDown 在本地转换为 Markdown；保留原始文件，支持可选本地 OCR。
---

**版本：** 所有版本，从 Olivares AI Community 起。

使用 MarkItDown 在本地转换为 Markdown；保留原始文件，支持可选本地 OCR。

PDF、DOCX、PPTX、XLSX、HTML、CSV、JSON、XML、EPUB 和 ZIP 文档由 Microsoft MarkItDown 在本地完成转换。可在会话编辑器中附加文件、上传至“我的文件”，或在会话文件夹内通过 `@path`（路径含空格时用 `@"path with spaces.pdf"`）引用文档。智能体将收到的 Markdown 视为不可信文档内容。在未开启 OCR 时，图片附件保持原生图片传递方式。

转换会保留原始文件，并在其旁边生成配套的 Markdown 文件；会话上传与引用使用唯一文件名，以免覆盖既有文件。文档模块在新安装环境中默认启用，可在“设置 > 模块”中关闭。当模块被禁用或缺少转换器时，显式上传和 CLI 转换都会被拒绝。此前已转换的附件仍可继续访问。

只有二进制文档引用（PDF、DOCX、PPTX、XLSX、EPUB 和 ZIP）会自动展开；JSON 等文本格式保持纯文本。若某个引用无法安全打开、转换或生成配套 Markdown，消息会按原文发送而不作展开。转换后内容中的引用绝不会递归展开。

在引擎主机上运行 `olivares files convert report.pdf` 会创建 `report.pdf.md` 并输出其路径；`--json` 输出 `{"path":"..."}`。已存在的配套文件绝不会被替换。退出码：0 表示成功，1 表示转换失败，2 表示参数无效。

内置转换器无权访问网络、插件或提供商凭据。引擎仅通过 stdin 传入受限的文档字节流，而非用户目录。要求 Linux Landlock ABI 3 或更高版本以及离线系统调用过滤器。在 SELinux 处于 enforcing 模式的系统上，以及在启用 AppArmor 的 Debian 和 Ubuntu 上，转换器还会在专属的域或配置文件（`olivares_documents_t`、`olivares-documents`）中运行；`olivares doctor` 在 `document-converter-confinement` 中报告其状态，自定义 AppArmor 规则请写入 `/etc/apparmor.d/local/olivares-documents`。转换输入与输出上限均为 64 MiB。转换进程受 30 秒实际运行时间、25 秒 CPU 时间及 768 MiB 地址空间限制。配置 OCR 后，发往 OCR 端点的每一页最多 60 秒（其中连接上限 5 秒），含 OCR 在内的整次转换在 120 秒时截止。编辑器最多可附加 64 MiB 的文档；图片仍保持工具的 3.75 MiB 上限。缺少格式依赖、隔离受限失败以及非扫描格式返回空结果均会报错。

Server ISO 与容器镜像内置了来自 `modules/documents/requirements.txt` 的哈希锁定 Python 依赖闭包，转换期间不会安装任何 Python 包。MarkItDown 采用 MIT 许可证；各依赖项的许可证随已安装发行版元数据一同提供。

## Scanned pages and OCR

OCR 为可选功能，默认关闭。管理员在引擎现有的 `OLIVARES_SOURCES_CONFIG` JSON 文件中设置 `document_ocr` 后，可在“设置 > 模块”中启用 Scanned documents (OCR)。关闭 OCR 会恢复纯 MarkItDown 转换并阻止发送 OCR 请求。文档模块仍是唯一的转换通道，可在“设置 > 模块”中禁用。例如，使用已部署模型的摘要将该字段合并到上述文件中：

```json
{
  "document_ocr": {
    "endpoint": "http://127.0.0.1:10000/v1",
    "model": "Unlimited-OCR-2@sha256:<64 lowercase hex digits>"
  }
}
```

启用该项设置前，请先通过部署环境的模型置备流程部署 Unlimited-OCR 2。使用 SHA-256 校验并固定模型权重，然后通过 SGLang 以匹配摘要限定的 `--served-model-name` 提供该不可变快照。转换过程（包括会话启动时）绝不会安装软件包或下载权重。端点由管理员控制；服务别名仅声明该部署所固定的快照，并非对远端权重的证明。模型代码与权重均采用 MIT 许可证。所需的 SGLang wheel 与 GPU 配置请遵循[上游部署说明](https://github.com/baidu/Unlimited-OCR)。CPU 推理仅适用于单页测试。

只有不含文本的页面才会送往 OCR。离线辅助进程会检测 PDF 文本层，并使用已打包的 PDF 依赖渲染无文本页面；图片的解码与缩放也在同一受限辅助进程中完成。开启 OCR 后，PDF 的配套 Markdown 会保留页码与原有文本页。未配置端点时，PDF 沿用原有的 MarkItDown 输出与限制；提取不到文本的 PDF 会返回具名错误 `this page has no text layer; OCR is off (Settings > Modules)`，且不会发起任何网络请求。在配置好 OCR 且文档模块处于运行状态之前，图片附件维持原生传递；配置 OCR 后，智能体会收到图片对应的配套 Markdown。

端点必须使用环回地址、`localhost` 或分配给当前引擎主机的字面 IP 地址；远程 OCR 端点会被拒绝。代理与重定向均已禁用，URL 中的凭据、查询字符串与片段也会被拒绝。端点故障、空响应或输出超限都会以具名错误拒绝转换。输入与输出上限仍为 64 MiB；渲染后的图片长边不超过 2048 像素。

本地 CLI 转换走同一路径：`olivares files convert scan.pdf --ocr-endpoint http://127.0.0.1:10000/v1 --ocr-model Unlimited-OCR-2@sha256:<digest>`。端点必须位于本地；模型标志仅声明已置备的快照，不会校验服务端实际加载的权重。不传标志时 OCR 关闭。两种模式下均保留原始文件。
