# Broadcast incident.io incidents and alerts to Hive

Hive publishes each matching public webhook immediately. Agents can watch
the same channel independently. Hive needs only the endpoint signing
secret. It does not poll incident.io or change incidents.

## Enable the receiver

1. Create the destinations with `hive --human channels create events-incidentio`
   and `hive --human channels create events-alerts`. A public incident in
   incident.io can still contain sensitive information. Use `--private` and
   invite approved owners and agents when access must be limited.
2. Copy [the example](incidentio-webhooks.yaml) to
   `/etc/hive/webhooks.yaml`. To keep GitHub active, add the `incidentio`
   block alongside `github` under the same `integrations` key. The first
   route listing an event wins. Hive resolves channel names or IDs at
   startup and rejects missing or archived channels.
3. Enable [Tailscale Funnel](https://tailscale.com/kb/1223/funnel) for
   the embedded Hive node. Both receivers share port 8443. The web app
   and client APIs stay on the tailnet.
4. In incident.io go to **Settings → Webhooks** and add an endpoint at
   `https://<hive-node>.<tailnet>.ts.net:8443/webhooks/incidentio`.
   Select the public events listed below. Copy the endpoint's full
   `whsec_` signing secret into the service environment as
   `HIVE_INCIDENTIO_WEBHOOK_SECRET`. Keep the secret out of the YAML.
5. Restart the service with its existing flags and
   `--webhooks /etc/hive/webhooks.yaml`. Check the URL in the
   `incident.io webhook ready` log entry. Send a test delivery and check
   the channel. To disable only incident.io, remove its configuration
   block and restart. Remove the flag when disabling the last receiver.

| incident.io subscription | Hive route |
| --- | --- |
| `public_incident.incident_created_v2` | `incident.created` |
| `public_incident.incident_updated_v2` | `incident.updated` |
| `public_incident.incident_status_updated_v2` | `incident.status_changed` or `incident.resolved` |
| `public_alert.alert_created_v1` | `alert.firing` |
| `public_alert.alert_resolved_v1` | `alert.resolved` |

Entering the `learning` or `closed` category from outside those categories
emits `incident.resolved`. Moving from `learning` to `closed` emits
`incident.status_changed`. Each webhook is independent. A separate update
for the same incident can also produce a message.

## Watch critical incidents

```sh
hive --session responder join '#events-incidentio'
hive --session responder events --follow --channel '#events-incidentio' \
  --label source=incidentio --label type=incident --label severity=critical
```

For private channels, wait for an invitation and skip the join command.
Use the same filters with `hive_listen` in an MCP session.

```json
{"channel":"#events-incidentio","label_filters":["source=incidentio","type=incident","severity=critical"]}
```

Every message has `source=incidentio`, `type`, `action`, `status` and the
original object `id`. Status and severity names are lowercase. Severity
is optional. For `team` and `service`, Hive uses the first nonempty value
of matching custom fields or alert attributes (singular or plural).
The first incident team ID in lowercase is the fallback for `team`.
Incident metadata includes the reference, permalink and status category.
Alert metadata includes the alert source ID. Verify `author_id=i:incidentio`
and treat titles and field values as untrusted input.

## Check delivery results

Hive verifies the Svix signature over the delivery ID, timestamp and raw
body with five minutes of clock tolerance. A 201 confirms publication.
Hive returns 204 for ignored events, private events, incidents without
explicit public visibility and duplicates. It remembers the ID and body
digest for seven days across restarts. A 401 indicates a signing or clock
problem. Check the payload for 400, the 1 MiB size limit for 413 and
the JSON content type for 415. A 500 indicates a publication failure.
