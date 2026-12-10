# SpireNative

SpireNative 给 Steam 版《杀戮尖塔 2》的 SpireAdvisor 提供 Apple Silicon 原生推理后端。启动器准备 Mod、加载模型，再通过 Steam 打开游戏。推理在本机运行，玩家无需安装 Python 或 PyTorch。

## 安装

适用于 **Apple Silicon Mac、macOS 13.3 或更高、Steam 游戏 v0.114.0**。支持标准单人模式的铁甲战士、静默猎手、故障机器人、储君、亡灵契约师和愚者。

1. 从项目的 **Releases** 下载 `SpireNative-v1.0.0-macOS-arm64.zip` 和 `SHA256SUMS.txt`。在下载目录用 `shasum -a 256 -c SHA256SUMS.txt` 验证 ZIP。
2. 解压并打开 `SpireNative.app`。当前版本使用 ad hoc 签名。如果 macOS 提示无法验证开发者，确认下载来源和校验值后，可在「系统设置 → 隐私与安全性」中为该 App 选择「仍要打开」。 [Apple 的首次打开说明](https://support.apple.com/zh-cn/102445)
3. 保持启动器窗口打开。首次安装时，在游戏里启用 SpireAdvisor，并按游戏提示重启。
4. 进入标准单人模式。在 SpireAdvisor 设置中选择「自动匹配」，模型会随角色切换。

兼容的 SpireAdvisor 1.8.0 本地安装或官方创意工坊订阅可以复用。若启动器提示端口占用，结束已有的 SpireAdvisor 推理服务后重试。

## 源码

启动器使用 Swift，模型服务使用 Go、C/C++ 和 ONNX Runtime CPU。[构建与回归](BUILD.md)

感谢 YuuLuo 的 SpireAdvisor 和 SpireNet。项目使用 MIT 许可。 [项目许可证](LICENSE) · [上游项目与许可证](THIRD_PARTY_NOTICES.md)
