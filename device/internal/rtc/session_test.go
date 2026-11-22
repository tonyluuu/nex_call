package rtc

import (
	"testing"

	"nexcall/device/internal/playout"
)

type memAssistant struct {
	accept bool
	frames int
	play   []int16
	pulled int
}

func (m *memAssistant) AcceptCapture() bool { return m.accept }
func (m *memAssistant) PushCapture(pcm []int16) {
	if len(pcm) > 0 {
		m.frames++
	}
}
func (m *memAssistant) PullPlayback(out []int16) {
	m.pulled++
	n := copy(out, m.play)
	m.play = m.play[n:]
	for i := n; i < len(out); i++ {
		out[i] = 0
	}
}

type stubDec struct{}

func (stubDec) Decode([]byte) ([]int16, error)    { return []int16{7, 7}, nil }
func (stubDec) DecodeFEC([]byte) ([]int16, error) { return []int16{0, 0}, nil }
func (stubDec) DecodePLC() ([]int16, error)       { return []int16{0, 0}, nil }

func TestCaptureAndPlaybackGoToAssistantOnlyWhenIdle(t *testing.T) {
	assistant := &memAssistant{accept: true, play: []int16{4, 5, 6, 7}}
	s := &Session{
		opts:    Options{Assistant: assistant},
		players: map[string]*playout.Player{},
	}
	s.onCaptureFrame([]int16{1, 2, 3, 4})
	if assistant.frames != 1 {
		t.Fatalf("frames %d", assistant.frames)
	}

	out := make([]int16, 4)
	s.pull(out)
	if out[0] != 4 || out[3] != 7 {
		t.Fatalf("playback %v", out)
	}

	s.held.Store(true)
	assistant.play = []int16{9, 9, 9, 9}
	s.pull(out)
	if out[0] != 0 || assistant.pulled != 1 {
		t.Fatalf("held playback %v pulled %d", out, assistant.pulled)
	}
	if len(assistant.play) != 4 {
		t.Fatal("held should not consume xiaozhi audio")
	}

	s.held.Store(false)
	assistant.accept = false
	s.onCaptureFrame([]int16{1})
	if assistant.frames != 1 {
		t.Fatal("should not capture while xiaozhi is paused or speaking")
	}

	s.players["remote"] = playout.New(stubDec{}, 2, 1, 4)
	assistant.play = []int16{5, 5}
	out = make([]int16, 2)
	before := assistant.pulled
	s.pull(out)
	if assistant.pulled != before {
		t.Fatal("remote audio should not mix xiaozhi")
	}
	if out[0] != 0 || out[1] != 0 {
		t.Fatalf("empty remote buffer played %v", out)
	}
}
