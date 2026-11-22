//go:build cgo

package xiaozhi

import (
	"fmt"

	"gopkg.in/hraban/opus.v2"
)

type opusEncoder struct {
	enc *opus.Encoder
	buf []byte
}

func newOpusEncoder() (*opusEncoder, error) {
	enc, err := opus.NewEncoder(uplinkRate, 1, opus.AppVoIP)
	if err != nil {
		return nil, err
	}
	if err := enc.SetBitrate(16000); err != nil {
		return nil, err
	}
	// 静音也要持续发包，服务端靠这路音频做语音活动检测。
	if err := enc.SetDTX(false); err != nil {
		return nil, err
	}
	return &opusEncoder{enc: enc, buf: make([]byte, 1500)}, nil
}

func (e *opusEncoder) Encode(pcm []int16) ([]byte, error) {
	n, err := e.enc.Encode(pcm, e.buf)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]byte, n)
	copy(out, e.buf[:n])
	return out, nil
}

type opusDecoder struct {
	dec  *opus.Decoder
	rate int
	buf  []int16
}

func newOpusDecoder(rate int) (*opusDecoder, error) {
	if rate <= 0 {
		rate = 24000
	}
	dec, err := opus.NewDecoder(rate, 1)
	if err != nil {
		return nil, fmt.Errorf("xiaozhi opus %d: %w", rate, err)
	}
	return &opusDecoder{dec: dec, rate: rate, buf: make([]int16, rate*120/1000)}, nil
}

func (d *opusDecoder) Decode(packet []byte) ([]int16, error) {
	n, err := d.dec.Decode(packet, d.buf)
	if err != nil {
		return nil, err
	}
	out := make([]int16, n)
	copy(out, d.buf[:n])
	return out, nil
}
