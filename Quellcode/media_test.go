package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMedia(t *testing.T) {
	s := server(t)
	f := filepath.Join(t.TempDir(), "v.mp4")
	if out, err := exec.Command(ffmpeg(), "-f", "lavfi", "-i", "testsrc=s=161x121:d=1", "-f", "lavfi", "-i", "sine=d=1", "-shortest", f).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	data, _ := os.ReadFile(f)
	for _, target := range []string{"mp4", "mkv", "mov", "webm", "gif", "mp3", "wav", "flac", "m4a", "opus", "ogg"} {
		if j := convertOne(t, s, "v.mp4", data, target); j.Status != "done" {
			t.Errorf("%s: %s\n%s", target, j.Message, j.Log)
		}
	}
}
