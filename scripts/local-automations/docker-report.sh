#!/bin/bash
# Локальный отчёт. Не читает содержимое томов или окружение контейнеров.
set -euo pipefail
export LC_ALL=C
umask 077
dest="${1:-$HOME/claude-cowork/outputs/2026-12-14-automation-audit/round2}"
mkdir -p "$dest"
dc=(docker --host "unix://$HOME/.orbstack/run/docker.sock")
metrics=$("${dc[@]}" system df -v)
labels=$("${dc[@]}" volume ls --format '{{.Name}}|{{.Driver}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.volume"}}')
printf '%s\n' "$labels" > "$dest/volume-labels.txt"
printf '%s\n' "$metrics" | awk '
  /^Local Volumes space usage:/ {volumes=1;next}
  volumes && /^VOLUME NAME/ {rows=1;next}
  rows && /^$/ {exit}
  rows && $2 ~ /^[0-9]+$/ {print $1 "|" $2 "|" $3}
' > "$dest/volume-sizes.txt"
awk -F'|' '
  NR==FNR {project[$1]=$3; role[$1]=$4;driver[$1]=$2;next}
  function bytes(s,u,n) {
    u=s;gsub(/[0-9.]/,"",u);n=s+0;
    if (u=="GB")return n*1e9;if(u=="MB")return n*1e6;if(u=="kB"||u=="KB")return n*1e3;
    if (u=="TB")return n*1e12;if(u=="B")return n; return -1
  }
  {
    b=bytes($3)
    if (b<0 || !($1 in project)){bad++;next}
    printf "%.0f\t%s\t%s\t%s\t%s\t%s\t%s\n",b,$2,$3,project[$1],role[$1],driver[$1],$1
  }
  END {if(bad){print "Неполная сводка, неизвестные строки: " bad > "/dev/stderr";exit 1}}
' "$dest/volume-labels.txt" "$dest/volume-sizes.txt" | sort -nr > "$dest/volumes.tsv"
n=$(awk 'NF{n++}END{print n+0}' "$dest/volume-labels.txt")
m=$(wc -l < "$dest/volumes.tsv" | tr -d ' ')
if [[ "$n" != "$m" || "$m" = 0 ]]; then
  echo "Сверьте формат docker system df -v. Томов в списке $n, распознано $m." >&2
  exit 1
fi
"${dc[@]}" ps -a --format '{{.Names}}|{{.Image}}|{{.Status}}|{{.Mounts}}' > "$dest/container-mounts.txt"
"${dc[@]}" image ls --no-trunc --format '{{.ID}}|{{.Repository}}|{{.Tag}}|{{.Size}}' > "$dest/images.txt"
awk -F '\t' '{p=($4==""?"без проекта Compose":$4);sizes[p]+=$1;count[p]++;if($2==0)free[p]+=$1}END{for(p in count) printf "%.3f ГБ всего, %.3f ГБ без ссылок, %d томов · %s\n",sizes[p]/1e9,free[p]/1e9,count[p],p}' "$dest/volumes.tsv" |sort -nr
echo "Томов проверено $m. Подробности в $dest. Нулевое число ссылок не означает, что данные можно удалить."
