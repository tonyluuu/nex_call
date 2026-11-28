package rtc

import (
	"errors"

	"nexcall/device/internal/audio"
)

// OpenAssistantAudio 不进房、只给小智打开声卡：麦克风送给小智，喇叭放小智的声音。
// 和 Join 共用同一块声卡，调用方要保证两者不同时打开。
func OpenAssistantAudio(opts Options) (*audio.Engine, error) {
	a := opts.Assistant
	if a == nil {
		return nil, errors.New("no assistant")
	}
	onFrame := func(pcm []int16) {
		if !a.AcceptCapture() {
			return
		}
		frame := make([]int16, len(pcm))
		copy(frame, pcm)
		a.PushCapture(frame)
	}
	return audio.Open(opts.Audio, onFrame, a.PullPlayback)
}
