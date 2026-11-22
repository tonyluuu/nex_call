package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeControl(t *testing.T, path string, voice bool, restart int) {
	t.Helper()
	body := fmt.Sprintf("{\"voice\":%t,\"restart\":%d}\n", voice, restart)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitControl(t *testing.T, applied <-chan struct{}) {
	t.Helper()
	select {
	case <-applied:
	case <-time.After(2 * time.Second):
		t.Fatal("control file was not applied")
	}
}

func waitRestarts(t *testing.T, f *fakeAssistant, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f.restartCount() == n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("restarts=%d, want %d", f.restartCount(), n)
}

func TestXiaozhiVoiceSwitchAndRestart(t *testing.T) {
	prev := xiaozhiPollEvery
	xiaozhiPollEvery = 15 * time.Millisecond
	t.Cleanup(func() { xiaozhiPollEvery = prev })

	applied := make(chan struct{}, 8)
	hook := afterXiaozhiControl
	afterXiaozhiControl = func() {
		select {
		case applied <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { afterXiaozhiControl = hook })

	path := filepath.Join(t.TempDir(), "xiaozhi-control")
	writeControl(t, path, false, 4)
	voice := &fakeAssistant{paused: true}
	h := start(t, Config{DeviceID: "pi1", Assistant: voice, XiaozhiControl: path})
	waitControl(t, applied)

	h.joinRoom()
	time.Sleep(40 * time.Millisecond)
	if !voice.isPaused() {
		t.Fatal("voice off should stay paused while the room is idle")
	}
	if voice.restartCount() != 0 {
		t.Fatal("stored restart count must not reconnect on startup")
	}

	writeControl(t, path, true, 4)
	waitAssistant(t, voice, false)

	writeControl(t, path, false, 4)
	waitAssistant(t, voice, true)

	writeControl(t, path, true, 5)
	waitAssistant(t, voice, false)
	waitRestarts(t, voice, 1)

	time.Sleep(50 * time.Millisecond)
	if voice.restartCount() != 1 {
		t.Fatalf("same restart count fired %d times", voice.restartCount())
	}
}

func TestReadXiaozhiControlRejectsGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xiaozhi-control")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := readXiaozhiControl(path); ok {
		t.Fatal("broken json should be ignored")
	}
	if _, _, ok := readXiaozhiControl(path + "-missing"); ok {
		t.Fatal("missing file should be ignored")
	}
}
