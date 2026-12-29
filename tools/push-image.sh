#!/bin/sh
# Sends an image to the app on a phone that adb can see. Usage: push-image.sh <file> <code from the app>
set -eu
file=${1:-} code=${2:-} port=17070
[ -f "$file" ] && [ -n "$code" ] || { echo "usage: make push-image FILE=image.tar.gz CODE=<code from the app: Images, Receive from a PC>"; exit 1; }
[ -z "${PHONE:-}" ] || { adb connect "$PHONE"; export ANDROID_SERIAL="$PHONE"; }
adb get-state > /dev/null || { echo "adb does not see one phone. See docs/BUILD_IMAGE.md"; exit 1; }
adb forward "tcp:$port" tcp:7070 > /dev/null
trap 'adb forward --remove "tcp:$port" > /dev/null 2>&1 || true; rm -f "$answer" "$header"' EXIT
answer=$(mktemp) header=$(mktemp)
echo "Authorization: Bearer push-$code" > "$header" # not in the list of processes
# The PC does not know the certificate of the agent. The code only lets one image in, so it gives nothing else away.
status=$(curl -sS --insecure --noproxy '*' -o "$answer" -w '%{http_code}' -H "@$header" -T "$file" -X POST "https://127.0.0.1:$port/v1/images/uploads") || {
  echo "The phone hung up. Is the agent running, and is the code still valid?"; cat "$answer"; exit 1; }
if [ "$status" = 200 ]; then echo "Sent. Confirm the import on the phone."; else echo "Refused ($status): $(cat "$answer")"; exit 1; fi
