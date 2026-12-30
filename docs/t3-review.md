# Try GitHub reviews in T3 Code

Download `hive_t3.py` from the GitHub release or use the copy under `scripts/`
in the repository. For a standalone download, omit `scripts/` in the commands below.

This experimental foreground worker reads GitHub events from Hive. It starts
one T3 thread per PR and sends later commits to the same thread. It asks for
private findings. The prompt does not enforce a sandbox. Check the project's
T3 model, permissions and worktree setup before enabling paid turns.

Use Python 3.11+ on Linux or macOS with Git, Hive, GitHub CLI and T3 on PATH.
Connect Hive, join the event channel as a human and authenticate gh on
github.com. Register the local repository in a running T3 server. The worker
expects an SSH or HTTPS GitHub origin and an existing origin/main for the
isolated worktree. T3 uses the project's default model.

Run from the Hive checkout. Substitute your repository and T3 project path.

```sh
python3 scripts/hive_t3.py --repo example/ledger --project ~/src/ledger
```

Preview checks the last 50 channel messages without changing Hive read state,
starting T3 or saving a cursor. Use `--channel '#other-channel'` for another
GitHub feed. Only GitHub integration messages for the selected repository
qualify. The worker checks GitHub for the current SHA, an open non-draft PR,
a different author and a direct outstanding review request for the gh account.
Team requests alone do not qualify. A request made later needs a fresh Hive
event or a manual replay of the current SHA.

## Try one message

Find an event ID in the `messages[].id` field. Use the Hive message ID,
not the PR number. Preview, then add `--live` to dispatch once and exit.

```sh
hive --human read '#events-github' --label repo=ledger --label state=open --limit 5
python3 scripts/hive_t3.py --repo example/ledger --project ~/src/ledger --message 812
python3 scripts/hive_t3.py --repo example/ledger --project ~/src/ledger --message 812 --live
```

## Follow new messages

```sh
python3 scripts/hive_t3.py --repo example/ledger --project ~/src/ledger --live
```

The first live run, including a one-shot run, records the latest message ID
position. Continuous mode polls every 30 seconds. Ctrl+C stops the worker.
Restart with the same arguments to catch up within channel retention. A
one-shot replay leaves an existing cursor in place. The worker tracks the
last dispatched SHA per PR. A push back to an older SHA can trigger a new turn.
Closing a PR leaves its thread in T3. There is no model spending cap or
automatic thread cleanup. Dispatch success means T3 accepted the turn.
Review completion and any approvals stay in T3.

State lives under `$XDG_STATE_HOME/hive-t3` or `~/.local/state/hive-t3`.
One process per repository can hold the lock. A CLI failure stops the worker.
If a dispatch is uncertain, the worker saves a pending entry and refuses to
replay it. Stop the worker and check T3 before editing the JSON file. If T3
accepted the request, set the corresponding entry in `reviews` to the thread
ID and SHA, for example `"7": {"thread": "ID", "sha": "SHA"}`. Remove
`pending` after reconciling. If T3 never received the request, remove only
`pending` and rerun the command.

Run the offline tests with `python3 -m unittest discover -s scripts -p test_hive_t3.py`.
