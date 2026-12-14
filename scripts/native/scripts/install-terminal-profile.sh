#!/bin/bash
set -euo pipefail
umask 077
profile=$1
prefs=$2
plist=/usr/bin/plutil
name=$("$plist" -extract name raw -o - "$profile")
[[ $name == "DVK Dark" && ! -L $prefs ]]
key="Window Settings.$name"
tmp=$(mktemp -d "$(dirname "$prefs")/.dvk-terminal.XXXXXXXX")
trap 'rm -f "$tmp/original" "$tmp/edit" "$tmp/profile" "$tmp/current"; rmdir "$tmp"' EXIT
edit=$tmp/edit
if [[ -e $prefs ]]; then
  cp -p "$prefs" "$tmp/original"
  cp -p "$tmp/original" "$edit"
else
  "$plist" -create binary1 "$edit"
fi
"$plist" -convert xml1 -o "$tmp/profile" "$profile"
if "$plist" -extract "$key" xml1 -o "$tmp/current" "$edit" 2>/dev/null; then
  if cmp -s "$tmp/current" "$tmp/profile"; then exit 0; fi
  op=-replace
else
  if ! "$plist" -extract 'Window Settings' xml1 -o - "$edit" >/dev/null 2>&1; then
    "$plist" -insert 'Window Settings' -dictionary "$edit"
  fi
  for field in 'Default Window Settings' 'Startup Window Settings'; do
    "$plist" -replace "$field" -string "$name" "$edit"
  done
  op=-insert
fi
"$plist" "$op" "$key" -xml "$(cat "$tmp/profile")" "$edit"
"$plist" -convert binary1 "$edit"
"$plist" -extract "$key" xml1 -o "$tmp/current" "$edit"
cmp -s "$tmp/current" "$tmp/profile"
if [[ -e $tmp/original ]]; then cmp -s "$prefs" "$tmp/original"; else [[ ! -e $prefs ]]; fi
mv "$edit" "$prefs"
