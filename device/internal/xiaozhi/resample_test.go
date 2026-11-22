package xiaozhi

import (
	"math"
	"testing"
)

func TestResampleLengthAndEnergy(t *testing.T) {
	const n = 2880 // 60 ms at 48 kHz
	down := make([]int16, n)
	for i := range down {
		down[i] = int16(8000 * math.Sin(2*math.Pi*200*float64(i)/48000))
	}
	got := Resample(down, 48000, 16000)
	if len(got) != 960 {
		t.Fatalf("48k->16k length %d", len(got))
	}
	if ratio := rms(got) / rms(down); ratio < 0.9 || ratio > 1.1 {
		t.Fatalf("48k->16k energy ratio %v", ratio)
	}

	const upN = 1440 // 60 ms at 24 kHz
	up := make([]int16, upN)
	for i := range up {
		up[i] = int16(6000 * math.Sin(2*math.Pi*200*float64(i)/24000))
	}
	got = Resample(up, 24000, 48000)
	if len(got) != 2880 {
		t.Fatalf("24k->48k length %d", len(got))
	}
	if ratio := rms(got) / rms(up); ratio < 0.9 || ratio > 1.1 {
		t.Fatalf("24k->48k energy ratio %v", ratio)
	}

	flat := make([]int16, 480)
	for i := range flat {
		flat[i] = 1000
	}
	got = Resample(flat, 48000, 16000)
	if len(got) != 160 {
		t.Fatalf("constant length %d", len(got))
	}
	for _, s := range got {
		if s != 1000 {
			t.Fatalf("constant sample %d", s)
		}
	}
}

func rms(pcm []int16) float64 {
	if len(pcm) == 0 {
		return 0
	}
	var sum float64
	for _, s := range pcm {
		v := float64(s)
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(pcm)))
}

func TestPlaybackQueueDrainsOnce(t *testing.T) {
	var q pcmQueue
	q.Write([]int16{1, 2})
	out := make([]int16, 4)
	if !q.Pull(out) {
		t.Fatal("expected the queue to empty")
	}
	if out[0] != 1 || out[1] != 2 || out[2] != 0 || out[3] != 0 {
		t.Fatalf("samples %v", out)
	}
	if q.Pull(out) {
		t.Fatal("empty queue should not report a fresh drain")
	}
	q.Write([]int16{3, 4, 5, 6, 7})
	if q.Pull(out) {
		t.Fatal("leftover samples should stay queued")
	}
	if q.Len() != 1 || out[0] != 3 {
		t.Fatalf("len %d out %v", q.Len(), out)
	}
	q.Clear()
	if q.Len() != 0 {
		t.Fatal("clear")
	}
}

func TestCollectorFrames(t *testing.T) {
	var c collector
	frame := make([]int16, 960) // 20 ms at 48 kHz
	for i := range frame {
		frame[i] = 1000
	}
	if c.Add(frame) != nil || c.Add(frame) != nil {
		t.Fatal("should wait for 60 ms")
	}
	got := c.Add(frame)
	if len(got) != 960 {
		t.Fatalf("uplink samples %d", len(got))
	}
	for _, s := range got {
		if s != 1000 {
			t.Fatalf("sample %d", s)
		}
	}
}
