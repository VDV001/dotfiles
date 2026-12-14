#!/bin/bash
set -euo pipefail
umask 077
export LC_ALL=C
case $# in
  0) root="$(cd "$(dirname "$0")/../.." && pwd)" ;;
  1) root="$(cd "$1" && pwd)" ;;
  *) exit 64 ;;
esac
[[ -d "$root/.claude/handoffs" || -d "$root/memory" ]] || exit 66
out="$root/SESSION_START.md"
tmp=$(mktemp "$root/.session-start.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
latest=""
for file in "$root"/.claude/handoffs/*.md; do
  if [[ -f $file && ${file##*/} != TEMPLATE.md && ( -z $latest || $file -nt $latest ) ]]; then
    latest=$file
  fi
done
{
  printf '# Session Start Context\n_Обновлено: %s_\n\n\n' "$(date '+%Y-%m-%d %H:%M')"
  if [[ -n $latest ]]; then
    name=${latest##*/}
    printf '## Последний handoff: %s' "${name%.md}"
    age=$(( ($(date +%s) - $(stat -f %m "$latest")) / 86400 ))
    if ((age >= 2)); then
      printf "\n\n> ⚠️ Этому handoff'у **%d дн.**" "$age"
      drafts=()
      for f in "$root"/outputs/*handoff*.md; do
        [[ -f $f && $f -nt $latest ]] || continue
        i=${#drafts[@]}
        while (( i > 0 )) && [[ $f -ot ${drafts[i-1]} ]]; do
          drafts[i]=${drafts[i-1]}
          i=$((i-1))
        done
        drafts[i]=$f
      done
      count=${#drafts[@]}
      if (( count )); then
        printf ' В `outputs/` лежат %d более свежих драфта, не перенесённых в зону:' "$count"
        for ((i=count>5?count-5:0; i<count; i++)); do printf '\n> - %s' "${drafts[i]##*/}"; done
      fi
    fi
    printf '\n\n\n'
    jq -Rrsj 'gsub("^\\s+|\\s+$";"")' "$latest"
  else
    printf '## Handoff\nНет записей.'
  fi
  if [[ -f $root/memory/chronicles.md ]]; then
    printf '\n\n\n## Последние решения (chronicles)\n\n\n'
    lines=$(awk 'NF && !/^(#|---)/' "$root/memory/chronicles.md" | tail -10)
    printf '%s' "$lines"
  fi
} > "$tmp"
mv "$tmp" "$out"
echo "SESSION_START.md обновлён → $out"
