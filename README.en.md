# SpireNative

[简体中文](README.md) · English

SpireNative provides a native inference backend for SpireAdvisor in the Steam edition of Slay the Spire 2. The launcher sets up the mod, warms up the models, and opens the game through Steam. Inference runs locally without requiring Python or PyTorch.

## Downloads

For game **v0.115.0**, use the [desktop preview](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.2.0-preview.1). The stable releases in the table below target **v0.114.0**.

| Platform | Stable release | ZIP | Checksums |
| --- | --- | --- | --- |
| Windows 10/11 x64 | [v1.1.1](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.1.1) | [Windows ZIP (~421 MiB)](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.1.1/SpireNative-v1.1.1-Windows-x64.zip) | [SHA256SUMS.txt](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.1.1/SHA256SUMS.txt) |
| Apple Silicon, macOS 13.3 or later | [v1.0.0](https://github.com/LinGinQiu/SpireNative-macOS/releases/tag/v1.0.0) | [macOS ZIP](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.0.0/SpireNative-v1.0.0-macOS-arm64.zip) | [SHA256SUMS.txt](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.0.0/SHA256SUMS.txt) |

Both platforms support **Steam game version v0.114.0**, with the Ironclad, Silent, Defect, Regent, Necrobinder, and Fool in standard single-player.

Existing Windows v1.1.0 users can apply the 4.5 MiB startup update. [Download the update ZIP](https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.1.1/SpireNative-v1.1.0-Windows-x64-Startup-Update.zip)

## Installation

1. Extract the entire ZIP to a new folder. Run `SpireNative.exe` on Windows or open `SpireNative.app` on macOS.
2. Wait for the launcher to open the game and keep it open while playing. On first install, enable SpireAdvisor in the game settings and restart when prompted.
3. Start a standard single-player run and select automatic model matching in the SpireAdvisor settings.

To upgrade, close the game and the previous launcher first. You can reuse a compatible local installation of SpireAdvisor 1.8.0 or the official Steam Workshop subscription. If the launcher reports that the port is in use, stop the previous inference service and try again.

If Windows needs the Visual C++ x64 redistributable, the launcher downloads and verifies the official Microsoft installer. The macOS app is ad hoc signed. If macOS cannot verify the developer, confirm the source and checksum before opening the app from Privacy & Security in System Settings. [Apple's instructions for opening the app](https://support.apple.com/en-us/102445)

## Resume an interrupted Windows download

Open PowerShell in your download folder. If the connection drops, run the same curl command again to resume from the partially downloaded file.

```powershell
curl.exe --fail --location --continue-at - --output SpireNative-v1.1.1-Windows-x64.zip https://github.com/LinGinQiu/SpireNative-macOS/releases/download/v1.1.1/SpireNative-v1.1.1-Windows-x64.zip
Get-FileHash .\SpireNative-v1.1.1-Windows-x64.zip -Algorithm SHA256
```

Compare the SHA-256 output with the checksum file in the downloads table. On macOS, run `shasum -a 256 -c SHA256SUMS.txt` in the download folder.

## Source code

The Windows launcher uses Go and the macOS launcher uses Swift. The inference service uses Go, C/C++, and ONNX Runtime CPU. [Windows build instructions](SpireNative-Windows/README.md) · [macOS v1.0.0 build instructions](https://github.com/LinGinQiu/SpireNative-macOS/blob/v1.0.0/BUILD.md)

Thanks to YuuLuo for SpireAdvisor and SpireNet. This project's source code is MIT licensed. [License](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md)
