#!/bin/bash
# Проверка до активации. Можно явно указать папку контрольных plist.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
original_dir="$PWD"
cd "$HOME/dotfiles"
target='.#darwinConfigurations.MacBook-Air-daniil.config.home-manager.users.daniil.launchd.agents'
expr='agents: builtins.mapAttrs (_: a: {
  inherit (a) enable;
  inherit (a.config) Label Program ProgramArguments StartCalendarInterval StartInterval KeepAlive WatchPaths QueueDirectories WorkingDirectory StandardErrorPath StandardOutPath RunAtLoad;
  collect = a.config.EnvironmentVariables.DIGEST_MODE or null;
}) (builtins.intersectAttrs { digest-cron = {}; digest-remind = {}; digest-catchup = {}; habr-inbox = {}; skill-guard = {}; audit-watch = {}; } agents)'
active=0
if [[ ${1:-} == --active ]]; then active=1; shift; fi
case "${1:-}" in
  --test) exec nix-instantiate --eval --strict --json "$here/test-calendar.nix";;
  --local)
    shift
    exprLocal='let m = import ./modules/local-automations.nix; in (m.homeModule { config.home.homeDirectory = builtins.getEnv "HOME"; lib = { mapAttrs = builtins.mapAttrs; optionalAttrs = yes: attrs: if yes then attrs else {}; }; }).launchd.agents'
    result=$(nix-instantiate --eval --strict --json -E "$exprLocal")
    echo "Проверка деклараций отдельно от профиля Home Manager.";;
  *)
    if ! result="$(nix --extra-experimental-features 'nix-command flakes' eval --offline --no-write-lock-file --json "$target" --apply "$expr")"; then
      echo "Профиль Nix не вычислен. Сравнение не выполнялось." >&2
      exit 2
    fi;;
esac
dir=${1:-"$HOME/Library/LaunchAgents"}
[[ "$dir" = /* ]] || dir="$original_dir/$dir"
names=(audit-watch digest-cron digest-remind digest-catchup habr-inbox skill-guard)
runner="$HOME/.local/libexec/dvk-job"
wrapped=()
loop_index=0
old='{}'
for name in "${names[@]}"; do
  wrapped[loop_index++]=""
  file="$dir/com.daniil.$name.plist"
  if ! data=$(/usr/bin/plutil -convert json -o - "$file"); then
    echo "Не удалось прочитать $file" >&2
    continue
  fi
  # Home Manager добавляет wait4path и окружение сертификатов при генерации plist.
  wrapper=""
  if jq -e '(.Program == null or .Program == "/bin/sh") and (.ProgramArguments | length==3 and .[0]=="/bin/sh" and .[1]=="-c")' <<<"$data" >/dev/null; then
    command_line=$(jq -r '.ProgramArguments[2]' <<<"$data")
    prefix='/bin/wait4path /nix/store && exec /bin/sh '
    cert=${command_line#"$prefix"}
    cert=${cert%% *}
    if [[ $cert =~ ^/nix/store/[a-z0-9]{32}-launchd-certificate-environment$ &&
          -f $cert && $command_line == "$prefix$cert $runner $name" ]]; then
      wrapper=$command_line
      data=$(jq -c --arg path "$runner" --arg job "$name" 'del(.Program) | .ProgramArguments=[$path,$job]' <<<"$data")
    fi
  fi
  wrapped[loop_index-1]=$wrapper
  old=$(jq -c --arg name "$name" --argjson item "$data" '.[$name]=$item' <<<"$old")
done
report=$(nix-instantiate --eval --strict --json "$here/compare.nix" --argstr old "$old" --argstr new "$result" --argstr home "$HOME")
failed=0
loop_index=0
for name in "${names[@]}"; do
  diff=$(jq -r --arg n "$name" '.[] | select(.name==$n) | .errors[]' <<<"$report")
  bin=$(jq -r --arg n "$name" '.[$n].ProgramArguments[0] // ""' <<<"$old")
  script=$(jq -r --arg n "$name" '.[$n].ProgramArguments[1] // ""' <<<"$old")
  wrapper=${wrapped[loop_index++]}
  if ((active)); then
    program=$bin
    argument=$name
    if [[ -n $wrapper ]]; then program=/bin/sh; argument=$wrapper; fi
    if [[ $bin != "$HOME/.local/libexec/dvk-job" || $script != "$name" ]]; then
      diff="$diff запуск ещё не переведён"
    elif ! state=$(/bin/launchctl print "gui/$(id -u)/com.daniil.$name" 2>/dev/null) ||
         ! sed -E 's/^[[:space:]]+//' <<<"$state" | grep -Fx "program = $program" >/dev/null ||
         ! sed -E 's/^[[:space:]]+//' <<<"$state" | grep -Fx "$argument" >/dev/null; then
      diff="$diff launchd не подтвердил новую команду"
    fi
  fi
  if [[ -n "$diff" || ( "$bin" == "$runner" && $active == 1 && ! -x "$bin" ) ||
        ( "$bin" != "$runner" && ( ! -x "$bin" || ! -f "$script" ) ) ]]; then
    printf 'ОШИБКА %s — %s\n' "$name" "${diff:-нет программы или скрипта}" >&2
    failed=$((failed+1))
  else
    printf 'OK %s\n' "$name"
  fi
done
printf 'Проверено %d заданий. Расхождений по заданиям — %d.\n' "${#names[@]}" "$failed"
[[ $failed == 0 ]]
