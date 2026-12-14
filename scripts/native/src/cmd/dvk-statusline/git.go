package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type gitStatus struct {
	at             time.Time
	branch         string
	added, removed int
}

func (s *server) status(cwd string, now time.Time) gitStatus {
	if prev, ok := s.cache[cwd]; ok && now.Sub(prev.at) < 3*time.Second {
		return prev
	}
	read := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, s.git, append([]string{"--no-optional-locks", "-C", cwd}, args...)...)
		cmd.WaitDelay = 250 * time.Millisecond
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(strings.ToValidUTF8(string(out), "�"))
	}
	info := gitStatus{at: now, branch: read("rev-parse", "--abbrev-ref", "HEAD")}
	if info.branch == "HEAD" {
		info.branch = read("rev-parse", "--short", "HEAD")
	}
	if info.branch != "" {
		for line := range strings.SplitSeq(read("diff", "--no-ext-diff", "--no-textconv", "--numstat", "HEAD", "--"), "\n") {
			fields := strings.SplitN(line, "\t", 3)
			if len(fields) != 3 {
				continue
			}
			plus, a := strconv.Atoi(fields[0])
			minus, b := strconv.Atoi(fields[1])
			if a == nil && b == nil && plus >= 0 && minus >= 0 {
				info.added += plus
				info.removed += minus
			}
		}
	}
	if len(s.cache) >= 16 {
		clear(s.cache)
	}
	s.cache[cwd] = info
	return info
}
