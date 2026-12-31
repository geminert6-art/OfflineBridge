# Building and testing OfflineBridge on Apple platforms

These are engineering builds. A green Apple workflow verifies its **exact commit**, not another revision, a real iPhone, every supported OS version, or distribution signing. The macOS bundle is ad-hoc signed, not Developer ID signed/notarized. The iOS device compile is **unsigned** and its ZIP cannot be installed by tapping it on a phone. No Apple account or paid service is used by CI.

## Reproduce the checks on a Mac

Install Xcode and an iOS Simulator runtime using Xcode's Settings, plus Go **1.27.5** and Python 3.10+. The CI reference environment is macOS 26 and **Xcode 26.6**; the runner image and OS patch can move. CI deliberately pins the Xcode path and Go/gomobile versions rather than silently changing SDKs. The commands below create temporary workspaces and preserve your checkout. Use new output directories. **Use a spare, disposable macOS user for the mac gate.** It temporarily selects a new empty keychain for the test user, runs fixtures, restores the original search list/default and deletes the scratch keychain; do not opt in from your everyday Mac login. iOS uses a fresh temporary simulator.

```bash
export DEVELOPER_DIR=/Applications/Xcode_26.6.app/Contents/Developer
OB_DISPOSABLE_MAC_USER=1 bash tools/apple-ci.sh mac "$HOME/Downloads/OfflineBridge-mac-verification"
bash tools/apple-ci.sh ios "$HOME/Downloads/OfflineBridge-ios-verification"
```

Each job builds from the **actual allowlisted source archive**, compares every source file, mode and digest before and after the build, and saves an aggregate concordance record. Outputs include build/SDK details and SHA-256 checksums (`shasum -a 256 -c SHA256SUMS.txt`). This is a reproducible procedure with pinned tool inputs, not a claim that Xcode signatures, timestamps or package bytes are identical across machines.

- **macOS:** Go vet, uncached Go tests, selected race tests, native smoke check of the packaged app. The three independent core gates each record their own status and still attempt the native bundle build/smoke if a core check fails; any failed gate rejects the job and prevents artifact upload. The archive contains a universal Intel/x86_64 + Apple silicon/arm64 bundle. CI runs the entry point tests independently on both CPU types. See `platform/macos/` for bundle-specific usage and distribution limitations.
- **iOS:** builds device and simulator slices from the *same pinned* Go binding; validates actual binary architectures; links the real app against the XCFramework; creates a fresh throwaway simulator, builds a Debug test product and runs/validates its unit and UI suites independently. A failed, skipped, or empty test run fails the gate. No existing user simulator is erased or selected. The workflow separately compiles a clean Release simulator app, extracts it from the final ZIP and asks the simulator to install and launch it. That ZIP is for Xcode Simulator, not a phone. Only aggregate metrics and engineering build outputs are uploaded; raw device state, keys, QR codes, XCTest screenshots/attachments and logs are not packaged as artifacts.
- **Physical device:** use Xcode with the local signing settings for your own team. A compatible physical iPhone or iPad, user-accepted local-network permissions and a consenting peer on the same LAN are needed to validate actual peer transfer, file-provider import/export, suspension/resume and interoperability. A simulator green check cannot establish those facts.
- **Store/production:** no release certificates, provisioning profiles or Apple credentials are stored in this repo. This workflow does not sign/post to the App Store, publish releases, or notarize macOS binaries.

To open the iOS source directly in Xcode:

```bash
bash tools/build-ios-binding.sh
open platform/ios/OfflineBridge.xcodeproj
```

Choose the **OfflineBridge** scheme, select a simulator and run or test. For your own hardware, select the team/signing settings in Xcode and a valid unique identifier if required. The build helper will not overwrite an existing `artifacts/Apple/Mobile.xcframework`; move the old generated copy out of the way before rerunning it. An empty framework output path can also be supplied for ephemeral builds. Apple targets must be built on macOS with a full Xcode install. The build derives its gomobile/gobind version from go.mod and verifies the pin against the tested release.

## CI scope

`.github/workflows/apple.yml` runs on the `apple-platform-support` branch, pushes to `main`, pull requests and manual dispatch. Only public repositories and the standard `macos-26` and `macos-26-intel` labels are used. It never uses a paid larger runner or an account credential. If a repository is private, these jobs deliberately skip: use a local Mac instead. Existing Windows and Android workflows are independent.

**References**

- [GitHub hosted runner sizes, labels and public/private usage](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)
- [Apple silicon macOS 26 image and available Xcodes/simulators](https://github.com/actions/runner-images/blob/main/images/macos/macos-26-arm64-Readme.md)
- [Intel macOS 26 image](https://github.com/actions/runner-images/blob/main/images/macos/macos-26-Readme.md)
- [Pinned golang.org/x/mobile gomobile reference](https://pkg.go.dev/golang.org/x/mobile@v0.0.0-20261210021432-8278c22f72ca/cmd/gomobile)
- [Apple: running on simulated or physical devices](https://developer.apple.com/documentation/xcode/running-your-app-on-simulated-or-physical-devices)
- [Apple: developer accounts, personal-device signing and distribution](https://developer.apple.com/help/account/basics/about-your-developer-account/)
