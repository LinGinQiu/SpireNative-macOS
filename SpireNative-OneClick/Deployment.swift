import CryptoKit
import Foundation

let steamGameID = "2868840"
let steamGameURL = URL(string: "steam://rungameid/\(steamGameID)")!
let gameBundleID = "com.megacrit.SlayTheSpire2"
let inferencePort = 47800
let advisorWorkshopItem = "3845124339"
let supportedGameVersion = "v0.115.0"
let advisorVersion = "1.9.0"
let standardCharacterFlags = [
    "IRONCLAD": 16775963, "SILENT": 795, "DEFECT": 6939,
    "REGENT": 16775963, "NECROBINDER": 16775963, "FOOL": 16775963
]

func hasCharacterRoster(_ runtime: URL) -> Bool {
    standardCharacterFlags.keys.contains { character in
        character != "IRONCLAD" && FileManager.default.fileExists(
            atPath: runtime.appendingPathComponent("\(character.lowercased())-fp32.onnx").path)
    }
}

enum DeploymentIssue: LocalizedError {
    case missingGame
    case unsupportedGame(String)
    case modConflict
    case duplicateMod
    case gameInUse
    case settingsConflict
    case modUpgrade
    case unreadableSettings
    case badPackage(String)
    case portOccupied
    case backendFailed(String)
    case steamUnavailable

    var errorDescription: String? {
        switch self {
        case .missingGame:
            return "在 Steam 游戏库中找不到《杀戮尖塔 2》。安装后重新打开 SpireNative。"
        case .unsupportedGame(let version):
            return "检测到游戏版本 \(version)。这个包适配 \(supportedGameVersion)。"
        case .modConflict:
            return "发现不兼容或不完整的 SpireAdvisor 安装。此包需要 Mod \(advisorVersion)。"
        case .duplicateMod:
            return "同时检测到本地和创意工坊的 SpireAdvisor。请先保留一份，再重试。"
        case .gameInUse:
            return "请先退出游戏，再重试安装或更新连接设置。"
        case .settingsConflict:
            return "现有配置使用了不同的推理服务。可以先备份，再把连接切到本机原生后端。"
        case .modUpgrade:
            return "检测到旧版 SpireAdvisor。升级到 \(advisorVersion) 会备份旧 Mod 并保留原有设置。"
        case .unreadableSettings:
            return "无法读取 SpireAdvisor.config.json，请检查这个配置文件。"
        case .badPackage(let name):
            return "程序包校验失败，请重新取得完整程序包。\n\(name)"
        case .portOccupied:
            return "本机端口 \(inferencePort) 正被其他服务使用。关闭该服务后重试。"
        case .backendFailed(let detail):
            return detail.isEmpty ? "原生推理服务启动失败。" : "原生推理服务启动失败。\n\(detail)"
        case .steamUnavailable:
            return "无法通过 Steam 启动游戏。请确认 Steam 已安装。"
        }
    }
}

struct GameInstallation {
    let app: URL
    let version: String
    let workshopAdvisor: URL?
    let userConfig: URL

    var mods: URL { app.appendingPathComponent("Contents/MacOS/mods", isDirectory: true) }
    var localAdvisor: URL { mods.appendingPathComponent("SpireAdvisor", isDirectory: true) }
    var advisor: URL { workshopAdvisor ?? localAdvisor }
    var config: URL { workshopAdvisor == nil ? advisor.appendingPathComponent("SpireAdvisor.config.json") : userConfig }
}

enum AdvisorSetup: String {
    case ready
    case install
    case createSettings
    case updateSettings
    case upgradeMod
}

private struct VersionFile: Decodable { let version: String }
private struct AdvisorManifest: Decodable {
    let id: String
    let version: String
}

private struct ConnectionSettings: Decodable {
    let server_host: String?
    let server_port: Int?
    let auto_manage_server: Bool?

    var isNative: Bool {
        let host = server_host ?? "127.0.0.1"
        return (host == "127.0.0.1" || host.lowercased() == "localhost") &&
            (server_port ?? inferencePort) == inferencePort && auto_manage_server == false
    }
}

struct Deployment {
    let resources: URL
    let steam: URL
    let userConfig: URL
    private let files = FileManager.default

    init(resources: URL, steam: URL = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/Steam", isDirectory: true),
         userConfig: URL = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/SpireAdvisor/SpireAdvisor.config.json")) {
        self.resources = resources
        self.steam = steam
        self.userConfig = userConfig
    }

    var runtime: URL { resources.appendingPathComponent("Runtime", isDirectory: true) }
    var allCharacters: Bool { hasCharacterRoster(runtime) }
    var sourceMod: URL { resources.appendingPathComponent("Mod/SpireAdvisor", isDirectory: true) }

    private func steamLibraries() -> [URL] {
        let apps = steam.appendingPathComponent("steamapps", isDirectory: true)
        let libraries = apps.appendingPathComponent("libraryfolders.vdf")
        let listed = (try? String(contentsOf: libraries, encoding: .utf8)) ?? ""
        let roots = [steam] + Self.vdfValues("path", in: listed).compactMap { path in
            path.hasPrefix("/") ? URL(fileURLWithPath: path, isDirectory: true) : nil
        }
        var visited = Set<String>()
        return roots.filter { visited.insert($0.standardizedFileURL.path).inserted }
    }

    func findGame() throws -> GameInstallation {
        let roots = steamLibraries()
        var foundVersions = [String]()
        for root in roots {
            let lib = root.appendingPathComponent("steamapps", isDirectory: true)
            let manifest = lib.appendingPathComponent("appmanifest_\(steamGameID).acf")
            guard let text = try? String(contentsOf: manifest, encoding: .utf8),
                  let name = Self.vdfValues("installdir", in: text).first,
                  !name.isEmpty, !name.contains("/"), name != ".", name != ".." else { continue }
            let app = lib.appendingPathComponent("common", isDirectory: true)
                .appendingPathComponent(name, isDirectory: true)
                .appendingPathComponent("SlayTheSpire2.app", isDirectory: true)
            guard Bundle(url: app)?.bundleIdentifier == gameBundleID else { continue }
            let release = app.appendingPathComponent("Contents/Resources/release_info.json")
            let version = (try? JSONDecoder().decode(VersionFile.self, from: Data(contentsOf: release)).version)
                ?? "未知"
            if version == supportedGameVersion || "v" + version == supportedGameVersion {
                let workshop = workshopAdvisor(in: [root] + roots.filter { $0 != root })
                return GameInstallation(app: app, version: version, workshopAdvisor: workshop, userConfig: userConfig)
            }
            foundVersions.append(version)
        }
        if let version = foundVersions.first { throw DeploymentIssue.unsupportedGame(version) }
        throw DeploymentIssue.missingGame
    }

    private func workshopAdvisor(in roots: [URL]) -> URL? {
        var incomplete: URL?
        for root in roots {
            let item = root.appendingPathComponent("steamapps/workshop/content/\(steamGameID)/\(advisorWorkshopItem)", isDirectory: true)
            guard files.fileExists(atPath: item.path) else { continue }
            for dir in [item, item.appendingPathComponent("SpireAdvisor", isDirectory: true)] where isAdvisor(dir) {
                return dir
            }
            incomplete = incomplete ?? item
        }
        return incomplete
    }

    private static func vdfValues(_ key: String, in text: String) -> [String] {
        let pattern = #"(?m)^\s*""# + NSRegularExpression.escapedPattern(for: key) +
            #""[ \t]+"((?:\\.|[^"\\])*)"[ \t]*\r?$"#
        guard let matcher = try? NSRegularExpression(pattern: pattern) else { return [] }
        return matcher.matches(in: text, range: NSRange(text.startIndex..., in: text)).compactMap { match in
            guard let range = Range(match.range(at: 1), in: text) else { return nil }
            return String(text[range]).replacingOccurrences(of: #"\""#, with: "\"")
                .replacingOccurrences(of: #"\\"#, with: #"\"#)
        }
    }

    private func isAdvisor(_ dir: URL, version: String = advisorVersion) -> Bool {
        let manifest = dir.appendingPathComponent("SpireAdvisor.json")
        let binary = dir.appendingPathComponent("SpireAdvisor.dll")
        guard (try? dir.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true,
              files.isReadableFile(atPath: binary.path),
              let data = try? Data(contentsOf: manifest),
              let mod = try? JSONDecoder().decode(AdvisorManifest.self, from: data) else { return false }
        return mod.id == "SpireAdvisor" && mod.version == version
    }

    func inspectAdvisor(_ game: GameInstallation) throws -> AdvisorSetup {
        if game.workshopAdvisor != nil && files.fileExists(atPath: game.localAdvisor.path) {
            throw DeploymentIssue.duplicateMod
        }
        if !files.fileExists(atPath: game.advisor.path) {
            if game.workshopAdvisor != nil { throw DeploymentIssue.modConflict }
            if (try? game.advisor.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink) == true {
                throw DeploymentIssue.modConflict
            }
            return .install
        }
        guard isAdvisor(game.advisor) else {
            if game.workshopAdvisor == nil && isAdvisor(game.advisor, version: "1.8.0") {
                return .upgradeMod
            }
            throw DeploymentIssue.modConflict
        }
        guard files.fileExists(atPath: game.config.path) else { return .createSettings }
        guard let data = try? Data(contentsOf: game.config),
              let config = try? JSONDecoder().decode(ConnectionSettings.self, from: data) else {
            throw DeploymentIssue.unreadableSettings
        }
        return config.isNative ? .ready : .updateSettings
    }

    @discardableResult
    func prepareAdvisor(_ game: GameInstallation, gameRunning: Bool, approved: AdvisorSetup? = nil) throws -> AdvisorSetup {
        let setup = try inspectAdvisor(game)
        if setup == .ready { return setup }
        guard !gameRunning else { throw DeploymentIssue.gameInUse }
        switch setup {
        case .ready:
            break
        case .install, .upgradeMod:
            if setup == .upgradeMod && approved != .upgradeMod { throw DeploymentIssue.modUpgrade }
            guard isAdvisor(sourceMod) else { throw DeploymentIssue.badPackage("SpireAdvisor") }
            try files.createDirectory(at: game.mods, withIntermediateDirectories: true)
            let outsideMods = game.mods.deletingLastPathComponent()
            let staging = outsideMods.appendingPathComponent(".spirenative-install-\(UUID().uuidString)")
            defer { try? files.removeItem(at: staging) }
            try files.copyItem(at: sourceMod, to: staging)
            let config = staging.appendingPathComponent("SpireAdvisor.config.json")
            var settings: [String: Any] = [:]
            if setup == .upgradeMod && files.fileExists(atPath: game.config.path) {
                settings = try Self.readSettings(game.config)
            }
            try Self.nativeSettings(from: settings).write(to: config, options: .atomic)
            if setup == .install {
                try files.moveItem(at: staging, to: game.advisor)
            } else {
                let backup = outsideMods.appendingPathComponent(".spirenative-mod-backup-\(UUID().uuidString)")
                try files.moveItem(at: game.advisor, to: backup)
                do {
                    try files.moveItem(at: staging, to: game.advisor)
                } catch let installError {
                    do { try files.moveItem(at: backup, to: game.advisor) }
                    catch { throw DeploymentIssue.badPackage("旧 Mod 已备份至 \(backup.path)\n\(installError.localizedDescription)") }
                    throw installError
                }
            }
        case .createSettings:
            try files.createDirectory(at: game.config.deletingLastPathComponent(), withIntermediateDirectories: true)
            try Self.nativeSettings().write(to: game.config, options: .withoutOverwriting)
        case .updateSettings:
            guard approved == .updateSettings else { throw DeploymentIssue.settingsConflict }
            let dictionary = try Self.readSettings(game.config)
            let original = try Data(contentsOf: game.config)
            let backup = game.config.deletingLastPathComponent()
                .appendingPathComponent("SpireAdvisor.config.\(UUID().uuidString).backup")
            try original.write(to: backup, options: .withoutOverwriting)
            try Self.nativeSettings(from: dictionary).write(to: game.config, options: .atomic)
        }
        return setup
    }

    private static func readSettings(_ config: URL) throws -> [String: Any] {
        guard try config.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile == true,
              let data = try? Data(contentsOf: config),
              let dictionary = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else {
            throw DeploymentIssue.unreadableSettings
        }
        return dictionary
    }

    private static func nativeSettings(from existing: [String: Any] = [:]) throws -> Data {
        var config = existing
        config["server_host"] = "127.0.0.1"
        config["server_port"] = inferencePort
        config["auto_manage_server"] = false
        return try JSONSerialization.data(withJSONObject: config, options: [.prettyPrinted, .sortedKeys])
    }

    func verifyRuntime() throws {
        var required = Set(["game_pilot", "raw_pilot", "ironclad-fp32.onnx", "selftest.obs",
                            "lib/libonnxruntime.1.20.1.dylib", "vocab/vocab.json", "vocab/removal-ratings.json"])
        let manifest = runtime.appendingPathComponent("SHA256SUMS")
        guard let checks = try? String(contentsOf: manifest, encoding: .utf8) else {
            throw DeploymentIssue.badPackage("SHA256SUMS")
        }
        let rosterGraphs = standardCharacterFlags.keys.map { "\($0.lowercased())-fp32.onnx" }
        if allCharacters || rosterGraphs.contains(where: { $0 != "ironclad-fp32.onnx" && checks.contains($0) }) {
            required.formUnion(rosterGraphs)
        }
        let compactAssets = standardCharacterFlags.keys.flatMap {
            ["\($0.lowercased())-small-fp32.onnx", "\($0.lowercased())-fp32.weights"]
        }
        if compactAssets.contains(where: {
            checks.contains($0) || files.fileExists(atPath: runtime.appendingPathComponent($0).path)
        }) {
            required.formUnion(rosterGraphs)
            required.formUnion(compactAssets)
        }
        var verified = Set<String>()
        for line in checks.split(whereSeparator: \.isNewline) {
            let parts = line.split(maxSplits: 1, whereSeparator: \.isWhitespace)
            guard parts.count == 2 else { throw DeploymentIssue.badPackage("SHA256SUMS") }
            let name = parts[1].trimmingCharacters(in: .whitespaces)
            guard required.contains(name) else { continue }
            let path = runtime.appendingPathComponent(name)
            guard let data = try? Data(contentsOf: path, options: .mappedIfSafe),
                  SHA256.hash(data: data).map({ String(format: "%02x", $0) }).joined() == parts[0] else {
                throw DeploymentIssue.badPackage(name)
            }
            verified.insert(name)
        }
        guard verified == required else { throw DeploymentIssue.badPackage("SHA256SUMS") }
        for program in ["game_pilot", "raw_pilot"] where !files.isExecutableFile(atPath: runtime.appendingPathComponent(program).path) {
            throw DeploymentIssue.badPackage(program)
        }
    }
}
