package canonical

type VideoRequest struct {
	Prompt string

	DurationMillis *int64
	Resolution     string
	FPS            *int
	AspectRatio    string
	Seed           *int64
	SourceImage    *MediaRef
	SourceVideo    *MediaRef
	User           string
	Extras         Extras
}

type VideoResult struct {
	Progress           int64
	Seconds            string
	Size               string
	Prompt             *string
	CompletedAt        *int64
	ExpiresAt          *int64
	RemixedFromVideoID *string
	Error              *VideoError
}

type VideoError struct {
	Code    string
	Message string
}
