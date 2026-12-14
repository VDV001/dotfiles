package main

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

type entry struct {
	URL    string   `json:"url"`
	Title  string   `json:"title"`
	Tags   []string `json:"tags"`
	Status string   `json:"status"`
}

type label struct {
	ID      any      `json:"habr_id"`
	Verdict string   `json:"verdict"`
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	At      string   `json:"at"`
	Tags    []string `json:"tags,omitempty"`
}

func entries(f fs.FS) ([]entry, error) {
	data, err := fs.ReadFile(f, catalog)
	if err != nil {
		return nil, err
	}
	var rows []entry
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
		err = json.Unmarshal(data, &rows)
		return rows, err
	}
	var doc struct {
		Entries []entry `json:"entries"`
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Entries != nil {
		return doc.Entries, nil
	}
	var byKey map[string]entry
	err = json.Unmarshal(data, &byKey)
	return slices.Collect(maps.Values(byKey)), err
}

func labels(f fs.FS) ([]label, error) {
	data, err := fs.ReadFile(f, feedbackPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []label
	for line := range bytes.Lines(data) {
		var r label
		if json.Unmarshal(line, &r) == nil {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

func feedback(args []string) error {
	if len(args) < 3 || !slices.Contains([]string{"keep", "skip"}, args[0]) {
		return errors.New("feedback keep|skip ID TITLE [SUMMARY]")
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	rows, err := labels(local)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if fmt.Sprint(r.ID) == args[1] && r.Verdict == args[0] {
			fmt.Printf("уже записано: %s #%s\n", args[0], args[1])
			return nil
		}
	}
	r := label{ID: args[1], Verdict: args[0], Title: args[2], At: time.Now().Format(iso)}
	if len(args) > 3 {
		r.Summary = args[3]
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(feedbackPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	fmt.Printf("записано: %s #%s\n", args[0], args[1])
	return nil
}

type set map[string]bool

func words(s string) set {
	m := set{}
	for w := range strings.FieldsSeq(s) {
		m[w] = true
	}
	return m
}

var stop = words("есть которые который которая одной один одна разных может можно будет было быть этот этом этого того чтобы когда если только очень просто также более всех всего себя свои своих надо нужно далее тему использовать часть через после перед около почему зачем")
var word = regexp.MustCompile(`[a-zа-яё][a-zа-яё-]{3,}`)

func tokens(s string) set {
	m := set{}
	for _, w := range word.FindAllString(strings.ToLower(s), -1) {
		if !stop[w] {
			m[w] = true
		}
	}
	return m
}

type model struct {
	weights  map[string]float64
	pos, neg int
}

func buildModel(f fs.FS, rows []entry) (model, error) {
	feedbackRows, err := labels(f)
	if err != nil {
		return model{}, err
	}
	m := model{weights: map[string]float64{}}
	pc, nc := map[string]int{}, map[string]int{}
	add := func(title string, tags []string, keep bool) {
		ws := tokens(title + " " + strings.Join(tags, " "))
		if len(ws) == 0 {
			return
		}
		counts := nc
		if keep {
			counts = pc
			m.pos++
		} else {
			m.neg++
		}
		for w := range ws {
			counts[w]++
		}
	}
	for _, r := range rows {
		switch r.Status {
		case "keep", "consider", "skip", "skip-unavailable":
			add(r.Title, r.Tags, r.Status == "keep")
		}
	}
	for _, r := range feedbackRows {
		add(r.Title, r.Tags, r.Verdict == "keep")
	}
	if m.pos > 0 && m.neg > 0 {
		for w := range nc {
			if _, ok := pc[w]; !ok {
				pc[w] = 0
			}
		}
		for w, n := range pc {
			if n+nc[w] < 5 {
				continue
			}
			p := float64(n+1) / float64(m.pos+2)
			q := float64(nc[w]+1) / float64(m.neg+2)
			m.weights[w] = math.Log(p / q)
		}
	}
	if len(m.weights) == 0 {
		return m, errors.New("модель пуста: не хватает размеченных примеров")
	}
	return m, nil
}

func loadModel(f fs.FS) (model, error) {
	rows, err := entries(f)
	if err != nil {
		return model{}, err
	}
	return buildModel(f, rows)
}

func (m model) ordered(ws set) []string {
	hits := []string{}
	for w := range ws {
		if _, ok := m.weights[w]; ok {
			hits = append(hits, w)
		}
	}
	slices.SortFunc(hits, func(a, b string) int { return cmp.Or(cmp.Compare(m.weights[b], m.weights[a]), strings.Compare(a, b)) })
	return hits
}

// Scoring intentionally uses title and summary, never the verdict-bearing catalog description.
func (m model) score(a article) (float64, []string) {
	hits := m.ordered(tokens(a.Title + " " + a.Summary))
	var sum float64
	for _, w := range hits {
		sum += m.weights[w]
	}
	n := float64(len(hits))
	if n == 0 {
		return 0, hits
	}
	return sum / n * n / (n + 3), hits
}

func rank(rows []article) {
	slices.SortStableFunc(rows, func(a, b article) int { return cmp.Compare(*b.Score, *a.Score) })
}

func relevance(args []string) error {
	m, err := loadModel(local)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "--info" {
		ws := set{}
		for w := range m.weights {
			ws[w] = true
		}
		top := m.ordered(ws)
		fmt.Printf("примеров: полезных %d, мимо %d; слов в модели %d\n\nтянут вверх: %s\n", m.pos, m.neg, len(top), strings.Join(top[:min(15, len(top))], ", "))
		slices.Reverse(top)
		fmt.Println("тянут вниз:  " + strings.Join(top[:min(10, len(top))], ", "))
		return nil
	}
	if len(args) != 2 || args[0] != "--rank" {
		return errors.New("relevance --info | --rank FILE")
	}
	var doc report
	data, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return err
	}
	rows := doc.Candidates
	for i, a := range rows {
		score, hits := m.score(a)
		rows[i].Score = new(score)
		rows[i].Hits = hits
	}
	rank(rows)
	for _, a := range rows[:min(len(rows), 15)] {
		fmt.Printf("%+.2f  #%s  %s\n", *a.Score, a.id(), clip(a.Title, 64))
		if len(a.Hits) > 0 {
			fmt.Println("        сработали: " + strings.Join(a.Hits[:min(6, len(a.Hits))], ", "))
		}
	}
	return nil
}
