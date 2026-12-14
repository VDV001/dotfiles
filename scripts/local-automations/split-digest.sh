#!/bin/bash
# split-digest.sh [--arts N] file.json [file.json ...]
set -euo pipefail
mode=digest
limit=4500
if [[ ${1:-} == --arts ]]; then
  [[ ${2:-} =~ ^(0|[1-9][0-9]{0,7})$ ]] || exit 64
  mode=arts
  limit=$2
  shift 2
fi
(( $# > 0 )) || exit 64
jq -r --arg mode "$mode" --argjson limit "$limit" '
  .result | if type!="string" then error("нет строки result") else . end |
  [splits("--- (?=https?://\\S+ ---)")] | .[1:][] |
  capture("^(?<url>https?://\\S+) ---(?<body>.*)$";"m") |
  (.body | gsub("^\\s+|\\s+$";"")) as $b |
  (if $mode=="arts" then "==========" else "=====" end) +
  " " + .url + " LEN " + ($b|length|tostring) + "\n" + $b[0:$limit] +
  (if $mode=="arts" then "\n" else "\n\n[...TAIL...]\n"+$b[-1200:]+"\n\n\n" end)
' -- "$@"
