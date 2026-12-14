#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export PATH="$root:$PATH" POST_BODY="$root/post-body"
cat > "$root/gh" <<'FAKE'
#!/bin/bash
set -eu
case "$*" in
 'repo view '*) echo fixture/repo ;;
 'pr view --json number '*) echo 1 ;;
 'pr view 42 '*) echo 'Target title' ;;
 'pr view 1 '*) echo 'Fixture title' ;;
 'api repos/fixture/repo/pulls/42'|'api repos/fixture/repo/pulls/1') echo '{"head":{"sha":"abcdef0123456789"},"base":{"ref":"main"},"state":"open","body":""}' ;;
 'api repos/fixture/repo/commits/abcdef0123456789/status '*) echo '[]' ;;
 'api -X POST repos/fixture/repo/issues/42/comments '*) echo target42 >> "$POST_BODY" ;;
 'api -X POST repos/fixture/repo/issues/1/comments '*) printf '%s\n' "$6" >> "$POST_BODY" ;;
 'api repos/fixture/repo/'*) ;;
 *) exit 99 ;;
esac
FAKE
chmod +x "$root/gh"
hook() {
  jq -nc --arg cwd "$root" --arg cmd "$1" --argjson result "$2" \
    '{cwd:$cwd,hook_event_name:"PostToolUse",tool_input:{command:$cmd},tool_response:$result}' |
    bash modules/claude-skills/pr-status/pr-status.sh --hook >/dev/null
}
hook 'git push --dry-run' '{"exit_code":0}'
hook 'git push "-n"' '{"exit_code":0}'
hook 'git push -n' '{"exit_code":0}'
hook 'git push' '{"exit_code":1}'
hook 'git push' '{}'
hook 'echo git push' '{"exit_code":0}'
hook 'gh pr create --dry-run' '{"exit_code":0}'
test ! -e "$POST_BODY"
hook 'git push --no-verify origin PRIVATE_MARKER' '{"exit_code":0}'
grep -q 'хук: git push' "$POST_BODY"
hook 'gh pr create --title PRIVATE_MARKER' '{"stdout":"created","stderr":"","interrupted":false}'
grep -q 'хук: gh pr create' "$POST_BODY"
if grep -q PRIVATE_MARKER "$POST_BODY"; then exit 1; fi
echo 'OK PR hook'
hook 'gh pr merge 42 --squash' '"Process exited with code 0"'
grep -q '^target42$' "$POST_BODY"
