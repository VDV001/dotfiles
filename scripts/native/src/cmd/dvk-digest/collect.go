package main

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	iso      = "2006-01-02T15:04:05-07:00"
	attempts = 3
	pause    = 3 * time.Second
)

var hubs = strings.Fields("go typescript nodejs nestjs devops postgresql reactjs artificial_intelligence machine_learning natural_language_processing image_processing bigdata cloud_services")
var idPattern = regexp.MustCompile(`/(?:articles|post|blog/[^/]+)/(\d+)`)
var htmlTag = regexp.MustCompile(`<[^>]+>`)

func habrID(link string) *string {
	m := idPattern.FindStringSubmatch(link)
	if m == nil {
		return nil
	}
	return &m[1]
}

func parseRSS(data []byte, hub string) ([]article, error) {
	var feed struct {
		Items []struct {
			Link        string   `xml:"link"`
			Title       string   `xml:"title"`
			Author      string   `xml:"creator"`
			Published   string   `xml:"pubDate"`
			Tags        []string `xml:"category"`
			Description string   `xml:"description"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, err
	}
	var rows []article
	for _, item := range feed.Items {
		link := strings.TrimSpace(item.Link)
		a := article{ID: habrID(link), URL: link, Title: strings.TrimSpace(item.Title), Hub: hub, Author: strings.TrimSpace(item.Author)}
		for _, t := range item.Tags {
			if t != "" {
				a.Tags = append(a.Tags, strings.TrimSpace(t))
			}
		}
		date := strings.TrimSpace(item.Published)
		t, err := mail.ParseDate(date)
		if err != nil {
			t, err = mail.ParseDate(date + " +0000")
		}
		if err == nil {
			a.Published = new(t.Format(iso))
		}
		a.Snippet = clip(strings.Join(strings.Fields(htmlTag.ReplaceAllString(item.Description, "")), " "), 500)
		rows = append(rows, a)
	}
	return rows, nil
}

func download(client *http.Client, hub string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, "https://habr.com/ru/rss/hub/"+hub+"/all/?fl=ru", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) HabrDigestBot/1.0")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTPError %s", res.Status)
	}
	return io.ReadAll(res.Body)
}

func fetchHub(hub string) ([]article, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	var err error
	for i := range attempts {
		if i > 0 {
			time.Sleep(pause)
		}
		var data []byte
		data, err = download(client, hub)
		if err == nil {
			return parseRSS(data, hub)
		}
	}
	return nil, err
}

type fetchFunc func(string) ([]article, error)

// A delayed second pass catches sources unavailable while DNS wakes up.
func collectHubs(names []string, limit int, fetch fetchFunc, sleep func(time.Duration)) ([]article, stats) {
	var rows []article
	var st stats
	var failed []string
	visit := func(h string) error {
		items, err := fetch(h)
		if err != nil {
			return err
		}
		n := limit
		if n < 0 {
			n = max(0, len(items)+n)
		}
		rows = append(rows, items[:min(n, len(items))]...)
		return nil
	}
	for _, h := range names {
		if visit(h) != nil {
			failed = append(failed, h)
		}
	}
	if len(failed) > 0 {
		sleep(attempts * pause)
	}
	for _, h := range failed {
		if err := visit(h); err != nil {
			st.Errors = append(st.Errors, h+": "+err.Error())
		} else {
			st.Recovered = append(st.Recovered, h)
		}
	}
	st.Raw = len(rows)
	return rows, st
}

func filter(rows []article, cat []entry, cutoff time.Time, st *stats) []article {
	ids, urls, seen := set{}, set{}, set{}
	for _, e := range cat {
		if e.URL == "" {
			continue
		}
		urls[strings.TrimRight(e.URL, "/")] = true
		if id := habrID(e.URL); id != nil {
			ids[*id] = true
		}
	}
	var kept []article
	for _, a := range rows {
		url := strings.TrimRight(a.URL, "/")
		id := value(a.ID)
		key := cmp.Or(id, url)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if ids[id] || urls[url] {
			st.Dup++
			continue
		}
		if t, err := time.Parse(time.RFC3339, value(a.Published)); err == nil && t.Before(cutoff) {
			st.Stale++
			continue
		}
		kept = append(kept, a)
	}
	slices.SortStableFunc(kept, func(a, b article) int { return strings.Compare(value(b.Published), value(a.Published)) })
	st.New = len(kept)
	return kept
}

func annotate(m model, rows []article) {
	for i, a := range rows {
		score, hits := m.score(a)
		rounded, _ := strconv.ParseFloat(strconv.FormatFloat(score, 'f', 3, 64), 64)
		rows[i].Score = new(rounded)
		rows[i].Hits = hits[:min(8, len(hits))]
	}
}

func collect(day string, hours, limit int) error {
	cat, err := entries(local)
	if err != nil {
		return err
	}
	raw, st := collectHubs(hubs, limit, fetchHub, time.Sleep)
	now := time.Now().UTC().Truncate(time.Microsecond)
	rows := filter(raw, cat, now.Add(-time.Duration(hours)*time.Hour), &st)
	m, modelErr := buildModel(local, cat)
	if modelErr == nil {
		annotate(m, rows)
	}
	st.Ranked = "published (свежесть); relevance — подсказка, не порядок"
	if topics, err := rules(local, "gap-topics", "topics"); err != nil {
		st.GapError = err.Error()
	} else {
		st.Gaps, _ = mark(rows, topics)
	}
	if tracks, err := rules(local, "tracks", "tracks"); err != nil {
		st.TrackError = err.Error()
	} else {
		st.Tracks = markTracks(rows, tracks)
	}
	doc := report{Date: day, Generated: now.Format("2006-01-02T15:04:05.000000-07:00"), Hubs: hubs, Hours: hours, Stats: st, Candidates: rows}
	path, err := filepath.Abs(candidateFile(day))
	if err != nil {
		return err
	}
	if err = save(path, doc); err != nil {
		return err
	}
	data, err := pretty(st)
	if err != nil {
		return err
	}
	fmt.Printf("%s\n\n-> %s\n", data, path)
	if modelErr != nil {
		fmt.Printf("\n⚠️ порядок по свежести: модель полезности недоступна (%v)\n", modelErr)
	}
	if len(rows) == 0 {
		return nil
	}
	fmt.Println("\nTOP-10 свежих (в скобках — подсказка полезности, порядок не по ней):")
	for _, a := range rows[:min(len(rows), 10)] {
		score := ""
		if a.Score != nil {
			score = fmt.Sprintf("%+.2f  ", *a.Score)
		}
		fmt.Printf("  %s[%22s] #%s  %s\n", score, a.Hub, a.id(), clip(a.Title, 60))
	}
	if modelErr == nil {
		rank(rows)
		fmt.Println("\nмодель полезности выделяет (подсказка, проверять глазами):")
		for _, a := range rows[:min(len(rows), 3)] {
			fmt.Printf("  %+.2f  #%s  %s\n", *a.Score, a.id(), clip(a.Title, 60))
		}
	}
	return nil
}
