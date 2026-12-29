#!/bin/sh
# Prints the Android versionCode of a version such as 1.2.3 or 1.2.3-rc.1. The release workflow and `make release` use
# it. Codes can only go up, and every step of a release has its own: alpha, then beta, then rc, then the release.
#
#   major * 1000000 + minor * 10000 + patch * 100 + stage
#
# stage: alpha.N is N (1 to 29), beta.N is 30 + N (1 to 29), rc.N is 60 + N (1 to 38), the release itself is 99.
set -eu
version="${1%%+*}" # without the commit
fail() {
  echo "version-code: '$version': $1" >&2
  exit 1
}
printf '%s' "$version" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[1-9][0-9]?)?$' \
  || fail "not a version such as 1.2.3 or 1.2.3-rc.1"
base="${version%%-*}"
IFS=. read -r major minor patch <<EOT
$base
EOT
# Leading zeros would make the shell read a number as octal.
major=$(expr "$major" + 0 || true) minor=$(expr "$minor" + 0 || true) patch=$(expr "$patch" + 0 || true)
[ "$major" -le 2099 ] && [ "$minor" -le 99 ] && [ "$patch" -le 99 ] || fail "minor and patch go up to 99, major to 2099"
stage=99
if [ "$version" != "$base" ]; then
  pre="${version#*-}"
  n="${pre#*.}"
  case "${pre%.*}" in
    alpha) offset=0 limit=29 ;;
    beta) offset=30 limit=29 ;;
    *) offset=60 limit=38 ;;
  esac
  [ "$n" -le "$limit" ] || fail "${pre%.*} goes up to $limit"
  stage=$((offset + n))
fi
echo $((major * 1000000 + minor * 10000 + patch * 100 + stage))
