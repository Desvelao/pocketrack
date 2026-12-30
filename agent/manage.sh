#!/usr/bin/env bash
# Manages what the app keeps in this folder. The agent writes this file each time it starts.
# Usage: manage.sh status|logs|stop|uninstall [--keep-data]
set -eu
root=$(cd "$(dirname "$0")" && pwd -P)
agent=$root/agent/agent

stop_all() {
  if [ -x "$agent" ]; then
    "$agent" stop-servers "$root"
    "$agent" stop
  fi
  if command -v termux-wake-unlock > /dev/null; then termux-wake-unlock || true; fi
}

# remove deletes only what it is given, also files that a server made read-only.
remove() {
  for path in "$@"; do
    if [ -e "$path" ] || [ -L "$path" ]; then
      [ -L "$path" ] || chmod -R u+rwX "$path" 2> /dev/null || true
      rm -rf -- "$path"
    fi
  done
}

# The Linux distributions that servers of this folder installed with proot-distro.
distros() {
  containers=${PREFIX:-}/var/lib/proot-distro/containers
  for server in "$root"/projects/*/; do
    [ -d "$server" ] || continue
    name=phone-$(basename "$server")
    if [ -d "$containers/$name" ]; then echo "$name"; fi
  done
}

uninstall() {
  keep=$1
  echo "Uninstall the app in Android first, or it installs the agent again when it is opened."
  if [ "$keep" = yes ]; then
    echo "This stops all servers and removes the agent. Servers, images and their data stay in $root."
  else
    echo "This stops all servers and DELETES, in $root:"
    for name in agent projects images udocker ca restore git; do
      if [ -e "$root/$name" ]; then echo "  $name"; fi
    done
    for name in $(distros); do echo "  the Linux distribution $name"; done
    echo "It cannot be undone."
  fi
  printf 'Type yes to go on: '
  read -r answer || answer=
  [ "$answer" = yes ] || { echo "Nothing was changed."; exit 1; }
  stop_all
  if [ "$keep" = yes ]; then
    remove "$agent" "$root/agent/agent.new" "$root/agent/token" "$root/agent/tls" "$root/agent/agent.log" "$root/agent/agent.log.1" "$root/agent/lock"
    echo "The agent is removed."
    return
  fi
  for name in $(distros); do proot-distro remove "$name" || echo "Remove it by hand: proot-distro remove $name"; done
  # Links that lead here from a folder that the data was moved from.
  if [ -f "$root/agent/links" ]; then
    while IFS= read -r link; do
      if [ -L "$link" ]; then
        rm -f -- "$link"
        rmdir -p -- "$(dirname "$link")" 2> /dev/null || true
      fi
    done < "$root/agent/links"
  fi
  for record in "$HOME"/.config/*/folder; do
    if [ -f "$record" ] && [ "$(cat "$record")" -ef "$root" ]; then
      rm -f -- "$record"
      rmdir -- "$(dirname "$record")" 2> /dev/null || true
    fi
  done
  remove "$root/agent" "$root/projects" "$root/images" "$root/udocker" "$root/ca" "$root/restore" "$root/git" "$root/manage.sh"
  cd "$HOME"
  if rmdir -- "$root" 2> /dev/null; then echo "Everything is removed."; else echo "Removed. Other files are left in $root."; fi
}

case "${1:-}${2:+ $2}" in
  status) exec "$agent" status ;;
  logs) tail -n "${LINES_OF_LOG:-40}" "$root/agent/agent.log" ;;
  stop) stop_all; echo "Servers and agent are stopped." ;;
  uninstall) uninstall no ;;
  "uninstall --keep-data") uninstall yes ;;
  *) echo "usage: manage.sh status|logs|stop|uninstall [--keep-data]"; exit 2 ;;
esac
