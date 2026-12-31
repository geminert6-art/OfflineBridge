import Foundation
import Darwin

/// The only address ever accepted by the macOS window is issued by the bundled
/// helper over a private pipe. Never accept an address from argv, a file, a
/// drag, or an external URL handler.
struct LocalOrigin: Equatable {
    let port: Int
    var base: String { "http://127.0.0.1:\(port)" }

    static func bootstrap(_ text: String) -> (LocalOrigin, URL)? {
        guard let u = URLComponents(string: text), u.scheme == "http", u.host == "127.0.0.1",
              let p = u.port, (1...65535).contains(p), u.user == nil, u.password == nil,
              u.percentEncodedPath == "/", u.fragment == nil, let q = u.percentEncodedQuery,
              q.hasPrefix("open=") else { return nil }
        let token = String(q.dropFirst(5))
        guard token.utf8.count == 32, token.utf8.allSatisfy({ b in
            (65...90).contains(b) || (97...122).contains(b) || (48...57).contains(b) || b == 45 || b == 95
        }) else { return nil }
        let origin = LocalOrigin(port: p)
        guard text == origin.base + "/?open=" + token, let url = URL(string: text) else { return nil }
        return (origin, url)
    }
    /// The shared UI is a single document using fragment navigation; fetching
    /// resources/API calls is distinct from top-level navigation.
    func allowsDocument(_ url: URL?, launch: URL?) -> Bool {
        guard let url, let c = URLComponents(url: url, resolvingAgainstBaseURL: false),
              c.scheme == "http", c.host == "127.0.0.1", c.port == port,
              c.user == nil, c.password == nil, c.percentEncodedPath == "/" else { return false }
        return c.percentEncodedQuery == nil || url == launch
    }
}

struct Ready: Decodable {
    let url: String
    let reopened: Bool
    let pid: Int32
}

enum SessionError: Error { case missingHelper, malformedReceipt, prematureExit }

final class EngineProcess {
    let task = Process()
    private let input = Pipe()
    private let output = Pipe()
    private var leaseClosed = false

    init(testRoot: URL?) throws {
        guard let exe = Bundle.main.executableURL else { throw SessionError.missingHelper }
        // Fixed path inside this very bundle. No PATH lookup, shell commands or
        // user-specified program. No user-controlled CLI arguments are forwarded.
        task.executableURL = exe.deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Helpers/offlinebridge-core")
        var args = ["--no-open", "--ready-json", "--parent-lease"]
        if let testRoot {
            args += ["--state-dir", testRoot.appendingPathComponent("State").path,
                     "--inbox", testRoot.appendingPathComponent("Inbox").path,
                     "--listen", "127.0.0.1:0", "--disable-discovery", "--name", "Mac UI smoke"]
        }
        task.arguments = args
        task.standardInput = input
        task.standardOutput = output
        // Never send local paths, invitations, or one-use launch links to Console.
        task.standardError = FileHandle.nullDevice
    }

    func readReady() throws -> Ready {
        // Reads occur on a background queue. The helper prints one short JSON
        // line, then remains alive; never wait for EOF on a healthy owner.
        let handle = output.fileHandleForReading
        defer { try? handle.close() }
        var data = Data()
        while data.count < 8192 {
            var scratch = [UInt8](repeating: 0, count: min(1024, 8192-data.count))
            let bytes = scratch.withUnsafeMutableBytes { ptr in
                Darwin.read(handle.fileDescriptor, ptr.baseAddress, ptr.count)
            }
            if bytes < 0 && errno == EINTR { continue }
            guard bytes > 0 else { throw SessionError.prematureExit }
            data.append(contentsOf: scratch.prefix(bytes))
            if let newline = data.firstIndex(of: 10) {
                guard newline == data.count-1 else { throw SessionError.malformedReceipt }
                return try JSONDecoder().decode(Ready.self, from: Data(data.prefix(upTo: newline)))
            }
        }
        throw SessionError.malformedReceipt
    }

    func releaseLease() {
        guard !leaseClosed else { return }; leaseClosed = true
        try? input.fileHandleForWriting.close()
    }
    deinit { releaseLease() }
}
