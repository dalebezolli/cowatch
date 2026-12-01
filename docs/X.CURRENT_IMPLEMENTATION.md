# Room and connection protocol

This documents the current code. See [Requirements](0.REQUIREMENTS.md), [Entities](1.ENTITIES.md), and [Protocol](2.PROTOCOL.md) for the redesign.

`docs/base` has two Go server entry points. The YouTube extension implements the root server's `/reflect` protocol. The Makefile builds `cmd/server`, which serves the separate `/api` protocol. The Next.js site contains landing and auth test/result pages.

## Extension and root Go server

| Schema | Fields |
| --- | --- |
| Go room | `RoomID`, `Host *Client`, `Viewers []*Client`, `Settings`, `CreatedAt`, cached `VideoDetails` |
| Wire room / TS `Room` | `roomID`, `host: Client`, `viewers: Client[]`, `settings: {name}`, `createdAt` (Unix seconds) |
| Go client | `Connection`, `IPAddress`, `PrivateToken`, `PublicToken`, `Type` (0 inactive, 1 host, 2 viewer), `Name`, `Image`, `Email`, `RoomID`, `LatestReply`. The connection manager indexes live sockets by private token. |
| Wire member / TS `Client` | `name`, `image`, `publicToken`. TS `AuthorizedClient` adds `privateToken`. Auth responses also include `email`. |
| TS `ClientState` | `systemStatuses`, `serverStatus` (connecting/connected/failed), `clientStatus` (disconnected/innactive/host/viewer), `connection`, `client`, `room`, `videoId`, `isPrimaryTab`, `isShowingTruePage`, `pingTimestamp`, `rtt`, `droppedPingRequestCount`, `pingRequestIntervalId`, `pingTimeoutId`. Socket, client and room are nullable. |
| Playback snapshot | `{id, state, time}` with YouTube video ID, numeric player state and position in seconds |
| Video details | `{title, author, authorImage, subscriberCount, likeCount}`, all strings |

Requests carry `{version, actionType, action}`, with a JSON string or empty string in `action`. Replies carry `{actionType, action, status, errorMessage}`, with JSON data or null in `action` and status `ok` or `error`. The server checks the version for every request except `Ping`.

| Flow | Events and effects |
| --- | --- |
| Sign in | `GET /auth-await` with a stored token returns the user. The login socket on the same route first sends `{success, client}`. `/auth/` redirects to Google, and `/auth/callback` completes the exchange and relays `{success, client, user?, error}`. UI emits `CollectClient`; core stores the token, sends `SendRoomUIClient` and opens `/reflect?auth=…`. `Authorize` exists in extension request/reply code, with no registered root-server handler. |
| Connect / resume | Socket upgrade looks up the authenticated client and reuses its record when present. `AttemptReconnect` replays the join flow for retained membership. With no retained room, it returns silently. Inactivity cleanup removes the client and may close its room. |
| Host | `HostRoom {name}` → `HostRoom Room`. Server validates the name and creates the room with the requester as host. |
| Join | `JoinRoom {roomID}` → `JoinRoom {room, clientType}`. Server may send cached `ReflectVideoDetails` to the joiner and sends `UpdateRoom Room` to room members. |
| Leave | `DisconnectRoom` → `DisconnectRoom` for the leaver. Viewer departure produces `UpdateRoom` for remaining members. Host departure disconnects viewers and unregisters the room. |
| Playback | Host `SendReflection` → `ReflectRoom` with the snapshot for viewers. Core sends `SendPlayerInterceptorClientStatus` and `UpdatePlayer`. The interceptor synchronizes the YouTube player. |
| Metadata | Host `SendVideoDetails` → cache on room and `ReflectVideoDetails` to viewers → `UpdateDetails` in the interceptor. |
| Heartbeat | Wire `Ping` → `Pong {timestamp}` → `SendRoomUIPingDetails`. The extension sends `timeStamp` from its socket timer. |
| Failure | Server errors use the same response envelope with `status: "error"`. Connection code emits `SendError {error, actionType, resolutionStrategy}` for handled errors. |

### Extension-local events

Document events use `CowatchClient:<event>` toward core and `CowatchCore:<event>` from core, with JSON text in `CustomEvent.detail`.

| Flow | Local events |
| --- | --- |
| Startup / state | `ModuleStatus {system, status}` updates readiness. `GetState` → `SendState`. `SendRoomUISystemStatus` reports module, client, server and primary-tab status. |
| Primary tab | `SwitchActiveTab` → runtime `UpdateActiveID`. Startup uses runtime `GetCurrentID`. Background replies to tabs with `{id, isActive}` and clears its active ID when that tab closes. |
| Room state | `HostRoom`, `JoinRoom`, `DisconnectRoom` send their wire counterparts. Replies and `UpdateRoom` drive `SendRoomUIUpdateRoom {room, status}` and `SendPlayerInterceptorClientStatus {clientStatus, videoId, isShowingTruePage, isPrimaryTab}`. |
| Player page | `ShowTruePage {videoId}` updates core's player-page state. `SendReflection` and `SendVideoDetails` carry the same payloads as the wire requests. |
| Declarations | DOM `Ping {timestamp}` and core `LimitInteractivity {videoId}` are declared without runtime wiring. `UpdatePlayer` is declared with empty details and receives the reflection snapshot at runtime. |

[Root server entry](../server/main.go) · [Room](../server/room.go) · [Client and envelopes](../server/client.go) · [Dispatch and membership](../server/manager.go) · [Handlers](../server/message_handlers.go) · [Auth](../server/auth.go) · [Extension schemas](../extension/src/types.ts) · [Local handlers](../extension/src/client_message_handlers.ts) · [Socket handlers](../extension/src/connection_messages.ts) · [Connection](../extension/src/connection.ts) · [Background](../extension/src/background.ts)

## `cmd/server` API

- `POST /api/rooms` creates a named room and reserves the creator's owner slot.
- `GET /api/rooms/{roomId}/connect` uses Bearer authentication and the `cowatch.v1.json` subprotocol. The joining socket receives `room.joined`. Existing members receive `room.members`.
- The room loop owns membership and replaces an older socket for the same member. The server sends WebSocket Ping frames every 10 seconds, with a 15-second read deadline renewed on Pong.
- Room events currently cover admission and roster updates. Queue, policy, and broadcaster fields carry initial values. The current room inactivity timer is 10 minutes.
- The Google OAuth flow uses `/api/auth/init` for the login socket, `GET /api/auth/redirect` for the provider URL, `GET /api/auth/callback` for the OAuth callback, and `GET /api/auth` for credential lookup.

See [Protocol](2.PROTOCOL.md) for v1 payloads and planned flows.

[API entry](../server/cmd/server/main.go) · [Routes](../server/internal/http/server.go) · [Room domain](../server/internal/domain/room/room.go) · [Events](../server/internal/domain/room/events.go) · [Room socket](../server/internal/http/room_socket.go) · [Socket output](../server/internal/http/websocket.go) · [Auth](../server/internal/http/auth.go) · [Auth relay](../server/internal/service/auth_relay.go)
