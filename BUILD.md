# 构建与回归

在 Apple Silicon Mac 上构建。开发工具为 Xcode Command Line Tools、Go 1.22 或更高、Python 3.11 和 Git。Python 依赖用于导出和测试模型。

## 准备输入

下载官方发布资产，并分别保存到本地。模型的文件名和 SHA-256 以 [model-audit.json](SpireNative-Model-Downloader/model-audit.json) 为准。

- `onnxruntime-osx-arm64-1.20.1.tgz`。[ONNX Runtime 发行版](https://github.com/microsoft/onnxruntime/releases/tag/v1.20.1)
- `SpireAdvisor-v1.9.0-STS2-v0.115.0.zip`。[SpireAdvisor 发行版](https://github.com/YuuLuo/spire-advisor/releases/tag/v1.9.0)
- 六份原始 `*-ema.pt`，放在同一个目录。[SpireNet v2.1 模型](https://github.com/YuuLuo/spirenet/releases/tag/v2.1)

从本仓库根目录执行以下命令。把前三个路径替换为上述文件和目录的绝对路径。

```bash
ORT_TGZ=/absolute/path/to/onnxruntime-osx-arm64-1.20.1.tgz
MOD_ZIP=/absolute/path/to/SpireAdvisor-v1.9.0-STS2-v0.115.0.zip
WEIGHTS=/absolute/path/to/weights
WORK="$(mktemp -d "${TMPDIR:-/tmp}/spirenative-build.XXXXXX")"
git clone --depth 1 --branch v1.9.0 https://github.com/YuuLuo/spire-advisor.git "$WORK/upstream"
python3.11 -m venv "$WORK/venv"
PYTHON="$WORK/venv/bin/python"
"$PYTHON" -m pip install -r requirements-export.txt
"$PYTHON" -B SpireNative-Game-Preview/export_models.py "$WORK" "$WEIGHTS" "$WORK/graphs" --compact
bash build_release.sh "$ORT_TGZ" "$WORK/upstream" "$WORK/graphs" "$MOD_ZIP" "$WORK/SpireNative.app"
```

导出程序检查 checkpoint 哈希，并用角色对应的合成观测对照 Torch 与 ONNX 输出。`--compact` 为每个角色导出 64 槽位和 192 槽位两张 FP32 图，共用一份权重文件。macOS 和 Windows 的推理服务根据每个局面的 token、动作和实体容量选图。编译脚本检查推理库、Mod 和上游 commit。生成的 macOS 应用使用 ad hoc 签名。

## 测试和打包

以下测试使用临时 Steam 安装和本地随机端口。六角色回放使用合成观测。

```bash
APP="$WORK/SpireNative.app"
RUNTIME="$APP/Contents/Resources/Runtime"
ONECLICK="$PWD/SpireNative-OneClick"
xcrun swiftc -O -target arm64-apple-macosx13.3 \
  "$ONECLICK/Deployment.swift" "$ONECLICK/Backend.swift" "$ONECLICK/DeploymentChecks.swift" \
  -o "$WORK/check-deployment"
"$WORK/check-deployment" "$APP" --network
"$PYTHON" -B SpireNative-Game-Preview/test_model_roster.py "$RUNTIME" "$WORK/upstream" "$WEIGHTS"

mkdir -p "$WORK/dist"
cd "$WORK/dist"
ditto -c -k --norsrc --keepParent "$APP" SpireNative-STS2-v0.115.0-macOS-arm64.zip
shasum -a 256 SpireNative-STS2-v0.115.0-macOS-arm64.zip > SHA256SUMS.txt
```
