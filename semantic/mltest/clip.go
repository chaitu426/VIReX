package mltest

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// MakeClip renders a 14 s, 10 fps clip with solid rectangles the fake ML model understands:
//
//	red   "person": walks in from the left edge at t=3, stops at x=120 at t=7, vanishes at t=10
//	blue  "phone":  in the person's box from t=5 to t=9
//	green "text":   on screen t=0..8
//	the background turns grey at t=7 (a scene cut)
func MakeClip(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	graph := strings.Join([]string{
		"color=c=white:s=320x180:r=10:d=14[bg]",
		"color=c=0xE61414:s=40x80:r=10:d=14[p]",
		"color=c=0x1414E6:s=16x24:r=10:d=14[ph]",
		"color=c=0x14E614:s=120x20:r=10:d=14[tx]",
		"[bg]drawbox=x=0:y=0:w=iw:h=ih:color=gray:t=fill:enable='gte(t,7)'[b1]",
		"[b1][p]overlay=x='if(lt(t,7),(t-3)*30,120)':y=50:enable='between(t,3,10)'[b2]",
		"[b2][ph]overlay=x=130:y=80:enable='between(t,5,9)'[b3]",
		"[b3][tx]overlay=x=180:y=20:enable='between(t,0,8)'[v]",
	}, ";")
	out := filepath.Join(dir, "clip.mp4")
	args := []string{"-v", "error", "-y", "-filter_complex", graph, "-map", "[v]", "-t", "14",
		"-c:v", "libx264", "-crf", "12", "-pix_fmt", "yuv420p", "-g", "20", out}
	if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
	return out
}
