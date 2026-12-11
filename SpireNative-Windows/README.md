# Windows x64 预览

以 Windows 10/11 x64、Steam 游戏 v0.115.0 和标准单人模式为目标。Windows 启动器使用控制台显示安装进度和推理状态。解压发行包后打开 `SpireNative.exe`，使用期间保持启动器窗口打开。包内的 [README.txt](README.txt) 写明了首次安装步骤。

## 构建

在 macOS 或 Linux 上准备 Go、Python 3、Git、`unzip` 和 Zig 0.15.2。按 [模型导出步骤](../BUILD.md) 使用 `--compact` 生成六个角色的 FP32 推理图和共享权重，并准备固定版本的 SpireAdvisor 源码与发布 ZIP。Windows 还需要 `onnxruntime-win-x64-1.20.1.zip`。[ONNX Runtime 1.20.1 发行版](https://github.com/microsoft/onnxruntime/releases/tag/v1.20.1)

在仓库根目录运行以下命令。

```bash
bash build_windows.sh /path/to/zig /path/to/onnxruntime-win-x64-1.20.1.zip \
  "$WORK/upstream" "$WORK/graphs" "$MOD_ZIP" "$WORK/SpireNative"
cd SpireNative-Windows
go test -v ./...
```

## 验证

`SpireNative.exe --check` 检查程序包、Steam 游戏版本、Mod 安装状态和推理端口。

正常启动时，如果 ONNX Runtime 缺少所需的 Visual C++ v14 x64 运行库，启动器会下载经过 SHA-256 校验的微软安装器。玩家在微软的安装窗口完成确认后，启动器继续打开游戏。`--check` 保持只读。 [微软运行库说明](https://learn.microsoft.com/zh-cn/cpp/windows/latest-supported-vc-redist/)

在隔离的 Wine 环境中，使用 Windows x64 程序测试了中文路径、非默认 Steam 库、首次安装、Steam 启动参数和推理进程退出。六个模型各通过 19 个观测的推理回归。Steam 游戏启动、Windows 首次打开提示和游戏内 HUD 仍需用 Windows 真机验证。
