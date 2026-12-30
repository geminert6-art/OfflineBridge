# Contributing

OfflineBridge values explicit consent, recoverability, trustworthy cross-platform behavior, accessible interactions and maintainable code. Please reproduce an issue with synthetic files before reporting. Do not submit private device certificate keys, live invitations, user files, paths, logs with personal data, signing credentials, or app state backups.

## Workflow
1. Read the relevant protocol or platform notes.
2. Create a small focused patch and add regression tests for it.
3. Run `go test ./...`, `go test -race ./internal/...`, and `go vet ./...`.
4. For UX changes run the browser workflow tests against actual disposable peers, check mobile and desktop layouts and keyboard use.
5. For platform changes build the actual APK/Windows executable. Label emulator/cross-build evidence separately from physical-device results.
6. Describe what was tested, limitations, threat-model changes, and any user-facing migration.

Do not weaken exact certificate pinning, origin checks, receiver approval, established profile grants, staging integrity, path confinement, no-clobber publication or recoverable version behavior to make a test pass. Never add telemetry, third-party runtime services, hidden filesystem scanning, or auto-start without explicit user control. Use standard cryptographic libraries, not custom encryption.

## Security issues
Prefer a private security report to a public issue for vulnerabilities that could expose files or enable unauthorized writes. Include minimal reproduction with disposable data and affected build version. Do not include exploit payloads targeting other users. See [SECURITY.md](SECURITY.md).
