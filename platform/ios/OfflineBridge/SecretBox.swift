import Foundation
import CryptoKit
import Security

/// A device-only, app-private Keychain item protects the PKCS#8 identity
/// envelope. Nothing is derived from a device ID or stored in preferences.
/// Losing this item fails closed; opening an envelope never generates a key.
enum SecretBox {
    private static let header = Data([0x4f, 0x42, 0x49, 0x01])
    private static let maxLength = 4 * 1024 * 1024
    private static let service = "org.offlinebridge.ios.identity"
    private static let account = "envelope-key-v1"
    private static var query: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecAttrAccount as String: account, kSecAttrSynchronizable as String: false]
    }
    private static func lookup() -> (OSStatus, SymmetricKey?) {
        var q = query
        q[kSecReturnData as String] = true; q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        guard status == errSecSuccess, let data = result as? Data, data.count == 32 else {
            return (status, nil)
        }
        return (status, SymmetricKey(data: data))
    }
    private static func key(create: Bool) -> SymmetricKey? {
        let (status, existing) = lookup()
        if status == errSecSuccess { return existing }
        guard create, status == errSecItemNotFound else { return nil }
        let generated = SymmetricKey(size: .bits256)
        var q = query
        q[kSecValueData as String] = generated.withUnsafeBytes { Data($0) }
        q[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        let inserted = SecItemAdd(q as CFDictionary, nil)
        if inserted == errSecSuccess { return generated }
        if inserted == errSecDuplicateItem { return lookup().1 }
        return nil
    }
    static func seal(_ data: Data) -> Data? {
        guard !data.isEmpty, data.count <= maxLength, let key = key(create: true),
              let box = try? AES.GCM.seal(data, using: key, authenticating: header), let body = box.combined else { return nil }
        return header + body
    }
    static func open(_ data: Data) -> Data? {
        guard data.count > header.count + 28, data.count <= header.count + maxLength + 28,
              data.starts(with: header), let key = key(create: false),
              let box = try? AES.GCM.SealedBox(combined: Data(data.dropFirst(header.count))) else { return nil }
        return try? AES.GCM.open(box, using: key, authenticating: header)
    }
}
