package canonical

import "encoding/json"

type MediaKind string

const (
	MediaKindImage MediaKind = "image"
	MediaKindAudio MediaKind = "audio"
	MediaKindVideo MediaKind = "video"
	MediaKindFile  MediaKind = "file"
)

type MediaRef struct {
	Kind          MediaKind
	MIMEType      string
	Filename      string
	SizeBytes     int64
	Inline        []byte
	BodyRef       *BodyRef
	SourcePath    string
	ReferenceType string
}

type BodyRef struct {
	SpoolPath string
	SizeBytes int64
	SHA256    string
}

func (m MediaRef) IsValid() bool {
	hasInline := len(m.Inline) > 0
	hasBody := m.BodyRef != nil
	if hasInline && hasBody {
		return false
	}
	return true
}

func (m MediaRef) IsEmpty() bool {
	return len(m.Inline) == 0 && m.BodyRef == nil
}

type Extras = map[string]json.RawMessage
