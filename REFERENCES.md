# Reference study
- [LocalSend protocol](https://github.com/localsend/protocol): separate discovery, prepare/accept, upload and cancel; discovery may fail. Implement manual/QR address fallback and explicit receiver offer.
- [Syncthing](https://docs.syncthing.net/users/syncing.html): block hashes, staged writes, reconciled watcher/scan, conflict preservation. Apply independent integrity checks, staged publication, common-baseline conflict copies and case clash detection.
- [KDE Connect](https://kdeconnect.kde.org/): durable named own-device relationships; show trusted devices, last contact and revoke.
- [Quick Share](https://support.google.com/android/answer/13801258?hl=en): receiver approval and destination transparency. Show identity, bytes, filenames and destination before acceptance.
- [Syncthing security](https://docs.syncthing.net/users/security.html): TLS authentication by certificate fingerprint; use exact SHA-256 DER fingerprint, explicit verified pairing.
- [Go os.Root](https://go.dev/blog/osroot): descriptor/handle-relative traversal-resistant directory operations.
- [Android SAF](https://developer.android.com/training/data-storage/shared/documents-files): persisted document/tree URIs and ContentResolver, no blanket filesystem access.
- [Android UIDT](https://developer.android.com/develop/background-work/background-tasks/uidt): visible user-initiated transfer, OS background restrictions.
- [Android LAN permissions](https://developer.android.com/privacy-and-security/local-network-permission): handle platform permission/denial.
- [DPAPI](https://learn.microsoft.com/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) and [Android Keystore](https://developer.android.com/privacy-and-security/keystore): device secret protection.
Original design/implementation; no copied unlicensed code. OfflineBridge differentiates through one account-free workspace with explicit transfer approvals and previewable, recoverable folder synchronization.
