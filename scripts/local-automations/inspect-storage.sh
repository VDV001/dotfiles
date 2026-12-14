#!/bin/bash
# Без GC и без обращения к службе симуляторов. Данные Docker читаем только в OrbStack.
set -uo pipefail
export LC_ALL=C
df -h /System/Volumes/Data
printf '\nПоколения Nix (ссылки и уникальные цели)\n'
for link in /nix/var/nix/profiles/system-*-link; do
  if [[ -L "$link" ]]; then readlink "$link"; fi
done | awk '{seen[$0]++;n++}END{for(k in seen) t++; print n+0,t+0}'
printf '\nOrbStack, размер на диске\n'
for disk in "$HOME"/Library/Group\ Containers/*dev.orbstack/data/data.img.raw; do
  if [[ -f "$disk" ]]; then du -sh "$disk"; fi
done
sock="$HOME/.orbstack/run/docker.sock"
if [[ ${1:-} == --docker && -S "$sock" ]] && docker --host "unix://$sock" system df; then
  docker --host "unix://$sock" ps -a --format '{{.Status}}' | awk '{s[$1]++}END{for(i in s)print i,s[i]}'
else
  echo "Для проверки запущенного Docker нужен --docker и доступный сокет."
fi
printf '\nСимуляторы по файлам конфигурации. Доступность среды не проверяется.\n'
for file in "$HOME"/Library/Developer/CoreSimulator/Devices/*/device.plist; do
  [[ -f "$file" ]] || continue
  /usr/bin/plutil -extract runtime raw -o - "$file" || echo unknown
done | sort | uniq -c
printf '\nКрупные хранилища, без очистки\n'
for dir in "$HOME"/{.ollama/models,Library/Caches/ms-playwright,Library/Caches/ms-playwright-mcp,.npm/_npx} "$HOME/Library/Application Support/Claude/vm_bundles"; do
  if [[ -d "$dir" ]]; then du -sh "$dir"; fi
done

printf '\nЗапуски штатной очистки Nix\n'
if ! /bin/launchctl print system/org.nixos.nix-gc 2>/dev/null |
    awk '/^[[:space:]]*(runs|last exit code) = / { print; seen=1 } END { exit !seen }'; then
  echo "Статус задания недоступен"
fi

printf '\nПовторяющиеся пакеты npx (МиБ, каталог, спецификация)\n'
for manifest in "$HOME"/.npm/_npx/*/package.json; do
  [[ -f $manifest ]] || continue
  dir=${manifest%/*}
  [[ ! -L $dir ]] || continue
  # Один каталог может содержать набор пакетов. Не приписываем размер каждому.
  item=$(jq -er 'select((.dependencies|type)=="object" and (.dependencies|length)==1)
    | [(.dependencies|keys[0]), ((._npx.packages // [(.dependencies|keys[0])])|join(" "))] | @tsv' "$manifest") || continue
  printf '%s\t%s\n' "$item" "$dir"
done | sort | awk -F '\t' '
  { rows[NR]=$0; freq[$1]++ }
  END { for(i=1;i<=NR;i++) { split(rows[i],r,"\t"); if(freq[r[1]]>1) print rows[i] } }
' | while IFS=$'\t' read -r package spec dir; do
  [[ -n $dir ]] || continue
  du -sk "$dir" | awk -v p="$package" -v s="$spec" -v d="${dir##*/}" '{printf "%s %.1f %s %s\n",p,$1/1024,d,s}'
done

printf '\nКэши браузеров и симуляторов от 10 МиБ (размер в КиБ), без удаления\n'
for dir in "$HOME"/Library/Caches/ms-playwright{,-mcp}/mcp-chrome-*/Default/Service\ Worker/CacheStorage \
           "$HOME"/Library/Developer/CoreSimulator/Devices/*/data/Library/Caches; do
  [[ -d $dir && ! -L $dir ]] || continue
  du -sk "$dir"
done | awk '$1>=10240' | sort -rn
