#!/bin/bash
# Check external prerequisites without opening any credentials or starting services.
set -eu
missing=0
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:/run/current-system/sw/bin"
check() {
  local testflag=$1 file=$2
  if test "$testflag" "$file"; then
    printf 'OK %s\n' "$file"
  else
    printf 'MISSING %s\n' "$file"
    missing=$((missing+1))
  fi
}
check -x "$HOME/Applications/kb.app/Contents/MacOS/kbengine"
check -x "$HOME/go/bin/kbengine-mcp"
check -x "$HOME/.pencil/mcp/visual_studio_code/out/mcp-server-darwin-arm64"
check -s "$HOME/.codex/subagents/codex-subagents-mcp/dist/codex-subagents.mcp.js"
check -d "$HOME/.codex/subagents/agents"
check -s "${WHISPER_MODEL:-$HOME/models/whisper/ggml-small.bin}"
check -s "$HOME/claude-cowork/knowledge-base/_data/catalog.json"
check -d "$HOME/claude-cowork/digest/out/logs"
check -d "$HOME/claude-cowork/knowledge-base/_tools/logs"
for cmd in node jq gh git ffmpeg whisper-cli gitleaks dvk-job dvk-send; do
  if command -v "$cmd" >/dev/null; then
    printf 'OK %s\n' "$cmd"
  elif [[ $cmd == gitleaks && -x $HOME/go/bin/gitleaks ]]; then
    echo 'OK ~/go/bin/gitleaks'
  else
    printf 'MISSING %s\n' "$cmd"
    missing=$((missing+1))
  fi
done
printf 'Missing dependencies: %d\n' "$missing"
[[ $missing == 0 ]]
