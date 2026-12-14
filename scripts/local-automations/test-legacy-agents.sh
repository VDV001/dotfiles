#!/bin/bash
set -euo pipefail
source "$(dirname "$0")/legacy-agents.sh"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root"
live="$root/Library/LaunchAgents"
mkdir -p "$live"
launchctl() {
  case "$1" in
    print) test -f "$root/${2##*/}.active" ;;
    bootstrap) grep -qx legacy "$3" && touch "$root/${3##*/}.restarted" ;;
    *) return 1 ;;
  esac
}
for name in failed success inactive; do
  echo legacy > "$live/com.daniil.$name.plist"
done
touch "$root/com.daniil.failed.active" "$root/com.daniil.success.active"
(
  trap 'touch "$root/cleaned"' EXIT
  dvk_prepare_agents failed success inactive
  dvk_arm_rollback
  for file in "$live"/*.plist; do echo managed > "$file"; done
  mv "$root/com.daniil.failed.active" "$root/unloaded"
  exit 1
) && exit 1
test -f "$root/cleaned"
test -f "$root/com.daniil.failed.plist.restarted"
test ! -f "$root/com.daniil.inactive.plist.restarted"
grep -qx legacy "$live/com.daniil.failed.plist"
grep -qx legacy "$live/com.daniil.inactive.plist"
grep -qx managed "$live/com.daniil.success.plist"
echo 'OK first launchd migration rollback'
