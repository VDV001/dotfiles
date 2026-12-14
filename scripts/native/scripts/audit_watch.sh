#!/bin/bash
# Семь независимых проверок. WATCH_DRY=1 выводит результат без отправки и записи состояния.
set -uo pipefail
watch_failed=0
ROOT="$HOME/claude-cowork"
export PATH="${DVK_BIN:+$DVK_BIN:}${PATH:-/usr/bin:/bin}:$HOME/Applications/kb.app/Contents/MacOS:$HOME/go/bin:$HOME/.local/bin:/etc/profiles/per-user/$(id -un)/bin:/opt/homebrew/bin:/usr/bin:/bin"
cd "$ROOT" || exit 1
command -v dvk-watch >/dev/null || { echo "FAIL: dvk-watch не найден" >&2; exit 1; }
CATALOG="$ROOT/knowledge-base/_data/catalog.json"
STATE="$ROOT/digest/out/.audit_seen.txt"
RUNSTATE="$ROOT/digest/out/.runs_seen.txt"
HUBSTATE="$ROOT/digest/out/.hubs_seen.txt"
LOGSTATE="$ROOT/digest/out/.logfail_seen.txt"
CARDSTATE="$ROOT/digest/out/.cards_gap_seen.txt"
FOOTERSTATE="$ROOT/digest/out/.footer_seen.txt"
REGEXSTATE="$ROOT/digest/out/.cyrregex_seen.txt"
DATE="$(TZ=Asia/Yekaterinburg date +%F)"
if [ "${WATCH_DRY:-0}" = "1" ]; then
  exec 3>&1
else
  mkdir -p digest/out/logs || exit 1
  exec 3>>"digest/out/logs/audit_$DATE.log" || exit 1
  # ponytail: после аварии блокировка живёт до часа. При долгих прогонах добавить проверку PID.
  LOCKDIR="$ROOT/digest/out/.audit_watch.lock"
  if ! mkdir "$LOCKDIR" 2>/dev/null; then
    if [ -n "$(find "$LOCKDIR" -maxdepth 0 -mmin +60 2>/dev/null)" ]; then
      rmdir "$LOCKDIR" 2>/dev/null && mkdir "$LOCKDIR" 2>/dev/null || exit 0
      echo "$(date) audit watch: замок был протухшим (старше часа), забрал"
    else
      echo "$(date) audit watch: уже выполняется, второй запуск пропущен"
      exit 0
    fi
  fi
  trap 'rmdir "$LOCKDIR" 2>/dev/null' EXIT
fi

notify() {
  if [ "${WATCH_DRY:-0}" = "1" ]; then
    printf 'СУХОЙ ПРОГОН — сообщение НЕ отправлено:\n%s\n' "$1"
    return 0
  fi
  dvk-send --text "$1"
}
commit_state() {
  if [ "${WATCH_DRY:-0}" = "1" ]; then
    echo "СУХОЙ ПРОГОН — состояние НЕ зафиксировано: $1"
    return 0
  fi
  dvk-watch state --state "$1" --commit
}

# Код 1 у этих двух проверок означает находки. Сбой проверки нельзя принять за пустой список.
report() {
  dvk-watch "$@" || [ "$?" = 1 ]
}

# Каждый блок в своей подоболочке, чтобы ошибка доставки не остановила другие проверки.
(
  echo "===== $(date) audit watch $DATE ====="

  if ! command -v kbengine >/dev/null 2>&1; then
    echo "kbengine не найден в PATH — тишина сегодня НЕ означает «чисто»"
    exit 0
  fi

  out="$(kbengine audit --catalog "$CATALOG" 2>&1)" || { echo "FAIL: kbengine audit"; exit 1; }
  now="$(printf '%s\n' "$out" | grep -oE '^\[[a-z-]+\] id=[0-9]+' | sort -u)"

  verdicts="$(printf '%s\n' "$now" | dvk-watch state --state "$STATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }

  fresh="$(printf '%s\n' "$verdicts" | sed -n 's/^NEW	//p')"
  stale="$(printf '%s\n' "$verdicts" | grep '^STALE' || true)"

  if [ -z "$fresh" ] && [ -z "$stale" ]; then
    echo "новых находок нет, залежавшихся нет — молчу"
    exit 0
  fi

  describe() {
    id="${1##*id=}"
    line="$(printf '%s\n' "$out" | grep -F "id=$id " | head -1)"
    title="$(printf '%s' "$line" | sed -n 's/.*title="\(.*\)"/\1/p' | cut -c1-60)"
    reasons="$(printf '%s' "$line" | sed -n 's/.*reasons=\(\[[^]]*\]\).*/\1/p')"
    printf '  · #%s %s %s' "$id" "$reasons" "$title"
  }

  msg=""
  count=0
  if [ -n "$fresh" ]; then
    count="$(printf '%s\n' "$fresh" | grep -c . || true)"
    detail="$(printf '%s\n' "$fresh" | while read -r key; do
      [ -z "$key" ] && continue
      describe "$key"; echo
    done)"
    msg="🔍 Аудит каталога: ${count} новых находок

${detail}"
  fi

  if [ -n "$stale" ]; then
    n_stale="$(printf '%s\n' "$stale" | grep -c . || true)"
    stale_detail="$(printf '%s\n' "$stale" | while IFS="$(printf '\t')" read -r _ key age; do
      [ -z "$key" ] && continue
      describe "$key"
      if [ "$age" = "unknown" ]; then
        echo " — лежит с прежнего формата, возраст неизвестен"
      else
        echo " — лежит $age дн."
      fi
    done)"
    [ -n "$msg" ] && msg="$msg

"
    msg="${msg}⏳ Лежат непрочитанными: ${n_stale}

${stale_detail}"
  fi

  notify "${msg}

Разобрать: kbengine audit --catalog knowledge-base/_data/catalog.json
О находке напоминаю раз в 14 дней, пока она жива."
  if [ $? -eq 0 ]; then
    commit_state "$STATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено: $count новых, $(printf '%s\n' "$stale" | grep -c . || true) залежавшихся"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
) >&3 2>&1 || watch_failed=1

(
  echo "----- прогоны $DATE -----"

  if ! command -v kbengine >/dev/null 2>&1; then
    echo "kbengine не найден — тишина о прогонах НЕ означает «чисто»"
    exit 0
  fi

  runs_out="$(kbengine runs --check 2>&1)"
  runs_code=$?

  if printf '%s' "$runs_out" | grep -q 'not defined'; then
    echo "установленный kbengine не знает --check — нужен kbup; тишина НЕ означает «чисто»"
    exit 0
  fi

  if [ "$runs_code" -eq 0 ]; then
    echo "инварианты журнала не нарушены — молчу"
    if [ "${WATCH_DRY:-0}" != 1 ]; then : > "$RUNSTATE" || exit 1; fi
    exit 0
  fi

  now_runs="$(printf '%s\n' "$runs_out" | sed -n 's/^  \[\([^]]*\)\] \([^ ,:]*\).*/\1|\2/p' | grep -v '^$' | sort -u)"

  verdicts_runs="$(printf '%s\n' "$now_runs" | dvk-watch state --state "$RUNSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }

  fresh_runs="$(printf '%s\n' "$verdicts_runs" | sed -n 's/^NEW	//p')"
  stale_runs="$(printf '%s\n' "$verdicts_runs" | grep '^STALE' || true)"

  if [ -z "$fresh_runs" ] && [ -z "$stale_runs" ]; then
    echo "новых находок по прогонам нет, залежавшихся нет — молчу"
    exit 0
  fi

  runs_line() {
    subj="${1%%|*}"
    word="${1#*|}"
    printf '%s\n' "$runs_out" | grep -F "[$subj]" | grep -F "$word" | head -1 | sed 's/^  /  · /'
  }

  msg_runs=""
  n=0
  if [ -n "$fresh_runs" ]; then
    n="$(printf '%s\n' "$fresh_runs" | grep -c . || true)"
    lines="$(printf '%s\n' "$fresh_runs" | while read -r key; do
      [ -z "$key" ] && continue
      runs_line "$key"
    done)"
    msg_runs="⏱ Журнал прогонов: ${n} новых находок

${lines}"
  fi

  if [ -n "$stale_runs" ]; then
    n_stale_runs="$(printf '%s\n' "$stale_runs" | grep -c . || true)"
    stale_lines="$(printf '%s\n' "$stale_runs" | while IFS="$(printf '\t')" read -r _ key age; do
      [ -z "$key" ] && continue
      line="$(runs_line "$key")"
      if [ "$age" = "unknown" ]; then
        printf '%s — с прежнего формата, возраст неизвестен\n' "$line"
      else
        printf '%s — лежит %s дн.\n' "$line" "$age"
      fi
    done | head -10)"
    if [ "$n_stale_runs" -gt 10 ]; then
      stale_lines="$stale_lines
  … и ещё $((n_stale_runs - 10)) — полностью: kbengine runs --check"
    fi
    [ -n "$msg_runs" ] && msg_runs="$msg_runs

"
    msg_runs="${msg_runs}⏳ Прогоны, лежащие непрочитанными: ${n_stale_runs}

${stale_lines}"
  fi

  notify "${msg_runs}

Полностью: kbengine runs --check
О находке напоминаю раз в 14 дней, пока она жива."
  if [ $? -eq 0 ]; then
    commit_state "$RUNSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по прогонам: $n новых, $(printf '%s\n' "$stale_runs" | grep -c . || true) залежавшихся"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1

(
  echo "----- источники $DATE -----"

  now_hubs="$(dvk-watch hubs --out "$ROOT/digest/out" | sort -u)" || { echo "FAIL: источники не проверены"; exit 1; }

  if [ -z "$now_hubs" ]; then
    echo "систематически падающих хабов нет — молчу"
    if [ "${WATCH_DRY:-0}" != 1 ]; then : > "$HUBSTATE" || exit 1; fi
    exit 0
  fi

  keys="$(printf '%s\n' "$now_hubs" | cut -d'|' -f1 | sort -u)"

  verdicts_hubs="$(printf '%s\n' "$keys" | dvk-watch state --state "$HUBSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }
  fresh_hubs="$(printf '%s\n' "$verdicts_hubs" | sed -n 's/^NEW	//p')"
  stale_hubs="$(printf '%s\n' "$verdicts_hubs" | grep '^STALE' || true)"

  if [ -z "$fresh_hubs" ] && [ -z "$stale_hubs" ]; then
    echo "новых находок по источникам нет, залежавшихся нет — молчу"
    exit 0
  fi

  line_for() { printf '%s\n' "$now_hubs" | grep -F "$1|" | head -1 | tr '|' ' '; }

  msg_hubs="📡 Источники дайджеста падают систематически"
  if [ -n "$fresh_hubs" ]; then
    lines="$(printf '%s\n' "$fresh_hubs" | while read -r k; do
      [ -z "$k" ] && continue
      printf '  %s прогонов\n' "$(line_for "$k")"
    done)"
    msg_hubs="$msg_hubs

Новые:
$lines"
  fi
  if [ -n "$stale_hubs" ]; then
    lines="$(printf '%s\n' "$stale_hubs" | while IFS="$(printf '\t')" read -r _ k age; do
      [ -z "$k" ] && continue
      if [ "$age" = "unknown" ]; then
        printf '  %s прогонов — возраст находки неизвестен\n' "$(line_for "$k")"
      else
        printf '  %s прогонов — держится %s дн.\n' "$(line_for "$k")" "$age"
      fi
    done)"
    msg_hubs="$msg_hubs

Держатся:
$lines"
  fi

  notify "${msg_hubs}

Три попытки в сборе уже есть — значит это не сеть, а хаб.
Проверить руками: dvk-watch hubs
О находке напоминаю раз в 14 дней, пока она жива."
  if [ $? -eq 0 ]; then
    commit_state "$HUBSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по источникам"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1
(
  echo "----- журналы заданий $DATE -----"
  now_logs="$(dvk-watch logs)" || {
    echo "FAIL: журналы заданий не проверены"; exit 1; }

  keys="$(printf '%s\n' "$now_logs" | sed '/^$/d' | cut -d'|' -f1-2 | sort -u)"
  if [ -z "$keys" ]; then
    echo "все задания в пределах порога — молчу"
    exit 0
  fi

  verdicts_logs="$(printf '%s\n' "$keys" | dvk-watch state --state "$LOGSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }
  fresh_logs="$(printf '%s\n' "$verdicts_logs" | sed -n 's/^NEW	//p')"
  stale_logs="$(printf '%s\n' "$verdicts_logs" | sed -n 's/^STALE	//p')"

  if [ -z "$fresh_logs" ] && [ -z "$stale_logs" ]; then
    echo "новых падающих заданий нет — молчу"
    exit 0
  fi

  line_for_log() { printf '%s\n' "$now_logs" | grep -F "$1|" | head -1; }

  msg_logs="🧰 Задания падают"
  if [ -n "$fresh_logs" ]; then
    lines="$(printf '%s\n' "$fresh_logs" | sed '/^$/d' | head -10 | while read -r k; do
      printf '  %s\n' "$(line_for_log "$k" | cut -d'|' -f2-)"
    done)"
    total="$(printf '%s\n' "$fresh_logs" | sed '/^$/d' | wc -l | tr -d ' ')"
    msg_logs="$msg_logs

Новое ($total):
$lines"
    [ "$total" -gt 10 ] && msg_logs="$msg_logs
  … и ещё $((total-10))"
  fi
  if [ -n "$stale_logs" ]; then
    total_stale="$(printf '%s\n' "$stale_logs" | sed '/^$/d' | wc -l | tr -d ' ')"
    msg_logs="$msg_logs

Залежалось ($total_stale) — падает дольше двух недель."
  fi

  notify "${msg_logs}

Порог — четверть отказов за последние 14 прогонов, и это СУЖДЕНИЕ, а не замер.
Проверить руками: dvk-watch logs"
  if [ $? -eq 0 ]; then
    commit_state "$LOGSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по журналам заданий"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1

(
  echo "----- карточки против каталога $DATE -----"

  gaps="$(dvk-watch cards --out "$ROOT/digest/out" \
            --catalog "$ROOT/knowledge-base/_data/catalog.json" \
            --today "$DATE" | sed -n 's/^CARDS://p')" || { echo "FAIL: карточки не проверены"; exit 1; }

  if [ -z "$gaps" ]; then
    echo "все отправленные карточки доехали до каталога — молчу"
    exit 0
  fi

  keys="$(printf '%s\n' "$gaps" | cut -d'|' -f1 | sort -u)"

  verdicts_cards="$(printf '%s\n' "$keys" | dvk-watch state --state "$CARDSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }
  fresh_cards="$(printf '%s\n' "$verdicts_cards" | sed -n 's/^NEW	//p')"

  if [ -z "$fresh_cards" ]; then
    echo "новых расхождений карточек с каталогом нет — молчу"
    exit 0
  fi

  total_fresh="$(printf '%s\n' "$fresh_cards" | sed '/^$/d' | wc -l | tr -d ' ')"
  lines_cards="$(printf '%s\n' "$fresh_cards" | head -5 | while read -r k; do
    [ -z "$k" ] && continue
    printf '  %s\n' "$(printf '%s\n' "$gaps" | grep "^$k|" | head -1 | cut -d'|' -f2-)"
  done)"

  msg_cards="📥 Карточки ушли в Telegram, а записей в каталоге нет

$lines_cards"
  [ "$total_fresh" -gt 5 ] && msg_cards="$msg_cards
  … и ещё $((total_fresh-5)) дней"

  notify "${msg_cards}

Сверка идёт по номеру статьи, а не по дате — разбор на следующий день законен.
НЕ проверяется: дошло ли сообщение в Telegram и совпадает ли вердикт записи с карточкой.
Посмотреть целиком: dvk-watch cards --today \$(date +%F)"
  if [ $? -eq 0 ]; then
    commit_state "$CARDSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по расхождению карточек с каталогом"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1

(
  echo "----- числа в подвале шпаргалок $DATE -----"

  drift="$(report footer --check | sed -n 's/^  \[/[/p')" || { echo "FAIL: подвал не проверен"; exit 1; }

  if [ -z "$drift" ]; then
    echo "числа в подвалах сходятся с разметкой и каталогом — молчу"
    exit 0
  fi

  verdicts_footer="$(printf '%s\n' "$drift" | dvk-watch state --state "$FOOTERSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }
  fresh_footer="$(printf '%s\n' "$verdicts_footer" | sed -n 's/^NEW	//p')"

  if [ -z "$fresh_footer" ]; then
    echo "новых расхождений в подвалах нет — молчу"
    exit 0
  fi

  msg_footer="📄 Шпаргалка описывает себя неверно

$(printf '%s\n' "$fresh_footer" | head -5 | sed 's/^/  /')"

  notify "${msg_footer}

Числа считаются ИЗ разметки и каталога, а не хранятся прописью.
Починить: dvk-watch footer --fix
НЕ проверяется: версия самого движка в подвале, дата правки и смысл текста вокруг чисел."
  if [ $? -eq 0 ]; then
    commit_state "$FOOTERSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по числам в подвале"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1

(
  echo "----- кириллические ловушки в регулярках $DATE -----"

  result="$(report regex)" || { echo "FAIL: регулярные выражения не проверены"; exit 1; }
  traps="$(printf '%s\n' "$result" | grep -E '^(JS-ЛОВУШКА|ASCII-РЕЖИМ)\|' || true)"

  if [ -z "$traps" ]; then
    echo "слепых регулярок нет — молчу"
    exit 0
  fi

  verdicts_regex="$(printf '%s\n' "$traps" | dvk-watch state --state "$REGEXSTATE" --today "$DATE")" || { echo "FAIL: не удалось подготовить состояние"; exit 1; }
  fresh_regex="$(printf '%s\n' "$verdicts_regex" | sed -n 's/^NEW	//p')"

  if [ -z "$fresh_regex" ]; then
    echo "новых ловушек нет — молчу"
    exit 0
  fi

  msg_regex="🔤 Регулярка ослепла на кириллице

$(printf '%s\n' "$fresh_regex" | head -5 | sed 's/^/  /')"

  notify "${msg_regex}

В JavaScript \\w это [A-Za-z0-9_] — кириллицы там нет и флага для этого нет.
Чинить классом: [а-яё] вместо \\w, \\p{L} с флагом u вместо \\b.
Проверять на словах С ОКОНЧАНИЯМИ, а не на корне: корень совпадает всегда.
НЕ проверяется: смысл регулярки, сборка шаблона в рантайме, shell-утилиты."
  if [ $? -eq 0 ]; then
    commit_state "$REGEXSTATE" || { echo "FAIL: ошибка сохранения состояния"; exit 1; }
    echo "отправлено по кириллическим ловушкам"
  else
    echo "доставка не удалась — состояние НЕ зафиксировано, находка останется новой"
    exit 1
  fi
  echo "===== done $(date) ====="
) >&3 2>&1 || watch_failed=1

exit "$watch_failed"
