#!/bin/bash
set -euo pipefail
umask 077
export TZ=Asia/Yekaterinburg
export DVK_BIN="$(cd "$(dirname "$(readlink "$0" 2>/dev/null || echo "$0")")" && pwd)"
export PATH="$DVK_BIN:$HOME/Applications/kb.app/Contents/MacOS:$PATH:/usr/bin:/bin:/usr/sbin:/sbin"
cd "$HOME/claude-cowork"
day=$(date +%F)
out=digest/out
case "$1" in
  audit-watch) exec /bin/bash "$DVK_BIN/audit_watch.sh" ;;
  skill-guard) exec dvk-guard --watch --notify ;;
  digest-cron) prefix=run ;;
  digest-remind) prefix=remind ;;
  digest-catchup) prefix=catchup ;;
  habr-inbox) prefix=habr_inbox ;;
  *) exit 64 ;;
esac
logs="$out/logs"
if [[ $prefix == habr_inbox ]]; then logs=knowledge-base/_tools/logs; fi
mkdir -p "$logs"
log="$PWD/$logs/${prefix}_$day.log"
exec >>"$log" 2>&1
trap 'rc=$?; if ((rc)); then echo "FAIL: $1 ($rc)"; fi; echo "===== done $(date) (код $rc) ====="' EXIT
echo "===== $(date) $1 $day ====="
case "$1" in
  digest-cron)
    [[ ${DIGEST_MODE:-collect} == collect ]]
    dvk-digest collect --date "$day"
    jq -er '.stats | select((.fetched_raw|type)=="number") |
      if .fetched_raw==0 and (.errors|length)>0 then error("СБОР НЕ СОСТОЯЛСЯ")
      else "режим collect: собрано \(.candidates_new) новых, ошибок \(.errors|length)" end' "$out/candidates_$day.json"
    ;;
  digest-remind|digest-catchup)
    mode=weekly
    if [[ $1 == digest-remind ]]; then
      mode=remind
      for item in "cards_$day.json" "digest_$day.md" ".reminded_$day"; do
        if [[ -e "$out/$item" ]]; then exit 0; fi
      done
    fi
    msg=$(dvk-digest "$mode" --date "$day")
    if [[ -n $msg ]]; then
      dvk-send --text "$msg"
      if [[ $mode == remind ]]; then touch "$out/.reminded_$day"; fi
    fi
    ;;
  habr-inbox)
    if ! dvk-inbox --fetch; then
      dvk-send --text "⚠️ Приём ссылок с GitHub не подтверждён. Проверь журнал $log"
      exit 1
    fi ;;
esac
