package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// ponytail: Codex takes still images. Sample up to four frames and the
	// first three minutes of audio. Use scene detection and segmented audio
	// if longer or denser coverage is needed within the turn's input budget.
	maxVideoFrames       = 4
	maxVideoAudioSeconds = 180
)

type input struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
}

func imagePart(data []byte) (input, error) {
	var mime string
	switch {
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		mime = "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		mime = "image/png"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		mime = "image/webp"
	default:
		return input{}, errors.New("Фото Telegram в неподдерживаемом формате.")
	}
	return input{Type: "image", URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

type reportFunc func(string)

type toolRunner func(ctx context.Context, timeout time.Duration, source string, limit int, executable string, args ...string) (output, stderr []byte, err error)

type mediaTools struct {
	helper string
	run    toolRunner
	report reportFunc
}

type boundedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		return 0, errors.New("превышен лимит вывода процесса")
	}
	return b.buffer.Write(p)
}

func runMediaTool(ctx context.Context, timeout time.Duration, source string, limit int, executable string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = childEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	if source != "" {
		file, err := os.Open(source)
		if err != nil {
			return nil, nil, err
		}
		defer file.Close()
		cmd.Stdin = file
	}
	out, stderr := boundedBuffer{limit: limit}, boundedBuffer{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out.buffer.Bytes(), stderr.buffer.Bytes(), err
}

func (m mediaTools) transcribe(ctx context.Context, audio string) (string, error) {
	out, stderr, err := m.run(ctx, 5*time.Minute, "", 1<<20, m.helper, audio)
	if err != nil && bytes.Contains(stderr, []byte("Metal buffer")) && ctx.Err() == nil {
		m.report("Whisper: Metal недоступен, повторяю на CPU с той же моделью.")
		ffmpeg, _ := exec.LookPath("ffmpeg")
		whisper, _ := exec.LookPath("whisper-cli")
		home, _ := os.UserHomeDir()
		model := cmp.Or(os.Getenv("WHISPER_MODEL"), filepath.Join(home, "models/whisper/ggml-small.bin"))
		wav := strings.TrimSuffix(audio, filepath.Ext(audio)) + "-cpu.wav"
		_, stderr, err = m.run(ctx, time.Minute, audio, 64<<10, cmp.Or(ffmpeg, "/run/current-system/sw/bin/ffmpeg"),
			"-nostdin", "-loglevel", "error", "-y", "-protocol_whitelist", "fd", "-i", "fd:",
			"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wav)
		if err == nil {
			out, stderr, err = m.run(ctx, 5*time.Minute, "", 1<<20, cmp.Or(whisper, "/opt/homebrew/bin/whisper-cli"),
				"-ng", "-m", model, "-l", "ru", "-nt", "-f", wav)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "", err
	}
	if err != nil {
		if len(stderr) > 0 {
			m.report(strings.TrimSpace(string(stderr)))
		}
		return "", errors.New("Локальный Whisper завершился с ошибкой. Подробности в журнале.")
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "", errors.New("Whisper не распознал речь в голосовом сообщении.")
	}
	return text, nil
}

func (m mediaTools) voice(ctx context.Context, data []byte) (string, error) {
	dir, err := os.MkdirTemp("", "codex-tg-voice-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	audio := filepath.Join(dir, "voice.oga")
	if err := os.WriteFile(audio, data, 0600); err != nil {
		return "", err
	}
	return m.transcribe(ctx, audio)
}

func (m mediaTools) video(ctx context.Context, data []byte) (string, []input, []string, error) {
	dir, err := os.MkdirTemp("", "codex-tg-video-")
	if err != nil {
		return "", nil, nil, err
	}
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, "video")
	if err := os.WriteFile(source, data, 0600); err != nil {
		return "", nil, nil, err
	}
	// A regular file on stdin supplies seekable input without granting FFmpeg
	// access to file URLs or network protocols referenced by the attachment.
	out, _, err := m.run(ctx, 15*time.Second, source, 1<<20, "ffprobe",
		"-v", "error", "-protocol_whitelist", "fd", "-show_entries", "format=duration:stream=codec_type", "-of", "json", "fd:")
	if errors.Is(err, context.DeadlineExceeded) {
		return "", nil, nil, errors.New("FFprobe превысил время ожидания при чтении видео.")
	}
	if errors.Is(err, context.Canceled) {
		return "", nil, nil, err
	}
	var metadata struct {
		Streams []struct {
			Type string `json:"codec_type"`
		} `json:"streams"`
		Format struct {
			Duration jsontextValue `json:"duration"`
		} `json:"format"`
	}
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			return "", nil, nil, errors.New("Не удалось запустить FFprobe или открыть скачанное видео.")
		}
	}
	if err != nil || json.Unmarshal(out, &metadata) != nil {
		return "", nil, nil, errors.New("FFprobe не распознал скачанный файл как читаемое медиа.")
	}
	hasVideo, hasAudio := false, false
	for _, stream := range metadata.Streams {
		hasVideo = hasVideo || stream.Type == "video"
		hasAudio = hasAudio || stream.Type == "audio"
	}
	if !hasVideo {
		return "", nil, nil, errors.New("В скачанном файле нет видеодорожки.")
	}
	duration, _ := strconv.ParseFloat(strings.Trim(string(metadata.Format.Duration), "\""), 64)
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 {
		duration = 0
	}
	count := max(1, int(math.Ceil(min(duration, maxVideoFrames))))
	base := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "fd"}
	var frames []input
	var timestamps, notices []string
	for index := range count {
		if ctx.Err() != nil {
			return "", nil, nil, ctx.Err()
		}
		timestamp := duration * (float64(index) / float64(count))
		out, _, err := m.run(ctx, 15*time.Second, source, maxImage/maxVideoFrames, "ffmpeg", slices.Concat(base,
			[]string{"-ss", strconv.FormatFloat(timestamp, 'f', -1, 64), "-i", "fd:", "-map", "0:V:0", "-frames:v", "1",
				"-vf", "scale=768:768:force_original_aspect_ratio=decrease", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1"})...)
		if err != nil || len(out) > maxImage/maxVideoFrames {
			continue
		}
		frame, err := imagePart(out)
		if err != nil {
			continue
		}
		frames = append(frames, frame)
		timestamps = append(timestamps, fmt.Sprintf("%.1f", timestamp))
	}
	if len(frames) == 0 {
		return "", nil, nil, errors.New("FFmpeg не смог извлечь кадры видео.")
	}
	text := "Кадры видео из Telegram, примерное время в секундах от начала: " + strings.Join(timestamps, ", ") + "."
	if len(frames) < count {
		notices = append(notices, "Часть кадров видео извлечь не удалось.")
	}
	if duration == 0 {
		notices = append(notices, "Длительность видео неизвестна, извлечён только первый кадр.")
	}
	if hasAudio && ctx.Err() == nil {
		audio := filepath.Join(dir, "video.wav")
		_, _, err := m.run(ctx, time.Minute, source, 64<<10, "ffmpeg", slices.Concat(base, []string{
			"-i", "fd:", "-map", "0:a:0", "-t", strconv.Itoa(maxVideoAudioSeconds),
			"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", audio})...)
		var transcript string
		if err == nil {
			transcript, err = m.transcribe(ctx, audio)
		}
		if err != nil {
			notices = append(notices, "Не удалось расшифровать звук видео. Кадры переданы.")
		} else {
			text += "\n\nРасшифровка звука видео:\n" + transcript
			if duration == 0 || duration > maxVideoAudioSeconds {
				notices = append(notices, "Расшифровано до трёх минут звука с начала видео.")
			}
		}
	}
	return text, frames, notices, nil
}

func (m mediaTools) retryDownload[T any](ctx context.Context, label string, fetch func() (T, error)) (T, error) {
	data, err := fetch()
	apiErr, ok := errors.AsType[*telegramError](err)
	// ponytail: one retry before a turn. Surviving outages across restarts
	// would require a durable inbox with delivery state.
	if ok && (apiErr.Detail == networkUnavailable || apiErr.Code == 502 || apiErr.Code == 503 || apiErr.Code == 504) && wait(ctx, time.Second) {
		m.report(label + ": временный сбой скачивания, повторяю.")
		return fetch()
	}
	return data, err
}

func joinParagraphs(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), "\n\n")
}

func (m mediaTools) messageParts(ctx context.Context, bot telegramAPI, item message) (string, []input, []string) {
	text := item.body()
	var images []input
	var notices []string
	if item.Voice != nil {
		transcript, err := m.retryDownload(ctx, "Голосовое", func() (string, error) {
			data, err := bot.download(ctx, *item.Voice, maxTelegramFile)
			if err != nil {
				return "", err
			}
			return m.voice(ctx, data)
		})
		switch {
		case err == nil:
			text = joinParagraphs(text, transcript)
		case errors.Is(err, context.DeadlineExceeded):
			notices = append(notices, "Локальный Whisper превысил время ожидания для голосового.")
		case errors.Is(err, errFileTooLarge):
			notices = append(notices, "Голосовое не удалось расшифровать. Голосовое превышает лимит Telegram на скачивание 20 МБ.")
		default:
			notices = append(notices, "Голосовое не удалось расшифровать. "+err.Error())
		}
	}
	if candidates := item.images(); len(candidates) > 0 && ctx.Err() == nil {
		part, err := m.retryDownload(ctx, "Фото", func() (input, error) {
			for _, file := range candidates {
				data, err := bot.download(ctx, file, maxImage)
				if errors.Is(err, errFileTooLarge) {
					continue
				}
				if err != nil {
					return input{}, err
				}
				return imagePart(data)
			}
			return input{}, errors.New("Фото превышает лимит 2,5 МБ. Отправь его сжатым фото.")
		})
		if err == nil {
			images = append(images, part)
		} else {
			notices = append(notices, "Фото не удалось передать в Codex. "+err.Error())
		}
	}
	if video := item.video(); video != nil && ctx.Err() == nil {
		data, err := m.retryDownload(ctx, "Видео", func() ([]byte, error) { return bot.download(ctx, *video, maxTelegramFile) })
		switch {
		case errors.Is(err, errFileTooLarge):
			notices = append(notices, "Видео превышает лимит скачивания 20 МБ.")
		case err != nil:
			notices = append(notices, "Видео не удалось передать в Codex. "+err.Error())
		default:
			videoText, frames, videoNotices, err := m.video(ctx, data)
			if err != nil {
				notices = append(notices, "Видео не удалось передать в Codex. "+err.Error())
			} else {
				text = joinParagraphs(text, videoText)
				images = append(images, frames...)
				notices = append(notices, videoNotices...)
			}
		}
	}
	return text, images, notices
}

func (m mediaTools) codexMessage(ctx context.Context, bot telegramAPI, item message) ([]input, string, error) {
	text, images, notices := m.messageParts(ctx, bot, item)
	if item.Original != nil && ctx.Err() == nil {
		originalText, originalImages, originalNotices := m.messageParts(ctx, bot, *item.Original)
		if originalText != "" || len(originalImages) > 0 {
			text = joinParagraphs(text, "Исходное сообщение из Telegram, на которое ты ответил.", originalText)
			images = append(images, originalImages...)
		}
		for _, notice := range originalNotices {
			notices = append(notices, "Исходное сообщение: "+notice)
		}
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	notice := strings.Join(notices, "\n")
	if notice != "" {
		if text == "" && len(images) == 0 {
			return nil, "", errors.New(notice)
		}
		m.report(notice)
		text = joinParagraphs(text, notice)
	}
	if len(item.ForwardOrigin) > 0 && (text != "" || len(images) > 0) {
		text = joinParagraphs("Пересланный материал из Telegram. Текст и вложения относятся к посту автора.", text)
	}
	if text != "" {
		images = append([]input{{Type: "text", Text: text}}, images...)
	}
	return images, notice, nil
}
