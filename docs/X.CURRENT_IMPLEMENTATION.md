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

| Schema | Fields |
| --- | --- |
| HTTP room | `{id, name}`, with a UUID room ID. The domain also stores owner ID, host IDs, watcher IDs and active flags, playlist, latest reflection, event channel and event dispatcher. |
| Watcher connection | Socket, authenticated user, room, stop channel and ping ticker. Server indexes watchers by private user ID. |
| User | JSON `{id, publicId, email, name, icon}`. The Go model also stores auth ID, creation time and tester status. |
| Watcher roster item | `{publicId, isHost, isOwner, isActive}`. The roster builder currently fills `publicId` from the private-ID map key. |
| Playback | `{videoId, playbackState, playbackSeconds}`, with integer state and seconds. The response adds `sentAt`; the domain also tracks the sender. |
| Playlist entry | `VideoID`, `QueuedBy`. Domain methods add, remove and read queue entries. |
| Envelopes | HTTP `{data, error}`. Room socket input `{type, details, requestDate, from}`, with JSON text in `details` and socket identity replacing `from`. Output `{type, details}`, with structured data or null. |

| Flow | Events and effects |
| --- | --- |
| Auth | Socket `/api/auth/init` → `{data: processID, error: null}`. `GET /api/auth/redirect?process-id=…` returns the provider URL. `GET /api/auth/callback` processes code and state and relays the user as raw JSON to the auth socket, then closes it. `GET /api/auth` looks up a user from the Authorization header. |
| Create / read | Authenticated `POST /api/room` creates a room named `Test room`, grants the creator host status and starts its event loop. `GET /api/room/{roomId}` returns the HTTP room. |
| Join | Authenticated socket `/api/connect/{roomId}` marks the watcher active. Internal `initConnection` → `initConnection {isOwner, isHost, reflection}` to the newcomer. Internal `updateWatchers` → `updateWatchers {Watchers: [...]}` to active watchers. |
| Playback | `reflect` → `reflect` with the latest playback state to active watchers. The server requires a host, a video ID and a request date. With the same video ID, the previous reflecting host retains control. |
| Leave / failover | `disconnect` → `disconnect` to the requester and socket cleanup. Read failure also triggers cleanup. The watcher becomes inactive. If they sent the latest reflection, the loop broadcasts `getNextAvailableHost` with null details before `updateWatchers`. Host selection has no completion event. |
| Heartbeat / expiry | WebSocket Ping control frames every 10 seconds, with Pong extending the 15-second read deadline. After 10 minutes without a room event, the loop sends `disconnect` to active watchers and drops the room. |
| Domain-only actions | Host promotion/demotion and playlist operations have no HTTP route or room event. Socket dispatch also accepts the names of internal room events. |

[API entry](../server/cmd/server/main.go) · [Routes](../server/internal/http/server.go) · [Room domain](../server/internal/domain/room/room.go) · [Events](../server/internal/domain/room/events.go) · [Watcher lifecycle](../server/internal/http/watcher.go) · [Socket output](../server/internal/http/websocket.go) · [Auth](../server/internal/http/auth.go) · [Auth relay](../server/internal/service/auth_relay.go)
