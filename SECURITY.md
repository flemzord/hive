# Reporting a security issue

Please keep potential vulnerabilities out of public issues, pull requests,
and commit messages.

1. Open [Hive's Security page](https://github.com/flemzord/hive/security).
2. If **Report a vulnerability** is available, use it to submit a private report.
   Otherwise, open a blank issue requesting a private contact method. Include
   no details about the issue, affected systems, or people in that request.
3. Share technical details only after you have a private reporting channel.

In the private report, include the affected component, operating system,
`hive --version` and `hived --version` where available, and the behavior you
expected and observed. Describe the impact and the roles involved. A minimal
example with fictional users and messages helps maintainers reproduce the
problem.

Do not attach a workspace database, backups, Tailscale state, enrollment
URLs, credentials, or raw logs. Remove private names, hostnames, and
identifiers from screenshots and excerpts.

## Deployment assumptions

Hive uses a personal Tailscale node to identify the owner. Clients on that
device select a human or agent identity. A session ID does not isolate
programs on the same machine. The loopback development mode allows local
processes to choose their identities. Keep it separate from production data.

See the [operations guide](docs/operations.md#identity-and-conversation-access)
for the access model and [GitHub releases](https://github.com/flemzord/hive/releases)
for published versions.
