package xiaozhi

import "sync"

// 上行一帧：48 kHz 的 60 ms，正好是通话 20 ms 帧的 3 倍。
const (
	captureRate = 48000
	uplinkRate  = 16000
	uplinkMs    = 60
	uplinkPCM   = captureRate * uplinkMs / 1000
	playRate    = 48000
	playMax     = playRate // 约 1 秒，再长就丢最旧的，避免越积越迟
)

// collector 把 48 kHz 帧拼成 60 ms 再降到 16 kHz。
type collector struct {
	mu  sync.Mutex
	buf []int16
}

func (c *collector) Add(frame []int16) []int16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf = append(c.buf, frame...)
	if len(c.buf) < uplinkPCM {
		return nil
	}
	chunk := Resample(c.buf[:uplinkPCM], captureRate, uplinkRate)
	c.buf = append([]int16(nil), c.buf[uplinkPCM:]...)
	return chunk
}

func (c *collector) Reset() {
	c.mu.Lock()
	c.buf = nil
	c.mu.Unlock()
}

// pcmQueue 是播放回调读取的 48 kHz 缓冲。Pull 在音频线程里，不能阻塞。
type pcmQueue struct {
	mu  sync.Mutex
	buf []int16
}

func (q *pcmQueue) Write(samples []int16) {
	if len(samples) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.buf = append(q.buf, samples...)
	if extra := len(q.buf) - playMax; extra > 0 {
		q.buf = append([]int16(nil), q.buf[extra:]...)
	}
}

// Pull 填满 out。返回值表示这次刚好把剩余样本取完。
func (q *pcmQueue) Pull(out []int16) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	had := len(q.buf) > 0
	n := copy(out, q.buf)
	q.buf = q.buf[n:]
	for i := n; i < len(out); i++ {
		out[i] = 0
	}
	return had && len(q.buf) == 0
}

func (q *pcmQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.buf)
}

func (q *pcmQueue) Clear() {
	q.mu.Lock()
	q.buf = nil
	q.mu.Unlock()
}
