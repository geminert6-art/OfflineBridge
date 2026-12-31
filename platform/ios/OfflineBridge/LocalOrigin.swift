import Foundation

/// The only trusted web document is the private root of the loopback
/// listener returned by this launch. The exact one-use URL may bootstrap an
/// authenticated session; no other query or top-level path is admitted.
struct LocalOrigin: Equatable {
    let port: Int
    private let launch: URL
    init?(bootstrap: URL) {
        guard let c = URLComponents(url: bootstrap, resolvingAgainstBaseURL: false),
              c.scheme == "http", c.host == "127.0.0.1", c.user == nil, c.password == nil,
              let port = c.port, (1...65535).contains(port),
              c.percentEncodedPath == "/", c.fragment == nil,
              let query = c.percentEncodedQuery, query.hasPrefix("open=") else { return nil }
        let token = String(query.dropFirst(5))
        guard token.utf8.count == 32, token.utf8.allSatisfy({ b in
            (65...90).contains(b) || (97...122).contains(b) || (48...57).contains(b) || b == 45 || b == 95
        }), bootstrap.absoluteString == "http://127.0.0.1:\(port)/?open=" + token else { return nil }
        self.port = port
        launch = bootstrap
    }
    func accepts(_ url: URL?) -> Bool { url == launch || acceptsDesk(url) }
    func acceptsDesk(_ url: URL?) -> Bool {
        guard let url = url, let c = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return false }
        return c.scheme == "http" && c.host == "127.0.0.1" && c.port == port && c.user == nil && c.password == nil
            && c.percentEncodedPath == "/" && c.percentEncodedQuery == nil
    }
}
