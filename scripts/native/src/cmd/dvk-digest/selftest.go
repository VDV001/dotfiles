package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing/fstest"
	"time"
)

// Exercise the installed command on fixtures only. No production files or requests.
type suite struct {
	count  int
	failed []string
}

func (s *suite) check(name string, ok bool) {
	s.count++
	if !ok {
		s.failed = append(s.failed, name)
	}
}

func selfTest(cmd string) error {
	var s suite
	switch cmd {
	case "collect":
		s.hubs()
	case "cards":
		s.cards()
	case "preflight":
		s.preflight()
	default:
		return fmt.Errorf("нет самопроверки %s", cmd)
	}
	if len(s.failed) > 0 {
		return fmt.Errorf("%s --self-test: провалено %d из %d: %s", cmd, len(s.failed), s.count, strings.Join(s.failed, ", "))
	}
	fmt.Printf("✓ %s --self-test: %d случаев, провалов: 0\n", cmd, s.count)
	return nil
}

func (s *suite) hubs() {
	names := hubs[:5]
	seen := set{}
	one := []article{{Title: "одна"}}
	dead := errors.New("DNS")
	flaky := func(h string) ([]article, error) {
		if !seen[h] && h != "devops" {
			seen[h] = true
			return nil, dead
		}
		return one, nil
	}
	noop := func(time.Duration) {}
	items, st := collectHubs(names, 10, flaky, noop)
	s.check("холодный старт", slices.Equal(st.Recovered, names[:4]))
	s.check("нет ошибок", len(st.Errors) == 0)
	s.check("пять хабов", len(items) == 5)
	items, st = collectHubs(names, 10, func(h string) ([]article, error) {
		if h == "devops" {
			return nil, dead
		}
		return one, nil
	}, noop)
	s.check("постоянная ошибка", slices.Equal(st.Errors, []string{"devops: DNS"}))
	s.check("не спасён", len(st.Recovered) == 0)
	s.check("остальные четыре", len(items) == 4)
	clear(seen)
	failures := 0
	for _, h := range names {
		if _, err := flaky(h); err != nil {
			failures++
		}
	}
	s.check("без повтора", failures == 4)
	var elapsed time.Duration
	cold := func(h string) ([]article, error) {
		if elapsed < 50*time.Second {
			elapsed += attempts * pause
			return nil, dead
		}
		return one, nil
	}
	items, st = collectHubs(names, 10, cold, func(d time.Duration) { elapsed += d })
	s.check("сеть встала", slices.Equal(st.Recovered, names))
	s.check("сеть без ошибок", len(st.Errors) == 0)
	s.check("сеть пять хабов", len(items) == 5)
	elapsed = 0
	_, st = collectHubs(names, 10, cold, noop)
	s.check("без паузы", slices.Equal(st.Errors, []string{"go: DNS"}) && slices.Equal(st.Recovered, names[1:]))
}

func (s *suite) cards() {
	const start = "шапка\n---\n"
	for _, tc := range []struct {
		md string
		n  int
	}{
		{start + "## 1. К ✅ / ❌\n## 2. К ✅ / ❌", 2},
		{start + "## 1. Оглавление\n## 2. К ✅ / ❌", 1},
		{start + "ничего", 0}, {"текст", 0},
		{start + "## 📌 1. К ✅ / ❌\n---\n## 📌 2. К ✅ / ❌", 2},
		{start + "## 📌 1. К ✅ / ❌\n## 2. К ✅ / ❌", 2},
	} {
		s.check(tc.md, len(splitBrief("", tc.md).Cards) == tc.n)
	}
	doc := splitBrief("", start+"## 1. К ✅ / ❌\n---\n## Промпты")
	s.check("шапка", len(doc.Cards) == 1 && !strings.Contains(doc.Cards[0].Text, "шапка"))
	s.check("разделитель", len(doc.Cards) == 1 && !strings.Contains(doc.Cards[0].Text, "---"))
	s.check("служебный хвост", len(doc.Cards) == 1 && !strings.Contains(doc.Cards[0].Text, "Промпты"))
	s.check("короткая", len(longCards(doc.Cards)) == 0)
	s.check("лимит", slices.Equal(longCards([]card{{strings.Repeat("к", 4097)}, {"короткая"}}), []int{1}))
}

func (s *suite) preflight() {
	files := fstest.MapFS{}
	day := "2026-01-02"
	c := checks{files, day}
	put := func(path, data string) { files[path] = &fstest.MapFile{Data: []byte(data)} }
	expect := func(check func() result, want string) {
		r := checked(check)
		s.check(want+" / "+r.detail, r.verdict == want)
	}
	p := candidateFile(day)
	expect(c.collector, nothing)
	put(p, `{"stats":{"errors":["a: DNS","b: DNS"]}}`)
	expect(c.collector, fail)
	put(p, `{"stats":{"fetched_raw":500}}`)
	expect(c.collector, pass)
	put(p, `{"stats":{"fetched_raw":1,"errors":["a: DNS"]}}`)
	expect(c.collector, fail)
	for _, tc := range []struct{ items, want string }{
		{`[{"published":"2026-01-02T06:00:00+00:00"}]`, pass},
		{`[{"published":"2025-01-01T00:00:00+00:00"}]`, fail},
		{`[{}]`, fail}, {`[]`, nothing},
	} {
		put(p, `{"since_hours":36,"generated_at":"2026-01-02T12:00:00+00:00","candidates":`+tc.items+"}")
		expect(c.freshness, tc.want)
	}
	put(p, `{"candidates":[{}]}`)
	expect(c.freshness, nothing)
	expect(c.regression, nothing)
	prev := candidateFile("2026-01-01")
	put(prev, "{}")
	put(p, `{"stats":{"errors":["go: DNS"]}}`)
	expect(c.regression, fail)
	files[prev] = files[p]
	expect(c.regression, pass)
	expect(c.config, fail)
	for _, path := range configs {
		put(path, "{}")
	}
	expect(c.config, pass)
	put(configs[1], "{битый")
	expect(c.config, fail)
	expect(c.base, fail)
	put(catalog, `{"entries":[]}`)
	expect(c.base, fail)
	put(catalog, `{"entries":[{"id":1}]}`)
	expect(c.base, pass)
	expect(c.state, nothing)
	put(out+".hubs_seen.txt", "x")
	expect(c.state, fail)
	put(out+".audit_seen.txt", "x")
	expect(c.state, pass)
	expect(c.cards, nothing)
	put(cardsFile(day), `{"cards":[]}`)
	expect(c.cards, fail)
	for _, tc := range []struct{ text, want string }{{"нормальная", pass}, {"TODO", fail}, {"<b>разметка</b>", pass}, {"<Заголовок>", fail}, {"", fail}} {
		put(cardsFile(day), `{"cards":[{"text":"`+tc.text+`"}]}`)
		expect(c.cards, tc.want)
	}
	s.check("новее", compareVersions("v0.28.1-0.2026", "v0.28.0").verdict == pass)
	s.check("старше", compareVersions("v0.27.1-0.2026", "v0.28.0").verdict == fail)
	s.check("неизвестна", compareVersions("unknown", "v0.28.0").verdict == nothing)
	expect(func() result { panic("сломана проверка") }, fail)
}
