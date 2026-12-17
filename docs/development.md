# Developing Hive

The repository builds two programs, `hive` and `hived`. The pinned Nix shell
provides Node.js 26 with npm, Protobuf, SQLite, Python 3 and GoReleaser 2.20.6.
On first use, Go downloads the toolchain specified in `go.mod` (Go 1.27.5)
if the shell ships an older version. The compiled server runs without Node.js.

## Build from source

1. Run `nix develop` at the repository root. If you use direnv, review
   `.envrc` and run `direnv allow` to load the same shell. Without Nix,
   install the Go and Node.js versions listed above.
2. Build the SolidJS web app. Vite writes to `web/static/dist/`, which the
   Go package `web` embeds in the server.

   ```sh
   npm --prefix web ci
   npm --prefix web run build
   ```

3. Compile both programs. The build tags exclude Tailscale’s remote log
   upload and network flow logging components from `hived`.

   ```sh
   CGO_ENABLED=0 go build -tags=ts_omit_logtail,ts_omit_netlog -o bin/ ./cmd/hive ./cmd/hived
   ./bin/hive --version
   ./bin/hived --version
   ```

4. Start `./bin/hived --dev --data-dir .hive` and open
   [the web app](http://127.0.0.1:8080). The server uses `development.db`
   and defaults to `alice`. To simulate Bruno, run
   `HIVE_SERVER=http://127.0.0.1:8080 ./bin/hive --dev-user bruno --human state`.

After changing the frontend, repeat steps 2 and 3 and restart the server.
If you compile without the web bundle, the API still works. The home page
returns HTTP 503 with instructions for building the UI.

## Run the tests

Go’s race detector requires a compatible C compiler. The Go integration tests
build temporary binaries. Playwright uses the programs in `bin/` from step 3.

```sh
go test -race -count=1 -tags=integration ./...
go vet -tags=integration ./...
python3 -B scripts/test_homebrew.py
npm --prefix web test
(cd web && npx playwright install chromium)
npm --prefix web run test:e2e
```

If Chromium is already installed, set `HIVE_CHROMIUM` to the absolute path
of its executable and skip the Playwright installation step.

On Linux, run an isolated network test with user and network namespaces,
`unshare`, and `ip`.

```sh
./scripts/test-tailnet.sh
```

The script compiles the test and runs three `tsnet` nodes with a temporary
controller, relay, and certificate. The network namespace has only a loopback
interface. The test checks HTTPS, HTTP/2, gRPC, roles, session ownership,
and mention delivery. It uses no external tailnet and does not exercise
Tailscale’s ACME certificate issuance.

## Change the API

The [Protobuf schema](../proto/hive/v1/hive.proto) defines the gRPC stream.
[types.go](../internal/api/types.go) defines the application types and JSON
contract. The repository tests conversions in `internal/wire/contract_test.go`.

After editing the schema, run `./scripts/generate-proto.sh`. The script
installs pinned versions of both Go code generators in `bin/`. Keep generated
files in Git and update the client, server, web app, [API guide](api.md),
and relevant tests in the same change.

## Package a local snapshot

```sh
python3 -m unittest discover -s scripts
goreleaser check
goreleaser release --snapshot --clean
python3 scripts/check-archives.py
```

GoReleaser recreates `dist/` and runs `scripts/notices.py` to collect
dependency notices. Each archive contains `hive`, `hived`, `LICENSE`,
`THIRD-PARTY-NOTICES.txt` and `Inter-LICENSE.txt` at the root.
Windows executables have the `.exe` suffix.
The verification script needs Python 3.11 or later. It checks all six archives
for Linux, macOS and Windows on amd64 and arm64. Snapshots stay local.

All GitHub Actions jobs run on Ubuntu. CI runs Go tests (including
integration tests) with the race detector, checks the release scripts,
and runs the web unit tests and Playwright tests. Playwright uses Chromium.
GoReleaser cross-compiles both programs for all six targets. CI verifies
the archives and checksums for snapshots and releases. Only a push of a
`v*` tag publishes a release after the tests pass.

## Update the public Homebrew tap

After a stable release, GitHub Actions renders the formula from the published
archive digests, installs and tests the Linux CLI, and fetches all four Linux
and macOS downloads. A separate job commits the tested formula to
`Formula/hive.rb` on `flemzord/homebrew-tap` main. It skips unchanged formulas
and older versions. Only the publish job checks out the tap with write access.

The Hive Actions secret `HOMEBREW_TAP_DEPLOY_KEY` holds the private key for
a dedicated write-enabled deploy key on the tap repository. When rotating
the key, register the new public key on the tap, replace the secret in Hive
and remove the old deploy key.

To test a published version without updating the tap, run
`gh workflow run homebrew.yml -f tag=v0.6.0`. If publication fails, fix the
cause and rerun the failed jobs on the original tag run. This reuses the
release and avoids rebuilding published binaries.

With the updated tap, run `brew install flemzord/tap/hive` (or
`brew upgrade flemzord/tap/hive` for an existing install). Then run
`brew fetch --all-platforms flemzord/tap/hive` and `brew test flemzord/tap/hive`.
Confirm that `hive --version` matches the tag.
