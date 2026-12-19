# Cowatch TODO

Use the existing repo. Build the new room path in `server/cmd/server` and migrate the extension in small, testable changes. Use concrete types and keep interfaces at the transport, identity, and player boundaries.

[Requirements](0.REQUIREMENTS.md) · [Entities](1.ENTITIES.md) · [Protocol](2.PROTOCOL.md) · [Current implementation](X.CURRENT_IMPLEMENTATION.md)

For each change, settle the relevant behavior in the spec and write a short acceptance scenario with an observable result. Verify it through the public HTTP/WebSocket flow or the browser. Defer tests for internals that are still changing.

## 1. Room lifecycle

- [x] Make one room loop own in-memory membership and lifecycle changes. Keep the room registry and socket I/O in the HTTP/WebSocket layer.
- [x] Implement create and join on the documented endpoints with `cowatch.v1.json`. Verify that a viewer joining first sees the creator's reserved owner slot and that the creator reclaims it on join.
- [x] Give each socket one writer, a bounded outbound queue, and cleanup that runs once. Route heartbeat and delivery without blocking the room loop.
    - [x] Verify that the event bus isn't blocked by stalled connections.
- [x] Implement disconnect, reservation, reconnect, explicit leave, ownership transfer, and expiry. Reject pending and late traffic from replaced sockets.
- [x] Verify create → join → disconnect → reconnect → leave against a local server over HTTP and WebSocket with a supplied test identity. Check concurrent joins, ownership transfer, and both expiry timers. In a full room, a reconnect reclaims its reserved slot. Closing a replaced socket leaves the new one active. Run `go test -race ./internal/...` from `server/`.

## 2. Queue and permissions

- [x] Add the bounded queue, versioned index edits, and author-based permissions. Reject stale or invalid edits without changing state.
- [x] Resolve policy submission and administrator grant rules in the protocol, then implement both flows.
- [x] Verify the queue cap, concurrent edits, ownership checks, admin reset on disconnect, and roster or queue updates after accepted changes.

To verify, let everyone add videos and limit removal to authors. Two authorized editors act on the same queue version. One edit succeeds. The other gets `stale_queue` and the current queue. An administrator loses their privileges after disconnecting and reconnecting.

## 2.5. Manual testing

- [x] Verify pinging.
- [x] Verify reconnections to the server (that they update presence correctly).
- [x] Verify that a socket connecting in a room that they're already connected to closes the old one
- [ ] Verify that connection to a new room for an existing socket is prohibited.
- [ ] Verify that a connection to a new room for a new socket with an existing ID is prohibited unless their presence is reserved.

Maybe reservation is too long :3

- [ ] Verify all other features

## 3. Authentication and credential boundaries

- [ ] Settle guest credential issuance and renewal, Google OAuth handoff, and browser-compatible WebSocket admission. Decide how the extension receives actionable admission failures.
- [ ] Support room creation and join for both guests and Google-signed-in users. Match reconnects by private identity.
- [ ] Keep credentials in extension-owned storage. Remove private IDs and credentials from public rosters, page events, and logs. Apply the agreed abuse limits before public access.
- [ ] Verify guest and Google sign-in, invalid or expired credentials, authenticated reconnect, and public payloads with no credentials.

## 4. Extension room session

- [ ] Repair the TypeScript config and make required build settings fail fast when missing.
- [ ] Move network state, retry, and cleanup into the room session. Keep one active session per browser and close the previous socket on tab switch. Replace per-ping listeners and cross-clock RTT calculations with the documented heartbeat and server-side latency measurement.
- [ ] Connect the existing UI to public room state and actions. Keep YouTube calls in the player adapter and limit the page bridge to the data it needs.
- [ ] Build and type-check the extension. Verify create, join, reconnect, leave, and tab switching in Chromium and Firefox.

## 5. Playback and broadcaster handoff

- [ ] Implement broadcaster selection, assignment terms, command routing, and timestamped snapshots. Follow the documented behavior for a disconnect after an accepted command.
- [ ] Resolve mismatched video on handoff, missing broadcaster on first load, and late or duplicate end reports before enabling automatic advance.
- [ ] Implement first load, play/pause/seek, skip, advance, and idle release. Collect metadata from the loaded page and stop player updates and timers when they no longer apply.
- [ ] Verify paused first load, a queue with repeated videos, disconnect and handoff, current video with an empty upcoming queue, final skip or end, and ad recovery on live YouTube in both browsers.

## 6. Cutover and capacity

- [ ] Run the complete new flow before retiring the legacy `/reflect` path. Align build and setup instructions with the server and extension that ship together.
- [ ] Resolve the legacy registry races before the final full-suite race check, either by fixing the retained path or retiring it with its tests at cutover.
- [ ] Load-test the target Droplet with 10k sockets, active 100-member rooms, slow clients, and reconnect bursts. Record p99 sync delivery separately from player application time. Measure room operation latency, memory, CPU, and JSON egress against the requirements.

## Test baseline

- `go test ./...` and `go build ./...` pass. `go test -race ./...` fails on the legacy socket registry. Track resolution in stage 6.
- Extension bundling passes. Type-checking fails because `tsconfig.json` references missing `src/types.d.ts`. Track resolution in stage 4.
- Live YouTube behavior and target capacity still need validation in stages 5 and 6.
