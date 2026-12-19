# Native workspace: host authorization seam (offline only)

**Status:** Default off. This package does not register a handler, start a worker, add a setting or contact a device. It must not be mounted alongside legacy pages on the same browser origin. No migration or production deployment is performed.

## Contract

- An independent trusted HomeHub control UI may post to the root of its control mux. The browser stays at the root; it never renders a device document or navigates to a device-specific subdirectory. Only exact registered IDs are accepted. Targets, paths, ports and worker endpoints are not client-supplied.
- Authorization reuses HomeHub's existing session signature, server-side session store, expected-origin checks and stream cancellation. No parallel login or fixture-cookie mechanism is introduced.
- Requests are POST, exact Host and Origin, JSON, an explicit same-origin-only header, no permissive CORS, no query string or route aliases. For local tests the only HTTP entry is a literal loopback address reached from a loopback peer without forwarding headers. Production HTTPS must use a direct TLS connection or the existing explicitly trusted HTTPS ingress. A private LAN address is not itself proof of identity.
- The typed worker receives a clean lifetime-bound context, never the browser request, its values or headers, user/session ID, HomeHub credentials or a device URL. A factory is configured by the host for exactly one immutable device registration. A view can return only a bounded raster image and accept bounded pointer clicks; no raw worker response, HTML, script, redirect, Set-Cookie or headers reach the browser. The in-process driver is a trusted boundary: drivers must reject excessive encoded size and dimensions before decoding untrusted pixels and must enforce the actual viewport bounds.
- Opaque random handles are checked against the verified session on every operation. Explicit close, logout, expiry and logout-all revoke the associated views. There are per-session and total live-view caps; all action calls have deadlines. Drivers must honor cancellation and dispose OS processes and credentials after abnormal termination.
- Do not include passwords in frames, JSON, URLs or logs. This seam does not implement device password storage, form injection, text entry, full session brokering or a deployment-ready browser.

## Proof

`go test -race ./cmd/homehub -run '^TestNativeWorkspace' -count=3` tests strict origin/JSON handling, unsigned and revoked sessions, exact registry selection, caps, click bounds, per-session ownership, frame re-encoding, clean request contexts and headers, explicit close, and cancellation of an in-flight frame on logout. The mock service listens on a temporary loopback TCP socket. It does not receive HomeHub cookies or authorization headers. No real credentials or external hosts are needed.

## Required before enablement

1. A trusted-only origin and control mux: remove all legacy paths and fallbacks that serve untrusted device HTML. HTTP cookies are scoped to host, not port: another port or a new backend process alone does not isolate a host cookie. Retire old workers, account for any existing service workers, and rotate old portal sessions before enabling on a repurposed origin. No permissive CORS. JSON and a custom header do not protect against same-origin script.
2. Wire a bounded raster/input transport and approved device registry adapter with an independent least-privilege per-device browser worker. Prove OS-level egress isolation, timeout/kill/reap, safe certificate verification, explicit lifecycle shutdown and a suitable idle timeout. Revoke any active workspace on registry changes; do not reuse a browser profile across devices.
3. Add a trusted UI with input ownership, viewport negotiation, sanitized diagnostics and accessible controls. Integrate the actual host login/CSRF, ingress and installed version, then run raster interaction tests with a real worker and Windows 11 Edge. This suite does not test real upstream login, LAN reachability, certificates, assets, downloads, WebSockets, or user-visible layout.
4. Keep the active 8098 deployment and saved configuration untouched until those boundaries and live product behaviors have been independently verified.
