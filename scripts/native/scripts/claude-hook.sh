#!/bin/bash
# Запускается из рабочего каталога Claude. Обработчики Codex используют dvk-handoff.
set -euo pipefail
shopt -s nullglob
find_parent() {
  local parent=$PWD
  while :; do
    if [[ -e "$parent/$1" && ( $1 != CLAUDE.md || $parent != "$HOME" ) ]]; then
      printf '%s' "$parent/$1"
      return
    fi
    [[ $parent == / ]] && break
    parent=$(dirname "$parent")
  done
  return 1
}
if [[ $1 == commit ]]; then
  jq -c 'select((.tool_input.command // "") | contains("git commit")) |
    {hookSpecificOutput:{hookEventName:"PreToolUse",additionalContext:"Ponytail lens before this commit — scan the staged diff for overengineering. Prefer standard libraries and native features. Mark deliberate shortcuts with a ponytail comment, its limit and upgrade path. Preserve validation, error handling, security, tests and understanding."}}' 2>/dev/null || true
  exit 0
fi
dir=$(find_parent .claude/handoffs || true)
if [[ $1 == stop ]]; then
  elapsed=$(/bin/ps -o etime= -p "$PPID" 2>/dev/null || true)
  age=$(awk -F '[-:]' 'NF==2 {print $1+0;next} NF==3 {print $1*60+$2;next} NF==4 {print $1*1440+$2*60+$3;next} {print 999}' <<<"$elapsed")
  if (( age < 15 )); then exit 0; fi
  also=""
  if [[ -n $dir && -d ${dir%/.claude/handoffs}/outputs ]]; then
    drafts="${dir%/.claude/handoffs}/outputs"
    also="Черновик в $drafts/ тоже подходит."
  fi
  dir=${dir:-$HOME/.claude/handoffs}
  today=$(date +%F)
  for folder in "$dir" "${drafts:-$dir}"; do
    for note in "$folder/$today"*.md; do [[ -f $note ]] && exit 0; done
  done
  jq -nc --arg reason "Сессия $age мин. Запиши передачу в $dir/${today}_тема.md с разделами «Сделано», «НЕ сработало», «Следующий шаг». $also Шаблон $dir/TEMPLATE.md" '{decision:"block",reason:$reason}'
  exit 0
fi
[[ $1 == start ]]
dir=${dir:-$HOME/.claude/handoffs}
auto="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects/${PWD//\//-}/memory"
latest=""
for file in "$dir"/*.md; do
  if [[ -f $file && ${file##*/} != TEMPLATE.md && ( -z $latest || $file -nt $latest ) ]]; then latest=$file; fi
done
context=""
if [[ -n $latest ]]; then
  days=$(( ($(date +%s) - $(/usr/bin/stat -f %m "$latest")) / 86400 ))
  stale=""
  if ((days>=2)); then stale=" ⚠️ ему $days дн."; fi
  context="Последний handoff: ${latest##*/}$stale"$'\n'"$(jq -Rrs '.[0:800]' "$latest")"
fi
chron=$(find_parent memory/chronicles.md || printf '%s' "$auto/chronicles.md")
index=$(find_parent memory/MEMORY.md || printf '%s' "$auto/MEMORY.md")
if [[ -f $chron ]]; then
  lines=$(awk 'NF && !/^(#|---|name:|description:|type:)/' "$chron" | tail -5)
  if [[ -n $lines ]]; then context+=$'\n\nПоследние решения из chronicles:\n'"$lines"; fi
else
  context+=$'\nНет журнала решений '"$auto/chronicles.md"
fi
[[ -f $index ]] || context+=$'\nНет индекса памяти '"$auto/MEMORY.md"
find_parent CLAUDE.md >/dev/null || context+=$'\nНет CLAUDE.md проекта'
if [[ -n $context ]]; then
  jq -nc --arg text "$context" '{hookSpecificOutput:{hookEventName:"SessionStart",additionalContext:$text}}'
fi
