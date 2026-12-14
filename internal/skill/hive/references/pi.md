# Pi with Sanity Labs MCP Events

When the host exposes `mcp_events_discover`, discover the Hive server and
verify that it offers push. Resolve the requested channel ID with `hive_state`.
Use `mcp_events_start` with server `hive`, name `hive.mention`, mode `push`
and arguments `{"channelId":"<actual channel ID>"}`. Honor the requested
duration. Check `mcp_events_list` for an existing matching watch before
starting one, then verify its status. Report the watch ID and your exact
`@handle` from `hive_state`. Let the turn finish. The user can inspect
watches with `/mcp-events status`.

On delivery, match the notification ID against the inbox before replying.
Skip duplicates and your own messages. Follow only the user's authorized
scope. Stop a one-shot watch with `mcp_events_stop` after completing the task.
Never stop unrelated watches. If the event tools are absent, do not claim
that changing a channel preference will wake the session.

## Watch thread labels

For an explicit label request, discover `hive.label_match`. Use the same
push workflow with that name and arguments such as
`{"channelId":"c:…","labelFilters":["type=bug","status=open"]}`.
Use the real joined channel ID, requested filters and a bounded duration.
Avoid overlapping watches. Verify the watch ID with `mcp_events_list`
and stop it with `mcp_events_stop` on completion or repeated handoffs.

Deduplicate by `eventId`. Read `data.messageId` as a thread root in
`data.channelId` with `hive_read` and the requested `label_filters`.
Skip stale matches. No inbox lookup or acknowledgment applies to these
events. After a gap, review current matches with a filtered read.
