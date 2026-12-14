# Sourced by Home Manager immediately before setupLaunchAgents.
# Keep its EXIT cleanup even when bootstrap exits the activation shell.
dvk_prepare_agents() {
  local name file label domain="gui/$UID"
  dvk_agent_backup=""
  for name in "$@"; do
    label="com.daniil.$name"
    file="$HOME/Library/LaunchAgents/$label.plist"
    [[ -f $file ]] || continue
    if [[ -n ${oldGenPath:-} && -f $oldGenPath/LaunchAgents/$label.plist ]]; then continue; fi
    if [[ -z $dvk_agent_backup ]]; then
      mkdir -p "$HOME/.local/state/dvk" || return 1
      dvk_agent_backup=$(mktemp -d "$HOME/.local/state/dvk/launchd.XXXXXXXX") || return 1
      echo "Исходные plist сохранены в $dvk_agent_backup"
    fi
    cp -pL "$file" "$dvk_agent_backup/$label.plist" || return 1
    if launchctl print "$domain/$label" >/dev/null 2>&1; then
      touch "$dvk_agent_backup/$label.loaded" || return 1
    fi
  done
}

dvk_restore_agents() {
  local saved file label temp domain="gui/$UID"
  for saved in "$dvk_agent_backup"/*.plist; do
    [[ -f $saved ]] || continue
    file="$HOME/Library/LaunchAgents/${saved##*/}"
    label=${saved##*/}
    label=${label%.plist}
    # A successful bootstrap for a sibling job must survive a partial failure.
    if launchctl print "$domain/$label" >/dev/null 2>&1; then continue; fi
    if ! temp=$(mktemp "$file.restore.XXXXXXXX") ||
       ! cp -p "$saved" "$temp" || ! mv -f "$temp" "$file"; then
      echo "Не удалось восстановить $file из $saved" >&2
      continue
    fi
    if [[ -f $dvk_agent_backup/$label.loaded ]]; then
      launchctl bootstrap "$domain" "$file" || echo "Не удалось загрузить $file после отката" >&2
    fi
  done
}

dvk_arm_rollback() {
  [[ -n $dvk_agent_backup ]] || return 0
  local previous
  previous=$(trap -p EXIT)
  # Bash quotes the previous handler as one shell argument.
  if [[ -n $previous ]]; then
    eval "set -- $previous"
    dvk_previous_exit=$3
  else
    dvk_previous_exit=""
  fi
  trap 'if [[ $? != 0 ]]; then dvk_restore_agents; fi; eval "$dvk_previous_exit"' EXIT
}
