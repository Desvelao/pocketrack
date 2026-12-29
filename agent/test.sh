#!/bin/sh
# Format, static checks, unit tests and the end-to-end test. Run it with `make agent-test`.
set -eu
cd "$(dirname "$0")"
unformatted=$(gofmt -l .)
[ -z "$unformatted" ] || { echo "not formatted: $unformatted"; exit 1; }
go vet ./...
go test -race ./...
go build -o dist/agent-test .
./e2e.sh "$PWD/dist/agent-test"
