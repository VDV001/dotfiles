#!/bin/bash
# Migrate the inline profiles to the per-profile files used by Codex.
set -euo pipefail
umask 077
dir="$HOME/.codex"
mkdir -p "$dir"
config="$dir/config.toml"
defaults=$1
work=$(mktemp -d "$dir/.profiles.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
if [[ -f $config ]]; then
  jaq --from toml -c . "$config" > "$work/config.json"
else
  echo '{}' > "$work/config.json"
fi
selected=$(jaq -r '.profile // ""' "$work/config.json")
if jaq -e --slurpfile managed "$defaults" '
  .profile != null or ((.profiles // {}) | keys | any(. as $k | $managed[0] | has($k)))
' "$work/config.json" >/dev/null; then
  backup=$(mktemp "$dir/config.before-profiles.XXXXXXXX")
  cp "$config" "$backup"
  echo "Исходные профили сохранены в $backup" >&2
  if [[ -n $selected ]]; then
    printf 'Выбранный профиль запускается через codex --profile %q\n' "$selected" >&2
  fi
fi
names=$(jaq -r 'keys[]' "$defaults")
for name in $names; do
  file="$dir/$name.config.toml"
  if [[ -L $file ]]; then
    echo "Проверьте ссылку профиля $file перед переносом" >&2
    exit 1
  fi
  if [[ -f $file ]]; then
    jaq --from toml -c . "$file" > "$work/current.json"
  else
    echo '{}' > "$work/current.json"
  fi
  jaq --to toml --arg name "$name" --slurpfile current "$work/current.json" --slurpfile managed "$defaults" '
    (.profiles[$name] // {}) * $current[0] * $managed[0][$name]
  ' "$work/config.json" > "$work/$name.toml"
  if ! cmp -s "$work/$name.toml" "$file"; then
    mv "$work/$name.toml" "$file"
  fi
done
