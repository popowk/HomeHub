# Authenticated device-action regression

Run from the repository root with the project Go toolchain:

```sh
go test -race ./cmd/homehub -run 'Test(AuthenticatedProxyActionMatrix|Local404|RegisteredUpstream404)'
```

The matrix exercises the real HomeHub handler, using synthetic HomeHub and
device sessions and an invented RFC1918 subnet. The only outbound connections
loop back into the mock device server. Both the trusted LAN HTTP entry on 8098
and the alternate authenticated HTTPS request shape are tested. No passwords,
production endpoints or firmware are required.

| Workflow | Observed action replayed | Genuine device 404 class |
| --- | --- | --- |
| OpenWrt | Mounted Quickstart and Network Guide document navigation | `device_wizard` |
| PassWall | Four known built-in connectivity checks, configured-node URL test using a synthetic ID | `device_latency` |
| DSM File Station | Verified standard and retina folder images: fixed alias, authenticated mounted GET and PNG reply | `device_file_icon` |
| qBittorrent | Properties pane/toolbar and General/Content/Trackers/Peers/Web Seeds JavaScript | `device_torrent_properties` |
| qBittorrent | Read-only list refresh with an existing `rid` | `device_torrent_sync` |

For each action, the same known path then returns 404 from the mock device;
HomeHub must retain this status/body and record a registered-upstream 404
without saving the query, session or response text. Separate cases verify a
genuine portal-root 404 never reaches a device, an unauthenticated request
cannot use the proxy and a device can still deny its own session.

Optional evidence replays, using only already saved public assets:

```sh
HOMEHUB_TEST_NODE=/path/to/node \
HOMEHUB_TEST_PUBLIC_VENDOR_ASSETS=/path/to/saved/public/luCI/assets \
HOMEHUB_TEST_QBIT_CLIENT=/path/to/saved/qbit-client.js \
go test ./cmd/homehub -run 'Test(ObservedQbitReadOnlyActionEvidence|ObservedLuCIPassWallLatencyCallbacks|QuickstartActualInlineNavigationFixture)' -v
```

The optional LuCI replay executes the digest-checked vendor XHR with a mock
network. The optional qBittorrent check verifies the observed public asset
contains those same relative paths and read-only GET. It does not execute the
full WebUI JavaScript.

This is not a real-device login, a full File Station folder/file operation,
a per-torrent detail/API inventory, a PassWall outbound probe, or proof of
compatibility for other firmware. A 404 returned outside HomeHub cannot appear
in its server-side log. Source and route-family labels are diagnostic only;
they do not create new aliases or select a destination.
