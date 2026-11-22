package xiaozhi

// Resample 用线性插值转换采样率。from、to 须为正。
// 长度按 len(in)*to/from 截断，不足一整点的尾部丢掉。
func Resample(in []int16, from, to int) []int16 {
	if len(in) == 0 || from <= 0 || to <= 0 {
		return nil
	}
	if from == to {
		out := make([]int16, len(in))
		copy(out, in)
		return out
	}
	outLen := len(in) * to / from
	if outLen == 0 {
		return nil
	}
	out := make([]int16, outLen)
	for i := range out {
		pos := i * from
		j := pos / to
		frac := pos % to
		a := int32(in[j])
		b := a
		if j+1 < len(in) {
			b = int32(in[j+1])
		}
		v := a
		if frac != 0 {
			v = a + (b-a)*int32(frac)/int32(to)
		}
		switch {
		case v > 32767:
			v = 32767
		case v < -32768:
			v = -32768
		}
		out[i] = int16(v)
	}
	return out
}
