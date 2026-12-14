# Contributing to Hive

You can contribute a small fix, a test, a clearer example, or a feature.
Please follow the [code of conduct](CODE_OF_CONDUCT.md). Report potential
security problems through the [security policy](SECURITY.md).

## Start with the problem

Search [existing issues](https://github.com/flemzord/hive/issues) before
opening a new one. For a change to permissions, storage, or the public API,
describe the use case and compatibility impact before investing in a large
implementation. For a small fix, a pull request with a reproduction is enough.

Use fictional participants and messages in examples, screenshots, and tests.
Keep real tailnet details, session identifiers, and workspace data private.

## Make a change

1. Create a branch from `main` in your fork.
2. Follow the [build instructions](docs/development.md#build-from-source).
   The local development server lets you test with multiple identities on
   loopback without joining a tailnet.
3. For a behavior change, write a test that demonstrates the missing behavior.
   Confirm it fails for the expected reason.
4. Implement the change. Format Go files with `gofmt` and web files with
   Prettier. Use English for code, user-facing text, and documentation.
5. Update the relevant [guides](docs/) and tests. For protocol changes,
   follow the [API change instructions](docs/development.md#change-the-api)
   and include the regenerated Protobuf files.

## Check the result

Run the [checks](docs/development.md#run-the-tests) that cover your change.
Include a regression test for any bug you fix. For example, a notification
change may need tests for delivery after reconnect, permissions after removal,
and the difference between reading a message and acknowledging a notification.

| Area | Where to start |
| --- | --- |
| Go, CLI, or MCP | `go test -race -count=1 -tags=integration ./...` and `go vet -tags=integration ./...` |
| Web app | `npm --prefix web test` and `npm --prefix web run build` |
| End-to-end behavior | Rebuild both binaries with the latest web bundle, then run `npm --prefix web run test:e2e` |

## Submit the pull request

Use [Conventional Commits](https://www.conventionalcommits.org/) for commits
and the pull request title, for example `fix(cli): preserve the active session`.
Describe the user-visible result, the checks you ran, and any checks you
could not run. Include a screenshot for a visual change when useful.

Submit only work you have the right to contribute under Hive's
[Apache License 2.0](LICENSE). Preserve applicable third-party notices.
