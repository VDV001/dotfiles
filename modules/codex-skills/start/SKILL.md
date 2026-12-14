---
name: start
description: Open or resume a Codex work session from the current project's memory and latest handoff. Use when the user invokes $start or /start, or asks to open or resume a project session.
---

# Opening a session

1. Identify the project from the current directory. Use the path from SessionStart if it belongs to the current project. Otherwise, use the nearest Git root or directory with project memory. Respect nested repository boundaries.
2. L1 — follow the project `AGENTS.md` already in context. If the project keeps its working rules in `CLAUDE.md` or another onboarding file, locate and read the relevant sections by heading.
3. L2 — use the latest handoff summary and relevant decisions from SessionStart. If there is no summary, find the latest dated handoff in `.claude/handoffs/` or a newer `outputs/YYYY-MM-DD_<topic>_handoff.md` draft. Both locations require all three handoff sections. Read the next-step and failed-attempt sections (headed `Следующий шаг` and `НЕ сработало` in existing handoffs). Cross-check the topic against `memory/chronicles.md` and the project's `memory/MEMORY.md` when present. Consult available Codex memory if it adds relevant context, searching by project and topic. Read the original handoff sections when the summary is truncated, ambiguous, or missing details needed to do or verify the work.
4. Verify facts that may have changed with commands that produce short output. Reply in Russian with the project, what remains, and the immediate next action. If the user also asked you to act, continue with the work.

If a memory source is missing, identify the missing layer and use the working tree. A fresh session can start from memory without a prompt from the previous session.
