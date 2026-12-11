package vision

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFFmpegArgsPerOS(t *testing.T) {
	s := Size{1280, 720, 15}
	base := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-nostats", "-fflags", "nobuffer", "-flags", "low_delay"}
	out := func(filters string) []string { return []string{"-an", "-vf", filters, "-f", "rawvideo", "pipe:1"} }
	for _, c := range []struct {
		goos string
		dev  Device
		want []string
	}{
		{"linux", Device{Input: "/dev/v4l/by-path/usb-0:1-video-index0", Number: -1}, slices.Concat(
			[]string{"-hide_banner", "-loglevel", "info", "-nostdin", "-nostats", "-fflags", "nobuffer", "-flags", "low_delay"},
			[]string{"-f", "v4l2", "-input_format", "mjpeg", "-video_size", "1280x720", "-framerate", "30", "-ts", "mono2abs", "-copyts", "-i", "/dev/v4l/by-path/usb-0:1-video-index0"},
			out("showinfo,fps=15,scale=1280:720,format=gray"))},
		{"windows", Device{Input: "video=USB Camera", Number: 2}, slices.Concat(base,
			[]string{"-f", "dshow", "-rtbufsize", "64M", "-vcodec", "mjpeg", "-video_size", "1280x720", "-framerate", "30", "-video_device_number", "2", "-i", "video=USB Camera"},
			out("fps=15,scale=1280:720,format=gray"))},
		{"darwin", Device{Input: "0:none", Number: -1}, slices.Concat(base,
			[]string{"-f", "avfoundation", "-video_size", "1280x720", "-framerate", "30", "-i", "0:none"},
			out("fps=15,scale=1280:720,format=gray"))},
	} {
		if got := ffmpegArgs(c.goos, c.dev, s); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.goos, got, c.want)
		}
	}
}

// ffmpeg's showinfo lines carry the cameras' capture times (pts in microseconds; pts_time is
// printed too coarsely, as on the owner's Pi: pts_time:1.79684e+09); anything else is kept for an
// error.
func TestFFmpegLogMeasuresTheDelay(t *testing.T) {
	c := newCamera(Device{}, Size{4, 2, 1})
	l := &ffmpegLog{onFrame: c.taken}
	taken := time.Now().Add(-150 * time.Millisecond).UnixMicro()
	fmt.Fprintf(l, "[Parsed_showinfo_0 @ 0x55] n:   7 pts:%d pts_time:1.79684e+09 pos: -1 fmt:yuvj422p\n", taken)
	fmt.Fprintf(l, "[Parsed_showinfo_0 @ 0x55] n:   8 pts:\n") // nothing to read: ignored
	l.Write([]byte("[video4linux2 @ 0x1] Cannot open video device: busy\n"))
	if d := c.Delay(); d < 140*time.Millisecond || d > 400*time.Millisecond {
		t.Errorf("delay %v, want about 150 ms", d)
	}
	if got := l.String(); !strings.Contains(got, "Cannot open") || strings.Contains(got, "showinfo") {
		t.Errorf("error tail %q", got)
	}
}

func TestParseDevices(t *testing.T) {
	dshow := `[dshow @ 0x1] "USB Camera" (video)
[dshow @ 0x1]   Alternative name "@device_pnp_\\?\usb#1"
[dshow @ 0x1] "USB Camera" (video)
[dshow @ 0x1] "Microphone (USB Audio)" (audio)
[dshow @ 0x1] "USB Camera" (video)`
	got := parseDshow(dshow)
	if len(got) != 3 || got[2].Number != 2 || got[0].Input != "video=USB Camera" {
		t.Errorf("dshow: %+v", got)
	}
	avf := `[AVFoundation indev @ 0x1] AVFoundation video devices:
[AVFoundation indev @ 0x1] [0] FaceTime HD Camera
[AVFoundation indev @ 0x1] [1] USB Camera
[AVFoundation indev @ 0x1] [2] Capture screen 0
[AVFoundation indev @ 0x1] AVFoundation audio devices:
[AVFoundation indev @ 0x1] [0] MacBook Pro Microphone`
	if got := parseAVFoundation(avf); len(got) != 2 || got[1].Input != "1:none" || got[1].Name != "USB Camera" {
		t.Errorf("avfoundation: %+v", got)
	}
}

func TestCameraSplitsFrames(t *testing.T) {
	c := newCamera(Device{}, Size{4, 2, 1})
	frames := make([]byte, 0, 16)
	for i := range 16 {
		frames = append(frames, byte(i))
	}
	if err := c.read(bytes.NewReader(frames)); err != io.EOF {
		t.Fatalf("read: %v", err)
	}
	if img, _ := c.Latest(); img == nil || img.Pix[0] != 8 || img.Pix[7] != 15 {
		t.Errorf("latest frame %v", img)
	}
}

// The real ffmpeg on its own test pattern: the command line and the pipe work end to end.
func TestCameraStreamsFromFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cam, err := openWith(ctx, "lavfi", Device{Input: "testsrc=size=64x36:rate=30"}, Size{64, 36, 10})
	if err != nil {
		t.Fatal(err)
	}
	shot, err := NewLive(ctx, []*Camera{cam}, 50*time.Millisecond).Next()
	if err != nil {
		t.Fatal(err)
	}
	if b := shot.View[0].Rect; b.Dx() != 64 || b.Dy() != 36 {
		t.Errorf("frame %v", b)
	}
}
