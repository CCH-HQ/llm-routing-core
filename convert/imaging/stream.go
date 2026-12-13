// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

const (
	PartialImageKind        = "openai.partial_image"
	PartialFailedKind       = "bytedance.partial_failed"
	NoImageGeneratedMessage = "the upstream model returned no image"
)

type streamCodec interface {
	newStreamDecoder(ep *catgen.Endpoint) structure.StreamDecoder
	newStreamEncoder(ep *catgen.Endpoint) structure.StreamEncoder
}

var streamCodecs = map[string]streamCodec{
	FormatOpenAI: openAIStreamCodec{},
	FormatArk:    arkStreamCodec{},
}

func Streams(format string) bool {
	_, ok := streamCodecs[format]
	return ok
}

type failedDecoder struct{ err error }

func (d failedDecoder) DecodeFrame(structure.Frame, *structure.StreamDecodeOutput) error {
	return d.err
}

func (d failedDecoder) Close(*structure.StreamDecodeOutput) error { return d.err }

type failedEncoder struct{ err error }

func (e failedEncoder) EncodeEvent(*composite.StreamEvent, *structure.StreamEncodeOutput) error {
	return e.err
}
func (e failedEncoder) Close(*structure.StreamEncodeOutput) error { return e.err }

func streamPart(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

func finishPart(u Usage) *composite.StreamEvent {
	p := streamPart(v4.LanguageModelStreamPartTypeFinish)
	p.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	p.SetUsage(u.Composite())
	return p
}

func terminalFrame(ep *catgen.Endpoint, f structure.Frame) bool {
	st := ep.ContentSignal.Stream
	if st == nil {
		return false
	}
	if st.DoneSentinel != "" && bytes.Equal(bytes.TrimSpace(f.Data), []byte(st.DoneSentinel)) {
		return true
	}
	return catalog.ContentFrameTerminates(&ep.ContentSignal, f.Event, f.Data)
}

func imageAsset(image Image, index *int64) *ext.MediaAsset {
	a := &ext.MediaAsset{
		Role:              ext.MediaAssetRoleImage,
		MIMEType:          strPtr(image.MediaType),
		Format:            strPtr(image.OutputFormat),
		Size:              strPtr(image.Size),
		Quality:           strPtr(image.Quality),
		Background:        strPtr(image.Background),
		UpstreamExpiresAt: clonePtr(image.ExpiresAt),
		Index:             index,
	}
	if image.Width > 0 {
		a.Width = ptr(int64(image.Width))
	}
	if image.Height > 0 {
		a.Height = ptr(int64(image.Height))
	}
	return a
}

func imagePart(image Image, index *int64) *composite.StreamEvent {
	p := streamPart(v4.LanguageModelStreamPartTypeFile)
	p.MediaType = ptr(image.MediaType)
	if image.URL != "" {
		p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeURL, URL: ptr(image.URL)}
	} else {
		p.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: image.Data}
	}
	p.Ext = &composite.StreamExt{MediaAsset: imageAsset(image, index)}
	return p
}

var (
	errNoStreamImageRef = errors.New("imaging: stream images carried by reference are not supported")
	errNoStreamImageURL = errors.New("imaging: OpenAI image streams require base64 image data")
)

func streamImageOf(evt *composite.StreamEvent) (Image, bool, error) {
	g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
	if !ok {
		return Image{}, false, nil
	}
	if evt.Data.DataRef != nil {
		return Image{}, false, errNoStreamImageRef
	}
	image := Image{MediaType: g.MediaType}
	if evt.Data.Type == v4.LanguageModelStreamPartDataTypeURL {
		image.URL = g.URL
	} else {
		image.Data = g.Base64
	}
	if evt.Ext != nil && evt.Ext.MediaAsset != nil {
		a := evt.Ext.MediaAsset
		image.Size, image.Quality, image.Background, image.OutputFormat = str(a.Size), str(a.Quality), str(a.Background), str(a.Format)
		image.Width, image.Height = int(deref(a.Width)), int(deref(a.Height))
		image.ExpiresAt = clonePtr(a.UpstreamExpiresAt)
	}
	return image, true, nil
}

func finishUsage(out *structure.StreamDecodeOutput, u Usage) error {
	c := u.Composite()
	tokens, err := structure.MarshalRaw(c.Tokens)
	if err != nil {
		return err
	}
	out.SetFinish("usage", tokens)
	x, err := structure.MarshalRaw(c.Ext)
	if err != nil {
		return err
	}
	if string(x) == "{}" {
		x = nil
	}
	out.SetFinish("ext.UsageExtension", x)
	return nil
}

func streamErrorOf(raw json.RawMessage) (message, kind string) {
	v := gjson.ParseBytes(raw)
	message = v.Get("message").String()
	if message == "" {
		message = v.Get("error.message").String()
	}
	if message == "" && v.Type == gjson.String {
		message = v.Str
	}
	kind = v.Get("type").String()
	if kind == "" {
		kind = v.Get("error.type").String()
	}
	return message, kind
}

// ---------------------------------------------------------------- OpenAI Images

type openAIStreamCodec struct{}

func (openAIStreamCodec) newStreamDecoder(*catgen.Endpoint) structure.StreamDecoder {
	return &openAIImageStreamDecoder{}
}

func (openAIStreamCodec) newStreamEncoder(ep *catgen.Endpoint) structure.StreamEncoder {
	return &openAIImageStreamEncoder{ep: ep}
}

const (
	imageGenerationEventPrefix = "image_generation."
	imageEditEventPrefix       = "image_edit."
)

func isOpenAIImageEvent(kind string) bool {
	return strings.HasPrefix(kind, imageGenerationEventPrefix) || strings.HasPrefix(kind, imageEditEventPrefix)
}

// StreamEventKind handles stream event kind.
func StreamEventKind(event string, data []byte) string {
	if t := gjson.GetBytes(data, "type"); t.Type == gjson.String && t.Str != "" {
		return t.Str
	}
	return event
}

type oaiImageStreamFrame struct {
	Type              string         `json:"type"`
	B64JSON           string         `json:"b64_json"`
	PartialImageIndex *int           `json:"partial_image_index"`
	Size              string         `json:"size"`
	Quality           string         `json:"quality"`
	Background        string         `json:"background"`
	OutputFormat      string         `json:"output_format"`
	CreatedAt         int64          `json:"created_at"`
	Usage             *oaiImageUsage `json:"usage"`
}

type oaiImageStreamCompleted struct {
	Type         string         `json:"type"`
	B64JSON      string         `json:"b64_json"`
	CreatedAt    int64          `json:"created_at"`
	Size         string         `json:"size"`
	Quality      string         `json:"quality"`
	Background   string         `json:"background"`
	OutputFormat string         `json:"output_format"`
	Usage        *oaiImageUsage `json:"usage"`
}

type openAIImageStreamDecoder struct {
	usage    Usage
	done     bool
	sawError bool
}

func (d *openAIImageStreamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if d.done {
		return nil
	}
	if string(f.Data) == "[DONE]" {
		d.done = true
		if !d.sawError {
			out.Events = append(out.Events, finishPart(d.usage))
		}
		return nil
	}
	if !gjson.ValidBytes(f.Data) {
		d.sawError = true
		return errors.New("openai decode image stream: the frame is not valid JSON")
	}
	kind := StreamEventKind(f.Event, f.Data)
	if isOpenAIImageEvent(kind) {
		if err := d.decodeImageEvent(kind, f, out); err != nil {
			d.sawError = true
			return err
		}
	} else if e := gjson.GetBytes(f.Data, "error"); e.Exists() && e.Type != gjson.Null {
		d.sawError = true
		p := streamPart(v4.LanguageModelStreamPartTypeError)
		p.Error = json.RawMessage(e.Raw)
		out.Events = append(out.Events, p)
	}
	return nil
}

func (d *openAIImageStreamDecoder) decodeImageEvent(kind string, f structure.Frame, out *structure.StreamDecodeOutput) error {
	var raw oaiImageStreamFrame
	if err := sonic.UnmarshalString(jsonview.Of(f.Data), &raw); err != nil {
		return fmt.Errorf("openai decode image stream: %w", err)
	}
	switch {
	case strings.HasSuffix(kind, ".partial_image"):
		out.Events = append(out.Events, openAIPartialImagePart(raw))
	case strings.HasSuffix(kind, ".completed"):
		image := Image{Data: raw.B64JSON, MediaType: MediaType(raw.OutputFormat, raw.B64JSON), Quality: raw.Quality, Size: raw.Size, Background: raw.Background, OutputFormat: raw.OutputFormat}
		if w, h, ok := DecodeDimensions(raw.B64JSON); ok {
			image.Width, image.Height = int(w), int(h)
		}
		d.usage = SumUsage(d.usage, openAIImageUsage(raw.Usage, []Image{image}, raw.Size, raw.Quality))
		if err := finishUsage(out, d.usage); err != nil {
			return err
		}
		if raw.B64JSON != "" {
			out.Events = append(out.Events, imagePart(image, nil))
		}
	}
	return nil
}

func (d *openAIImageStreamDecoder) Close(out *structure.StreamDecodeOutput) error {
	if !d.done && !d.sawError {
		d.done = true
		out.Events = append(out.Events, finishPart(d.usage))
	}
	return nil
}

func openAIPartialImagePart(raw oaiImageStreamFrame) *composite.StreamEvent {
	p := streamPart(v4.LanguageModelStreamPartTypeCustom)
	p.Kind = ptr(PartialImageKind)
	mediaType := MediaType(raw.OutputFormat, raw.B64JSON)
	index := int64PtrOf(raw.PartialImageIndex)
	x := &composite.StreamExt{MediaAsset: imageAsset(Image{MediaType: mediaType, OutputFormat: raw.OutputFormat, Size: raw.Size, Quality: raw.Quality, Background: raw.Background}, index)}
	if raw.B64JSON != "" {
		x.BinaryDelta = &ext.BinaryDelta{Data: raw.B64JSON, MediaType: mediaType, Index: clonePtr(index)}
	}
	p.Ext = x
	return p
}

type openAIImageStreamEncoder struct {
	ep       *catgen.Endpoint
	images   []Image
	finished bool
}

func (e *openAIImageStreamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if e.finished {
		return nil
	}
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeError:
		e.finished = true
		message, kind := streamErrorOf(evt.Error)
		return writeImagesStreamError(out, firstNonEmpty(message, "stream failed"), firstNonEmpty(kind, "api_error"))
	case v4.LanguageModelStreamPartTypeFile:
		image, ok, err := streamImageOf(evt)
		if err != nil {
			return err
		}
		if ok {
			if StripDataURL(image.Data) == "" {
				return errNoStreamImageURL
			}
			e.images = append(e.images, image)
		}
	case v4.LanguageModelStreamPartTypeFinish:
		e.finished = true
		if len(e.images) == 0 {
			return writeImagesStreamError(out, NoImageGeneratedMessage, "upstream_error")
		}
		u, _ := evt.Usage()
		kind := imageGenerationEventPrefix + "completed"
		if e.ep.Operation == OperationEdit {
			kind = imageEditEventPrefix + "completed"
		}
		now := time.Now().Unix()
		for i, image := range e.images {
			b64 := StripDataURL(image.Data)
			if b64 == "" {
				return errNoStreamImageURL
			}
			c := oaiImageStreamCompleted{
				Type:         kind,
				B64JSON:      b64,
				CreatedAt:    now,
				Size:         firstNonEmpty(image.Size, sizeOf(image), "auto"),
				Quality:      firstNonEmpty(image.Quality, "auto"),
				Background:   firstNonEmpty(image.Background, "auto"),
				OutputFormat: firstNonEmpty(image.OutputFormat, FormatOf(image.MediaType), "png"),
				Usage:        encodeOpenAIImageUsage(Usage{}),
			}
			if i == len(e.images)-1 {
				c.Usage = encodeOpenAIImageUsage(usageFromComposite(u))
			}
			data, err := sonic.Marshal(c)
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Event: kind, Data: data})
		}
	}
	return nil
}

func (e *openAIImageStreamEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

func writeImagesStreamError(out *structure.StreamEncodeOutput, message, kind string) error {
	data, err := sonic.Marshal(map[string]any{"error": map[string]any{"code": nil, "message": message, "param": nil, "type": kind}})
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Event: "error", Data: data})
	return nil
}

type arkStreamCodec struct{}

func (arkStreamCodec) newStreamDecoder(ep *catgen.Endpoint) structure.StreamDecoder {
	return &arkImageStreamDecoder{ep: ep}
}

func (arkStreamCodec) newStreamEncoder(*catgen.Endpoint) structure.StreamEncoder {
	return &arkImageStreamEncoder{}
}

const (
	arkEventPartialSucceeded = "image_generation.partial_succeeded"
	arkEventPartialFailed    = "image_generation.partial_failed"
	arkEventCompleted        = "image_generation.completed"
)

type arkStreamFrame struct {
	Type       string    `json:"type"`
	Model      string    `json:"model,omitempty"`
	Created    int64     `json:"created,omitempty"`
	ImageIndex int       `json:"image_index"`
	URL        string    `json:"url,omitempty"`
	B64JSON    string    `json:"b64_json,omitempty"`
	Size       string    `json:"size,omitempty"`
	Usage      *arkUsage `json:"usage,omitempty"`
	Error      *arkError `json:"error,omitempty"`
}

type arkPartialSucceededOut struct {
	Type       string `json:"type"`
	Model      string `json:"model"`
	Created    int64  `json:"created"`
	ImageIndex int    `json:"image_index"`
	URL        string `json:"url,omitempty"`
	B64JSON    string `json:"b64_json,omitempty"`
	Size       string `json:"size"`
}

type arkCompletedOut struct {
	Type    string    `json:"type"`
	Model   string    `json:"model,omitempty"`
	Created int64     `json:"created,omitempty"`
	Usage   *arkUsage `json:"usage,omitempty"`
}

type arkImageStreamDecoder struct {
	ep       *catgen.Endpoint
	usage    Usage
	model    string
	done     bool
	sawError bool
}

type arkFrameOutcome uint8

const (
	arkFrameContinue arkFrameOutcome = iota
	arkFrameCompleted
	arkFrameFailed
)

func (d *arkImageStreamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if d.done {
		return nil
	}
	outcome := arkFrameContinue
	if !bytes.Equal(bytes.TrimSpace(f.Data), []byte("[DONE]")) {
		var err error
		if outcome, err = d.decode(f, out); err != nil {
			d.sawError = true
			return err
		}
	}
	if outcome == arkFrameFailed {
		d.sawError = true
		return nil
	}
	if !d.sawError && (outcome == arkFrameCompleted || (outcome == arkFrameContinue && terminalFrame(d.ep, f))) {
		d.done = true
		out.Events = append(out.Events, finishPart(d.usage))
	}
	return nil
}

func (d *arkImageStreamDecoder) decode(f structure.Frame, out *structure.StreamDecodeOutput) (arkFrameOutcome, error) {
	if !gjson.ValidBytes(f.Data) {
		return arkFrameContinue, errors.New("ark image stream event: the frame is not valid JSON")
	}
	var raw arkStreamFrame
	if err := sonic.UnmarshalString(jsonview.Of(f.Data), &raw); err != nil {
		return arkFrameContinue, fmt.Errorf("ark image stream event: %w", err)
	}
	if raw.Model != "" && raw.Model != d.model {
		d.model = raw.Model
		meta := streamPart(v4.LanguageModelStreamPartTypeResponseMetadata)
		meta.ModelID = ptr(raw.Model)
		out.Events = append(out.Events, meta)
	}
	switch StreamEventKind(f.Event, f.Data) {
	case arkEventPartialSucceeded:
		var image Image
		switch {
		case raw.B64JSON != "":
			image = base64Image(raw.B64JSON, "")
		case raw.URL != "":
			image = urlImage(raw.URL, "", raw.Created, arkResultTTL)
		default:

			return arkFrameContinue, nil
		}
		image.Size = raw.Size
		d.usage = SumUsage(d.usage, imagesUsage([]Image{image}, "", ""))
		if err := finishUsage(out, d.usage); err != nil {
			return arkFrameContinue, err
		}
		out.Events = append(out.Events, imagePart(image, ptr(int64(raw.ImageIndex))))
	case arkEventPartialFailed:
		reason := ""
		if raw.Error != nil {
			reason = raw.Error.Code + ": " + raw.Error.Message
		}
		p := streamPart(v4.LanguageModelStreamPartTypeCustom)
		p.Kind = ptr(PartialFailedKind)
		p.Ext = &composite.StreamExt{Audit: &ext.Audit{FieldAudit: []ext.AuditFieldAudit{{
			Direction:   ptr("response"),
			Kind:        ptr(AuditImageNotDelivered),
			Surface:     ptr("stream"),
			EndpointKey: ptr(d.ep.Key),
			WirePath:    fmt.Sprintf("$.image_index=%d", raw.ImageIndex),
			Reason:      ptr(reason),
		}}}}
		out.Events = append(out.Events, p)
	case arkEventCompleted:
		if raw.Error != nil {
			return arkErrorPart(raw.Error, out)
		}
		if raw.Usage != nil {
			d.usage.OutputTokens = max(d.usage.OutputTokens, raw.Usage.OutputTokens)
			d.usage.ImageOutputTokens = max(d.usage.ImageOutputTokens, raw.Usage.OutputTokens)
			d.usage.TotalTokens = max(d.usage.TotalTokens, raw.Usage.TotalTokens)
			if err := finishUsage(out, d.usage); err != nil {
				return arkFrameContinue, err
			}
		}
		return arkFrameCompleted, nil
	default:
		if raw.Error != nil {
			return arkErrorPart(raw.Error, out)
		}
	}
	return arkFrameContinue, nil
}

func (d *arkImageStreamDecoder) Close(out *structure.StreamDecodeOutput) error {
	if !d.done && !d.sawError {
		d.done = true
		out.Events = append(out.Events, finishPart(d.usage))
	}
	return nil
}

func arkErrorPart(e *arkError, out *structure.StreamDecodeOutput) (arkFrameOutcome, error) {
	raw, err := sonic.Marshal(arkError{Code: e.Code, Message: e.Message, Type: firstNonEmpty(e.Type, e.Code)})
	if err != nil {
		return arkFrameContinue, err
	}
	p := streamPart(v4.LanguageModelStreamPartTypeError)
	p.Error = raw
	out.Events = append(out.Events, p)
	return arkFrameFailed, nil
}

type arkImageStreamEncoder struct {
	index    int
	model    string
	finished bool
}

func (e *arkImageStreamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	if e.finished {
		return nil
	}
	if m := structure.ResponseModel(evt); m != "" {
		e.model = m
	}
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeFile:
		image, ok, err := streamImageOf(evt)
		if err != nil || !ok {
			return err
		}
		item := arkPartialSucceededOut{Type: arkEventPartialSucceeded, Model: e.model, Created: time.Now().Unix(), ImageIndex: e.index, Size: pixelSize(image)}
		if image.Data != "" {
			item.B64JSON = StripDataURL(image.Data)
		} else {
			item.URL = image.URL
		}
		data, err := sonic.Marshal(item)
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Event: arkEventPartialSucceeded, Data: data})
		e.index++
	case v4.LanguageModelStreamPartTypeError:
		e.finished = true
		ce := arkError{Code: "InternalServiceError", Message: "upstream stream failed", Type: "InternalServerError"}
		if len(evt.Error) > 0 {
			ce.Message, ce.Type = streamErrorOf(evt.Error)
			ce.Code = firstNonEmpty(ce.Type, "InternalServiceError")
		}
		data, err := sonic.Marshal(map[string]any{"error": ce})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Event: "error", Data: data})
	case v4.LanguageModelStreamPartTypeFinish:
		e.finished = true
		u, _ := evt.Usage()
		usage := usageFromComposite(u)
		done := arkCompletedOut{Type: arkEventCompleted, Model: e.model, Created: time.Now().Unix(), Usage: &arkUsage{GeneratedImages: int64(e.index), OutputTokens: usage.OutputTokens, TotalTokens: usage.InputTokens + usage.OutputTokens}}
		data, err := sonic.Marshal(done)
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Event: arkEventCompleted, Data: data}, structure.Frame{Data: []byte("[DONE]")})
	}
	return nil
}

func (e *arkImageStreamEncoder) Close(*structure.StreamEncodeOutput) error { return nil }
