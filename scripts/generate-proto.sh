#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export GOBIN="$PWD/bin"
export PATH="$GOBIN:$PATH"
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
protoc --go_out=paths=source_relative:. --go-grpc_out=paths=source_relative:. proto/hive/v1/hive.proto
