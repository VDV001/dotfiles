package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const remindDays = 14
const unknown = "unknown"

type dates struct{ first, last string }

func readState(path string) (map[string]dates, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	seen := map[string]dates{}
	for raw := range strings.SplitSeq(string(data), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		key, rest, _ := strings.Cut(raw, "\t")
		first, rest, _ := strings.Cut(rest, "\t")
		last, _, _ := strings.Cut(rest, "\t")
		seen[strings.TrimSpace(key)] = dates{cmp.Or(strings.TrimSpace(first), unknown), strings.TrimSpace(last)}
	}
	return seen, nil
}

// Legacy one-column rows have no known age. Keep that distinction across reminders.
func (d dates) reminder(now time.Time) (string, error) {
	elapsed := func(iso string) (int, error) {
		date, err := time.Parse(time.DateOnly, iso)
		return int(now.Sub(date) / (24 * time.Hour)), err
	}
	age := unknown
	if d.first != unknown {
		n, err := elapsed(d.first)
		if err != nil || n < remindDays {
			return "", err
		}
		age = strconv.Itoa(n)
	}
	if d.last != "" {
		n, err := elapsed(d.last)
		if err != nil || n < remindDays {
			return "", err
		}
	}
	return age, nil
}

func state(path, today string, commit, dry bool, in io.Reader, out io.Writer) error {
	if path == "" {
		return errors.New("нужен --state")
	}
	pending := path + ".pending"
	if commit {
		if dry {
			return nil
		}
		return os.Rename(pending, path)
	}
	now, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return err
	}
	prev, err := readState(path)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	var keys []string
	for raw := range strings.SplitSeq(string(data), "\n") {
		if k := strings.TrimSpace(raw); k != "" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	next := make(map[string]dates)
	var fresh, stale strings.Builder
	for _, key := range keys {
		d, ok := prev[key]
		if !ok {
			d = dates{today, today}
			fmt.Fprintf(&fresh, "NEW\t%s\n", key)
		} else {
			age, err := d.reminder(now)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if age != "" {
				d.last = today
				fmt.Fprintf(&stale, "STALE\t%s\t%s\n", key, age)
			}
		}
		next[key] = d
	}
	if !dry {
		var buf []byte
		for _, key := range slices.Sorted(maps.Keys(next)) {
			d := next[key]
			buf = fmt.Appendf(buf, "%s\t%s\t%s\n", key, d.first, d.last)
		}
		if err := os.WriteFile(pending, buf, 0600); err != nil {
			return err
		}
	}
	_, err = fmt.Fprint(out, fresh.String(), stale.String())
	return err
}
