//go:build (!amd64 && !arm64) || go1.28 || !go1.17 || (arm64 && !go1.20)

package protocol

// DecodeErrorWithoutContent decodes error without content from wire format.
func DecodeErrorWithoutContent(err error) error {
	return err
}
