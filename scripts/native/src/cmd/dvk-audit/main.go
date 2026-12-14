// Command dvk-audit records only allowlisted tool metadata. It never blocks Codex.
package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

type policy struct {
	Log   string `json:"log"`
	Rules []struct {
		Match   *string `json:"match"`
		Purpose *string `json:"purpose"`
	} `json:"rules"`
	Parameters map[string]string `json:"parameters"`
}

type record struct {
	Time       string                    `json:"time"`
	Tool       string                    `json:"tool"`
	Session    jsontext.Value            `json:"session_id"`
	ID         jsontext.Value            `json:"tool_use_id"`
	Purpose    string                    `json:"purpose"`
	Known      bool                      `json:"known_tool"`
	Parameters map[string]jsontext.Value `json:"parameters"`
	Other      []string                  `json:"other_parameter_names"`
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{1,60}$`)
var invalid = errors.New("invalid policy or event")

func matches(pattern, s string) (bool, error) {
	return regexp.MatchString(`\A(?:`+pattern+`)\z`, s)
}

// Preserve JSON types and the exact digits of integer IDs. Reject floats, null and containers.
func visible(value jsontext.Value, pattern string) (bool, error) {
	var s string
	switch value.Kind() {
	case '"':
		if err := json.Unmarshal(value, &s); err != nil {
			return false, err
		}
	case 't', 'f':
		s = string(value)
	case '0':
		if strings.ContainsAny(string(value), ".eE") {
			return false, nil
		}
		s = string(value)
	default:
		return false, nil
	}
	if utf8.RuneCountInString(s) > 160 {
		return false, nil
	}
	return matches(pattern, s)
}

func appendRecord(path string, row record) error {
	data, err := json.Marshal(row, json.Deterministic(true))
	if err != nil {
		return err
	}
	// Open without following the destination or blocking on a FIFO, then check
	// the actual descriptor before changing permissions or appending anything.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Uid != uint32(os.Getuid()) || stat.Nlink != 1 {
		return errors.New("invalid audit destination")
	}
	if err := f.Chmod(0600); err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	return err
}

func audit(path string, in io.Reader, now time.Time) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var p policy
	var event map[string]jsontext.Value
	if json.Unmarshal(data, &p) != nil || p.Rules == nil || p.Parameters == nil || json.UnmarshalRead(in, &event) != nil || event == nil {
		return invalid
	}
	row := record{
		Time: now.UTC().Format("2006-01-02T15:04:05-07:00"), Session: event["session_id"], ID: event["tool_use_id"],
		Purpose: "Инструмент отсутствует в каталоге dotfiles", Parameters: make(map[string]jsontext.Value),
	}
	if value := event["tool_name"]; value.Kind() == '"' {
		if err := json.Unmarshal(value, &row.Tool); err != nil {
			return err
		}
	}
	for _, rule := range p.Rules {
		if rule.Match == nil {
			return invalid
		}
		ok, err := matches(*rule.Match, row.Tool)
		if err != nil {
			return err
		}
		if ok {
			if rule.Purpose == nil {
				return invalid
			}
			row.Known = true
			row.Purpose = *rule.Purpose
			break
		}
	}
	var args map[string]jsontext.Value
	if value := event["tool_input"]; value.Kind() == '{' {
		if err := json.Unmarshal(value, &args); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		if pattern, found := p.Parameters[name]; found {
			ok, err := visible(args[name], pattern)
			if err != nil {
				return err
			}
			if ok {
				row.Parameters[name] = args[name]
				continue
			}
		}
		if len(row.Other) < 80 && namePattern.MatchString(name) {
			row.Other = append(row.Other, name)
		}
	}
	return appendRecord(p.Log, row)
}

func main() {
	if len(os.Args) < 2 || audit(os.Args[1], os.Stdin, time.Now()) != nil {
		fmt.Fprintln(os.Stderr, "Codex не записал событие в журнал аудита. Проверьте конфигурацию и права.")
	}
}
