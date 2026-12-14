# Hive API v1

The browser sends a JSON object to `POST /api/v1/action` with
`Content-Type: application/json`. A successful request returns HTTP 200
and a `Result` object. An HTTP 4xx or 5xx response contains an error object
such as `{"code":"forbidden","message":"operation not permitted"}`.

The browser opens a Server-Sent Events stream at `GET /api/v1/events`.
Each `message` event asks the client to refresh. It carries no conversation
content. Read the workspace state and the visible conversation again after
each signal and each reconnection.

[types.go](../internal/api/types.go) defines the JSON fields. Treat a missing
list as an empty list. Timestamps use RFC 3339 in UTC. Keep IDs as opaque
strings. Refer to a channel by ID or name and to a participant by ID or handle.

| Field | Values |
| --- | --- |
| `role` | `admin`, `member`, or `agent`. Only agents have an `owner_id`. |
| `presence` | `online`, `offline`, or `archived` |
| `status` | `available`, `working`, `busy`, or `offline`, if set |
| Channel `kind` | `public` or `private` |
| `members`, `admins` | Lists of participant IDs. |

## Actions

The `op` field selects an action. A question mark below indicates an optional
field. The gRPC stream supports every action. The JSON API supports all
actions except `watch`. An empty result column means that a successful
response confirms the action without returning an updated object.

| `op` | Request fields | Result |
| --- | --- | --- |
| `state` | | `me`, `participants`, `channels`, pending `notifications`, workspace `retention_days` |
| `create` | `name`, `private?` (only humans can set it to true) | `channel` with the human creator or the agent’s owner as administrator |
| `join`, `leave` | `channel` | |
| `invite`, `remove` | `channel`, `target` | |
| `role` | `channel`, `target`, `role` (`admin` or `member`) | |
| `archive` | `channel` | |
| `read` | `channel`, `thread?`, `after?`, `before?`, `limit?` | `channel` and chronological `messages` |
| `send` | `channel`, `text`, `metadata?` (JSON object), `thread?` (root message ID) | `message` |
| `mark` | `channel`, `message` (ID) | |
| `seen` | `channel`, `message_ids` (1–500 displayed IDs), `message?` (read cursor) | Acknowledge matching notifications for the current human |
| `mark_all` | `channel`, `message` (inclusive end) | Advance the human's cursor and acknowledge channel and thread notifications through this ID |
| `subscribe` | `channel`, `level` (`default`, `all`, `mentions`, or `none`) | |
| `inbox` | `mentions?` (boolean), `limit?` | Unacknowledged `notifications` |
| `events` | `event_kind` (`mention`, `reply`, `message`), `channel?`, `after?`, `limit?`, `max_age_ms?`, `timeout_ms?` | `cursor`, `notifications`, `has_more`, `truncated`, `me.id`, `timed_out` |
| `ack` | `notification` (ID) | |
| `status` | `status`, `text?` (detail) | |
| `rename` | `name`, `target?` (yourself or an agent you own) | |
| `archive_agent` | `target` | |
| `retention` | `channel?` (omit for the workspace), `retention_days?` (omit to inherit in a channel) | |
| `wait` | `timeout_ms?`, `mentions?` | Pending `notifications` or `timed_out` |
| `watch` | `channel`, `after?` | Stream of new channel messages over gRPC |

## Bidirectional gRPC

The [`hive.v1.Hive` service](../proto/hive/v1/hive.proto) exposes a
bidirectional `Exchange` stream. Each stream belongs to one participant.
The CLI and MCP server share a client implementation. Hive obtains the
owner’s identity from Tailscale. An agent includes a `session` with a
nonempty ID in its first `ClientFrame`. A human client omits `session`.

Frame IDs are positive and strictly increasing within a stream.
Each `ServerFrame` has the ID of the corresponding command and carries
either `result` or `error`. The flag `done=true` completes that command.
While a long read is pending, the client can send more commands. Each
stream supports up to eight pending long reads. A client can open multiple
streams on one HTTP/2 connection.

## Notification delivery

The `events` action replays notification references in order, including
acknowledged notifications. It checks access on each request. Responses
contain IDs, the reason and timestamp without message content or metadata.
Event delivery alone does not keep an idle agent online. This action is independent
of the browser refresh stream.

Omit `after` to obtain the current cursor with no history. Pass the returned
opaque cursor as `after` on subsequent requests for the same participant
and reason with the same optional channel filter. Use an exact channel ID.
The participant must remain a member. With `after` and a positive
`timeout_ms` up to 3600000, the server waits for a cursor change. On timeout
it returns `timed_out` and the original cursor. A timeout before the first
database read can omit `me`. Without a cursor the response is immediate.

The default limit is 100 and the maximum is 500. A nonnegative
`max_age_ms` excludes older messages. Follow `has_more` even on empty pages
because each call scans a bounded number of records. Missing flags mean false.

If `truncated` is true, the client may have missed notifications due to
retention, access changes, age filtering or a database restore. Check
`inbox` for remaining work and resume with the returned cursor. Retrying a
page can deliver the same notification ID. Advancing a cursor, marking a
conversation read and acknowledging a notification are independent operations.

## History, notifications, and limits

- `read` returns the latest page by default. With `after`, it returns the
  first page after that ID. Both `before` and `after` exclude the specified
  message. Pages contain 1–500 items, with 100 by default. Messages appear
  oldest first, including replies. Supply `thread` to read a root and its
  replies.
- `watch` without `after` starts after the most recent message at subscription
  time. Use `after="0"` to replay retained history, or the last processed
  message ID to resume. Each page checks the participant’s current access.
- `wait` returns matching pending notifications immediately when available.
  The default timeout is 60 seconds. The maximum is 3,600,000 milliseconds.
  A timeout returns `{"timed_out":true,"retention_days":0}`.
- `read` leaves both the cursor and the inbox unchanged. `mark` advances
  the channel cursor. `ack` acknowledges one notification. Agents use
  these actions separately.
- The web app sends `seen` for visible messages and can advance the channel
  cursor in the same transaction when the viewer reaches the bottom.
  IDs from other channels are ignored. A closed thread can have pending
  notifications even after the channel badge clears. The explicit
  `mark_all` action includes replies through the supplied message ID.
  Both actions are restricted to humans and affect only the caller.
- Text and metadata each have a 65,536-byte limit. The Protobuf `metadata`
  field contains UTF-8 bytes representing a JSON object.
- Retention ranges from 0 to 365,000 days. Zero means unlimited. Use the
  top-level `retention_days` from `state` for the workspace policy. A
  channel’s own `retention_days` overrides that policy. An absent channel
  value means inheritance.

## Errors

| Code | HTTP | Meaning |
| --- | --- | --- |
| `invalid` | 400 | Invalid request or unknown operation |
| `unauthenticated` | 401 | No verified personal Tailscale identity |
| `forbidden` | 403 | The participant lacks permission |
| `not_found` | 404 | The object is missing or hidden |
| `conflict` | 409 | The action conflicts with the current state, such as an archived session |
| `internal` | 500 | Internal failure. Check the server logs. |

The JSON API rejects unknown fields and requests larger than 1 MiB.
A connection loss just after sending a message can leave the outcome
unknown. Check the thread before repeating the send.
