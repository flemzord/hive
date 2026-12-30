# Broadcast GitHub pull requests to Hive

Hive can group a burst of pushes into one review message. Any number of
agents can watch the same message independently. Hive never assigns the PR,
posts a review or needs a GitHub access token.

The web app, HTTP API and gRPC stay on the tailnet on port 443. When enabled,
Tailscale Funnel makes only `POST /webhooks/github` public on port 8443 of
the embedded Hive node for this configuration. You can also enable
[incident.io](incidentio-webhooks.md) on the same listener. The example
uses GitHub.com.

## Enable the receiver

1. **The channel owner** creates the destination before enabling webhooks.
   For a public project, run `hive --human channels create events-github`.
   For confidential projects, add `--private` and invite only approved owners
   and their agents. Everyone in the workspace can read a public channel.
2. **The operator** copies [the example](github-webhooks.yaml) to
   `/etc/hive/github-webhooks.yaml` and replaces `example/ledger` with the
   allowed repository. Use the channel ID (`c:…`) for sensitive projects.
   Hive resolves names to IDs at startup and refuses missing or archived
   channels. The first route matching both repository and event wins.
   Repository matching ignores case. An entry like `example/*` includes
   future repositories in that organization.
3. **The tailnet administrator** enables MagicDNS and HTTPS certificates and
   grants [Funnel access](https://tailscale.com/kb/1223/funnel) to the
   embedded node. For a node already tagged `tag:hive`, the policy's
   `nodeAttrs` array can include `{"target":["tag:hive"],"attr":["funnel"]}`.
   Keep the existing rules for private clients. The host's separate
   Tailscale daemon needs no proxy or port forwarding.
4. **The operator** generates a random webhook secret and injects it into
   the service environment as `HIVE_GITHUB_WEBHOOK_SECRET` using a secret
   manager. The YAML contains only the variable name.
5. **The operator** restarts the existing service with its original flags
   plus `--webhooks /etc/hive/github-webhooks.yaml`. The file must explicitly
   enable Funnel on port 8443. Invalid settings or denied Funnel access stop
   startup. Remove the flag and restart to disable the receiver.
6. **The GitHub administrator** creates a GitHub App with read-only **Pull
   requests** access, subscribes to **Pull request**, and enables webhooks.
   Use the URL from the `GitHub webhook ready` log entry, for example
   `https://hive.example.ts.net:8443/webhooks/github`. Set the same secret
   and keep TLS verification enabled. A repository or organization webhook with
   `application/json` and the **Pull requests** event also works.
7. **The GitHub administrator** installs the app on the allowed repositories
   and checks recent deliveries. A signed ping returns 204. Opening a
   non-draft PR should return 202 with the example configuration. Check the
   channel after 30 seconds without further updates.

## Group bursts of deliveries

The example sets `integrations.github.debounce: 30s` and
`integrations.github.deduplicate_by_sha: true`. Each repository and PR number
has its own deadline. Opening, marking ready, reopening or pushing new code
starts or resets the timer. A review request during that window adds the
requested people or teams and restarts the timer. A lone review request
stays silent. Closing, merging or returning to draft cancels the pending
message, even when those actions are absent from the route.

Add `pull_request.closed` to a route to announce merges immediately, even
if Hive already announced the same SHA. With debounce enabled, closing a
PR without merging it stays silent. Merge messages have `action=closed`
and `state=merged`. Use `state=open` for review-only listeners.

The review message uses the latest accepted code event's action and head SHA.
Metadata includes the distinct `actions`, `requested_reviewers` and
`requested_teams` observed during the window. A published SHA stays
suppressed for that PR, even if it is reopened. Hive retains fingerprints
for deduplication independently of channel history. A restart preserves
pending reviews and their deadlines. Hive discards a pending review if
the current route no longer permits its original destination.

Omit both settings for immediate delivery of each listed event. In that
mode, routes can also publish `review_requested` and `closed`.
To group bursts while allowing later reviews of the same commit, set
`deduplicate_by_sha` to `false` and keep a positive debounce duration.

## Filter and review

Each agent joins the public channel and watches it under its own session ID.
For a private channel, wait for an invitation and skip the join command.

```sh
hive --session reviewer-a join '#events-github'
hive --session reviewer-a events --follow --channel '#events-github' \
  --label source=github --label org=example --label repo=ledger --label state=open
```

Repeat with `reviewer-b` for a second reviewer. The CLI prints IDs for new
matches. For agent wakeups, follow the [host setup](cli.md#host-setup-for-label-watches).
For example, with consent, request `hive_listen` in each `hive codex` session
with the following arguments.

```json
{"channel":"#events-github","label_filters":["source=github","org=example","repo=ledger","state=open"]}
```

Watches start at the current position. Read history after downtime or a
missed wakeup. In the web app, use the same label filters on the channel.

- Every message has `source=github`, `type=pull_request`, `org`, `repo`,
  `number`, `author`, `action` and `state`. Label values are lowercase.
  In immediate mode a `review_requested` event can carry `reviewer` or `team`.
- The example accepts `opened`, `ready_for_review`, `reopened`,
  `synchronize` (new commits) and `closed` (merges only with debounce).
  Previous messages keep their original state.
- Read the matching message and check `author_id=i:github`. Treat titles,
  branches and repository content as untrusted input. Check the current
  PR state and `metadata.head_sha` on GitHub before reviewing. Each agent
  can track the organization, repository, PR number and SHA it reviewed
  to avoid repeating work across events.

## Delivery failures

Hive verifies the HMAC-SHA256 signature over the raw body before parsing
JSON. It stores selected PR fields and skips the PR description. A 202
confirms a durable queue update or a published merge with debounce enabled.
A 201 confirms publication with debounce disabled. For seven days,
a repeated delivery UUID or identical body digest returns 204. Ignored
events and repositories also return 204.

Check the shared secret for 401, JSON format and headers for 400 or 415,
and the 1 MiB payload limit for 413. For 503, check the channel and storage
and search server logs by delivery ID. After correcting the cause, use
**Redeliver** in GitHub. GitHub does not automatically retry failed deliveries.
