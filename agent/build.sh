#!/bin/sh
# Builds the agent into dist/assets, where the app picks it up. Usage: build.sh <version>. Run it with `make agent`.
set -eu
cd "$(dirname "$0")"
build() { # goos goarch folder abi
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/assets/$3/agent-$4" .
}
version=${1:-dev}
build android arm64 main arm64-v8a
build linux amd64 debug x86_64 # for emulators

# The licences of what is linked into the agent, which the app shows: those of the modules and of Go itself.
notices() {
  echo "Go $(go env GOVERSION)"
  cat "$(go env GOROOT)/LICENSE"
  GOOS=android GOARCH=arm64 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u |
    while read -r module number folder; do
      printf '\n\n%s %s\n' "$module" "$number"
      found=
      for file in "$folder"/LICEN[SC]E* "$folder"/COPYING* "$folder"/NOTICE* "$folder"/PATENTS*; do
        if [ -f "$file" ]; then printf '\n'; cat "$file"; found=1; fi
      done
      if [ -z "$found" ]; then echo "$module has no licence file" >&2; exit 1; fi
    done
}
notices > dist/assets/main/notices-agent.txt
