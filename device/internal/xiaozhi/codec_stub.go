//go:build !cgo

package xiaozhi

import "errors"

// 本机没有可用的 libopus 时，协议测试仍能编译。真正编解码只在 cgo 构建里。

type opusEncoder struct{}

func newOpusEncoder() (*opusEncoder, error) {
	return nil, errors.New("opus requires cgo")
}

func (e *opusEncoder) Encode([]int16) ([]byte, error) {
	return nil, errors.New("opus requires cgo")
}

type opusDecoder struct {
	rate int
}

func newOpusDecoder(rate int) (*opusDecoder, error) {
	return nil, errors.New("opus requires cgo")
}

func (d *opusDecoder) Decode([]byte) ([]int16, error) {
	return nil, errors.New("opus requires cgo")
}
