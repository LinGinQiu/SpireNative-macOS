# SpireNative

简体中文 · [English](README.en.md)

SpireNative 为 Steam 版《杀戮尖塔 2》的 SpireAdvisor 提供原生推理后端。启动器准备 Mod、预热模型并通过 Steam 打开游戏。推理在本机运行，玩家无需安装 Python 或 PyTorch。

## 下载

[**SpireNative v1.2.0**](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.2.0) 适用于 **Steam 游戏 v0.115.0** 和标准单人模式，支持铁甲战士、静默猎手、故障机器人、储君、亡灵契约师和愚者。

| 平台 | 安装包 |
| --- | --- |
| Apple Silicon，macOS 13.3 或更新 | [macOS ZIP](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.2.0/SpireNative-v1.2.0-macOS-arm64.zip) |
| Windows 10/11 x64 | [Windows ZIP](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.2.0/SpireNative-v1.2.0-Windows-x64.zip) |

[SHA256SUMS.txt](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.2.0/SHA256SUMS.txt)。游戏仍为 v0.114.0 的玩家可使用 [旧版 macOS 安装包](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.0.0) 或 [旧版 Windows 安装包](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.1.1)。

## 安装

1. 把对应平台的 ZIP 完整解压到新文件夹。Windows 运行 `SpireNative.exe`，macOS 打开 `SpireNative.app`。
2. 等待启动器打开游戏，游玩期间保持启动器窗口打开。首次安装时，在游戏设置中启用 SpireAdvisor，并按提示重启游戏。
3. 进入标准单人模式，在 SpireAdvisor 设置里选择「自动匹配」。模型会随角色切换。

升级前先退出游戏并关闭旧版启动器。启动器可备份并升级本地 SpireAdvisor 1.8.0，同时保留设置。已有的兼容 SpireAdvisor 1.9.0 或官方工坊订阅可以复用。

Windows 缺少 Visual C++ x64 运行库时，启动器会下载并校验微软官方安装程序。macOS 安装包使用 ad hoc 签名。如果系统提示无法验证开发者，确认下载来源和校验值后，可在「系统设置 → 隐私与安全性」选择「仍要打开」。 [Apple 的首次打开说明](https://support.apple.com/zh-cn/102445)

## Windows 下载中断时续传

在保存 ZIP 的目录打开 PowerShell。下载断开时重新运行同一个命令，curl 会从已有文件大小继续下载。

```powershell
curl.exe --fail --location --continue-at - --output SpireNative-v1.2.0-Windows-x64.zip https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.2.0/SpireNative-v1.2.0-Windows-x64.zip
Get-FileHash .\SpireNative-v1.2.0-Windows-x64.zip -Algorithm SHA256
```

将输出的 SHA-256 与下载区的校验文件比对。macOS 上可在同一目录运行 `shasum -a 256 -c SHA256SUMS.txt`。

## 源码

Windows 启动器使用 Go，macOS 启动器使用 Swift。推理服务使用 Go、C/C++ 和 ONNX Runtime CPU。 [Windows 构建](SpireNative-Windows/README.md) · [macOS 构建](BUILD.md)

感谢 YuuLuo 的 SpireAdvisor 和 SpireNet。项目源码采用 MIT 许可。 [项目许可证](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES.md)
