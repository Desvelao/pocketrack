#!/bin/sh
# Runs the real agent: token, native server, crash recovery, handover to a new agent, and a Compose project with a
# stand-in for udocker. Usage: e2e.sh <agent binary> [native|compose]
# The two halves do not need each other and can run at the same time in containers of their own.
set -eu
HOME=$(mktemp -d); export HOME
root=$HOME/some-app; bin=$root/agent; mkdir -p "$bin"; cp "$1" "$bin/agent"
mkdir "$HOME/bin"; cp "$(dirname "$0")/testdata/udocker" "$HOME/bin/"; PATH=$HOME/bin:$PATH
mkdir -p "$root/udocker/lib"; touch "$root/udocker/lib/VERSION"
token=0123456789abcdef0123456789abcdef; printf %s "$token" > "$bin/token"
api=https://127.0.0.1:7070/v1
# The only certificate that is accepted, as the app does it.
export CURL_CA_BUNDLE="$bin/tls/cert.pem"
trap 'code=$?; "$bin/agent" stop || true; pkill -f "$bin/agent testserver" || true; [ $code = 0 ] || cat "$HOME/log"; rm -rf "$HOME"' EXIT
serve() { "$bin/agent" serve >> "$HOME/log" 2>&1 & pid=$!; wait_for "$api/status" '"version"'; }
call() { curl -s -H "Authorization: Bearer $token" "$@"; }
wait_for() { for _ in $(seq 60); do call "$1" | grep -q "$2" && return; sleep 0.25; done; echo "FAILED: no $2 at $1"; exit 1; }
ok() { echo "ok: $1"; }
status() { code=0; out=$("$bin/agent" status 2>&1) || code=$?; }

server() { pgrep -f "$bin/agent testserver"; }

status; [ $code = 3 ] && [ "$out" = "not running" ]; ok "status without an agent"
serve
status; [ $code = 0 ]; echo "$out" | grep -q "^running, pid $pid\$"; echo "$out" | grep -q "^version "; ok "status of the running agent"
if [ "${2:-all}" != compose ]; then
[ "$(curl -s -o /dev/null -w '%{http_code}' $api/projects)" = 401 ]; ok "no token, no answer"
[ "$("$bin/agent" cert)" = "$(cat "$bin/tls/cert.pem")" ]; if curl -s http://127.0.0.1:7070/v1/status | grep -q version; then exit 1; fi; ok "only TLS with the certificate of the agent"
if "$bin/agent" serve 2>/dev/null; then exit 1; fi; ok "a second agent is refused"
printf 'id: test\nstart: exec "$AGENT_BIN" testserver\nport: 8099\nhealth: /health\ninstall: [echo installed]\nenv: {DB_PASSWORD: hunter22}\n' > "$HOME/m"
call --data-binary "@$HOME/m" $api/projects | grep -q stopped; ok "created"
call -X POST $api/projects/test/start > /dev/null
wait_for $api/projects/test '"running"'; [ "$(curl -s http://127.0.0.1:8099/health)" = ok ]; call $api/projects/test | grep -q '"scheme":"http"'; ok "installed, started and answers"
call $api/projects/test/logs | grep -q installed; ok "log is readable"

before=$(server); kill -9 $pid; sleep 0.5; serve; wait_for $api/projects/test '"running"'
[ "$(server)" = "$before" ]; ok "agent killed: the server went on and was adopted"
kill -9 $pid; kill -9 "$before"; sleep 0.5; serve; wait_for $api/projects/test '"running"'
[ "$(server)" != "$before" ]; ok "agent and server killed: the server came back"
before=$(server); "$bin/agent" stop; serve; [ "$(server)" = "$before" ]; ok "agent replaced without stopping the server"
kill -9 "$before"; wait_for $api/projects/test '"restarts":1'; wait_for $api/projects/test '"running"'; ok "crashed server restarted"
call -X POST $api/projects/test/stop > /dev/null; wait_for $api/projects/test '"stopped"'
if server; then exit 1; fi; ok "stopped"
# The script for the user.
manage=$root/manage.sh; [ -x "$manage" ]; "$manage" status | grep -q "^running"; ok "manage.sh: status"
call -X POST $api/projects/test/start > /dev/null; wait_for $api/projects/test '"running"'
kill -9 $pid; sleep 0.5; "$manage" stop > /dev/null; if server; then exit 1; fi; "$manage" status | grep -q "not running"; ok "manage.sh stops servers that have no agent"
"$manage" logs | grep -q listens; ok "manage.sh: log of the agent it started"
serve; wait_for $api/projects/test '"stopped"'
[ "$(call -o /dev/null -w '%{http_code}' -X DELETE $api/projects/test)" = 204 ]; [ ! -e "$root/projects/test" ]; ok "removed"

fi
# uninstall deletes only what the agent made.
uninstall() {
  cp -a "$root" "$HOME/copy"
  echo no | "$root/manage.sh" uninstall > /dev/null && exit 1; [ -e "$bin/agent" ]; ok "manage.sh: nothing happens without yes"
  echo yes | "$root/manage.sh" uninstall --keep-data > /dev/null; [ ! -e "$bin/agent" ] && [ ! -e "$bin/token" ] && [ -e "$bin/state.json" ]; ok "manage.sh: the agent removed, the data kept"
  cp "$HOME/copy/agent/agent" "$HOME/copy/agent/token" "$bin/"; cp -a "$HOME/copy/agent/tls" "$bin/"
  echo mine > "$root/mine"; mkdir -p "$HOME/.config/a.b"; printf %s "$root" > "$HOME/.config/a.b/folder"
  echo yes | "$root/manage.sh" uninstall > /dev/null; [ "$(ls -A "$root")" = mine ]; [ ! -e "$HOME/.config/a.b" ]; ok "manage.sh: everything removed but what is not of the app"
}
if [ "${2:-all}" = native ]; then uninstall; exit 0; fi

# A Compose project whose image comes from a file.
case $(uname -m) in aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
mkdir "$HOME/image"; cd "$HOME/image"
echo '{"architecture":"'$arch'","os":"linux","config":{"Cmd":["serve","it"],"Volumes":{"/data":{}}}}' > config.json
echo layer > layer.tar; echo '[{"Config":"config.json","RepoTags":["web:dev"],"Layers":["layer.tar"]}]' > manifest.json
tar -czf ../image.tar.gz config.json layer.tar manifest.json; cd ..
cat > draft.json <<'J'
{"id":"demo","name":"Demo","env":"SECRET=hunter22","compose":"services:\n  web:\n    image: web:dev\n    ports: ['8080:8098']\n    environment: {PORT: 8098, DB_PASSWORD: '${SECRET}'}\n    volumes: ['data:/data']\n    restart: always\nvolumes: {data: {}}\nx-phone-host: {health: /health, tls: volumes/data/tls}\n"}
J
call --data-binary @draft.json $api/compose | grep -q image_missing; ok "project added, its image is missing"
call -X POST $api/projects/demo/start | grep -q "has to be imported"; ok "it cannot start without it"
upload=$(call -T image.tar.gz -X POST $api/images/uploads | sed 's/.*"upload":{"id":"\([a-z0-9]*\)".*/\1/')
image=$(call $api/images | sed 's/.*"images":\[{"id":"\([0-9a-f]*\)".*/\1/')
call -d "{\"images\":[{\"id\":\"$image\",\"name\":\"web:dev\"}]}" "$api/images/uploads/$upload/confirm" > /dev/null
wait_for $api/images '"state":"done"'; [ -z "$(ls "$root/images/uploads")" ]; ok "image imported, the upload is gone"
call -X POST $api/projects/demo/start > /dev/null; wait_for $api/projects/demo '"state":"running"'; ok "container made, started and answers"
files=$root/projects/demo/volumes/data
[ "$(cat "$files/seed.txt")" = from-image ]; [ -s "$files/tls/cert.pem" ]; ok "the volume has the files of the image and a certificate"
call -X PUT -d '{"address":"192.168.43.1"}' $api/host-address
openssl x509 -in "$files/tls/cert.pem" -noout -ext subjectAltName | grep -q 192.168.43.1; ok "certificate for the hotspot"
call "$api/projects/demo/logs?service=web" | grep -q "running demo-"; ok "log of a service"
call -X DELETE "$api/images/$image" | grep -q "used by Demo"; ok "an image in use stays"
kill -9 $pid; sleep 0.5; before=$(server); serve; wait_for $api/projects/demo '"state":"running"'; [ "$(server)" = "$before" ]; ok "container adopted by a new agent"
echo saved > "$files/save"; kill -9 "$before"; wait_for $api/projects/demo '"restarts":1'; wait_for $api/projects/demo '"state":"running"'; [ -e "$files/save" ]; ok "killed container came back with its files"

# A newer build, and back.
image2() { # writes a build with another note into $HOME/$1.tar
  cd "$HOME/image"; echo '{"architecture":"'$arch'","os":"linux","note":"'$1'","config":{"Cmd":["serve","it"],"Volumes":{"/data":{}}}}' > config.json
  tar -cf "../$1.tar" config.json layer.tar manifest.json; cd ..; }
id_of() { call $api/images | sed 's/.*"upload":{[^[]*\[{"id":"\([0-9a-f]*\)".*/\1/'; }
running() { wait_for $api/projects/demo '"state":"running","startedAt"'; }
image2 two; code=$(call -X POST $api/push-code | sed 's/.*"code":"\([A-Z0-9]*\)".*/\1/')
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer push-$code" $api/projects)" = 403 ]
upload=$(curl -s -H "Authorization: Bearer push-$code" -T two.tar -X POST $api/images/uploads | sed 's/{"id":"\([a-z0-9]*\)".*/\1/'); new=$(id_of)
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer push-$code" -T two.tar -X POST $api/images/uploads)" = 401 ]; ok "a PC sent an image with a code that works once"
call -d "{\"images\":[{\"id\":\"$new\",\"name\":\"web:dev\"}]}" "$api/images/uploads/$upload/confirm" > /dev/null; wait_for $api/images '"state":"done"'
call $api/projects/demo | grep -q '"outdated":true'; ok "the server still runs the older build"
before=$(server); call -X POST $api/projects/demo/restart > /dev/null; kill -9 $pid; sleep 0.5; serve; running
[ "$(server)" != "$before" ]; [ -e "$files/save" ]; if call $api/projects/demo | grep -q outdated; then exit 1; fi; ok "restarted with the new build although the agent was killed, with its files"
call -X POST "$api/images/$image/restore" > /dev/null; call $api/projects/demo | grep -q '"outdated":true'; call -X POST $api/projects/demo/restart > /dev/null
wait_for $api/projects/demo '"installing"\|"starting"'; running; if call $api/projects/demo | grep -q outdated; then exit 1; fi; [ -e "$files/save" ]; ok "rolled back"

call -f -d '{"password":"correct horse"}' $api/projects/demo/backup > saved.age; running; ok "backup made, and the server runs again"
if grep -q hunter22 saved.age; then exit 1; fi
secret=$(printf 'correct horse' | base64); echo changed > "$files/save"
[ "$(call -o /dev/null -w '%{http_code}' -H "X-Password: $(printf wrong | base64)" -T saved.age -X POST $api/restore)" = 403 ]; ok "a wrong password is refused"
restore=$(call -H "X-Password: $secret" -T saved.age -X POST $api/restore | sed 's/{"token":"\([a-z0-9]*\)".*/\1/')
[ "$(call -o /dev/null -w '%{http_code}' -d '{"replace":true}' $api/restore/$restore/confirm)" = 409 ]; ok "a server that runs is not replaced"
call $api/projects/demo/bundle/contents | grep -q '"hidden":\["SECRET"\],"leaks":\[\]'; call -f $api/projects/demo/bundle > demo.bundle
gzip -dc demo.bundle | tar -xO files/.env | grep -qx 'SECRET='; gzip -dc demo.bundle | tar -t | grep -qx images.tar; ok "bundle with the image and without the secret"
call -X POST $api/projects/demo/stop > /dev/null; wait_for $api/projects/demo '"state":"stopped"'
call -d '{"replace":true}' $api/restore/$restore/confirm | grep -q '"stopped"'; [ "$(cat "$files/save")" = saved ]; ok "restored"
call -d "{\"images\":[\"$new\"]}" $api/storage/cleanup; wait_for $api/images '"kind":"delete","state":"done"'; [ -e "$files/save" ]; ok "cleaned up without touching saved data"
call -X DELETE $api/projects/demo; call -X DELETE "$api/images/$image" > /dev/null; sleep 1.5
answer=$(call -T demo.bundle -X POST $api/restore); restore=$(echo "$answer" | sed 's/{"token":"\([a-z0-9]*\)".*/\1/'); upload=$(echo "$answer" | sed 's/.*"upload":"\([a-z0-9]*\)".*/\1/')
call -d '{"values":{"SECRET":"other $1"}}' $api/restore/$restore/confirm | grep -q '"image_missing"'
call -d "{\"images\":[{\"id\":\"$image\",\"name\":\"web:dev\"}]}" "$api/images/uploads/$upload/confirm" > /dev/null; wait_for $api/images '"state":"done"'
call -X POST $api/projects/demo/start > /dev/null; running; [ ! -e "$files/save" ]; grep -q 'other' "$root/projects/demo/.env"; ok "a bundle became a new server with its image"
call -X POST $api/projects/demo/stop > /dev/null; wait_for $api/projects/demo '"state":"stopped"'
call -X DELETE $api/projects/demo; call -X DELETE "$api/images/$image" > /dev/null; wait_for $api/images '"kind":"delete","state":"done"'; sleep 1
[ -z "$(ls "$root/udocker/containers" "$root/projects" | grep demo)" ]; [ -z "$(ls "$root/udocker/repos/phone")" ]; ok "project, container and image removed"
uninstall
