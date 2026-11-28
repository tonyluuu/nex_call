package agent

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"nexcall/device/internal/signal"
)

type linkLog struct {
	mu  sync.Mutex
	got []string
}

func (l *linkLog) add(signal bool, room string) {
	l.mu.Lock()
	l.got = append(l.got, fmt.Sprintf("%t/%s", signal, room))
	l.mu.Unlock()
}

func (l *linkLog) wait(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		got := strings.Join(l.got, " ")
		l.mu.Unlock()
		if got == strings.Join(want, " ") {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t.Fatalf("links %v, want %v", l.got, want)
}

func TestLinkReportsSignalAndRoom(t *testing.T) {
	links := &linkLog{}
	h := start(t, Config{DeviceID: "pi1", OnLink: links.add})
	links.wait(t, "false/none", "true/none")

	h.joinRoom()
	links.wait(t, "false/none", "true/none", "true/joining", "true/joined")

	close(h.media.done)
	links.wait(t, "false/none", "true/none", "true/joining", "true/joined", "true/none")

	h.msgs <- signal.Message{Type: signal.EventDisconnected}
	links.wait(t, "false/none", "true/none", "true/joining", "true/joined", "true/none", "false/none")
}

func TestLinkReportsJoinFailure(t *testing.T) {
	links := &linkLog{}
	h := start(t, Config{DeviceID: "pi1", OnLink: links.add})
	h.joinErr = errors.New("livekit down")
	h.joinRoom()
	links.wait(t, "false/none", "true/none", "true/joining")
}
