// Command dvk-digest runs from the claude-cowork root. Only collect uses HTTP.
// remind and weekly print a message for the caller, without acknowledging delivery.
package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	out          = "digest/out/"
	catalog      = "knowledge-base/_data/catalog.json"
	feedbackPath = out + "feedback.jsonl"
)

var local = os.DirFS(".")

type article struct {
	ID        *string  `json:"habr_id"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	Hub       string   `json:"hub"`
	Author    string   `json:"author"`
	Tags      []string `json:"tags"`
	Published *string  `json:"published"`
	Snippet   string   `json:"snippet"`
	Summary   string   `json:"summary,omitempty"`
	Score     *float64 `json:"relevance,omitzero"`
	Hits      []string `json:"relevance_hits,omitzero"`
	Topics    []string `json:"gap_topics,omitempty"`
	Terms     []string `json:"gap_terms,omitempty"`
	Tracks    []string `json:"tracks,omitempty"`
}

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (a article) id() string {
	if a.ID == nil {
		return "None"
	}
	return *a.ID
}

type stats struct {
	Raw        int      `json:"fetched_raw"`
	New        int      `json:"candidates_new"`
	Dup        int      `json:"dup_vs_catalog"`
	Stale      int      `json:"stale_filtered"`
	Errors     []string `json:"errors"`
	Recovered  []string `json:"recovered_hubs"`
	Ranked     string   `json:"ranked_by"`
	Gaps       int      `json:"gap_candidates"`
	GapError   string   `json:"gap_error"`
	Tracks     int      `json:"track_candidates"`
	TrackError string   `json:"track_error"`
}

type report struct {
	Date       string    `json:"date"`
	Generated  string    `json:"generated_at"`
	Hubs       []string  `json:"hubs"`
	Hours      int       `json:"since_hours"`
	Stats      stats     `json:"stats"`
	Candidates []article `json:"candidates"`
}

func candidateFile(day string) string { return out + "candidates_" + day + ".json" }
func cardsFile(day string) string     { return out + "cards_" + day + ".json" }
func briefFile(day string) string     { return out + "digest_" + day + ".md" }
func read(f fs.FS, path string, dest any) error {
	data, err := fs.ReadFile(f, path)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func pretty(v any) ([]byte, error) {
	return json.Marshal(v, jsontext.WithIndent("  "), json.Deterministic(true))
}

func save(path string, v any) error {
	data, err := pretty(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".digest-*")
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func exists(f fs.FS, path string) bool {
	info, err := fs.Stat(f, path)
	return err == nil && info.Mode().IsRegular()
}

func clip(s string, n int) string { r := []rune(s); return string(r[:min(n, len(r))]) }
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "dvk-digest collect|remind|weekly|relevance|gaps|feedback|cards|preflight")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(command string, args []string) error {
	switch command {
	case "feedback":
		return feedback(args)
	case "relevance":
		return relevance(args)
	case "gaps":
		return gaps(args)
	}
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	dayKey := "date"
	if command == "preflight" {
		dayKey = "day"
	}
	date := flags.String(dayKey, time.Now().In(time.FixedZone("ЕКБ", 5*3600)).Format(time.DateOnly), "YYYY-MM-DD")
	var self bool
	if command == "collect" || command == "cards" || command == "preflight" {
		flags.BoolVar(&self, "self-test", false, "проверка без сети")
	}
	var hours, limit int
	if command == "collect" {
		flags.IntVar(&hours, "since-hours", 36, "окно свежести")
		flags.IntVar(&limit, "max-per-hub", 40, "лимит статей на хаб")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("лишние аргументы: %v", flags.Args())
	}
	day, err := time.Parse(time.DateOnly, *date)
	if err != nil {
		return err
	}
	if self {
		return selfTest(command)
	}
	var msg string
	switch command {
	case "collect":
		return collect(*date, hours, limit)
	case "cards":
		return buildCards(*date)
	case "preflight":
		return preflight(*date)
	case "remind":
		msg, err = remind(local, *date)
	case "weekly":
		msg, err = weekly(local, day)
	default:
		return fmt.Errorf("неизвестная команда %q", command)
	}
	if msg != "" && err == nil {
		_, err = fmt.Println(msg)
	}
	return err
}
