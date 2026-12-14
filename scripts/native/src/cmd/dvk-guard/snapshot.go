package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type files map[string]string

func hookConfig(name string) bool {
	switch name {
	case "hooks.json", "settings.json", "plugin.json":
		return true
	}
	return false
}

func watched(path string) bool {
	name := filepath.Base(path)
	if hookConfig(name) {
		return true
	}
	ext := filepath.Ext(name)
	if ext == name {
		ext = ""
	}
	switch strings.ToLower(ext) {
	case ".sh", ".py", ".mjs", ".js", ".ts", ".bash", ".zsh", ".rb", ".pl":
		return true
	case "":
		return syscall.Access(path, 1) == nil
	}
	return false
}

func fingerprint(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:8]), nil
}

type scanner struct {
	home  string
	store string
	found files
}

func (s scanner) key(path string) string {
	if name, ok := strings.CutPrefix(path, s.home+string(filepath.Separator)); ok {
		return "~/" + name
	}
	return path
}

func (s scanner) record(path string) error {
	value, err := fingerprint(path)
	if err != nil {
		number, ok := errors.AsType[syscall.Errno](err)
		if !ok {
			return err
		}
		value = fmt.Sprintf("НЕЧИТАЕМ:%d", int(number))
	}
	s.found[s.key(path)] = value
	return nil
}

// ReadDir follows the root itself, preserving its logical name. Nested directory
// symlinks are never traversed, except for direct Nix links in .codex/skills.
func (s scanner) tree(root string, units, nixSkills bool) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(root, name)
		link := e.Type()&os.ModeSymlink != 0
		skip := name == "__pycache__" || strings.HasSuffix(name, ".pyc")
		info, err := os.Stat(path)
		if err != nil {
			if link && (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR)) {
				if !skip {
					s.found[s.key(path)] = "БИТЫЙ-СИМЛИНК"
				}
				continue
			}
			return err
		}
		if info.IsDir() {
			if units && !strings.HasPrefix(name, "__") {
				s.found["ЕДИНИЦА "+s.key(path)] = "установлена"
			}
			if skip {
				continue
			}
			if link {
				if !nixSkills {
					continue
				}
				target, err := filepath.EvalSymlinks(path)
				if err != nil {
					return err
				}
				if !strings.HasPrefix(target, s.store+"/") {
					continue
				}
				if err := s.extra(filepath.Join(path, "SKILL.md")); err != nil {
					return err
				}
			}
			if err := s.tree(path, false, false); err != nil {
				return err
			}
		} else if !skip && info.Mode().IsRegular() && watched(path) {
			if err := s.record(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s scanner) extra(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		return s.record(path)
	}
	return nil
}

func snapshot(home, store string, roots, hooks []string) (files, error) {
	defaults := len(roots) == 0 && len(hooks) == 0
	if len(roots) == 0 {
		roots = []string{filepath.Join(home, ".claude/skills"), filepath.Join(home, ".claude/plugins/cache")}
	}
	if len(hooks) == 0 {
		hooks = []string{filepath.Join(home, ".claude/hooks")}
	}
	skills := filepath.Join(home, ".codex/skills")
	if defaults {
		roots = append(roots, skills, filepath.Join(home, ".agents/skills"), filepath.Join(home, ".codex/plugins/cache"))
		hooks = append(hooks, filepath.Join(home, ".codex/hooks"), filepath.Join(home, "dotfiles/modules/codex-hooks"), filepath.Join(home, "dotfiles/modules/codex-telegram"))
	}
	s := scanner{home: home, store: store, found: files{}}
	for _, root := range roots {
		if err := s.tree(root, true, defaults && root == skills); err != nil {
			return nil, err
		}
	}
	for _, root := range hooks {
		if err := s.tree(root, false, false); err != nil {
			return nil, err
		}
	}
	if defaults {
		for _, name := range []string{".codex/hooks.json", ".codex/AGENTS.md"} {
			if err := s.extra(filepath.Join(home, name)); err != nil {
				return nil, err
			}
		}
	}
	return s.found, nil
}
