#!/usr/bin/env bash
# Транскрипция голосового Telegram (.oga/opus) → текст. Офлайн, whisper.cpp.
# Использование: transcribe.sh <путь к .oga> [язык, по умолчанию ru]
#
# ⚠️ Почему бинарь ищется, а не зовётся по имени (11.09.2026): whisper-cli лежит
# в /opt/homebrew/bin, которого нет в PATH у процессов, поднятых не из
# интерактивного shell. Прежняя редакция звала его коротким именем И глушила
# stderr через 2>/dev/null — наружу выходила ПУСТАЯ строка, неотличимая от
# «в записи тишина». Проверка, которая не смогла выполниться, обязана падать
# вслух, а не возвращать пустой успех.
set -euo pipefail
IN="${1:?нужен путь к аудиофайлу}"
LANG="${2:-ru}"
MODEL="${WHISPER_MODEL:-$HOME/models/whisper/ggml-small.bin}"

find_bin() {
  local name="$1"; shift
  local p
  p="$(command -v "$name" 2>/dev/null)" && { printf '%s' "$p"; return 0; }
  for p in "$@"; do [ -x "$p" ] && { printf '%s' "$p"; return 0; }; done
  echo "transcribe: не найден $name (ни в PATH, ни в $*)" >&2
  return 1
}

FFMPEG="$(find_bin ffmpeg /opt/homebrew/bin/ffmpeg /usr/local/bin/ffmpeg /run/current-system/sw/bin/ffmpeg)"
WHISPER="$(find_bin whisper-cli /opt/homebrew/bin/whisper-cli /usr/local/bin/whisper-cli)"
[ -f "$MODEL" ] || { echo "transcribe: нет модели $MODEL" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -f "$work/audio.wav" "$work/log"; rmdir "$work"' EXIT
"$FFMPEG" -nostdin -loglevel error -y -i "$IN" -ar 16000 -ac 1 -c:a pcm_s16le "$work/audio.wav"
args=(-m "$MODEL" -l "$LANG" -nt -f "$work/audio.wav")
if text=$("$WHISPER" "${args[@]}" 2>"$work/log"); then
  printf '%s\n' "$text"
elif grep -q 'Metal buffer' "$work/log"; then
  echo 'Whisper перешёл на CPU' >&2
  "$WHISPER" -ng "${args[@]}"
else
  cat "$work/log" >&2
  exit 1
fi
