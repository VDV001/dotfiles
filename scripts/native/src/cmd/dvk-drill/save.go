package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func localCommand(timeout time.Duration, name, fallback string, args ...string) (string, error) {
	program, err := exec.LookPath(name)
	if err != nil {
		program = fallback
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, program, args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && name == "whisper-cli" && strings.Contains(string(exit.Stderr), "Metal buffer") && ctx.Err() == nil {
		output, err = exec.CommandContext(ctx, program, append([]string{"-ng"}, args...)...).Output()
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		msg := []rune(strings.TrimSpace(string(exit.Stderr)))
		if len(msg) > 0 {
			return "", fmt.Errorf("%s не смог: %s", name, string(msg[:min(300, len(msg))]))
		}
	}
	return strings.TrimSpace(string(output)), err
}

// Keep the original recording even when conversion or transcription fails.
func (d drill) voice(src string, id int) (string, string, error) {
	dir := filepath.Join(d.dir, "audio")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", "", err
	}
	input, err := os.Open(src)
	if err != nil {
		return "", "", err
	}
	defer input.Close()
	audio, err := os.CreateTemp(dir, fmt.Sprintf("%d-*-original%s", id, filepath.Ext(src)))
	if err != nil {
		return "", "", err
	}
	_, err = io.Copy(audio, input)
	if err == nil {
		err = audio.Sync()
	}
	if err = errors.Join(err, audio.Close()); err != nil {
		return "", "", err
	}
	wav, err := os.CreateTemp(dir, "*.wav")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(wav.Name())
	if err := wav.Close(); err != nil {
		return "", "", err
	}
	if _, err := localCommand(time.Minute, "ffmpeg", "/run/current-system/sw/bin/ffmpeg", "-nostdin", "-loglevel", "error", "-y", "-i", audio.Name(), "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wav.Name()); err != nil {
		return "", "", err
	}
	model := filepath.Join(d.home, "models/whisper/ggml-small.bin")
	text, err := localCommand(5*time.Minute, "whisper-cli", "/opt/homebrew/bin/whisper-cli", "-m", model, "-l", "ru", "-nt", "-f", wav.Name())
	return text, filepath.Join("audio", filepath.Base(audio.Name())), err
}

var tokens = regexp.MustCompile(`[а-яёa-z0-9]+`)

func words(text string) []string { return tokens.FindAllString(strings.ToLower(text), -1) }
func grams(w []string) map[[4]string]bool {
	set := map[[4]string]bool{}
	for i := 0; i+4 <= len(w); i++ {
		set[[4]string(w[i:i+4])] = true
	}
	return set
}
func borrowed(w []string, source string) *float64 {
	if len(w) < 4 {
		return nil
	}
	a, b := grams(w), grams(words(source))
	hits := 0
	for g := range a {
		if b[g] {
			hits++
		}
	}
	return new(float64(hits) / float64(len(a)))
}

func (d drill) save(src string, unclear bool) error {
	data, err := os.ReadFile(d.pendingPath)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("нечего сохранять: сначала pick")
	}
	if err != nil {
		return err
	}
	var r record
	if err = json.Unmarshal(data, &r.pending); err != nil {
		return err
	}
	r.Unclear = unclear
	r.Mode = "text"
	switch strings.ToLower(filepath.Ext(src)) {
	case ".wav", ".mp3", ".m4a", ".ogg":
		fmt.Fprintln(d.out, "расшифровываю…")
		r.Mode = "voice"
		r.Text, r.Audio, err = d.voice(src, r.ID)
	default:
		if src == "-" {
			data, err = io.ReadAll(d.in)
		} else {
			data, err = os.ReadFile(src)
		}
		r.Text = strings.TrimSpace(string(data))
	}
	if err != nil {
		return err
	}
	if r.Text == "" && !unclear {
		return errors.New("пусто — объяснения нет")
	}
	entries, err := d.entries()
	if err != nil {
		return err
	}
	var source *entry
	for i := range entries {
		if entries[i].ID == r.ID {
			source = &entries[i]
		}
	}
	if source == nil {
		return errors.New("запись отсутствует в каталоге")
	}
	w := words(r.Text)
	r.Words = len(w)
	share := borrowed(w, source.Description)
	if share != nil {
		rounded, _ := strconv.ParseFloat(fmt.Sprintf("%.3f", *share), 64)
		r.Borrowed = &rounded
	}
	r.At = time.Now().In(zone).Format(time.RFC3339)
	data, err = json.Marshal(r)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(d.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(data, '\n'))
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = os.Remove(d.pendingPath); err != nil {
		return err
	}
	fmt.Fprintf(d.out, "\n  записано: #%d · %s · %d слов\n", r.ID, r.Mode, r.Words)
	if unclear {
		fmt.Fprintln(d.out, "  помечено «не понял» — это не провал, это данные")
	}
	if share != nil {
		fmt.Fprintf(d.out, "  дословно из источника: %.0f%% четырёхсловий\n", *share*100)
		if *share > .25 {
			fmt.Fprintln(d.out, "  ↑ это пересказ, а не объяснение — вернись и скажи своими словами")
		}
	}
	if r.Repeat {
		fmt.Fprintln(d.out, "\n  это был ПОВТОР — запись уже разбиралась. Сравнение в stats.")
	}
	return nil
}

func stats(out io.Writer, entries []entry, log []record) {
	seen, checked := map[int]bool{}, map[int]bool{}
	var voiced, unclear, count, pool int
	var sum float64
	for _, r := range log {
		seen[r.ID] = true
		if r.Repeat {
			checked[r.ID] = true
		}
		if r.Unclear {
			unclear++
		}
		if r.Mode == "voice" {
			voiced++
		}
		if r.Borrowed != nil {
			sum += *r.Borrowed
			count++
		}
	}
	for _, e := range entries {
		if e.worthy() {
			pool++
		}
	}
	fmt.Fprintf(out, "\n  прогонов: %d · записей: %d · голосом: %d\n", len(log), len(seen), voiced)
	if count > 0 {
		fmt.Fprintf(out, "  пересказа в среднем: %.0f%%\n", sum/float64(count)*100)
	}
	fmt.Fprintf(out, "  признаний «не понял»: %d\n", unclear)
	if len(log) >= 5 && unclear == 0 {
		fmt.Fprintf(out, "    ↑ ноль признаний за %d прохода — это подозрительно, а не хорошо\n", len(log))
	}
	fmt.Fprintf(out, "\n  ЧЕГО МЫ НЕ ЗНАЕМ:\n    · %d записей из %d ни разу не проверялись повторно\n      — про них не известно ничего, кроме того, что ты о них говорил\n", len(seen)-len(checked), len(seen))
	if voiced == 0 {
		fmt.Fprintln(out, "    · ни одного голосового прохода: запинки не видны в тексте")
	}
	fmt.Fprintf(out, "    · разобрано %d из %d годных записей базы (%.1f%%)\n\n", len(seen), pool, 100*float64(len(seen))/float64(max(1, pool)))
}
