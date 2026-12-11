import Darwin
import Foundation

private struct CheckFailed: Error {
    let message: String
}

private func check(_ condition: Bool, _ message: String) throws {
    if !condition { throw CheckFailed(message: message) }
}

@main
struct DeploymentChecks {
    static func main() throws {
        let args = Array(CommandLine.arguments.dropFirst())
        guard let app = args.first else { throw CheckFailed(message: "Supply a built SpireNative.app") }
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("spirenative-install-\(UUID())")
        let resources = URL(fileURLWithPath: app).appendingPathComponent("Contents/Resources")
        let steam = root.appendingPathComponent("Steam")
        let library = root.appendingPathComponent("Steam Volume")
        let primary = steam.appendingPathComponent("steamapps")
        let secondary = library.appendingPathComponent("steamapps")
        let game = secondary.appendingPathComponent("common/Slay the Spire 2/SlayTheSpire2.app")
        let metadata = game.appendingPathComponent("Contents/Resources")
        defer { try? FileManager.default.removeItem(at: root) }
        try FileManager.default.createDirectory(at: primary, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: metadata, withIntermediateDirectories: true)
        try "\"path\"\t\"\(library.path)\"\n".write(to: primary.appendingPathComponent("libraryfolders.vdf"),
                                                     atomically: true, encoding: .utf8)
        try "\"installdir\"  \"Slay the Spire 2\"\n".write(to: secondary.appendingPathComponent("appmanifest_2868840.acf"),
                                                       atomically: true, encoding: .utf8)
        let gameInfo = ["CFBundleIdentifier": gameBundleID, "CFBundlePackageType": "APPL"]
        let plist = try PropertyListSerialization.data(fromPropertyList: gameInfo, format: .xml, options: 0)
        try plist.write(to: game.appendingPathComponent("Contents/Info.plist"))
        let release = metadata.appendingPathComponent("release_info.json")
        try Data(#"{"version":"v0.115.0"}"#.utf8).write(to: release)

        let sharedConfig = root.appendingPathComponent("Support/SpireAdvisor.config.json")
        let tool = Deployment(resources: resources, steam: steam, userConfig: sharedConfig)
        try tool.verifyRuntime()
        let found = try tool.findGame()
        let first = try tool.inspectAdvisor(found)
        try check(first == .install && found.app.path == game.path, "secondary Steam library discovery")
        do {
            try tool.prepareAdvisor(found, gameRunning: true, approved: nil)
            throw CheckFailed(message: "installed Mod while game was open")
        } catch DeploymentIssue.gameInUse {}

        let installed = try tool.prepareAdvisor(found, gameRunning: false, approved: nil)
        let afterward = try tool.inspectAdvisor(found)
        try check(installed == .install && afterward == .ready, "clean install and local back-end settings")
        let originalDLL = try Data(contentsOf: tool.sourceMod.appendingPathComponent("SpireAdvisor.dll"))
        let installedDLL = try Data(contentsOf: found.advisor.appendingPathComponent("SpireAdvisor.dll"))
        try check(originalDLL == installedDLL, "Mod binary bytes")

        let modManifest = found.advisor.appendingPathComponent("SpireAdvisor.json")
        let oldManifest = Data(#"{"id":"SpireAdvisor","version":"1.8.0"}"#.utf8)
        let oldConfig = Data(#"{"auto_manage_server":true,"autoplay_enabled":true,"custom":"keep"}"#.utf8)
        try oldManifest.write(to: modManifest)
        try oldConfig.write(to: found.config)
        do {
            try tool.prepareAdvisor(found, gameRunning: false, approved: .updateSettings)
            throw CheckFailed(message: "upgraded Mod without matching approval")
        } catch DeploymentIssue.modUpgrade {}
        let upgrade = try tool.prepareAdvisor(found, gameRunning: false, approved: .upgradeMod)
        let afterUpgrade = try tool.inspectAdvisor(found)
        try check(upgrade == .upgradeMod && afterUpgrade == .ready, "upgraded Mod is ready")
        let appFiles = try FileManager.default.contentsOfDirectory(at: found.mods.deletingLastPathComponent(),
                                                                   includingPropertiesForKeys: nil)
        guard let oldMod = appFiles.first(where: { $0.lastPathComponent.hasPrefix(".spirenative-mod-backup-") }) else {
            throw CheckFailed(message: "old Mod backup missing")
        }
        let savedConfig = try Data(contentsOf: oldMod.appendingPathComponent("SpireAdvisor.config.json"))
        let upgradedConfig = try String(contentsOf: found.config, encoding: .utf8)
        try check(savedConfig == oldConfig && upgradedConfig.contains(#""keep""#), "upgrade backed up and preserved settings")

        let ready = Data(#"{"server_host":"localhost","auto_manage_server":false,"autoplay_enabled":true,"custom":"keep"}"#.utf8)
        try ready.write(to: found.config)
        let reuse = try tool.prepareAdvisor(found, gameRunning: true, approved: nil)
        let unchanged = try Data(contentsOf: found.config)
        try check(reuse == .ready && ready == unchanged, "existing settings preserved")

        let conflict = Data(#"{"server_host":"192.0.2.1","server_port":6000,"auto_manage_server":true,"autoplay_enabled":true,"custom":"keep"}"#.utf8)
        try conflict.write(to: found.config)
        do {
            try tool.prepareAdvisor(found, gameRunning: false, approved: nil)
            throw CheckFailed(message: "changed settings without approval")
        } catch DeploymentIssue.settingsConflict {}
        let beforeRepair = try Data(contentsOf: found.config)
        try check(conflict == beforeRepair, "conflict left the config intact")
        let repaired = try tool.prepareAdvisor(found, gameRunning: false, approved: .updateSettings)
        let newSetup = try tool.inspectAdvisor(found)
        let configFiles = try FileManager.default.contentsOfDirectory(at: found.advisor, includingPropertiesForKeys: nil)
        guard let backup = configFiles.first(where: { $0.pathExtension == "backup" }) else {
            throw CheckFailed(message: "missing config backup")
        }
        let backedUp = try Data(contentsOf: backup)
        let updated = try JSONSerialization.jsonObject(with: Data(contentsOf: found.config)) as? [String: Any]
        try check(repaired == .updateSettings && newSetup == .ready && backedUp == conflict, "settings backup")
        try check(updated?["autoplay_enabled"] as? Bool == true && updated?["custom"] as? String == "keep",
                  "repair keeps unrelated settings")

        let workshop = secondary.appendingPathComponent("workshop/content/2868840/\(advisorWorkshopItem)/SpireAdvisor")
        try FileManager.default.createDirectory(at: workshop.deletingLastPathComponent(), withIntermediateDirectories: true)
        try FileManager.default.copyItem(at: tool.sourceMod, to: workshop)
        let mixed = try tool.findGame()
        do {
            _ = try tool.inspectAdvisor(mixed)
            throw CheckFailed(message: "accepted duplicate Mod")
        } catch DeploymentIssue.duplicateMod {}
        try FileManager.default.removeItem(at: found.localAdvisor)
        let reuseWorkshop = try tool.findGame()
        let workshopSetup = try tool.prepareAdvisor(reuseWorkshop, gameRunning: false, approved: nil)
        let workshopReady = try tool.inspectAdvisor(reuseWorkshop)
        try check(reuseWorkshop.advisor.path == workshop.path && reuseWorkshop.config == sharedConfig &&
                  workshopSetup == .createSettings && workshopReady == .ready, "reused subscribed Mod and user config")
        try check(!FileManager.default.fileExists(atPath: found.localAdvisor.path), "installed duplicate workshop Mod")

        try Data(#"{"version":"v0.114.0"}"#.utf8).write(to: release)
        do {
            _ = try tool.findGame()
            throw CheckFailed(message: "accepted incompatible game")
        } catch DeploymentIssue.unsupportedGame("v0.114.0") {}
        print("PASS: secondary Steam library, first install, local Mod upgrade, existing settings, Workshop reuse, duplicate detection, game version")

        if args.contains("--network") {
            let (fd, port) = try localPort()
            try check(probeBackend(port: port) == .occupied, "unrelated listener must not be reused")
            close(fd)
            let owner = Backend()
            defer { owner.stop() }
            try owner.start(runtime: tool.runtime, port: port)
            try check(probeBackend(port: port, allCharacters: tool.allCharacters) == .compatible,
                      "shipped backend startup and handshake")
            let other = Backend()
            try other.start(runtime: tool.runtime, port: port)
            other.stop()
            try check(probeBackend(port: port, allCharacters: tool.allCharacters) == .compatible,
                      "reused service must survive second caller")
            owner.stop()
            let timeout = ProcessInfo.processInfo.systemUptime + 3
            while probeBackend(port: port) != .free && ProcessInfo.processInfo.systemUptime < timeout {
                Thread.sleep(forTimeInterval: 0.05)
            }
            try check(probeBackend(port: port) == .free, "owned backend termination")
            print("PASS: packaged model warm-up, real handshake, port conflict and process ownership")
        }
    }

    private static func localPort() throws -> (Int32, Int) {
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else { throw CheckFailed(message: "socket") }
        var address = sockaddr_in()
        address.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        address.sin_family = sa_family_t(AF_INET)
        address.sin_addr.s_addr = inet_addr("127.0.0.1")
        let length = socklen_t(MemoryLayout<sockaddr_in>.size)
        let bound = withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(fd, $0, length) }
        }
        var received = length
        let name = withUnsafeMutablePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { getsockname(fd, $0, &received) }
        }
        guard bound == 0, name == 0, listen(fd, 2) == 0 else {
            close(fd)
            throw CheckFailed(message: "bind an isolated port")
        }
        return (fd, Int(UInt16(bigEndian: address.sin_port)))
    }
}
