package canonical

type SpeechRequest struct {
	Input string

	Voice string

	Instructions string

	ResponseFormat string

	Speed *float64
}

const (
	TranscriptionTaskTranscribe = "transcribe"
	TranscriptionTaskTranslate  = "translate"
)

type TranscriptionRequest struct {
	Task string

	Audio []byte

	FileName  string
	MediaType string

	Language string
	Prompt   string

	ResponseFormat string
}

type OutputAudioConfig struct {
	Voice  string
	Format string
}

func (r *Request) WantsAudioOutput() bool {
	return r != nil && r.OutputAudio != nil
}
