package main

import (
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestSelfTests(t *testing.T) {
	for _, cmd := range []string{"collect", "cards", "preflight"} {
		t.Run(cmd, func(t *testing.T) {
			if err := selfTest(cmd); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRSS(t *testing.T) {
	data := []byte(`<rss xmlns:dc="http://purl.org/dc/elements/1.1/"><channel>
 <item><title> &lt;Go&gt; </title><link>https://habr.com/ru/companies/abc/articles/111222/</link>
 <dc:creator> Ирина </dc:creator><category> GO </category><pubDate>Mon, 14 Dec 2026 09:00:00 +0300</pubDate>
 <description><![CDATA[<p> Тест
 с пробелом </p>]]></description></item>
 <item><link>https://habr.com/ru/post/111222/</link></item>
 <item><link>https://habr.com/ru/blog/dev/333444/</link></item>
 <item><link>https://habr.com/other</link><pubDate>unknown</pubDate></item>
 <item><link>https://habr.com/old</link><pubDate>Tue, 01 Dec 2026 09:00:00 +0300</pubDate></item>
 </channel></rss>`)
	rows, err := parseRSS(data, "go")
	if err != nil || len(rows) != 5 {
		t.Fatal(rows, err)
	}
	a := rows[0]
	if a.Title != "<Go>" || a.Snippet != "Тест с пробелом" || a.Author != "Ирина" || value(a.Published) != "2026-12-14T09:00:00+03:00" || !slices.Equal(a.Tags, []string{"GO"}) {
		t.Fatalf("%+v", a)
	}
	cutoff, _ := time.Parse(time.RFC3339, "2026-12-14T06:00:00Z")
	var st stats
	got := filter(rows, []entry{{URL: "https://habr.com/articles/333444"}}, cutoff, &st)
	if st.New != 2 || st.Dup != 1 || st.Stale != 1 || got[0].id() != "111222" || got[1].Published != nil {
		t.Fatal(st, got)
	}
	if _, err = parseRSS([]byte("<rss>"), "go"); err == nil {
		t.Fatal("bad feed accepted")
	}
}

func TestReportEncoding(t *testing.T) {
	rows := []article{{Title: "нет слов"}}
	annotate(model{}, rows)
	data, err := pretty(report{Candidates: rows})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"relevance": 0`, `"relevance_hits": []`, `"tags": []`, `"published": null`, `"habr_id": null`, `"errors": []`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("missing %s: %s", key, data)
		}
	}
}

func TestReminder(t *testing.T) {
	day := "2026-12-14"
	files := fstest.MapFS{}
	check := func(want string) {
		t.Helper()
		got, err := remind(files, day)
		if err != nil || (want == "" && got != "") || !strings.Contains(got, want) {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	check("не собрались даже кандидаты")
	put := func(s string) { files[candidateFile(day)] = &fstest.MapFile{Data: []byte(s)} }
	put(`{"stats":{"errors":["go: DNS"]}}`)
	check("сбор не состоялся")
	put(`{"stats":{"fetched_raw":1}}`)
	check("")
	put(`{"stats":{"fetched_raw":1,"candidates_new":1,"errors":["go: DNS"]},"candidates":[{"title":"<Teст> & 'кавычки'"}]}`)
	check("&lt;Teст&gt; &amp; &#x27;кавычки&#x27;")
	for _, p := range []string{briefFile(day), cardsFile(day), out + ".reminded_" + day} {
		files[p] = &fstest.MapFile{}
		check("")
		delete(files, p)
	}
	put("{")
	if _, err := remind(files, day); err == nil {
		t.Fatal("invalid input silenced")
	}
}

func TestWeekly(t *testing.T) {
	day, _ := time.Parse(time.DateOnly, "2026-12-14")
	f := fstest.MapFS{}
	put := func(path, s string) { f[path] = &fstest.MapFile{Data: []byte(s)} }
	var rows []entry
	for range 10 {
		rows = append(rows, entry{Title: "отладка индекса", Status: "keep"}, entry{Title: "мимо", Status: "skip"})
	}
	data, err := json.Marshal(map[string]any{"entries": rows})
	if err != nil {
		t.Fatal(err)
	}
	put(catalog, string(data))
	put(briefFile("2026-12-01"), "#111111")
	put(candidateFile("2026-12-13"), `{"candidates":[{"habr_id":"111111","title":"отладка"},{"habr_id":"222222","title":"индекса & отладка"}]}`)
	put(candidateFile("2026-12-07"), `{"candidates":[{"habr_id":"222222","title":"отладка"},{"habr_id":"444444","title":"мимо"}]}`)
	put(candidateFile("2026-12-06"), `{"candidates":[{"habr_id":"333333","title":"отладка"}]}`)
	msg, err := weekly(f, day)
	if err != nil || !strings.Contains(msg, "индекса &amp; отладка") || !strings.Contains(msg, "прошло 2;") || !strings.Contains(msg, "добор: 1") {
		t.Fatal(msg, err)
	}
	put(cardsFile("2026-12-13"), "222222")
	if msg, err = weekly(f, day); err != nil || msg != "" {
		t.Fatal(msg, err)
	}
}

func TestRules(t *testing.T) {
	rows := []article{{Title: "пропрошивка", Tags: []string{"google"}}, {Snippet: "Новая прошивка", Tags: []string{"Go"}}}
	count, _ := mark(rows, terms{"тема": {"прошивк"}})
	if count != 1 || len(rows[0].Topics) != 0 || len(rows[1].Terms) != 1 {
		t.Fatal(rows)
	}
	if markTracks(rows, terms{"go": {"go"}}) != 1 || len(rows[0].Tracks) > 0 {
		t.Fatal(rows)
	}
}

func TestFileWriters(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := feedback([]string{"keep", "111222", "заголовок"}); err != nil {
		t.Fatal(err)
	}
	if err := feedback([]string{"keep", "111222", "ещё раз"}); err != nil {
		t.Fatal(err)
	}
	if err := feedback([]string{"skip", "111222", "заголовок"}); err != nil {
		t.Fatal(err)
	}
	if rows, err := labels(local); err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	day := "2026-12-13"
	if err := os.WriteFile(briefFile(day), []byte("шапка\n---\n## 1. Заголовок\n✅ / ❌\nхвост"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := buildCards(day); err != nil {
		t.Fatal(err)
	}
	var doc cards
	if err := read(local, cardsFile(day), &doc); err != nil || len(doc.Cards) != 1 || doc.Cards[0].Text != "## 1. Заголовок\n✅ / ❌" {
		t.Fatal(doc, err)
	}
	if err := save(configs[0], map[string]any{"topics": terms{"go": {"golang"}}}); err != nil {
		t.Fatal(err)
	}
	path := candidateFile(day)
	if err := os.WriteFile(path, []byte(`{"meta":"retain","stats":{"unknown":1},"candidates":[{"title":"golang","more":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gaps([]string{path, "--apply"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"retain", "unknown", "more", "gap_topics", "gap_candidates"} {
		if !strings.Contains(string(b), k) {
			t.Fatal(k, string(b))
		}
	}
}

// Optional read-only differential check. The live catalog changes, so historic
// relevance scores may drift. Compare them only with a same-day snapshot.
func TestArchive(t *testing.T) {
	root := os.Getenv("DVK_DIGEST_ARCHIVE")
	if root == "" {
		t.Skip("set DVK_DIGEST_ARCHIVE to replay the local digest")
	}
	f := os.DirFS(root)
	m, err := loadModel(f)
	if err != nil {
		t.Fatal(err)
	}
	topics, err := rules(f, "gap-topics", "topics")
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := rules(f, "tracks", "tracks")
	if err != nil {
		t.Fatal(err)
	}
	var n, scores, gapCount, trackCount int
	for day := 8; day <= 14; day++ {
		var doc report
		path := candidateFile(fmt.Sprintf("2026-12-%02d", day))
		if err := read(f, path, &doc); err != nil {
			t.Fatal(err)
		}
		rows := slices.Clone(doc.Candidates)
		mark(rows, topics)
		markTracks(rows, tracks)
		annotate(m, rows)
		for i, a := range rows {
			old := doc.Candidates[i]
			n++
			if slices.Equal(a.Topics, old.Topics) && slices.Equal(a.Terms, old.Terms) {
				gapCount++
			}
			if slices.Equal(a.Tracks, old.Tracks) {
				trackCount++
			}
			if a.Score != nil && old.Score != nil && *a.Score == *old.Score {
				scores++
			}
		}
	}
	t.Logf("archive n=%d, matched scores=%d, gaps=%d, tracks=%d", n, scores, gapCount, trackCount)
	if gapCount != n || trackCount != n || n == 0 {
		t.Error("mismatch")
	}
	var total, matched int
	// SHA-256 of the original split_digest header and cards separated by NUL.
	// Two archived files predate the current splitter.
	reference := map[string]string{
		"2026-09-01": "f28f4f424e5b8f23859122d56b777a916a2c78fad5374cba315f3124587348cc",
		"2026-09-02": "4f41449c355a8fc7988cb53c886283d60a497a38bb73ce344bee5635cedf0eb1",
	}
	paths, err := fs.Glob(f, out+"digest_2026-09-??.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		day := strings.TrimSuffix(strings.TrimPrefix(path, out+"digest_"), ".md")
		var old cards
		if err := read(f, cardsFile(day), &old); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		b, err := fs.ReadFile(f, path)
		if err != nil {
			t.Fatal(err)
		}
		got := splitBrief(day, string(b))
		parts := []string{got.Header}
		for _, c := range got.Cards {
			parts = append(parts, c.Text)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
		if expected, ok := reference[day]; ok {
			if digest != expected {
				t.Errorf("different split on %s", day)
			}
		} else if !slices.Equal(got.Cards, old.Cards) || got.Header != old.Header {
			t.Errorf("different cards on %s", day)
		}
		total++
		if slices.Equal(got.Cards, old.Cards) && got.Header == old.Header {
			matched++
		}
	}
	t.Logf("identical saved cards: %d/%d", matched, total)
	if total != 8 {
		t.Errorf("archive incomplete: %d briefs", total)
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (fn fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestCollectOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save(catalog, map[string]any{"entries": []entry{{URL: "https://habr.com/articles/666666/"}}}); err != nil {
		t.Fatal(err)
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	calls := 0
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if calls >= len(hubs) || r.URL.String() != "https://habr.com/ru/rss/hub/"+hubs[calls]+"/all/?fl=ru" || !strings.Contains(r.UserAgent(), "HabrDigestBot") {
			t.Fatal(r.URL)
		}
		calls++
		feed := `<rss><channel>
 <item><link>https://habr.com/articles/666666/</link></item>
 <item><link>https://habr.com/articles/999999/</link><title>новая</title></item>
 <item><link>https://habr.com/articles/888888/</link></item>
 </channel></rss>`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(feed))}, nil
	})
	day := "2026-12-14"
	if err := run("collect", []string{"--date", day, "--max-per-hub", "2", "--since-hours", "24"}); err != nil {
		t.Fatal(err)
	}
	var doc report
	if err := read(local, candidateFile(day), &doc); err != nil {
		t.Fatal(err)
	}
	if calls != 13 || doc.Hours != 24 || doc.Stats.Raw != 26 || doc.Stats.New != 1 || doc.Stats.Dup != 1 || doc.Candidates[0].id() != "999999" || doc.Stats.GapError == "" || doc.Stats.TrackError == "" {
		t.Fatal(doc)
	}
}
