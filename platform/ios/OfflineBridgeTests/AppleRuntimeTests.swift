import XCTest
import Foundation
import Darwin
@testable import OfflineBridge

/// Native validation uses a simulator's throwaway app container; these tests
/// never operate on a user's photos, peers, or existing Inbox/Workspace.
final class AppleRuntimeTests: XCTestCase {
    func testLoopbackOriginDoesNotTrustOtherListenersOrCredentials() throws {
        let good = try XCTUnwrap(URL(string:"http://127.0.0.1:51111/?open=0123456789abcdef0123456789ABCDEF"))
        let origin = try XCTUnwrap(LocalOrigin(bootstrap:good))
        XCTAssertTrue(origin.accepts(URL(string:"http://127.0.0.1:51111/#desk")))
        XCTAssertTrue(origin.accepts(good)); XCTAssertFalse(origin.acceptsDesk(good))
        for s in ["http://127.0.0.1:51112/", "https://127.0.0.1:51111/", "http://localhost:51111/",
                  "http://127.0.0.1.example:51111/","http://user@127.0.0.1:51111/","file:///tmp/desk",
                  "https://example.com/","about:blank","http://127.0.0.1:51111/api/state",
                  "http://127.0.0.1:51111/?open=00000000000000000000000000000000",
                  "http://127.0.0.1:51111/?external=x","http://127.0.0.1:51111/%2f"] { XCTAssertFalse(origin.accepts(URL(string:s))) }
        XCTAssertNil(LocalOrigin(bootstrap:URL(string:"http://127.0.0.1:51111/?open=a&open=b")!))
    }
    func testPortableFileNamesAllowUserDotfilesAndRejectReservedNames() {
        for s in [".profile", ".assets", "Untitled 1.mp4", "山.png"] { XCTAssertTrue(SandboxFiles.portableName(s)) }
        for s in ["", ".", "..", "../secret", "folder/asset", "COM0.txt", "LPT².txt", "AUX.txt",
                  ".offlinebridge-staged", ".OFFLINEBRIDGE.json", "line\nfeed", "x\u{202e}z", "x.", "x "] {
            XCTAssertFalse(SandboxFiles.portableName(s))
        }
    }
    func testSnapshotChecksInodeTimesAndFileType() throws {
        var ship = stat()
        ship.st_mode = mode_t(S_IFREG | 0o600)
        ship.st_ino = 1; ship.st_dev = 1; ship.st_size = 4
        ship.st_mtimespec.tv_sec = 101; ship.st_ctimespec.tv_sec = 102
        XCTAssertTrue(SandboxFiles.sameSnapshot(ship, ship))
        var changed = ship; changed.st_ctimespec.tv_nsec += 1
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
        changed = ship; changed.st_mtimespec.tv_nsec += 1
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
        changed = ship; changed.st_ino += 1
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
        changed = ship; changed.st_dev += 1
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
        changed = ship; changed.st_size += 1
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
        changed = ship; changed.st_mode = mode_t(S_IFLNK)
        XCTAssertFalse(SandboxFiles.sameSnapshot(ship, changed))
    }
    func testKeychainEnvelopeRejectsTampering() throws {
        #if targetEnvironment(simulator)
        let plain=Data("fixture only".utf8), a=try XCTUnwrap(SecretBox.seal(plain)), b=try XCTUnwrap(SecretBox.seal(plain))
        XCTAssertNotEqual(a,b); XCTAssertNotEqual(a,plain); XCTAssertEqual(SecretBox.open(a),plain)
        var bad=a; bad[bad.count-1] ^= 1; XCTAssertNil(SecretBox.open(bad))
        bad=a; bad[0] ^= 1; XCTAssertNil(SecretBox.open(bad)); XCTAssertNil(SecretBox.open(Data()))
        #else
        throw XCTSkip("Identity test runs only in a disposable simulator")
        #endif
    }

    func testAuthenticatedDeskAndWorkspaceRoundTrip() async throws {
        #if targetEnvironment(simulator)
        let fm=FileManager.default, temp=fm.temporaryDirectory.resolvingSymlinksInPath()
        let fixture=temp.appendingPathComponent("apple-test-"+UUID().uuidString,isDirectory:true)
        let dir=fixture.appendingPathComponent("PrivateState",isDirectory:true)
        try fm.createDirectory(at:dir,withIntermediateDirectories:true,attributes:[.posixPermissions:0o700])
        defer { try? fm.removeItem(at:fixture) }
        XCTAssertTrue(OBInstallProtector({SecretBox.seal($0)},{SecretBox.open($0)}))
        guard let raw=OBStartEngine(dir.path,"Simulator"), let boot=URL(string:raw), LocalOrigin(bootstrap:boot) != nil else {
            XCTFail("The real Apple engine did not start"); return
        }
        defer { XCTAssertTrue(OBStopEngine()) }
        let config=URLSessionConfiguration.ephemeral; config.timeoutIntervalForRequest=10
        let session=URLSession(configuration:config); defer { session.invalidateAndCancel() }
        let (_,hello)=try await session.data(from:boot)
        XCTAssertEqual((hello as? HTTPURLResponse)?.statusCode,200)
        let address=try XCTUnwrap(URL(string:"/api/state?view=compact",relativeTo:boot)?.absoluteURL)
        let (body,reply)=try await session.data(from:address); XCTAssertEqual((reply as? HTTPURLResponse)?.statusCode,200)
        let obj=try XCTUnwrap(JSONSerialization.jsonObject(with:body) as? [String:Any])
        let capabilities=try XCTUnwrap(obj["capabilities"] as? [String:Any])
        XCTAssertEqual(capabilities["platform"] as? String,"ios")
        let source=fixture.appendingPathComponent("Field notes.txt"), bytes=Data("hello from iOS\n".utf8)
        try bytes.write(to:source); try SandboxFiles.importFile(source,root:dir,flag:CancellationFlag())
        XCTAssertTrue(try SandboxFiles.list(dir,area:.mirror,components:[]).contains { $0.name==source.lastPathComponent && !$0.directory })
        try Data("different".utf8).write(to:source)
        XCTAssertThrowsError(try SandboxFiles.importFile(source,root:dir,flag:CancellationFlag()))
        guard OBLockWorkspace() else { XCTFail("Mirror gate unavailable"); return }
        let copy=OBCopyExport("mirror",source.lastPathComponent); OBUnlockWorkspace()
        let path=try XCTUnwrap(copy); defer { _=OBReleaseExport(path) }
        XCTAssertEqual(try Data(contentsOf:URL(fileURLWithPath:path)),bytes)
        XCTAssertTrue(OBReleaseExport(path)); XCTAssertFalse(fm.fileExists(atPath:path))
        #else
        throw XCTSkip("Engine transfer fixture runs only in a disposable simulator")
        #endif
    }
}
