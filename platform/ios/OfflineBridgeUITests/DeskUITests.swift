import XCTest

final class DeskUITests: XCTestCase {
    func testForegroundLaunchAndPrivateFileBrowsers() throws {
        #if targetEnvironment(simulator)
        continueAfterFailure=false
        let app=XCUIApplication(); app.launch()
        let open=app.buttons["open.desk"]; XCTAssertTrue(open.waitForExistence(timeout:8)); open.tap()
        // The application exposes these links only inside the trusted web
        // workspace. This is not a native splash-screen assertion.
        let desk=app.webViews.firstMatch
        XCTAssertTrue(desk.links["OfflineBridge transfer desk"].waitForExistence(timeout:30))
        XCTAssertTrue(desk.buttons["Preferences"].exists)
        let inbox=app.buttons["native.inbox"]; XCTAssertTrue(inbox.isEnabled); inbox.tap()
        XCTAssertTrue(app.navigationBars["Inbox"].waitForExistence(timeout:8)); app.buttons["Done"].tap()
        app.buttons["native.workspace"].tap()
        XCTAssertTrue(app.navigationBars["Workspace"].waitForExistence(timeout:8))
        XCTAssertTrue(app.buttons["Import…"].exists); app.buttons["Done"].tap()
        // Background/foreground must obtain a fresh session, not replay the
        // consumed bootstrap URL from the previous WebView.
        XCUIDevice.shared.press(.home); app.activate()
        XCTAssertTrue(app.webViews.links["OfflineBridge transfer desk"].waitForExistence(timeout:30))
        #else
        throw XCTSkip("Use the documented physical-device checklist instead")
        #endif
    }
}
