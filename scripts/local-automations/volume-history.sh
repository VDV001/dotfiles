#!/bin/bash
# Только метаданные известных томов. Ничего не монтирует и не удаляет.
set -euo pipefail
export LC_ALL=C
umask 077
dest="${1:-$HOME/claude-cowork/outputs/2026-12-14-automation-audit/round2}"
cd "$dest"
[[ -s volumes.tsv ]] || { echo "Сначала нужен отчёт docker-report.sh" >&2; exit 1; }
dc=(docker --host "unix://$HOME/.orbstack/run/docker.sock")
fmt='{{.Name}}|{{.CreatedAt}}|{{.Driver}}|{{range $key, $value := .Labels}}{{$key}};{{end}}'
batch=()
collect() {
  while IFS= read -r name; do
    [[ "$name" =~ ^[a-f0-9]{64}$ ]] || return 2
    batch+=("$name")
    if (( ${#batch[@]} == 50 )); then
      "${dc[@]}" volume inspect --format "$fmt" "${batch[@]}" || return 1
      batch=()
    fi
  done
  if (( ${#batch[@]} )); then
    "${dc[@]}" volume inspect --format "$fmt" "${batch[@]}"
  fi
}
ids="$(awk -F '\t' '$2==0 && $6=="local" && $7~/^[0-9a-f]+$/ && length($7)==64 {print $7}' volumes.tsv)"
[[ -n "$ids" ]] || { echo 'Нет подходящих томов';exit 0; }
meta="$(collect <<<"$ids")"
diff -q <(sort <<<"$ids") <(cut -d '|' -f1 <<<"$meta" |sort) >/dev/null || { echo 'Список изменился. Повторите docker-report.sh'; exit 1; }
printf '%s\n' "$meta" > volume-history.txt
awk -F'|' '{print substr($2,1,10)}' volume-history.txt |sort|uniq -c|sort -nr|head -15 || true
wc -l volume-history.txt
echo "Готово. Список и даты сохранены на Mac. Данные томов не открывались."
