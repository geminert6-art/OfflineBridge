import Foundation
import UIKit
import Darwin

enum Area: String { case inbox, mirror
    var title: String { self == .inbox ? "Inbox" : "Workspace" }
    var note: String {
        self == .inbox ? "Received files stay private until you choose Save to Files." :
        "Files in this private folder can participate in approved folder links. Importing makes a copy, not a live link to Files or iCloud."
    }
}

struct Entry {
    let name: String, directory: Bool, bytes: Int64
}

enum DeskError: String, Error, LocalizedError {
    case privateStore = "Private storage is unavailable. Unlock this device and try again."
    case startup = "The local engine couldn’t start. Unlock this device, then try again."
    case localPage = "The private transfer desk couldn’t open. Reopen the workspace to reconnect."
    case badName = "This name cannot be safely shared across devices. Rename the original in Files and try again."
    case changed = "This document changed, disappeared, or isn’t a regular file. Nothing was replaced."
    case busy = "A folder operation is already active. Wait for it to finish and try again."
    case noRoom = "There isn’t enough free space to make this copy."
    case tooLarge = "This file is above the 64 GiB limit."
    case fileProvider = "Files couldn’t read this item. Download it from its provider and try again."
    case publish = "The file was not imported. A file with that name may already exist."
    case listing = "This folder is unavailable, changed, or contains more than 25,000 entries."
    case export = "A safe copy couldn’t be prepared. Check free space and try again."
    case inactive = "OfflineBridge paused. Reopen it and try again."
    var errorDescription: String? { rawValue }
}

final class CancellationFlag {
    private let lock = NSLock()
    private var cancelled = false
    private weak var coordination: NSFileCoordinator?
    func cancel() {
        lock.lock(); cancelled = true; let waiting = coordination; lock.unlock()
        // If a cloud-backed File Provider is still acquiring the document,
        // do not strand a pending engine stop behind it on the serial queue.
        waiting?.cancel()
    }
    func begin(_ coordinator: NSFileCoordinator) -> Bool {
        lock.lock(); defer { lock.unlock() }
        guard !cancelled else { return false }
        coordination = coordinator; return true
    }
    func end(_ coordinator: NSFileCoordinator) {
        lock.lock(); defer { lock.unlock() }
        if coordination === coordinator { coordination = nil }
    }
    var isCancelled: Bool { lock.lock(); defer { lock.unlock() }; return cancelled }
}

enum SandboxFiles {
    static let fileLimit: Int64 = 64 * 1024 * 1024 * 1024
    static let reserve: Int64 = 128 * 1024 * 1024

    // iOS exposes /var as an alias of /private/var. Canonicalize the
    // OS-supplied container BEFORE adding an app-owned child; never
    // canonicalize arbitrary peer-provided or selected filenames.
    static func stateDirectory() throws -> URL {
        let fm = FileManager.default
        let parent = try fm.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                appropriateFor: nil, create: true).resolvingSymlinksInPath()
        var url = parent.appendingPathComponent("OfflineBridge", isDirectory: true)
        let attrs: [FileAttributeKey: Any] = [.posixPermissions: 0o700, .protectionKey: FileProtectionType.complete]
        let pfd = Darwin.open(parent.path, O_RDONLY | O_DIRECTORY | O_CLOEXEC | O_NOFOLLOW)
        guard pfd >= 0 else { throw DeskError.privateStore }; defer { Darwin.close(pfd) }
        if mkdirat(pfd, "OfflineBridge", 0o700) != 0 && errno != EEXIST { throw DeskError.privateStore }
        let dfd = OBOpenDirectoryAt(pfd, "OfflineBridge")
        guard dfd >= 0 else { throw DeskError.privateStore }; defer { Darwin.close(dfd) }
        var st = stat()
        guard fstat(dfd, &st)==0, st.st_uid == geteuid(), fchmod(dfd, 0o700)==0 else { throw DeskError.privateStore }
        try fm.setAttributes(attrs, ofItemAtPath: url.path)
        var values = URLResourceValues(); values.isExcludedFromBackup = true
        try url.setResourceValues(values)
        return url
    }

    static func list(_ root: URL, area: Area, components: [String]) throws -> [Entry] {
        guard let rows = OBListEntries(root.path, area.rawValue, components) else { throw DeskError.listing }
        return rows.compactMap { row in
            guard let name = row["name"] as? String, let d = row["dir"] as? NSNumber, let size = row["size"] as? NSNumber else { return nil }
            return Entry(name: name, directory: d.boolValue, bytes: size.int64Value)
        }.sorted { a,b in
            a.directory != b.directory ? a.directory : a.name.localizedStandardCompare(b.name) == .orderedAscending
        }
    }

    static func portableName(_ s: String) -> Bool {
        let lower = s.lowercased()
        guard !s.isEmpty, s != ".", s != "..", lower != ".offlinebridge", !lower.hasPrefix(".offlinebridge-"),
            !lower.hasPrefix(".offlinebridge."), !s.hasSuffix("."), !s.hasSuffix(" "), s.utf8.count <= 240,
            s.rangeOfCharacter(from: .controlCharacters) == nil,
            s.rangeOfCharacter(from: CharacterSet(charactersIn: "/\\:*?\"<>|")) == nil else { return false }
        guard s.unicodeScalars.allSatisfy({ $0.properties.generalCategory != .format && $0.value != 0x2028 && $0.value != 0x2029 && $0.value != 0xfffd }) else { return false }
        let prefix = String(s.prefix(while: { $0 != "." }).reversed().drop(while: { $0 == " " }).reversed()).uppercased()
        return !["CON","PRN","AUX","NUL","CLOCK$","CONIN$","CONOUT$"].contains(prefix)
            && !((prefix.hasPrefix("COM") || prefix.hasPrefix("LPT")) && prefix.count == 4 && prefix.last.map { "0123456789¹²³".contains($0) } == true)
    }

    /// Only URLs explicitly returned by UIDocumentPicker reach this path.
    /// Work on the engine/file queue, never the main/UI thread. The user
    /// source is read-only and access is released on every exit.
    static func importFile(_ selected: URL, root: URL, flag: CancellationFlag) throws {
        guard selected.isFileURL, portableName(selected.lastPathComponent) else { throw DeskError.badName }
        guard !flag.isCancelled else { throw DeskError.inactive }
        let name = selected.lastPathComponent
        let scoped = selected.startAccessingSecurityScopedResource()
        defer { if scoped { selected.stopAccessingSecurityScopedResource() } }
        var error: NSError?, operation: Error?, readOccurred = false
        let coordinator = NSFileCoordinator(filePresenter: nil)
        guard flag.begin(coordinator) else { throw DeskError.inactive }
        defer { flag.end(coordinator) }
        coordinator.coordinate(readingItemAt: selected, options: [.withoutChanges], error: &error) { actual in
            readOccurred = true
            do { try stageCopy(actual, name: name, root: root, flag: flag) } catch { operation = error }
        }
        if let e = operation { throw e }
        if flag.isCancelled { throw DeskError.inactive }
        if error != nil || !readOccurred { throw DeskError.fileProvider }
    }

    static func sameSnapshot(_ a: stat, _ b: stat) -> Bool {
        (b.st_mode & S_IFMT) == S_IFREG && a.st_dev == b.st_dev && a.st_ino == b.st_ino
            && a.st_size == b.st_size && a.st_mode == b.st_mode
            && a.st_mtimespec.tv_sec == b.st_mtimespec.tv_sec && a.st_mtimespec.tv_nsec == b.st_mtimespec.tv_nsec
            && a.st_ctimespec.tv_sec == b.st_ctimespec.tv_sec && a.st_ctimespec.tv_nsec == b.st_ctimespec.tv_nsec
    }

    private static func stageCopy(_ source: URL, name: String, root: URL, flag: CancellationFlag) throws {
        guard !flag.isCancelled else { throw DeskError.inactive }
        let src = Darwin.open(source.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK)
        guard src >= 0 else { throw DeskError.fileProvider }; defer { Darwin.close(src) }
        var before = stat()
        guard fstat(src, &before) == 0, (before.st_mode & S_IFMT) == S_IFREG, before.st_size >= 0 else { throw DeskError.changed }
        guard before.st_size <= fileLimit else { throw DeskError.tooLarge }
        let rootfd = Darwin.open(root.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
        guard rootfd >= 0 else { throw DeskError.privateStore }; defer { Darwin.close(rootfd) }
        let sfd = OBOpenDirectoryAt(rootfd, "AppleStaging")
        guard sfd >= 0 else { throw DeskError.privateStore }; defer { Darwin.close(sfd) }
        var fs = statfs()
        guard fstatfs(sfd, &fs) == 0 else { throw DeskError.privateStore }
        let available = UInt64(fs.f_bavail).multipliedReportingOverflow(by: UInt64(fs.f_bsize))
        guard available.overflow || available.partialValue >= UInt64(before.st_size + reserve) else { throw DeskError.noRoom }
        let stage = ".offlinebridge-import-" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased() + ".part"
        let dst = OBCreateStageAt(sfd, stage)
        guard dst >= 0 else { throw DeskError.privateStore }
        var open = true
        defer { if open { Darwin.close(dst) }; _ = unlinkat(sfd, stage, 0) }
        var buffer = [UInt8](repeating: 0, count: 128 * 1024), count: Int64 = 0
        while true {
            if flag.isCancelled { throw DeskError.inactive }
            let n = buffer.withUnsafeMutableBytes { Darwin.read(src, $0.baseAddress, $0.count) }
            if n == -1 && errno == EINTR { continue }
            if n < 0 { throw DeskError.fileProvider }
            if n == 0 { break }
            count += Int64(n)
            guard count <= before.st_size && count <= fileLimit else { throw DeskError.changed }
            var pos = 0
            while pos < n {
                let w = buffer.withUnsafeBytes { Darwin.write(dst, $0.baseAddress!.advanced(by: pos), n-pos) }
                if w == -1 && errno == EINTR { continue }
                guard w > 0 else { throw DeskError.noRoom }
                pos += w
            }
        }
        guard count == before.st_size else { throw DeskError.changed }
        guard fsync(dst) == 0 else { throw DeskError.noRoom }
        open = false
        guard Darwin.close(dst) == 0 else { throw DeskError.noRoom }
        guard !flag.isCancelled else { throw DeskError.inactive }
        guard OBLockWorkspace() else { throw DeskError.busy }; defer { OBUnlockWorkspace() }
        // Still inside the provider's coordination callback. Check the open
        // descriptor AND the coordinated path immediately before publishing:
        // a replacement/rename, same-size rewrite, symlink, or mtime restored
        // by an editor must not silently accept mixed or unrelated bytes.
        var after = stat(), atPath = stat()
        guard fstat(src, &after)==0, sameSnapshot(before, after),
              lstat(source.path, &atPath)==0, sameSnapshot(before, atPath) else { throw DeskError.changed }
        guard !flag.isCancelled else { throw DeskError.inactive }
        guard OBPublishWorkspaceFile(stage, name) else { throw DeskError.publish }
    }
}
