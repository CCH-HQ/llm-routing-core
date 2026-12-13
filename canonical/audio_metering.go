package canonical

type AudioMetering struct {
	Measured             bool
	InputMillis          int64
	InputFormat          string
	SpeechInputChars     int64
	SpeechInputHanChars  int64
	SpeechInputTokens    int64
	SpeechResponseFormat string
}

// SpeechChars handles speech chars.
func (m AudioMetering) SpeechChars(hanDouble bool) int64 {
	if hanDouble {
		return m.SpeechInputChars + m.SpeechInputHanChars
	}
	return m.SpeechInputChars
}
