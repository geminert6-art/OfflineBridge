# OfflineBridge security model

OfflineBridge is designed for file exchange across a local, potentially hostile network. It does not require a cloud account, hosted relay, central discovery server, telemetry or WAN connectivity. This is a design and implementation contract, not a claim that the software has been professionally audited.

## Threat model and limits

| In scope | Security control |
| --- | --- |
| LAN eavesdropping, packet injection, DNS/ARP spoofing | TLS 1.3, exact peer certificate pins, authenticated TLS client certificates. |
| Impersonation via a copied name, claimed ID, stale IP or discovery announcement | Never trust discovery; use the SHA-256 fingerprint of the actual certificate from the completed TLS handshake. |
| Unsolicited sharing and previously paired peers | Explicit pairing and destination approval; re-check trust per operation; revoke locally; do not grant access to unrelated folders. |
| Malicious manifests and files | Validate every field, path, size and hash; stage writes under a selected destination, and publish only verified data. Never execute or automatically open incoming files. |
| Unexpected disconnect, resume/replay, concurrent changes | Receiver-generated opaque IDs, persistent verified chunk state, idempotent authorized retries, conflict preservation. |
| Local websites attacking the desktop UI | Separate loopback-only UI/control listener; bootstrap/session authentication, strict Host/Origin checks and CSRF protection for mutations. |

A compromised operating system, malicious process running as your user, physical access to an unlocked device, compromised Android document provider, or malicious recipient who already has the file is not solved by transport encryption. A hostile access point can delay, drop, or block service. Local discovery may reveal an app/device presence and listening port; encryption does not hide network endpoint addresses or traffic volume. Never send pairing codes to strangers or expose the LAN listener to the internet.

## Device identity

- Each installation creates an Ed25519 keypair and a self-signed X.509 certificate using Go's cryptographic standard library. Device ID = lowercase hexadecimal SHA-256 of the exact DER leaf certificate (64 hexadecimal characters). It is stable across restarts, not derived from the user name, phone number, machine name, address or filesystem.
- The certificate is long-lived (20 years), with a 24-hour generation clock allowance. An expired/corrupt/undecryptable identity fails closed instead of silently regenerating. Reinstallation or a reset that destroys the ID requires explicit re-pairing on both sides.
- The key and certificate are saved atomically to the service's private state directory. On Windows the identity blob is encrypted at rest with current-user DPAPI, not machine scope; if DPAPI fails, startup fails. Linux uses owner-only permissions, not filesystem encryption. On Android the native wrapper provisions a non-exportable Android Keystore AES-GCM key to protect and authenticate the stored Ed25519 identity blob. Both protection callbacks must be initialized before the core opens its identity directory; no plaintext fallback is allowed. The decrypted Ed25519 key necessarily exists in service memory during TLS signing, so this does not make the Ed25519 key itself non-exportable. Android state belongs in the app-private no-backup directory; hardware backing depends on the device.
- Identity storage is designed for one active service instance per state directory. Do not share identity directories between devices or concurrent service processes. The trust list is persisted by atomic same-directory staging/rename and never mutated in memory before the write succeeds. Local directory permissions and OS policy remain the at-rest boundary.

## Transport and pairing protocol

TLS 1.3 is mandatory for LAN peer transport. Server requires a client certificate, verifies the handshake's proof of key possession and allows an unknown certificate to reach only the explicitly restricted pairing flow. Session tickets are disabled. The client always pins the expected server fingerprint and expiration, verifying the signature through TLS; there is no certificate-warning override, plaintext fallback or arbitrary unverified endpoint.

1. A device user opens pairing to generate a one-use QR/manual invitation. The invitation includes protocol version (1), local device name and ID, endpoint, 256-bit random URL-safe token and expiration (two minutes). It is sensitive, should never be logged or sent to a central service, and is stored only as a token hash in memory. Regeneration, cancellation, redemption, expiration and restart invalidate it.
2. The other user enters/scans the invitation out of band. Connect to its endpoint only after configuring its exact certificate pin. Obtain the inviting device name/ID from the local invitation UI, not a network assertion.
3. During pairing, the receiver compares the request's claimed ID to the actual authenticated TLS peer certificate digest. Consume the token atomically and create a short-lived pending request associated with that exact peer ID, not with the IP or user name.
4. Show a locally generated identity confirmation on both devices. Receiving side explicitly approves the pending request; sender has explicitly elected to pair with the inviting certificate. A consumed invitation **does not** create a trust record on its own. Failed, rejected, expired or cancelled requests must require a fresh attempt. No silent trust via discovery.
5. Trust persists the explicitly approved device ID and sanitized display name. Future transport authenticates each endpoint by its certificate pin/proof of possession. The request handler derives peer identity from the TLS session and checks current trust for every action. Never authorize by a device ID in JSON or an unauthenticated HTTP header.
6. Revoking trust invalidates authorization for future requests immediately. The transfer layer should terminate/deny ongoing operations before the next durable chunk/publish check and must re-check authorization before accepting final data. A peer can keep already-received copies; revoking cannot retrieve them.

Unknown peers may invoke only bounded invitation/pairing routes. Pair admission, status and cancellation should be scoped by cryptographic peer ID and short expiry. No unknown-peer file lists, root paths, outgoing files or sync metadata. An approved peer is not a universal file permission; explicit transfer acceptance and selected folders remain required. HTTP clients must not follow redirects to another endpoint and must use bounded headers, bodies, connection/response times and concurrency.

## File boundaries

Treat every wire filename and relative path as untrusted. Reject traversal, absolute/drive/UNC names, alternate data streams, Windows reserved names, control characters, path component collisions and ambiguous normalization. Reject links/reparse points and escape attempts. Use descriptor/handle-relative os.Root operations, not only string-prefix containment, and never expose an arbitrary local-file-read API. Stage data in the destination's controlled area, check declared chunk lengths and repeated chunk bytes, then independently verify the full-file SHA-256, revalidate destination, then safely publish without overwriting an unrelated file. A destination update during transfer must produce a conflict or require renewed approval.

On Android, selected shared folders/files come from the Storage Access Framework's picker and URI permissions. Do not seek broad storage access or derive physical paths from content URIs. A document provider may lack safe atomic replace semantics; when unavailable keep both versions and require explicit resolution. Revocation or missing URI permission must fail safely. Do not promise background behavior beyond Android platform constraints.

## Reporting and release validation

Report suspected vulnerabilities privately to the maintainer when a verified project contact is available. Do not publish private files, device key material, live invitation tokens or LAN addresses in public issue reproductions. Include a minimal synthetic repro and platform/build details. Never describe cloud tests as a physical-device security audit. Windows DPAPI must be checked on actual Windows; Android app-private state and scoped access on an actual device; network isolation and hostile peer tests on representative networks.

## Primary-source design references

- [TLS 1.3 standard, RFC 9846](https://www.rfc-editor.org/info/rfc9846/)
- [Syncthing security principles](https://docs.syncthing.net/users/security.html) and [device ID design](https://docs.syncthing.net/dev/device-ids.html)
- [Go traversal-resistant root APIs](https://go.dev/blog/osroot)
- [Windows DPAPI](https://learn.microsoft.com/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata)
- [Windows file naming/namespace rules](https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file) and [reparse points](https://learn.microsoft.com/en-us/windows/win32/fileio/reparse-points)
- [Android Keystore](https://developer.android.com/privacy-and-security/keystore) and [Storage Access Framework](https://developer.android.com/training/data-storage/shared/documents-files)
