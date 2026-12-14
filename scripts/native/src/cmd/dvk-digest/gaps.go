package main

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type terms map[string][]string

func rules(f fs.FS, name, key string) (terms, error) {
	var doc map[string]jsontext.Value
	if err := read(f, "digest/"+name+".json", &doc); err != nil {
		return nil, err
	}
	if doc[key] == nil {
		return nil, fmt.Errorf("%s: нет поля %s", name, key)
	}
	var rules terms
	err := json.Unmarshal(doc[key], &rules)
	return rules, err
}

// Match stems at a Unicode word start. Track labels instead require an entire tag.
func match(text, term string) bool {
	if term == "" {
		return true
	}
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], term)
		if i < 0 {
			return false
		}
		start := offset + i
		r, _ := utf8.DecodeLastRuneInString(text[:start])
		if start == 0 || !(unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_') {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		offset = start + size
	}
	return false
}

func mark(rows []article, topics terms) (int, map[string]int) {
	counts := map[string]int{}
	n := 0
	for i, a := range rows {
		text := strings.ToLower(strings.Join([]string{a.Title, a.Summary, a.Snippet, strings.Join(a.Tags, "', '")}, " "))
		hit, found := set{}, set{}
		for topic, words := range topics {
			for _, w := range words {
				if match(text, strings.ToLower(w)) {
					hit[topic] = true
					found[w] = true
				}
			}
		}
		rows[i].Topics = slices.Sorted(maps.Keys(hit))
		rows[i].Terms = slices.Sorted(maps.Keys(found))
		if len(hit) > 0 {
			n++
		}
		for topic := range hit {
			counts[topic]++
		}
	}
	return n, counts
}

func markTracks(rows []article, tracks terms) int {
	n := 0
	for i, a := range rows {
		tags := set{}
		for _, tag := range a.Tags {
			tags[strings.ToLower(tag)] = true
		}
		var names []string
		for track, want := range tracks {
			if slices.ContainsFunc(want, func(w string) bool { return tags[strings.ToLower(w)] }) {
				names = append(names, track)
			}
		}
		slices.Sort(names)
		rows[i].Tracks = names
		if len(names) > 0 {
			n++
		}
	}
	return n
}

func gaps(args []string) error {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && args[1] != "--apply") {
		return errors.New("gaps FILE [--apply]")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var d struct {
		Candidates []article `json:"candidates"`
	}
	if err = json.Unmarshal(data, &d); err != nil {
		return err
	}
	topics, err := rules(local, "gap-topics", "topics")
	if err != nil {
		return err
	}
	n, counts := mark(d.Candidates, topics)
	fmt.Printf("кандидатов %d, закрывают пробел %d\n", len(d.Candidates), n)
	names := slices.Sorted(maps.Keys(counts))
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(counts[b], counts[a]) })
	for _, name := range names {
		fmt.Printf("  %3d  %s\n", counts[name], name)
	}
	if n == 0 {
		fmt.Println("  (ни одна статья не попала в пробелы — это обычный день, а не поломка)")
	}
	if len(args) == 1 {
		return nil
	}
	// Patch only the annotations, preserving additional fields from other consumers.
	type object = map[string]jsontext.Value
	var doc object
	if err = json.Unmarshal(data, &doc); err != nil {
		return err
	}
	st := object{}
	if raw := doc["stats"]; raw != nil {
		if err = json.Unmarshal(raw, &st); err != nil {
			return err
		}
		if st == nil {
			st = object{}
		}
	}
	st["gap_candidates"], err = json.Marshal(n)
	if err != nil {
		return err
	}
	doc["stats"], err = json.Marshal(st)
	if err != nil {
		return err
	}
	if raw := doc["candidates"]; raw != nil {
		var rows []object
		if err = json.Unmarshal(raw, &rows); err != nil {
			return err
		}
		for i, a := range d.Candidates {
			row := rows[i]
			if len(a.Topics) == 0 {
				delete(row, "gap_topics")
				delete(row, "gap_terms")
			} else {
				row["gap_topics"], err = json.Marshal(a.Topics)
				if err != nil {
					return err
				}
				row["gap_terms"], err = json.Marshal(a.Terms)
				if err != nil {
					return err
				}
			}
		}
		doc["candidates"], err = json.Marshal(rows)
		if err != nil {
			return err
		}
	}
	if err = save(args[0], doc); err != nil {
		return err
	}
	fmt.Println("-> записано в " + args[0])
	return nil
}
