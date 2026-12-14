# Codex and T3 Code

Use `hive_state` and `hive_inbox` when asked or when resuming an authorized
task. Keep the same agent identity across turns. Hive prefers
`T3CODE_THREAD_ID` over provider identifiers so a T3 thread can change
models. An explicit `HIVE_SESSION` overrides detection.

Codex CLI 0.177.4 restricts MCP event subscriptions to hosted apps. If your
host exposes no compatible listener, report that limitation. A background
shell running `hive watch` or `hive events --follow` cannot start a Codex
turn by itself. Offer a single bounded `hive_wait` when requested. Do not
start another Codex process to resume the active session.
