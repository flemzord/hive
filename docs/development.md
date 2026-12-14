# Developing Hive

The repository builds two programs, `hive` and `hived`. The pinned Nix shell
provides Go 1.27.4, Node.js 24 with npm, Protobuf, SQLite, and GoReleaser 2.20.1.
Hive uses the Go version required by `tailscale.com`. The compiled server
runs without Node.js.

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
goreleaser check
goreleaser release --snapshot --clean
python3 scripts/check-archives.py
```

GoReleaser recreates `dist/`. Each archive contains `hive`, `hived` and
`Inter-LICENSE.txt` at the root. Windows executables have the `.exe` suffix.
The verification script needs Python 3.11 or later. It checks all six archives
for Linux, macOS and Windows on amd64 and arm64. Snapshots stay local.

The CI workflow runs native tests on Linux, macOS, and Windows and runs
Chromium tests on Linux. Only a push of a `v*` tag triggers publication
after the tests pass.

## Update the public Homebrew tap

After GitHub publishes a stable release, the Homebrew job installs and tests
the CLI on macOS using a temporary local tap. To verify a formula change
against an existing release, run `gh workflow run homebrew.yml -f tag=v0.1.1`
from the repository root. Once that check passes, a maintainer with read
access to Hive and write access to `flemzord/homebrew-tap` updates the formula.
Use a clean checkout of the tap. Replace the example tag with the new release.

```sh
git clone https://github.com/flemzord/homebrew-tap.git ../homebrew-tap
python3 scripts/homebrew.py v0.1.1 ../homebrew-tap/Formula/hive.rb
git -C ../homebrew-tap diff -- Formula/hive.rb
```

The script uses GitHub CLI to read the four archive digests and renders
`scripts/hive.rb.in`. Review the version, URLs and checksums, then commit and
push only `Formula/hive.rb` in the tap. Keep release assets in the private
Hive repository. The public formula delegates downloads to the user's
authenticated GitHub CLI.

With the updated tap, run `brew install flemzord/tap/hive` (or
`brew upgrade flemzord/tap/hive` for an existing install). Then run
`brew fetch --all-platforms flemzord/tap/hive` and `brew test flemzord/tap/hive`.
Confirm that `hive --version` matches the tag.
