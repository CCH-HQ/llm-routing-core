// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

var updateGolden = flag.Bool("update", false, "rewrite the client codec golden files")

const (
	goldenPublicID = "cchp_01JAKQ9V4G8E2N6X5W7Y3Z1T0R"
	goldenModel    = "veo-3.1-generate-preview"
	goldenBase     = "https://gw.example.com"

	upstreamMarker = "upstream.example.net"
)

var clientEndpoints = map[string][]AnswerRole{
	"openai.video.generate":            {AnswerSubmit, AnswerGet, AnswerDelete},
	"openai.video.remix":               {AnswerSubmit, AnswerGet, AnswerDelete},
	"openai.video.edit":                {AnswerSubmit, AnswerGet, AnswerDelete},
	"openai.video.extend":              {AnswerSubmit, AnswerGet, AnswerDelete},
	"google.video.generate":            {AnswerSubmit, AnswerGet},
	"google.video.generate~vertex":     {AnswerSubmit, AnswerGet},
	"xai.video.generate":               {AnswerSubmit, AnswerGet},
	"dashscope.video.generate":         {AnswerSubmit, AnswerGet, AnswerCancel},
	"dashscope.video.generate~kf2v":    {AnswerSubmit, AnswerGet, AnswerCancel},
	"ark.video.generate":               {AnswerSubmit, AnswerGet, AnswerCancel},
	"kling.video.generate":             {AnswerSubmit, AnswerGet},
	"kling.video.generate~image2video": {AnswerSubmit, AnswerGet},
	"minimax.video.generate":           {AnswerSubmit, AnswerGet, AnswerContent},
	"minimax.video.generate~v2":        {AnswerSubmit, AnswerGet, AnswerCancel},
	"minimax.video.prompt":             {AnswerSubmit, AnswerGet, AnswerCancel},
	"minimax.video.remix":              {AnswerSubmit, AnswerGet, AnswerCancel},
	"runway.video.generate":            {AnswerSubmit, AnswerGet, AnswerCancel},
	"luma.video.generate":              {AnswerSubmit, AnswerGet, AnswerDelete},
	"replicate.video.generate":         {AnswerSubmit, AnswerGet, AnswerCancel},
	"tripo.model3d.generate":           {AnswerSubmit, AnswerGet},
	"meshy.model3d.generate":           {AnswerSubmit, AnswerGet},
	"meshy.model3d.generate~image":     {AnswerSubmit, AnswerGet},
}

var callbackEndpoints = map[string]bool{
	"openai.video.generate":            true,
	"openai.video.remix":               true,
	"openai.video.edit":                true,
	"openai.video.extend":              true,
	"google.video.generate":            true,
	"replicate.video.generate":         true,
	"ark.video.generate":               false,
	"kling.video.generate":             false,
	"kling.video.generate~image2video": false,
	"minimax.video.generate":           false,
	"minimax.video.generate~v2":        false,
	"minimax.video.prompt":             false,
	"minimax.video.remix":              false,
	"luma.video.generate":              false,
}

var allRoles = []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel, AnswerDelete, AnswerContent}

var allStates = []ext.TaskStatusState{
	ext.TaskStatusStateQueued, ext.TaskStatusStateRunning, ext.TaskStatusStateSucceeded,
	ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired,
}

func goldenLinks(taskID string) ClientLinks {
	return ClientLinks{
		TaskID: taskID,
		ContentURL: func(index int) string {
			return fmt.Sprintf("%s/v1/cchp/tasks/%s/files/%d/content", goldenBase, goldenPublicID, index)
		},
		PreviewURL: func(index int) string {
			if index != 0 {
				return ""
			}
			return fmt.Sprintf("%s/v1/cchp/tasks/%s/files/%d/content?variant=preview", goldenBase, goldenPublicID, index)
		},
	}
}

func ptr[T any](v T) *T { return &v }

func goldenTask(model3d bool, s ext.TaskStatusState) composite.MediaTask {
	created := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	t := composite.MediaTask{
		Task: ext.MediaTask{
			TaskID:                  ptr(goldenPublicID),
			Model:                   ptr(goldenModel),
			Prompt:                  ptr("a lighthouse in a storm"),
			CreatedAt:               &created,
			DeliveryMode:            ext.MediaTaskDeliveryModeAsync,
			Kind:                    ext.MediaTaskKindVideo,
			Operation:               ptr("video.generate"),
			RequestedDurationMillis: ptr(int64(8000)),
			RequestedResolution:     ptr("1280x720"),
		},
		Status: ext.TaskStatus{State: s},
	}
	if model3d {
		t.Task.Kind = ext.MediaTaskKindModel3d
		t.Task.Operation = ptr("model3d.generate")
		t.Task.Model = ptr("tripo-v3.1")
		t.Task.RequestedDurationMillis, t.Task.RequestedResolution = nil, nil
	}
	if terminalState(s) {
		t.Task.CompletedAt = ptr(created.Add(3 * time.Minute))
	}
	switch s {
	case ext.TaskStatusStateRunning:
		t.Status.ProgressPpm = ptr(int64(400_000))
	case ext.TaskStatusStateFailed:
		t.Status.ErrorMessage = ptr("The upstream service failed to generate the result.")
	case ext.TaskStatusStateSucceeded:
		t.Task.FilesExpireAt = ptr(created.Add(72 * time.Hour))
		if model3d {
			t.Assets = []ext.MediaAsset{
				{Index: ptr(int64(0)), Role: ext.MediaAssetRoleMesh, Format: ptr("glb"), MIMEType: ptr("model/gltf-binary"), SizeBytes: ptr(int64(1024)), UpstreamURL: ptr("https://" + upstreamMarker + "/m.glb")},
				{Index: ptr(int64(1)), Role: ext.MediaAssetRoleMesh, Format: ptr("fbx"), MIMEType: ptr("application/octet-stream"), UpstreamURL: ptr("https://" + upstreamMarker + "/m.fbx")},
				{Role: ext.MediaAssetRoleThumbnail, MIMEType: ptr("image/png"), UpstreamURL: ptr("https://" + upstreamMarker + "/r.png")},
			}
		} else {
			t.Assets = []ext.MediaAsset{
				{Index: ptr(int64(0)), Role: ext.MediaAssetRoleVideo, MIMEType: ptr("video/mp4"), Width: ptr(int64(1280)), Height: ptr(int64(720)), DurationMillis: ptr(int64(8000)), SizeBytes: ptr(int64(4096)), UpstreamURL: ptr("https://" + upstreamMarker + "/v.mp4")},
				{Role: ext.MediaAssetRoleThumbnail, MIMEType: ptr("image/webp"), UpstreamURL: ptr("https://" + upstreamMarker + "/t.webp")},
			}
		}
	}
	return t
}

func isModel3D(key string) bool { return strings.Contains(key, ".model3d.") }
func isImage(key string) bool   { return strings.Contains(key, ".image.") }

func goldenTaskFor(key string, s ext.TaskStatusState) composite.MediaTask {
	t := goldenTask(isModel3D(key), s)
	switch key {
	case "minimax.video.prompt":
		t.Task.Kind = ext.MediaTaskKindText
		t.Task.Operation = ptr("video.prompt")
		t.Task.RequestedResolution = nil
		if s == ext.TaskStatusStateSucceeded {
			t.Assets = []ext.MediaAsset{TextAsset("[Shot 1] A lighthouse in a storm, waves breaking over the rocks.")}
		}
	case "minimax.video.remix":
		t.Task.Operation = ptr("video.remix")
	default:
		if isImage(key) {
			t.Task.Kind = ext.MediaTaskKindImage
			t.Task.Operation = ptr("image.generate")
			t.Task.Model = ptr("fal-ai/flux/dev")
			t.Task.RequestedDurationMillis = nil
			if key == "stability.image.upscale~creative" {
				t.Task.Operation = ptr("image.upscale")
			}
			if s == ext.TaskStatusStateSucceeded {
				data := ""
				if key == "stability.image.upscale~creative" {
					data = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
				}
				t.Assets = []ext.MediaAsset{
					{Index: ptr(int64(0)), Role: ext.MediaAssetRoleImage, MIMEType: ptr("image/png"), Width: ptr(int64(1024)), Height: ptr(int64(1024)), Data: data, UpstreamURL: ptr("https://" + upstreamMarker + "/0.png")},
					{Index: ptr(int64(1)), Role: ext.MediaAssetRoleImage, MIMEType: ptr("image/png"), Width: ptr(int64(1024)), Height: ptr(int64(1024)), Data: data, UpstreamURL: ptr("https://" + upstreamMarker + "/1.png")},
				}
			}
		}
	}
	return t
}

func clientFor(t *testing.T, key string) ClientCodec {
	t.Helper()
	c, err := LookupClient(key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type goldenAnswer struct {
	Status           int             `json:"status,omitempty"`
	EventType        string          `json:"eventType,omitempty"`
	StandardWebhooks *bool           `json:"standardWebhooks,omitempty"`
	ContentType      string          `json:"contentType,omitempty"`
	Body             json.RawMessage `json:"body"`
}

func checkGolden(t *testing.T, name string, got goldenAnswer) {
	t.Helper()
	if len(got.Body) == 0 {
		got.Body = json.RawMessage("null")
	}
	if bytes.Contains(got.Body, []byte(upstreamMarker)) {
		t.Errorf("%s: the answer leaks an upstream address: %s", name, got.Body)
	}
	path := filepath.Join("testdata", "client", name+".json")
	if *updateGolden {
		var indented bytes.Buffer
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Indent(&indented, raw, "", "  "); err != nil {
			t.Fatal(err)
		}
		indented.WriteByte('\n')
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, indented.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update to create it)", name, err)
	}
	gotRaw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wantDoc, gotDoc any
	if err := json.Unmarshal(want, &wantDoc); err != nil {
		t.Fatalf("%s: golden file: %v", name, err)
	}
	if err := json.Unmarshal(gotRaw, &gotDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wantDoc, gotDoc) {
		t.Errorf("%s mismatch\n got: %s\nwant: %s", name, gotRaw, bytes.TrimSpace(want))
	}
}

func TestClientCodecRegistry(t *testing.T) {
	for key := range clientEndpoints {
		if got := clientFor(t, key).SubmitEndpoint(); got != key {
			t.Errorf("LookupClient(%s).SubmitEndpoint() = %s", key, got)
		}
	}
}

func TestClientCodecGolden(t *testing.T) {
	for key, roles := range clientEndpoints {
		c := clientFor(t, key)
		taskID := c.ClientTaskID(goldenPublicID, goldenModel)
		links := goldenLinks(taskID)
		for _, role := range allRoles {
			supported := false
			for _, r := range roles {
				supported = supported || r == role
			}
			for _, s := range allStates {
				task := goldenTaskFor(key, s)
				answer, err := c.EncodeTask(role, task, links)
				if !supported {
					if !errors.Is(err, ErrUnsupported) {
						t.Errorf("%s %s %s: want ErrUnsupported, got %v", key, role, s, err)
					}
					continue
				}
				if role == AnswerContent && s != ext.TaskStatusStateSucceeded {
					if err == nil {
						t.Errorf("%s %s %s: a task without a result file must not describe one", key, role, s)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s %s %s: %v", key, role, s, err)
					continue
				}
				checkGolden(t, fmt.Sprintf("%s_%s_%s", key, role, s), goldenAnswer{
					Status: answer.Status, ContentType: answer.Header.Get("Content-Type"), Body: answer.Body,
				})
			}
		}
	}
}

func TestClientCodecCallbacks(t *testing.T) {
	for key := range clientEndpoints {
		c := clientFor(t, key)
		links := goldenLinks(c.ClientTaskID(goldenPublicID, goldenModel))
		standard, has := callbackEndpoints[key]
		for _, s := range allStates {
			msg, err := c.EncodeCallback(goldenTaskFor(key, s), links)
			switch {
			case !has:
				if !errors.Is(err, ErrUnsupported) {
					t.Errorf("%s %s: want ErrUnsupported, got %v", key, s, err)
				}
				continue
			case !terminalState(s):
				if err == nil {
					t.Errorf("%s %s: a non-terminal task must not have a callback", key, s)
				}
				continue
			case err != nil:
				t.Errorf("%s %s: %v", key, s, err)
				continue
			}
			if msg.StandardWebhooks != standard {
				t.Errorf("%s %s: StandardWebhooks = %v, want %v", key, s, msg.StandardWebhooks, standard)
			}
			checkGolden(t, fmt.Sprintf("%s_callback_%s", key, s), goldenAnswer{
				EventType: msg.EventType, StandardWebhooks: &msg.StandardWebhooks, ContentType: msg.Header.Get("Content-Type"), Body: msg.Body,
			})
		}
	}
}

func TestClientTaskIDsParse(t *testing.T) {
	models := []string{goldenModel, "projects/p1/locations/us-central1/publishers/google/models/veo-3.1-generate-001"}
	for key := range clientEndpoints {
		c := clientFor(t, key)
		for _, model := range models {
			id := c.ClientTaskID(goldenPublicID, model)
			got, ok := ParseTaskID(id)
			if !ok || got != goldenPublicID {
				t.Errorf("%s: ParseTaskID(%q) = %q %v", key, id, got, ok)
			}
		}
	}
	forms := map[string]string{
		"openai.video.generate":        "video_" + goldenPublicID,
		"google.video.generate":        "models/veo-3.1-generate-preview/operations/" + goldenPublicID,
		"google.video.generate~vertex": "projects/-/locations/-/publishers/google/models/veo-3.1-generate-preview/operations/" + goldenPublicID,
		"xai.video.generate":           goldenPublicID,
		"meshy.model3d.generate":       goldenPublicID,
	}
	for key, want := range forms {
		if got := clientFor(t, key).ClientTaskID(goldenPublicID, goldenModel); got != want {
			t.Errorf("%s: ClientTaskID = %q, want %q", key, got, want)
		}
	}
	vertex := clientFor(t, "google.video.generate~vertex").ClientTaskID(goldenPublicID, models[1])
	if want := models[1] + "/operations/" + goldenPublicID; vertex != want {
		t.Errorf("vertex resource ClientTaskID = %q, want %q", vertex, want)
	}
	gemini := clientFor(t, "google.video.generate").ClientTaskID(goldenPublicID, "models/veo-3.1-generate-preview")
	if want := "models/veo-3.1-generate-preview/operations/" + goldenPublicID; gemini != want {
		t.Errorf("gemini ClientTaskID with a models/ prefix = %q", gemini)
	}
}

func TestClientCodecRequiresTaskID(t *testing.T) {
	for key := range clientEndpoints {
		if _, err := clientFor(t, key).EncodeTask(AnswerSubmit, goldenTaskFor(key, ext.TaskStatusStateQueued), ClientLinks{}); err == nil {
			t.Errorf("%s: an answer without a client task id must fail", key)
		}
	}
}

func TestNewMediaTaskClientCodecsContract(t *testing.T) {
	specs := map[string]struct {
		roles    []AnswerRole
		callback *bool
	}{
		"replicate.model3d.generate":       {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}, callback: ptr(true)},
		"fal.video.generate":               {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.video.generate~app":           {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.video.generate~app4":          {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.video.generate~app5":          {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.model3d.generate":             {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.model3d.generate~app":         {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.model3d.generate~app4":        {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"rodin.model3d.generate":           {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerContent}},
		"dashscope.image.generate~async":   {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"kling.image.generate":             {roles: []AnswerRole{AnswerSubmit, AnswerGet}},
		"runway.image.generate":            {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"replicate.image.generate":         {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}, callback: ptr(false)},
		"stability.image.upscale~creative": {roles: []AnswerRole{AnswerSubmit, AnswerGet}},
		"fal.image.generate":               {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.image.generate~app":           {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
		"fal.image.generate~app4":          {roles: []AnswerRole{AnswerSubmit, AnswerGet, AnswerCancel}},
	}
	models := []string{goldenModel, "fal-ai/trellis", "projects/p1/locations/us-central1/publishers/google/models/veo-3.1-generate-001"}
	for key, spec := range specs {
		t.Run(key, func(t *testing.T) {
			c := clientFor(t, key)
			if got := c.SubmitEndpoint(); got != key {
				t.Fatalf("SubmitEndpoint() = %q, want %q", got, key)
			}
			for _, m := range models {
				id := c.ClientTaskID(goldenPublicID, m)
				got, ok := ParseTaskID(id)
				if !ok || got != goldenPublicID {
					t.Fatalf("ParseTaskID(%q) = %q %v", id, got, ok)
				}
			}
			if _, err := c.EncodeTask(AnswerSubmit, goldenTaskFor(key, ext.TaskStatusStateQueued), ClientLinks{}); err == nil {
				t.Fatal("an answer without a client task id must fail")
			}
			taskID := c.ClientTaskID(goldenPublicID, goldenModel)
			links := goldenLinks(taskID)
			wantURL0 := links.ContentURL(0)

			for _, role := range allRoles {
				supported := false
				for _, r := range spec.roles {
					supported = supported || r == role
				}
				for _, s := range allStates {
					task := goldenTaskFor(key, s)
					ans, err := c.EncodeTask(role, task, links)
					if !supported {
						if !errors.Is(err, ErrUnsupported) {
							t.Fatalf("%s %s: want ErrUnsupported, got %v", role, s, err)
						}
						continue
					}
					if role == AnswerContent && s != ext.TaskStatusStateSucceeded {
						if err == nil {
							t.Fatalf("%s %s: expected error for non-succeeded content", role, s)
						}
						continue
					}
					if err != nil {
						t.Fatalf("%s %s: %v", role, s, err)
					}
					if bytes.Contains(ans.Body, []byte(upstreamMarker)) {
						t.Fatalf("%s %s leaked upstream marker: %s", role, s, ans.Body)
					}
					if !strings.Contains(ans.Header.Get("Content-Type"), "application/json") {
						t.Fatalf("%s %s content-type = %q", role, s, ans.Header.Get("Content-Type"))
					}
					var doc map[string]any
					if err := json.Unmarshal(ans.Body, &doc); err != nil {
						t.Fatalf("%s %s invalid JSON: %v (%s)", role, s, err, ans.Body)
					}
					assertNewClientDoc(t, key, role, s, taskID, wantURL0, doc)
				}
			}

			for _, s := range allStates {
				msg, err := c.EncodeCallback(goldenTaskFor(key, s), links)
				if spec.callback == nil {
					if !errors.Is(err, ErrUnsupported) {
						t.Fatalf("callback %s: want ErrUnsupported, got %v", s, err)
					}
					continue
				}
				if !terminalState(s) {
					if err == nil {
						t.Fatalf("callback %s: expected error for non-terminal task", s)
					}
					continue
				}
				if err != nil {
					t.Fatalf("callback %s: %v", s, err)
				}
				if msg.StandardWebhooks != *spec.callback {
					t.Fatalf("callback %s: StandardWebhooks = %v, want %v", s, msg.StandardWebhooks, *spec.callback)
				}
				if bytes.Contains(msg.Body, []byte(upstreamMarker)) {
					t.Fatalf("callback %s leaked upstream marker: %s", s, msg.Body)
				}
			}
		})
	}
}

func assertNewClientDoc(t *testing.T, key string, role AnswerRole, s ext.TaskStatusState, taskID, wantURL0 string, doc map[string]any) {
	t.Helper()
	switch {
	case strings.HasPrefix(key, "fal."):
		if doc["request_id"] != taskID {
			t.Fatalf("fal %s %s request_id = %v, want %q", role, s, doc["request_id"], taskID)
		}
		if role == AnswerSubmit || role == AnswerGet {
			for _, u := range []string{"status_url", "response_url", "cancel_url"} {
				if str, _ := doc[u].(string); str == "" || !strings.Contains(str, taskID) {
					t.Fatalf("fal %s %s %s = %v", role, s, u, doc[u])
				}
			}
		}
		if role == AnswerGet {
			switch s {
			case ext.TaskStatusStateSucceeded:
				if doc["status"] != "COMPLETED" {
					t.Fatalf("fal status = %v, want COMPLETED", doc["status"])
				}
				if isImage(key) {
					imgs, _ := doc["images"].([]any)
					if len(imgs) != 2 {
						t.Fatalf("fal images = %v, want 2 images", doc["images"])
					}
					first, _ := imgs[0].(map[string]any)
					if first["url"] != wantURL0 {
						t.Fatalf("fal images[0].url = %v, want %q", first["url"], wantURL0)
					}
				} else {
					field := "video"
					if isModel3D(key) {
						field = "model_mesh"
					}
					nested, _ := doc[field].(map[string]any)
					if nested["url"] != wantURL0 {
						t.Fatalf("fal %s.url = %v, want %q", field, nested["url"], wantURL0)
					}
				}
			case ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
				if doc["status"] != "COMPLETED" {
					t.Fatalf("fal status = %v, want COMPLETED (with error)", doc["status"])
				}
				if errMsg, _ := doc["error"].(string); errMsg == "" {
					t.Fatalf("fal %s missing error message: %v", s, doc)
				}
			}
		}
	case key == "rodin.model3d.generate":
		switch role {
		case AnswerSubmit:
			jobs, _ := doc["jobs"].(map[string]any)
			if doc["uuid"] != taskID || jobs["subscription_key"] != taskID {
				t.Fatalf("rodin submit = %v", doc)
			}
		case AnswerGet:
			jobs, _ := doc["jobs"].([]any)
			if len(jobs) == 0 {
				t.Fatalf("rodin get missing jobs: %v", doc)
			}
			if s == ext.TaskStatusStateSucceeded {
				list, _ := doc["list"].([]any)
				if len(list) == 0 {
					t.Fatalf("rodin get succeeded missing list: %v", doc)
				}
				first, _ := list[0].(map[string]any)
				if first["url"] != wantURL0 {
					t.Fatalf("rodin get list[0].url = %v, want %q", first["url"], wantURL0)
				}
			}
		case AnswerContent:
			list, _ := doc["list"].([]any)
			first, _ := list[0].(map[string]any)
			if first["url"] != wantURL0 {
				t.Fatalf("rodin content list[0].url = %v, want %q", first["url"], wantURL0)
			}
		}
	case key == "replicate.model3d.generate":
		if doc["id"] != taskID {
			t.Fatalf("replicate id = %v, want %q", doc["id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded {
			out, _ := doc["output"].([]any)
			if len(out) == 0 || out[0] != wantURL0 {
				t.Fatalf("replicate output = %v, want %q first", doc["output"], wantURL0)
			}
		}
	case key == "replicate.image.generate":
		if doc["id"] != taskID {
			t.Fatalf("replicate image id = %v, want %q", doc["id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded {
			out, _ := doc["output"].([]any)
			if len(out) != 2 || out[0] != wantURL0 {
				t.Fatalf("replicate image output = %v, want 2 gateway URLs", doc["output"])
			}
		}
	case key == "dashscope.image.generate~async":
		if doc["request_id"] != taskID {
			t.Fatalf("dashscope image request_id = %v, want %q", doc["request_id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded {
			output, _ := doc["output"].(map[string]any)
			results, _ := output["results"].([]any)
			if len(results) != 2 || results[0].(map[string]any)["url"] != wantURL0 {
				t.Fatalf("dashscope image results = %v", output["results"])
			}
		}
	case key == "kling.image.generate":
		data, _ := doc["data"].(map[string]any)
		if data["task_id"] != taskID {
			t.Fatalf("kling image task_id = %v, want %q", data["task_id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded {
			tr, _ := data["task_result"].(map[string]any)
			imgs, _ := tr["images"].([]any)
			if len(imgs) != 2 || imgs[0].(map[string]any)["url"] != wantURL0 {
				t.Fatalf("kling image images = %v", tr["images"])
			}
		}
	case key == "runway.image.generate":
		if doc["id"] != taskID {
			t.Fatalf("runway image id = %v, want %q", doc["id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded {
			out, _ := doc["output"].([]any)
			if len(out) != 2 || out[0] != wantURL0 {
				t.Fatalf("runway image output = %v", doc["output"])
			}
		}
	case key == "stability.image.upscale~creative":
		if doc["id"] != taskID {
			t.Fatalf("stability creative id = %v, want %q", doc["id"], taskID)
		}
		if role == AnswerGet && s == ext.TaskStatusStateSucceeded && doc["image"] == "" {
			t.Fatalf("stability creative missing inline image: %v", doc)
		}
	}
}

func TestXAIClientPollStatusCode(t *testing.T) {
	codec, err := LookupClient("xai.video.generate")
	if err != nil {
		t.Fatal(err)
	}
	want := map[ext.TaskStatusState]int{
		ext.TaskStatusStateQueued: http.StatusAccepted, ext.TaskStatusStateRunning: http.StatusAccepted,
		ext.TaskStatusStateSucceeded: http.StatusOK, ext.TaskStatusStateFailed: http.StatusOK,
		ext.TaskStatusStateCancelled: http.StatusOK, ext.TaskStatusStateExpired: http.StatusOK,
	}
	for _, s := range allStates {
		answer, err := codec.EncodeTask(AnswerGet, goldenTask(false, s), goldenLinks(goldenPublicID))
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if answer.Status != want[s] {
			t.Errorf("%s: HTTP status = %d, want %d", s, answer.Status, want[s])
		}
	}
}

func TestSyncImageCodecDecodesInlineAndURLResults(t *testing.T) {
	openaiSync, ok := LookupSync("openai.image.generate")
	if !ok {
		t.Fatal("openai.image.generate must have a SyncCodec")
	}
	b64Snap, err := openaiSync.DecodeResult(Response{
		Status: http.StatusOK,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(`{"created":1700000000,"data":[{"b64_json":"aGVsbG8="},{"b64_json":"d29ybGQ="}]}`),
	})
	if err != nil || b64Snap.Status.State != ext.TaskStatusStateSucceeded || len(b64Snap.Assets) != 2 {
		t.Fatalf("openai b64 DecodeResult = %+v, %v", b64Snap, err)
	}
	if b64Snap.Assets[0].Data != "aGVsbG8=" || b64Snap.Assets[1].Data != "d29ybGQ=" {
		t.Fatalf("openai inline data = %+v", b64Snap.Assets)
	}
	if b64Snap.Usage == nil || b64Snap.Usage.Ext.ImageOutputCount == nil || *b64Snap.Usage.Ext.ImageOutputCount != 2 {
		t.Fatalf("openai usage = %+v", b64Snap.Usage)
	}

	dsSync, ok := LookupSync("dashscope.image.generate")
	if !ok {
		t.Fatal("dashscope.image.generate must have a SyncCodec")
	}
	urlSnap, err := dsSync.DecodeResult(Response{
		Status: http.StatusOK,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(`{"request_id":"r1","output":{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[{"image":"https://oss.example/0.png"},{"image":"https://oss.example/1.png"}]}}]},"usage":{"image_count":2,"width":1024,"height":1024}}`),
	})
	if err != nil || urlSnap.Status.State != ext.TaskStatusStateSucceeded || len(urlSnap.Assets) != 2 {
		t.Fatalf("dashscope url DecodeResult = %+v, %v", urlSnap, err)
	}
	if urlSnap.Assets[0].UpstreamURL == nil || *urlSnap.Assets[0].UpstreamURL != "https://oss.example/0.png" {
		t.Fatalf("dashscope upstream URL = %+v", urlSnap.Assets[0])
	}
}
