import Darwin
import Foundation

enum BackendStatus {
    case free
    case compatible
    case occupied
}

private struct AdvisorHello: Decodable {
    struct Model: Decodable {
        struct Tokenizer: Decodable { let reset_flags: Int }
        let character: String
        let tokenizer: Tokenizer
    }
    let ok: Bool
    let server_version: String
    let model_character: String
    let model_file: String
    let reset_flags: Int
    let ux_guard_enabled: Bool
    let available_models: [Model]?

    func compatible(allCharacters: Bool) -> Bool {
        guard ok && server_version == advisorVersion && ux_guard_enabled else { return false }
        if !allCharacters {
            return model_character == "IRONCLAD" && model_file == "SpireNative 铁甲" && reset_flags == 16775963
        }
        guard model_file.hasPrefix("SpireNative "), standardCharacterFlags[model_character] == reset_flags,
              let models = available_models, models.count == standardCharacterFlags.count else { return false }
        return Set(models.map(\.character)) == Set(standardCharacterFlags.keys) &&
            models.allSatisfy { standardCharacterFlags[$0.character] == $0.tokenizer.reset_flags }
    }
}

func probeBackend(port: Int = inferencePort, allCharacters: Bool = false) -> BackendStatus {
    let fd = socket(AF_INET, SOCK_STREAM, 0)
    guard fd >= 0 else { return .occupied }
    defer { close(fd) }

    var timeout = timeval(tv_sec: 0, tv_usec: 800_000)
    let timeoutSize = socklen_t(MemoryLayout.size(ofValue: timeout))
    _ = setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, timeoutSize)
    _ = setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, timeoutSize)
    var enabled: Int32 = 1
    _ = setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &enabled, socklen_t(MemoryLayout.size(ofValue: enabled)))

    var address = sockaddr_in()
    address.sin_len = UInt8(MemoryLayout.size(ofValue: address))
    address.sin_family = sa_family_t(AF_INET)
    address.sin_port = UInt16(port).bigEndian
    address.sin_addr.s_addr = inet_addr("127.0.0.1")
    let connected = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
            connect(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
        }
    }
    guard connected == 0 else { return errno == ECONNREFUSED ? .free : .occupied }

    let hello = Data(#"{"op":"hello","client":"SpireAdvisor/\#(advisorVersion)"}"#.utf8)
    var request = Data()
    func appendLength(_ size: Int) {
        var number = UInt32(size).littleEndian
        withUnsafeBytes(of: &number) { request.append(contentsOf: $0) }
    }
    appendLength(4 + hello.count)
    appendLength(hello.count)
    request.append(hello)
    let sent = request.withUnsafeBytes { bytes -> Bool in
        var offset = 0
        while offset < bytes.count {
            let count = send(fd, bytes.baseAddress?.advanced(by: offset), bytes.count - offset, 0)
            if count < 0 && errno == EINTR { continue }
            guard count > 0 else { return false }
            offset += count
        }
        return true
    }

    func read(_ count: Int) -> Data? {
        var data = Data(count: count)
        let success = data.withUnsafeMutableBytes { bytes -> Bool in
            var offset = 0
            while offset < count {
                let size = recv(fd, bytes.baseAddress?.advanced(by: offset), count - offset, 0)
                if size < 0 && errno == EINTR { continue }
                guard size > 0 else { return false }
                offset += size
            }
            return true
        }
        return success ? data : nil
    }
    guard sent, let header = read(4) else { return .occupied }
    let size = header.enumerated().reduce(0) { $0 | (Int($1.element) << (8 * $1.offset)) }
    guard (1...65_536).contains(size), let body = read(size),
          let reply = try? JSONDecoder().decode(AdvisorHello.self, from: body),
          reply.compatible(allCharacters: allCharacters) else {
        return .occupied
    }
    return .compatible
}

private final class ProcessOutput {
    private var tail = Data()
    private let lock = NSLock()

    func append(_ data: Data) {
        lock.lock()
        defer { lock.unlock() }
        tail.append(data)
        if tail.count > 4096 { tail.removeFirst(tail.count - 4096) }
    }

    func summary() -> String {
        lock.lock()
        defer { lock.unlock() }
        return String(decoding: tail, as: UTF8.self).split(whereSeparator: \.isNewline)
            .suffix(3).joined(separator: "\n")
    }
}

/// Owns only the process launched by this window. A compatible running service can be reused.
final class Backend {
    private var owned: Process?

    func start(runtime: URL, port: Int = inferencePort) throws {
        let allCharacters = hasCharacterRoster(runtime)
        switch probeBackend(port: port, allCharacters: allCharacters) {
        case .compatible: return
        case .occupied: throw DeploymentIssue.portOccupied
        case .free: break
        }
        let process = Process()
        process.executableURL = runtime.appendingPathComponent("game_pilot")
        process.currentDirectoryURL = runtime
        process.qualityOfService = .userInitiated
        let model = allCharacters ? "--all-characters" : "./ironclad-fp32.onnx"
        process.arguments = ["./raw_pilot", model, String(port)]
        let output = Pipe()
        let tail = ProcessOutput()
        output.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            if data.isEmpty {
                handle.readabilityHandler = nil
            } else {
                tail.append(data)
            }
        }
        process.standardOutput = output
        process.standardError = output
        // Keep inference responsive while the game covers the launcher window.
        let activity = ProcessInfo.processInfo.beginActivity(options: .userInitiatedAllowingIdleSystemSleep,
                                                             reason: "SpireNative local game inference")
        process.terminationHandler = { _ in ProcessInfo.processInfo.endActivity(activity) }
        do {
            try process.run()
        } catch {
            ProcessInfo.processInfo.endActivity(activity)
            throw error
        }
        owned = process
        let deadline = ProcessInfo.processInfo.systemUptime + 12
        while process.isRunning && ProcessInfo.processInfo.systemUptime < deadline {
            if probeBackend(port: port, allCharacters: allCharacters) == .compatible {
                return
            }
            Thread.sleep(forTimeInterval: 0.10)
        }
        stop()
        throw DeploymentIssue.backendFailed(tail.summary())
    }

    func stop() {
        if let process = owned, process.isRunning { process.terminate() }
        owned = nil
    }
}
