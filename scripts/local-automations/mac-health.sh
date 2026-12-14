#!/bin/bash
# Локальный снимок без аргументов команд, содержимого томов и сетевых запросов.
set -euo pipefail
umask 077
state="$HOME/.local/state/dvk"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
date
df -k /System/Volumes/Data | awk 'NR==2 {printf "Free %.2f GiB\n",$4/1048576}'
memory_pressure -Q
pmset -g batt
pmset -g assertions | awk '/^Assertion status/{show=1} /^Listed by owning/{show=0} show'
vm_stat | grep -E 'Swapins|Swapouts|Pageouts|Pages occupied by compressor'
if /bin/ps -A -o pcpu=,rss=,comm= > "$work/ps"; then
  for i in 1 2 3; do
    sleep 5
    /bin/ps -A -o pcpu=,rss=,comm= >> "$work/ps"
  done
  awk 'NF>=3 {
    cpu=$1; ram=$2; $1=$2=""; sub(/^ +/,""); sub(/^.*\//,"")
    load[$0]+=cpu; mem[$0]+=ram
  } END {for (name in load) printf "%.2f %.1f %s\n",load[name]/4,mem[name]/4096,name}' "$work/ps" > "$work/summary"
  echo "CPU %, RSS MiB, process (mean over four samples, grouped by executable)"
  sort -nr "$work/summary" | sed -n '1,12p'
  echo "Largest RSS groups"
  sort -k2nr "$work/summary" | sed -n '1,12p'
else
  echo "Process statistics unavailable in this environment" >&2
fi
sock="$HOME/.orbstack/run/docker.sock"
if [[ -S $sock ]]; then
  mkdir -p "$state"
  docker --host "unix://$sock" volume ls --filter dangling=true --format '{{.Name}}' > "$work/volumes"
  count=$(awk '/^[a-f0-9]+$/ && length==64 {n++} END {print n+0}' "$work/volumes")
  printf '%s\t%s\n' "$(date +%FT%T)" "$count" >> "$state/orbstack-volumes.tsv"
  echo "Unreferenced anonymous-looking volumes, last five samples"
  tail -5 "$state/orbstack-volumes.tsv"
  if ((count >= 50)); then
    echo "Проверьте источник накопления томов через docker-report.sh до следующего CI." >&2
  fi
else
  echo "OrbStack offline, volume count unknown"
fi
