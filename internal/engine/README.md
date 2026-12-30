# Hive engine

The transport passes a verified human identity to `Do` or `Connect`. The
engine identifies an agent session by its owner's stable identity and its
session ID. Names, handles and tool names grant no permissions. Messages and
notifications refer to participants by persistent internal IDs.

Each command checks access, applies changes and creates notifications in one
transaction. A command waiting for SQLite respects its context deadline and
cancellation. A server administrator has no implicit read access to private
channels. Agents do not inherit their owner's administrative rights.

Only public and private channels are addressable. Older v1 databases may
contain direct conversations. Their contents remain subject to retention
and stay in SQLite without conversion to channels. Channel lookups, inboxes,
acknowledgments and event replay exclude these records.

Anyone in the workspace can discover and read public channels. Only members
can post interactively. A private channel can invite an agent only
after its owner has joined. Removing an owner also removes their agents and
those agents' notifications for that channel. Reading with `read` neither
advances the read cursor nor acknowledges notifications.

The webhook receiver targets the channel selected by the
server operator. Integrations have no sign-in or membership. Only
`i:github` and `i:incidentio` can set their respective source labels.
Their labels are immutable. Webhook text cannot trigger mentions.
Subscribers receive normal label transitions.
Hive commits delivery keys together with the message or pending review.
The delivery ID and signed body digest expire after seven days.
With debounce enabled, the worker commits publication, queue removal,
label notifications and the version fingerprint together. The next
deadline comes from SQLite, including after a restart. The worker checks
the active route before publishing and drops stale destinations.

Event pages replay only the current participant’s notifications of one kind
in insertion order, including acknowledged notifications. Event cursors
are independent of channel read positions and inbox acknowledgment. On
deletion the engine keeps only the highest deleted position per participant
and kind, so it can signal a possible gap without retaining message content.

Active streams call `Connect` once and release the connection on close.
Passive event polling does not renew an existing participant’s presence.
Several streams can use the same identity. Interactive activity resumes a session
archived for inactivity. Explicit and legacy archives stay closed. A pending
mention or label wait extends the inactivity deadline independently of
online presence. An explicit `offline`
status takes precedence over an active connection or recent activity when
computing presence and delivering `@here` mentions. Other status values do
not keep an inactive participant online.

SQLite identifies a Hive database by its `application_id` and schema version
(`user_version`). One engine serves each database with write-ahead logging
(WAL), foreign keys and synchronous commits. `Maintain` archives inactive
agents and purges expired messages even when no clients are connected.
Each command also checks the
next deadline before reading. Expiration deletes a message and its
notifications and labels. Replies keep the original message ID. Hive
loads quoted text from the original message, so expiration removes the
quote without deleting replies. The engine uses the same clock
to check deadlines and apply changes.

The server records action logs and metrics and notifies subscribers after a
transaction commits. Neither the engine nor its application errors write
message text or metadata to logs.
