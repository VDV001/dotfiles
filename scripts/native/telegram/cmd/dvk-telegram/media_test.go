package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVoiceAndImmediateReply(t *testing.T) {
	for _, quoted := range []bool{false, true} {
		t.Run(map[bool]string{false: "voice", true: "reply to voice"}[quoted], func(t *testing.T) {
			item := message{ID: 24, Chat: chat{testOwner, "private"}, From: sender{ID: testOwner}}
			if quoted {
				item.Text = new("Разбери эту запись")
				item.Original = &message{ID: 23, Voice: &attachment{ID: "voice"}, Original: &message{Text: new("дальний ответ")}}
			} else {
				item.Voice = &attachment{ID: "voice"}
			}
			transcriptions := 0
			tools := mediaTools{helper: "synthetic-whisper", run: func(_ context.Context, _ time.Duration, source string, _ int, executable string, args ...string) ([]byte, []byte, error) {
				transcriptions++
				if executable != "synthetic-whisper" || source != "" || len(args) != 1 || filepath.Base(args[0]) != "voice.oga" {
					t.Fatalf("bad helper invocation: %s %v", executable, args)
				}
				if got, err := os.ReadFile(args[0]); err != nil || string(got) != "fixture voice" {
					t.Fatalf("voice data: %q %v", got, err)
				}
				return []byte("Текст записи\n"), nil, nil
			}}
			c, _ := deliver(t, item, tools, func(_ context.Context, file attachment, limit int64) ([]byte, error) {
				if file.ID != "voice" || limit != maxTelegramFile {
					t.Fatalf("unexpected download %s %d", file.ID, limit)
				}
				return []byte("fixture voice"), nil
			}, true)
			want := "Текст записи"
			if quoted {
				want = "Разбери эту запись\n\nИсходное сообщение из Telegram, на которое ты ответил.\n\n" + want
			}
			if transcriptions != 1 || len(c.turns) != 1 || !slices.Equal(c.turns[0], []input{{Type: "text", Text: want}}) {
				t.Fatalf("voice: %d calls, %v", transcriptions, c.turns)
			}
		})
	}
}

func TestWhisperMetalFallback(t *testing.T) {
	model := filepath.Join(t.TempDir(), "synthetic-model")
	t.Setenv("WHISPER_MODEL", model)
	var reports []string
	calls := 0
	audio := filepath.Join(t.TempDir(), "voice.oga")
	tools := mediaTools{helper: "fixture-transcribe", report: func(text string) { reports = append(reports, text) },
		run: func(_ context.Context, _ time.Duration, source string, _ int, executable string, args ...string) ([]byte, []byte, error) {
			calls++
			switch calls {
			case 1:
				if executable != "fixture-transcribe" || !slices.Equal(args, []string{audio}) {
					t.Fatal("helper arguments")
				}
				return nil, []byte("Metal buffer failed"), errors.New("exit status 1")
			case 2:
				if filepath.Base(executable) != "ffmpeg" || source != audio || !slices.Contains(args, "fd:") ||
					!slices.Contains(args, "16000") || !slices.Contains(args, "pcm_s16le") {
					t.Fatal("conversion must use seekable stdin and PCM")
				}
				return nil, nil, nil
			case 3:
				wav := filepath.Join(filepath.Dir(audio), "voice-cpu.wav")
				if filepath.Base(executable) != "whisper-cli" || source != "" || !slices.Equal(args, []string{"-ng", "-m", model, "-l", "ru", "-nt", "-f", wav}) {
					t.Fatal("CPU Whisper arguments")
				}
				return []byte(" текст CPU\n"), nil, nil
			default:
				t.Fatal("unexpected call")
			}
			return nil, nil, nil
		},
	}
	got, err := tools.transcribe(t.Context(), audio)
	if err != nil || got != "текст CPU" || calls != 3 || len(reports) != 1 || !strings.Contains(reports[0], "Metal") {
		t.Fatalf("fallback: %q %v, calls %d, reports %v", got, err, calls, reports)
	}
}

func videoFixture(t *testing.T, name string, args ...string) (string, []byte) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("FFprobe unavailable")
	}
	path := filepath.Join(t.TempDir(), name)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, append([]string{"-nostdin", "-v", "error"}, append(args, path)...)...)
	cmd.Env = childEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture FFmpeg: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestForwardedVideoAndReplyWithFrameAndAudio(t *testing.T) {
	_, data := videoFixture(t, "fixture.mp4", "-f", "lavfi", "-i", "testsrc2=duration=4:size=128x96:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-c:v", "mpeg4", "-c:a", "aac")
	tools := mediaTools{helper: "synthetic-whisper", run: func(ctx context.Context, timeout time.Duration, source string, limit int, executable string, args ...string) ([]byte, []byte, error) {
		if executable != "synthetic-whisper" {
			return runMediaTool(ctx, timeout, source, limit, executable, args...)
		}
		wav, err := os.ReadFile(args[0])
		if err != nil {
			t.Fatal(err)
		}
		if len(wav) < 40 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " ||
			binary.LittleEndian.Uint16(wav[22:]) != 1 || binary.LittleEndian.Uint32(wav[24:]) != 16000 ||
			binary.LittleEndian.Uint16(wav[34:]) != 16 || len(wav) < 120_044 {
			t.Fatal("expected at least 60K mono PCM samples at 16 kHz")
		}
		return []byte("текст из видео"), nil, nil
	}}
	video := photoMessage()
	video.Photo = nil
	video.Video = &attachment{ID: "video"}
	video.Caption += " https://example.invalid/"
	for _, quoted := range []bool{false, true} {
		t.Run(map[bool]string{false: "forward", true: "reply"}[quoted], func(t *testing.T) {
			item := video
			if quoted {
				item = message{ID: 24, Chat: video.Chat, From: video.From, Text: new("Посмотри это"), Original: &video}
			}
			c, replies := deliver(t, item, tools, func(_ context.Context, file attachment, limit int64) ([]byte, error) {
				if file.ID != "video" || limit != maxTelegramFile {
					t.Fatal("unexpected download")
				}
				return data, nil
			}, true)
			if len(c.turns) != 1 || len(c.turns[0]) != 1+maxVideoFrames {
				t.Fatalf("expected one turn with four frames")
			}
			inputs := c.turns[0]
			for _, fragment := range []string{testLink, "https://example.invalid/", "0.0, 1.0, 2.0, 3.0", "текст из видео"} {
				if !strings.Contains(inputs[0].Text, fragment) {
					t.Errorf("missing %q from %s", fragment, inputs[0].Text)
				}
			}
			if quoted && !strings.HasPrefix(inputs[0].Text, "Посмотри это\n\nИсходное сообщение") {
				t.Fatal("lost reply text")
			}
			frames := make(map[string]bool)
			for _, frame := range inputs[1:] {
				if frame.Type != "image" || !strings.HasPrefix(frame.URL, "data:image/jpeg;base64,") {
					t.Fatal("expected JPEG frame")
				}
				frames[frame.URL] = true
			}
			if len(frames) != 4 || len(replies) != 1 || replies[0]["text"] != "готово" {
				t.Fatal("video frames or Telegram reply are incomplete")
			}
		})
	}
}

func TestVideoFormats(t *testing.T) {
	for _, tc := range []struct {
		filename, codec, mime string
		animation, live       bool
	}{
		{"fixture.avi", "mpeg4", "application/octet-stream", false, false},
		{"fixture.ts", "mpeg2video", "application/octet-stream", false, false},
		{"fixture.m2ts", "mpeg2video", "application/octet-stream", false, false},
		{"fixture.flv", "flv", "video/x-flv", false, false},
		{"fixture.gif", "gif", "image/gif", true, false},
		{"live.webm", "libvpx", "", false, true},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			options := []string{"-f", "lavfi", "-i", "testsrc2=duration=2:size=128x96:rate=10", "-c:v", tc.codec}
			if tc.live {
				options = append(options, "-live", "1")
			}
			_, data := videoFixture(t, tc.filename, options...)
			item := photoMessage()
			item.Photo = nil
			file := &attachment{ID: "video", Name: tc.filename, MIME: tc.mime}
			if tc.animation {
				item.Animation = file
			} else {
				item.Document = file
			}
			c, replies := deliver(t, item, mediaTools{run: runMediaTool}, func(context.Context, attachment, int64) ([]byte, error) { return data, nil }, true)
			if len(c.turns) != 1 || len(c.turns[0]) < 2 || !strings.Contains(c.turns[0][0].Text, testLink) {
				t.Fatalf("missing frames or caption, replies: %v", replies)
			}
			if tc.live && (len(c.turns[0]) != 2 || !strings.Contains(c.turns[0][0].Text, "Длительность видео неизвестна")) {
				t.Fatal("expected one frame for unknown duration")
			}
		})
	}
}

func TestUndeliverableVideoAndPlaylistIsolation(t *testing.T) {
	path, _ := videoFixture(t, "fixture.mp4", "-f", "lavfi", "-i", "color=blue:size=128x96:duration=1", "-c:v", "mpeg4")
	playlist := []byte("ffconcat version 1.0\nfile '" + path + "'\n")
	tools := mediaTools{run: runMediaTool, report: func(string) {}}
	if _, _, _, err := tools.video(t.Context(), playlist); err == nil {
		t.Fatal("untrusted playlist was allowed to open another file")
	}
	item := photoMessage()
	item.Photo = nil
	item.Document = &attachment{ID: "invalid", MIME: "video/mp4"}
	c, replies := deliver(t, item, tools, func(context.Context, attachment, int64) ([]byte, error) { return []byte("broken video"), nil }, true)
	if len(c.turns) != 1 || len(c.turns[0]) != 1 || !strings.Contains(c.turns[0][0].Text, testLink) ||
		!strings.Contains(replies[0]["text"].(string), "Видео не удалось передать") {
		t.Fatal("a video error should preserve the caption")
	}
	item.Document, item.Caption, item.CaptionEntities = nil, "", nil
	item.VideoNote = &attachment{ID: "big", Size: maxTelegramFile + 1}
	c, replies = deliver(t, item, tools, func(context.Context, attachment, int64) ([]byte, error) {
		t.Fatal("download exceeded limit")
		return nil, nil
	}, true)
	if len(c.turns) != 0 || len(replies) != 1 || !strings.Contains(replies[0]["text"].(string), "20 МБ") {
		t.Fatal("oversized video note should report failure without a turn")
	}
}

func TestBoundedMediaOutput(t *testing.T) {
	out, _, err := runMediaTool(t.Context(), time.Second, "", 4, "/bin/sh", "-c", "printf 123456789")
	if err == nil || len(out) > 4 {
		t.Fatal("media process output cap did not apply")
	}
	out, _, err = runMediaTool(t.Context(), time.Second, "", 5, "/bin/sh", "-c", "printf 12345")
	if err != nil || !bytes.Equal(out, []byte("12345")) {
		t.Fatalf("output at limit: %q %v", out, err)
	}
}
