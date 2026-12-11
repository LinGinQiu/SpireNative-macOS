import AppKit
import Foundation

private func findSteam() -> URL? {
    let id = "com.valvesoftware.steam"
    let workspace = NSWorkspace.shared
    let candidates = [workspace.urlForApplication(toOpen: steamGameURL),
                      workspace.urlForApplication(withBundleIdentifier: id),
                      URL(fileURLWithPath: "/Applications/Steam.app"),
                      FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Applications/Steam.app")]
    return candidates.compactMap { $0 }.first { Bundle(url: $0)?.bundleIdentifier == id }
}

@main
struct Launcher {
    static func main() {
        guard let resources = Bundle.main.resourceURL else { exit(1) }
        let deployment = Deployment(resources: resources)
        if CommandLine.arguments.dropFirst() == ["--check"] {
            do {
                try deployment.verifyRuntime()
                guard findSteam() != nil else { throw DeploymentIssue.steamUnavailable }
                let game = try deployment.findGame()
                print("steam installed")
                print("game \(game.version)")
                print("mod \(try deployment.inspectAdvisor(game).rawValue)")
                if deployment.allCharacters { print("native models \(standardCharacterFlags.count)") }
                switch probeBackend(allCharacters: deployment.allCharacters) {
                case .free: print("backend free")
                case .compatible: print("backend compatible")
                case .occupied: print("backend occupied")
                }
            } catch {
                fputs("\(error.localizedDescription)\n", stderr)
                exit(1)
            }
            return
        }
        let application = NSApplication.shared
        let controller = LauncherWindow(deployment: deployment)
        application.setActivationPolicy(.regular)
        application.delegate = controller
        withExtendedLifetime(controller) { application.run() }
    }
}

final class LauncherWindow: NSObject, NSApplicationDelegate {
    private let deployment: Deployment
    private let backend = Backend()
    private let work = DispatchQueue(label: "spirenative.launch")
    private var window: NSWindow!
    private let heading = NSTextField(labelWithString: "")
    private let message = NSTextField(wrappingLabelWithString: "")
    private let retry = NSButton(title: "重试", target: nil, action: nil)
    private let spinner = NSProgressIndicator()
    private var approvedSetup: AdvisorSetup?

    init(deployment: Deployment) {
        self.deployment = deployment
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let quit = NSMenuItem(title: "退出 SpireNative", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        let appMenu = NSMenu()
        appMenu.addItem(quit)
        let rootMenu = NSMenu()
        let item = NSMenuItem()
        item.submenu = appMenu
        rootMenu.addItem(item)
        NSApp.mainMenu = rootMenu

        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 232),
                          styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
        window.title = "SpireNative"
        window.isReleasedWhenClosed = false
        heading.font = .systemFont(ofSize: 24, weight: .semibold)
        message.font = .systemFont(ofSize: 14)
        message.textColor = .secondaryLabelColor
        message.maximumNumberOfLines = 0
        message.preferredMaxLayoutWidth = 408
        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.isDisplayedWhenStopped = false
        retry.target = self
        retry.action = #selector(retryLaunch)
        retry.bezelStyle = .rounded
        retry.keyEquivalent = "\r"

        let row = NSStackView(views: [spinner, retry])
        row.orientation = .horizontal
        row.alignment = .centerY
        let hint = NSTextField(labelWithString: "关闭此窗口会停止由它启动的推理服务。")
        hint.font = .systemFont(ofSize: 12)
        hint.textColor = .tertiaryLabelColor
        let content = NSStackView(views: [heading, message, row, hint])
        content.orientation = .vertical
        content.alignment = .leading
        content.spacing = 11
        content.translatesAutoresizingMaskIntoConstraints = false
        window.contentView?.addSubview(content)
        if let view = window.contentView {
            NSLayoutConstraint.activate([
                content.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 26),
                content.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -26),
                content.topAnchor.constraint(equalTo: view.topAnchor, constant: 26),
                message.widthAnchor.constraint(equalTo: content.widthAnchor)
            ])
        }
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        launch()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationWillTerminate(_ notification: Notification) {
        work.sync { backend.stop() }
    }

    @objc private func retryLaunch() {
        launch(approved: approvedSetup)
    }

    private func progress(_ title: String, _ detail: String) {
        heading.stringValue = title
        message.stringValue = detail
        retry.isHidden = true
        spinner.startAnimation(nil)
    }

    private func showError(_ error: Error) {
        switch error as? DeploymentIssue {
        case .settingsConflict:
            approvedSetup = .updateSettings
            heading.stringValue = "确认连接设置"
            retry.title = "备份并切换连接"
        case .modUpgrade:
            approvedSetup = .upgradeMod
            heading.stringValue = "升级 SpireAdvisor"
            retry.title = "备份并升级"
        default:
            approvedSetup = nil
            heading.stringValue = "启动需要处理"
            retry.title = "重试"
        }
        message.stringValue = error.localizedDescription
        retry.isHidden = false
        spinner.stopAnimation(nil)
    }

    private func launch(approved: AdvisorSetup? = nil) {
        progress("正在检查游戏", "正在核对 Steam 安装、Mod 和原生模型。")
        guard let steam = findSteam() else {
            showError(DeploymentIssue.steamUnavailable)
            return
        }
        work.async { [self] in
            do {
                let game = try deployment.findGame()
                try deployment.verifyRuntime()
                if probeBackend(allCharacters: deployment.allCharacters) == .occupied { throw DeploymentIssue.portOccupied }
                let running = NSRunningApplication.runningApplications(withBundleIdentifier: gameBundleID).first
                let setup = try deployment.prepareAdvisor(game, gameRunning: running != nil,
                                                          approved: approved)
                DispatchQueue.main.async { [self] in
                    progress("正在启动推理", "正在预热默认模型。")
                }
                try backend.start(runtime: deployment.runtime)
                DispatchQueue.main.async { [self] in
                    openGame(through: steam, firstUse: setup == .install || setup == .createSettings)
                }
            } catch {
                DispatchQueue.main.async { [self] in showError(error) }
            }
        }
    }

    private func openGame(through steam: URL, firstUse: Bool) {
        if let running = NSRunningApplication.runningApplications(withBundleIdentifier: gameBundleID).first,
           running.activate(options: []) {
            showReady(firstUse: firstUse)
            return
        }
        NSWorkspace.shared.open([steamGameURL], withApplicationAt: steam,
                                configuration: NSWorkspace.OpenConfiguration()) { [self] _, error in
            DispatchQueue.main.async {
                if error == nil { self.showReady(firstUse: firstUse) }
                else { self.showError(DeploymentIssue.steamUnavailable) }
            }
        }
    }

    private func showReady(firstUse: Bool) {
        heading.stringValue = "推理服务已就绪"
        if firstUse {
            message.stringValue = "SpireAdvisor 已就绪。首次使用请在游戏设置里启用 Mod，并按游戏提示重启。"
        } else if deployment.allCharacters {
            message.stringValue = "进入标准单人游戏即可使用。SpireAdvisor 的模型设置可选「自动匹配」。"
        } else {
            message.stringValue = "切回游戏，进入标准单人铁甲战士即可使用。"
        }
        spinner.stopAnimation(nil)
        retry.isHidden = true
    }
}
