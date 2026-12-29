#!/usr/bin/env bash
# Publishes the documentation of a release with mike, into the gh-pages branch of origin. Run by release.yml.
# Each x.y line has one version of the site, which its newest patch release replaces. The alias "latest" and the
# first page of the site follow the newest line only.
set -euo pipefail

version="${1:-}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "usage: $0 <x.y.z> (a final release)" >&2
  exit 1
fi
line="${version%.*}"

# Without what is published already, mike would start the branch again.
if [[ -n "$(git ls-remote --heads origin gh-pages)" ]]; then
  git fetch origin +gh-pages:refs/remotes/origin/gh-pages
fi

published=$(mike list --json)

# The release that the line shows now, if any.
current=$(python3 -c 'import json, sys
print(next((v["title"] for v in json.loads(sys.argv[1]) if v["version"] == sys.argv[2]), ""))' "$published" "$line")
if [[ -n "$current" && "$(printf '%s\n%s\n' "$current" "$version" | sort -V | tail -n1)" != "$version" ]]; then
  echo "The documentation of $line is of $current, which is newer than $version. Nothing was changed."
  exit 0
fi

newest=$(python3 -c 'import json, sys
lines = [v["version"] for v in json.loads(sys.argv[1])] + [sys.argv[2]]
print(max(lines, key=lambda l: tuple(int(n) for n in l.split("."))))' "$published" "$line")

# copy: the aliases are real folders, which every web host can serve.
if [[ "$newest" == "$line" ]]; then
  mike deploy --push --alias-type=copy --update-aliases --title "$version" "$line" latest
  mike set-default --push latest
else
  mike deploy --push --alias-type=copy --title "$version" "$line"
fi
