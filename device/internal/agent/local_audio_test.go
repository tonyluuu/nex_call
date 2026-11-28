package agent

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nexcall/device/internal/signal"
)

type fakeLocal struct {
	mu     sync.Mutex
	fail   bool
	opens  int
	closes int
}

func (f *fakeLocal) open() (LocalAudio, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return nil, errors.New("no sound card")
	}
	f.opens++
	return localHandle{f}, nil
}

type localHandle struct{ f *fakeLocal }

func (h localHandle) Close() {
	h.f.mu.Lock()
	h.f.closes++
	h.f.mu.Unlock()
}

func (f *fakeLocal) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens, f.closes
}

func (f *fakeLocal) setFail(v bool) {
	f.mu.Lock()
	f.fail = v
	f.mu.Unlock()
}

func waitLocal(t *testing.T, f *fakeLocal, opens, closes int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if o, c := f.counts(); o == opens && c == closes {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	o, c := f.counts()
	t.Fatalf("local opens=%d closes=%d, want %d/%d", o, c, opens, closes)
}

func TestXiaozhiTalksWithoutSignalServer(t *testing.T) {
	local := &fakeLocal{}
	voice := &fakeAssistant{paused: true}
	h := start(t, Config{DeviceID: "pi1", Assistant: voice, OpenLocalAudio: local.open})

	// 刚连上信令、还没进房时就有本地声卡
	waitLocal(t, local, 1, 0)
	waitAssistant(t, voice, false)

	// 进房前让出声卡，之后小智走通话媒体
	h.joinRoom()
	waitLocal(t, local, 1, 1)
	waitAssistant(t, voice, false)

	// 有人进房：小智停，本地声卡也不开
	h.media.occ <- 1
	waitAssistant(t, voice, true)
	h.media.occ <- 0
	waitAssistant(t, voice, false)
	waitLocal(t, local, 1, 1)

	// 信令断了：媒体关闭，换回本地声卡继续对话
	h.msgs <- signal.Message{Type: signal.EventDisconnected}
	h.wait(Offline)
	waitLocal(t, local, 2, 1)
	waitAssistant(t, voice, false)
}

func TestLocalAudioFollowsVoiceSwitch(t *testing.T) {
	prev := xiaozhiPollEvery
	xiaozhiPollEvery = 15 * time.Millisecond
	t.Cleanup(func() { xiaozhiPollEvery = prev })

	path := filepath.Join(t.TempDir(), "xiaozhi-control")
	writeControl(t, path, false, 0)
	local := &fakeLocal{}
	voice := &fakeAssistant{paused: true}
	h := start(t, Config{DeviceID: "pi1", Assistant: voice, XiaozhiControl: path, OpenLocalAudio: local.open})
	h.msgs <- signal.Message{Type: signal.EventDisconnected}
	h.wait(Offline)

	time.Sleep(60 * time.Millisecond)
	if o, _ := local.counts(); o != 0 {
		t.Fatal("voice off must not open the sound card")
	}
	if !voice.isPaused() {
		t.Fatal("voice off should stay paused")
	}

	writeControl(t, path, true, 0)
	waitLocal(t, local, 1, 0)
	waitAssistant(t, voice, false)

	writeControl(t, path, false, 0)
	waitLocal(t, local, 1, 1)
	waitAssistant(t, voice, true)
}

func TestLocalAudioRetriesAfterFailure(t *testing.T) {
	prevPoll, prevRetry := xiaozhiPollEvery, localAudioRetry
	xiaozhiPollEvery, localAudioRetry = 10*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { xiaozhiPollEvery, localAudioRetry = prevPoll, prevRetry })

	path := filepath.Join(t.TempDir(), "xiaozhi-control")
	writeControl(t, path, true, 0)
	local := &fakeLocal{fail: true}
	voice := &fakeAssistant{paused: true}
	h := start(t, Config{DeviceID: "pi1", Assistant: voice, XiaozhiControl: path, OpenLocalAudio: local.open})
	h.msgs <- signal.Message{Type: signal.EventDisconnected}
	h.wait(Offline)

	time.Sleep(30 * time.Millisecond)
	if !voice.isPaused() {
		t.Fatal("no sound card, xiaozhi should stay paused")
	}
	local.setFail(false)
	waitLocal(t, local, 1, 0)
	waitAssistant(t, voice, false)
}
