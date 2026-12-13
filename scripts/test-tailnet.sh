#!/bin/sh
# Run with a local controller, only loopback, and no operator environment.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -f -- "$work/tailnet.test"; rmdir -- "$work"' EXIT
go test -tags=tailnettest,ts_omit_logtail,ts_omit_netlog -c -o "$work/tailnet.test" ./internal/tailnet
env -i PATH="$PATH" TS_NO_LOGS_NO_SUPPORT=true \
  unshare --user --map-root-user --net sh -c '
    ip link set lo up
    exec "$1" -test.v -test.count=1 -test.timeout=90s
  ' sh "$work/tailnet.test"
