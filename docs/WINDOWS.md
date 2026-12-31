# OfflineBridge on Windows

OfflineBridge shares **only the files you select** or a folder you explicitly link to a particular trusted device. The Windows app runs under your own account. It needs no administrator service, subscription, or internet connection at runtime.

## Local folder paths

The Windows filesystem compatibility patch accepts valid short (8.3) and long names for ordinary local-volume directories. Folder authorization rejects symbolic links, junctions, other reparse points and ambiguous trailing-dot/space paths; protected application state and overlapping linked roots remain excluded. Select a real folder on a local volume rather than a UNC/mapped network share or a substituted drive. This constraint keeps the selected directory's identity and containment checks meaningful. If an older linked directory is unavailable (for example, on an unplugged drive), new grants may be refused until that directory is reconnected or the old profile is removed.

The patch changes the source, not previously distributed R12 installers. Do not rely on a package built before this fix for irreplaceable files; keep a separate backup and complete native-device validation.

## Install and pair

1. Compare the downloaded installer or portable executable with its entry in the matching release checksum file. In PowerShell, use `Get-FileHash -Algorithm SHA256 -LiteralPath '.\OfflineBridge-1.0.0-rc.1-r12-windows-x64-setup.exe'` for R12; substitute the actual downloaded filename for other revisions. This release candidate is **not Authenticode-signed**; a matching digest proves you have the published bytes, not that Windows has certified the publisher. Do not disable security software.
2. Run the x64 installer for your Windows account and launch **OfflineBridge** from Start. If you prefer no installer, run the portable x64 executable. The portable build still stores its **private state in your profile**, not beside the EXE. By default a dedicated Edge app window opens where machine-installed Edge is available; otherwise your default browser opens the local app.
3. Put Windows and Android on the same local Wi-Fi network or personal hotspot. WAN access is not needed. If Windows asks for firewall access, allow it only on a private network you trust. Do not enable router port forwarding or disable your firewall.
4. Choose **Pair a device** on Windows. On the other device, choose **Use an invitation** and scan or paste that invitation **only into OfflineBridge**. It contains a short-lived secret. Check the device identity in the approval dialog before trusting the other device; an advertised name alone is not proof.
5. Choose the paired device and the files to send. Review the proposed files and destination on the receiver, then accept. No file executes automatically.

The local window can show an address beginning `http://127.0.0.1`. That is the UI **on this PC**, not the network file-transfer service. Peer transfers use a separate TLS 1.3 listener and pinned device identities. Do not send your browser's launch address or test readiness file to another person.

## Close, reopen and quit

- **Closing the window is not quitting the app.** This lets an approved transfer continue while the interface is closed.
- Launch OfflineBridge again to reopen the existing process. It does not create another identity or another listener for the same state folder. The native launcher authenticates the existing instance before asking for a fresh, one-use UI link.
- In the Windows notification area (possibly under the hidden-icons arrow), click its bridge icon to open the app, or use the context menu for **Open** / **Quit**. Keyboard activation is supported by the standard Windows notification UI. Quit asks for confirmation and indicates whether transfers are active or pending.
- You can also choose **Preferences → Quit OfflineBridge** in the app. This stops the listeners; already received files are kept. Reopen both peers and choose **Retry** on interrupted outgoing transfers when available.
- No scheduled task, startup item, service, firewall rule, or browser extension is installed. Turning the computer off stops its transfers until you run it again.

## Files and device state

| Location | Purpose |
| --- | --- |
| Your Windows **Downloads** known folder → `OfflineBridge Inbox` | Default place for accepted files. You can change future acceptances in Preferences. |
| `%LOCALAPPDATA%\OfflineBridge` | Private device identity, peer trust, staged file data, transfer receipts and sync metadata. Do not share or synchronize this folder. |
| `%LOCALAPPDATA%\Programs\OfflineBridge` | Installed program, license and third-party notices. Portable mode does not install here. |

The launcher uses Windows known-folder APIs, so a redirected Downloads folder may differ from `%USERPROFILE%\Downloads`. A private state directory created by the launcher has a protected access-control list for the current Windows user and SYSTEM; an existing state folder must already be private. It will not repurpose an unrelated nonempty directory. The device identity and desktop-reopen credential use current-user Windows DPAPI. **The inbox and staged file contents are not encrypted at rest by OfflineBridge.** Windows account permissions and your device's storage protection still matter.

The installer removes program files on uninstall, not your received files, linked folders, identity, or history. If intentionally resetting a test identity, first quit OfflineBridge. Renaming or removing the private state folder makes existing device pairings unusable; use device revocation in the other app and pair again. Do not do this to fix an ordinary connection issue.

## If a peer is not visible

- Keep both apps open and on the same LAN. Avoid guest networks that isolate clients; some access points block multicast discovery even when normal local connections work.
- Use an invitation or update a trusted peer's local IP and port. Choose the active Wi-Fi/Ethernet LAN address when creating an invitation; `127.0.0.1` only reaches the same machine. VPN adapters may have another local address.
- Check the receiver's app is still running and its Windows firewall allowance is for the intended private network.
- Pairing does not grant unlimited filesystem access: a file offer needs acceptance, and a named folder link is separately granted to one trusted device. If a fingerprint changes unexpectedly, do not approve it as the old peer.
- If the app says “state is already open,” use its tray icon or existing window to quit, then relaunch. The program will not kill processes or steal locks. A broken **desktop session record** is distinct from the permanent peer certificates; do not reset your device identity just to reopen a window.

## Developer / headless use

Running a second command with the same state folder reopens the first process; its existing preferences, listen address and inbox remain unchanged. A **new, dedicated, private** state folder creates an independent device identity. Keep the inbox outside that folder.

```powershell
.\OfflineBridge-1.0.0-rc.1-windows-x64.exe --help
.\OfflineBridge-1.0.0-rc.1-windows-x64.exe --version
```

Options: `--state-dir`, `--inbox`, `--name`, `--listen`, `--no-open`, `--disable-discovery`. `--no-open` runs without a browser or tray. Use `--listen 127.0.0.1:0` for local-only QA. The GUI-subsystem Windows release may not display console output when double-clicked. For terminal-focused development, build the Go main without `-H=windowsgui`.

Two opt-in test outputs are available: `--ready-file <NEW path>` and `--ready-json`. Both include a sensitive, expiring, one-use local UI URL; **never publish or paste those records**. Use `--no-open` when testing so a browser does not consume the single-use link. The readiness file uses no-clobber atomic publication, requires a private parent directory on a hard-link-capable filesystem, and will not replace an existing file. Ordinary launches never print session links. Before starting the next test use a distinct readiness filename, not the original file.

## Verification and limits

The command supports reproducible tests with disposable state. From the repository:
```sh
. tools/cloud-env.sh                   # optional pinned toolchain
go build -buildvcs=false -o /tmp/offlinebridge ./cmd/offlinebridge
go test -buildvcs=false -race ./cmd/offlinebridge
python3 cmd/offlinebridge/testdata/process_smoke.py /tmp/offlinebridge
python3 cmd/offlinebridge/testdata/transfer_shutdown_smoke.py /tmp/offlinebridge
```

The Linux cloud tests exercise the same Go launcher/control service across real separate processes, a real loopback TLS pairing, reopening, explicit Quit and abrupt restart/resume. The Windows x64 GUI binary is cross-compiled from the actual application, and its NSIS payload can be checked against the standalone executable. **These checks do not establish actual Windows install/launch, DPAPI, notification-area rendering, physical Wi-Fi throughput, or physical Android interoperability.** See the release's independent QC report for its tested platforms and open issues.

Implementation references: Microsoft's [notification-area guidance](https://learn.microsoft.com/en-us/windows/win32/shell/notification-area), [NOTIFYICONDATAW](https://learn.microsoft.com/en-us/windows/win32/api/shellapi/ns-shellapi-notifyicondataw), [TrackPopupMenu](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-trackpopupmenu), and [current-user DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata). OfflineBridge does not require those sites at runtime.
