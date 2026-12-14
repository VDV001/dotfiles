#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp"/{.claude/handoffs,outputs,memory}
run() { bash build-session-start.sh "$tmp" >/dev/null; }
out=$tmp/SESSION_START.md
run
grep -q 'Нет записей' "$out"
echo first >"$tmp/.claude/handoffs/z.md"
echo second >"$tmp/.claude/handoffs/a.md"
touch -t 202001010000 "$tmp/.claude/handoffs/z.md"
touch -t 202101010000 "$tmp/.claude/handoffs/a.md"
echo ignore >"$tmp/.claude/handoffs/TEMPLATE.md"
for i in {1..7}; do touch -t "20220201000$i" "$tmp/outputs/${i} handoff.md"; done
seq 12 > "$tmp/memory/chronicles.md"
run
grep -q '^second$' "$out"
grep -q '7 более свежих' "$out"
[[ $(grep -c '^> - ' "$out") == 5 ]]
[[ $(tail -10 "$out") == "$(seq 3 12)" ]]
touch "$tmp/.claude/handoffs/a.md"
run
! grep -q 'более свежих' "$out" || exit 1
printf '%s\n' '{"result":"intro --- https://x.ru ---  Тест 😃 --- http://a.ru ---ABCD "}' >"$tmp/test.json"
bash split-digest.sh --arts 3 "$tmp/test.json" >"$tmp/result"
printf '========== https://x.ru LEN 6\nТес\n\n========== http://a.ru LEN 4\nABC\n\n' | cmp - "$tmp/result"
bash split-digest.sh "$tmp/test.json" | grep 'TAIL' >/dev/null
if bash split-digest.sh --arts bad "$tmp/test.json" 2>/dev/null; then exit 1; fi
echo "OK session and digest tools"
