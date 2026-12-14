#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root"
mkdir "$root/.codex"
echo '{"review":{"default_permissions":"read-guarded"},"engineering":{}}' > "$root/defaults"
printf 'profile = "review"\n[profiles.review]\nmodel = "fixture"\n' > "$root/.codex/config.toml"
bash codex-profiles.sh "$root/defaults" 2>"$root/log"
grep -q 'codex --profile review' "$root/log"
cmp "$root/.codex/config.toml" "$root"/.codex/config.before-profiles.*
profile="$root/.codex/review.config.toml"
jaq --from toml -e '.model == "fixture" and .default_permissions == "read-guarded"' "$profile" >/dev/null
echo 'model = "local"' > "$profile"
echo '[profiles.review]' > "$root/.codex/config.toml"
bash codex-profiles.sh "$root/defaults"
jaq --from toml -e '.model == "local" and .default_permissions == "read-guarded"' "$profile" >/dev/null
echo 'OK Codex profiles'
