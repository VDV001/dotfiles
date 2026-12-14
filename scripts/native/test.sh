#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root" TZ=Asia/Yekaterinburg
mkdir -p "$root/bin" "$root/claude-cowork/digest/out"
cp scripts/dvk-job.sh "$root/bin/dvk-job"
chmod +x "$root/bin/dvk-job"
ln -s "$root/bin/dvk-job" "$root/job"
for cmd in dvk-send dvk-digest dvk-inbox dvk-guard; do
  cat >"$root/bin/$cmd" <<'EOF'
#!/bin/bash
echo "$(basename "$0") $1" >>"$HOME/calls"
case "$(basename "$0")" in
  dvk-send) exit "$SEND_RC";;
  dvk-inbox) exit 1;;
  dvk-digest) echo сообщение;;
esac
EOF
  chmod +x "$root/bin/$cmd"
done
marker="$root/claude-cowork/digest/out/.reminded_$(date +%F)"
export SEND_RC=1
if "$root/job" digest-remind || [[ -e $marker ]]; then exit 1; fi
export SEND_RC=0
"$root/job" digest-remind
[[ -f $marker ]]
"$root/job" digest-remind
[[ $(grep -c '^dvk-send' "$root/calls") == 2 ]]
if "$root/job" habr-inbox; then exit 1; fi
[[ $(grep -c '^dvk-send' "$root/calls") == 3 ]]
"$root/job" skill-guard
grep -q '^dvk-guard --watch$' "$root/calls"
if "$root/job" invalid; then exit 1; fi
prefs="$root/test.plist"
profile="$root/test.terminal"
cp ../../modules/codex-theme/dvk-dark.terminal "$profile"
chmod u+w "$profile"
apply_profile() { /bin/bash scripts/install-terminal-profile.sh "$profile" "$prefs"; }
apply_profile
[[ $(plutil -extract 'Default Window Settings' raw -o - "$prefs") == 'DVK Dark' ]]
plutil -replace 'Default Window Settings' -string 'Custom' "$prefs"
plutil -insert 'Blob' -data AQI= "$prefs"
plutil -insert 'Fixture' -bool true "$profile"
apply_profile
[[ $(plutil -extract 'Default Window Settings' raw -o - "$prefs") == Custom ]]
[[ $(plutil -extract Blob raw -o - "$prefs") == AQI= ]]
[[ $(plutil -extract 'Window Settings.DVK Dark.Fixture' raw -o - "$prefs") == true ]]
cp "$prefs" "$root/copy"
apply_profile
cmp "$root/copy" "$prefs"
echo 'OK jobs and Terminal'

hook="$PWD/scripts/claude-hook.sh"
renderer="$PWD/../../modules/claude-skills/pr-status/pr-status.sh"
mkdir -p "$root/project/.claude/handoffs" "$root/project/outputs" "$root/project/memory"
cd "$root/project"
echo передача > .claude/handoffs/one.md
echo шаблон > .claude/handoffs/TEMPLATE.md
echo решение > memory/chronicles.md
/bin/bash "$hook" start | jq -e '.hookSpecificOutput.additionalContext | contains("передача") and contains("решение") and contains("MEMORY.md") and (contains("шаблон")|not)' >/dev/null
echo '{"tool_input":{"command":"git commit -m test"}}' | /bin/bash "$hook" commit | jq -e '.hookSpecificOutput.hookEventName=="PreToolUse"' >/dev/null
[[ -z $(echo '{"tool_input":{"command":"git status"}}' | /bin/bash "$hook" commit) ]]
sed 's|/bin/ps -o etime= -p "$PPID"|echo 01:23:45|' "$hook" > "$root/stop.sh"
/bin/bash "$root/stop.sh" stop | jq -e '.decision=="block" and (.reason|contains("83 мин"))' >/dev/null
touch "outputs/$(date +%F)_draft.md"
[[ -z $(/bin/bash "$root/stop.sh" stop) ]]
sed -n '/^render() {/,/^}/p' "$renderer" > "$root/render.sh"
echo render >> "$root/render.sh"
printf '%s\n' '| ◆ | **Сборка** | Проверить | 12:00 |' '| ✓ | Тест | Готово |  |' | bash "$root/render.sh" > "$root/output"
printf '%s\n' '    ◆ Сборка               Проверить  · 12:00' '    ✓ Тест                 Готово' | cmp - "$root/output"
echo 'OK Claude hooks and PR rendering'
