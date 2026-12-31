import XCTest

final class DeskUITests: XCTestCase {
    // Native navigation readiness and actual WebKit accessibility readiness
    // are separate gates. Simulator AX snapshots can take many seconds under
    // CI load. The longer second deadline does not hide a native startup
    // failure, and no extra launches or fallback UI can satisfy this test.
    @MainActor private func awaitDesk(_ app:XCUIApplication, phase:String) {
        XCTContext.runActivity(named:"\(phase): native desk becomes ready") { _ in
            let inbox=app.buttons["native.inbox"]
            let ready=inbox.waitForExistence(timeout:30)
                && inbox.wait(for:\.isEnabled,toEqual:true,timeout:115)
            if !ready {
                // Fixed native status titles only: do not serialize a web
                // accessibility tree containing invitation/file information.
                let status=app.staticTexts["desk.status.title"]
                let known=["Your transfer desk","Opening your desk","Loading transfer desk",
                           "Desk unavailable","Desk disconnected","Transfers paused"]
                let label=status.exists ? status.label : ""
                let safe=known.contains(label) ? label : "no visible native status"
                XCTFail("\(phase): native desk did not become ready (\(safe))")
            }
        }
        XCTContext.runActivity(named:"\(phase): actual authenticated WebKit controls appear") { _ in
            let desk=app.webViews.firstMatch
            XCTAssertTrue(desk.waitForExistence(timeout:30),"\(phase): no WebView after native readiness")
            // The brand link and Preferences button are exposed only by the
            // embedded shared UI, not the native loading or error screen.
            XCTAssertTrue(desk.links["OfflineBridge transfer desk"].waitForExistence(timeout:100),
                          "\(phase): expected web document link missing after native readiness")
            XCTAssertTrue(desk.buttons["Preferences"].waitForExistence(timeout:30),
                          "\(phase): authenticated web Preferences button missing")
        }
    }

    @MainActor private func dismissBrowser(_ app:XCUIApplication, title:String) {
        let done=app.buttons["Done"]
        XCTAssertTrue(done.waitForExistence(timeout:25),"\(title): no Done button")
        done.tap()
        XCTAssertTrue(app.navigationBars[title].waitForNonExistence(timeout:25),
                      "\(title): private file browser did not dismiss")
    }

    @MainActor func testForegroundLaunchAndPrivateFileBrowsers() throws {
        #if targetEnvironment(simulator)
        continueAfterFailure=false
        let app=XCUIApplication(); app.launch()
        let open=app.buttons["open.desk"]
        XCTAssertTrue(open.waitForExistence(timeout:30),"Native launcher missing"); open.tap()
        awaitDesk(app,phase:"Initial launch")

        let inbox=app.buttons["native.inbox"]; XCTAssertTrue(inbox.isEnabled); inbox.tap()
        XCTAssertTrue(app.navigationBars["Inbox"].waitForExistence(timeout:25),"Inbox did not open")
        dismissBrowser(app,title:"Inbox")
        let workspace=app.buttons["native.workspace"]; XCTAssertTrue(workspace.isEnabled); workspace.tap()
        XCTAssertTrue(app.navigationBars["Workspace"].waitForExistence(timeout:25),"Workspace did not open")
        XCTAssertTrue(app.buttons["Import…"].waitForExistence(timeout:25),"Native Import picker control missing")
        dismissBrowser(app,title:"Workspace")

        // Wait for the app to actually leave the foreground before activating
        // again. The resumed desk must pass both readiness gates anew.
        XCUIDevice.shared.press(.home)
        let background=app.state == .runningBackgroundSuspended || app.state == .runningBackground
            || app.wait(for:.runningBackground,timeout:8) || app.wait(for:.runningBackgroundSuspended,timeout:22)
        XCTAssertTrue(background,"App never entered background")
        app.activate()
        awaitDesk(app,phase:"Foreground resume")
        #else
        throw XCTSkip("Use the documented physical-device checklist instead")
        #endif
    }
}
