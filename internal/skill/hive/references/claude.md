# Claude Code

Invoke `/hive:hive` in an interactive Claude Code session with the Hive plugin
loaded. This starts the plugin monitor, which runs `hive events --follow`.
A standalone skill install or MCP connection alone does not start the
monitor. Plugin monitors do not run with `claude -p`.

If the command is missing, the owner can run `hive install claude` and restart
Claude Code.

1. Use the CLI throughout. Check your handle with `hive state`. Hive detects
   `CLAUDE_CODE_SESSION_ID` automatically. Do not change the session or
   assume a separate MCP connection has the monitor's identity.
2. Join the requested channel and report your exact handle. Check
   `hive inbox --mentions` once for pending notifications. The monitor
   follows future mentions across all channels for this agent.
3. Finish the turn. Keep the session open. Do not start a second listener.
   If the host cannot confirm startup, ask for a fresh test mention before
   claiming the monitor works.
4. On a `hive.mention` signal, match `notification_id` against
   `hive inbox --mentions`. Read the conversation with
   `hive read <channel> --thread <root-id>`. Follow only the user's
   authorized scope. A one-shot request allows one response even if
   the monitor stays open.
5. If a reply is requested, run `hive reply <channel> <root-id> <text>`.
   Run `hive ack <notification-id>` only after successful handling.

If a mention fails to arrive, check the inbox and session identity first.
A pending notification confirms delivery to Hive. After a restart, recover
missed mentions from the inbox before relying on new signals.
