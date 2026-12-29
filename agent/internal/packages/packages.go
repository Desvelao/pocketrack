// Package packages installs programs in Termux.
package packages

// Script defines the shell function get, which installs the packages in its arguments. Termux picks one of many mirrors
// and stays with it, even if it is broken or half updated. Then the main server is asked directly.
const Script = `get() {
  export DEBIAN_FRONTEND=noninteractive
  # Without an answer for changed configuration files, dpkg asks, finds no input and fails at every retry.
  dpkg --force-confold --configure -a
  if pkg update -y && pkg install -y -o Dpkg::Options::=--force-confold "$@"; then return 0; fi
  echo "The mirror does not work. Trying the main server."
  list=$(mktemp)
  echo "deb https://packages-cf.termux.dev/apt/termux-main stable main" > "$list"
  set -- -y -o Dir::Etc::SourceList="$list" -o Dir::Etc::SourceParts=/dev/null -o Dpkg::Options::=--force-confold install "$@"
  apt-get -o Dir::Etc::SourceList="$list" -o Dir::Etc::SourceParts=/dev/null update && apt-get "$@"
  code=$?
  rm -f "$list"
  return $code
}
`
