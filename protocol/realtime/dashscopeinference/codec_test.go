package dashscopeinference

import (
	"flag"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/realtimetest"
)

var update = flag.Bool("update", false, "rewrite golden files")

const endpointKey = "dashscope.realtime.session.connect~inference"

func TestGoldenInference(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "inference.json"), realtimetest.Sides{
		Client: New(nil), Upstream: New(catalog.MustEndpoint(endpointKey).Usage), ClientPeer: New(nil), UpstreamPeer: New(nil),
	}, *update)
}

func TestParseHandshakeRunTask(t *testing.T) {
	c := New(nil)
	r := httptest.NewRequest("GET", "/api-ws/v1/inference", nil)
	if _, needFirst, err := c.ParseHandshake(r, nil); err != nil || !needFirst {
		t.Fatalf("without first frame: needFirst=%v err=%v", needFirst, err)
	}
	cfg, needFirst, err := c.ParseHandshake(r, []byte(`{"header":{"action":"run-task","task_id":"t1","streaming":"duplex"},"payload":{"model":"paraformer-realtime-v2","parameters":{"format":"opus","sample_rate":48000,"language_hints":["en"]},"input":{}}}`))
	if err != nil || needFirst || cfg.Model != "paraformer-realtime-v2" || cfg.InputAudioFormat.SampleRate != 48000 ||
		cfg.InputAudioFormat.Encoding != canonical.RealtimeAudioOpus || cfg.InputTranscription == nil || cfg.InputTranscription.Language != "en" {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	if _, _, err := c.ParseHandshake(r, []byte(`{"header":{"action":"finish-task","task_id":"t1"}}`)); err == nil {
		t.Fatal("a first instruction other than run-task was accepted")
	}
}

func TestRewriteModel(t *testing.T) {
	c := New(nil)
	got, err := c.RewriteModel([]byte(`{"header":{"action":"run-task","task_id":"t1","streaming":"duplex"},"payload":{"model":"alias","parameters":{"sample_rate":16000},"input":{}}}`), "fun-asr-realtime")
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(got, "payload.model").String() != "fun-asr-realtime" || gjson.GetBytes(got, "header.task_id").String() != "t1" || gjson.GetBytes(got, "payload.parameters.sample_rate").Int() != 16000 {
		t.Fatalf("rewritten = %s", got)
	}
	frame := `{"header":{"action":"finish-task","task_id":"t1","streaming":"duplex"},"payload":{"input":{}}}`
	if same, err := c.RewriteModel([]byte(frame), "fun-asr-realtime"); err != nil || string(same) != frame {
		t.Fatalf("finish-task changed: %s err=%v", same, err)
	}
}

func TestIsReadyAndIsError(t *testing.T) {
	c := New(nil)
	started := []byte(`{"header":{"task_id":"t1","event":"task-started","attributes":{}},"payload":{}}`)
	if !c.IsReady(websocket.MessageText, started) || c.IsReady(websocket.MessageBinary, started) {
		t.Fatal("task-started readiness")
	}
	result := []byte(`{"header":{"task_id":"t1","event":"result-generated"},"payload":{"output":{"sentence":{"text":"task-started"}}}}`)
	if c.IsReady(websocket.MessageText, result) {
		t.Fatal("result-generated is ready")
	}
	if isErr, fatal := c.IsError(websocket.MessageText, []byte(`{"header":{"task_id":"t1","event":"task-failed","error_code":"CLIENT_ERROR","error_message":"timeout"},"payload":{}}`)); !isErr || !fatal {
		t.Fatalf("task-failed: isError=%v fatal=%v", isErr, fatal)
	}
	if isErr, _ := c.IsError(websocket.MessageText, result); isErr {
		t.Fatal("result-generated is an error")
	}
}

func TestUsageSentenceDurations(t *testing.T) {
	o := New(catalog.MustEndpoint(endpointKey).Usage).NewUsageObserver()
	frames := []string{
		`{"header":{"task_id":"t1","event":"result-generated"},"payload":{"output":{"sentence":{"text":"好","sentence_end":false}},"usage":null}}`,
		`{"header":{"task_id":"t1","event":"result-generated"},"payload":{"output":{"sentence":{"text":"好，我知道了。","sentence_end":true}},"usage":{"duration":3}}}`,
		`{"header":{"task_id":"t1","event":"result-generated"},"payload":{"output":{"sentence":{"text":"谢谢。","sentence_end":true}},"usage":{"duration":2}}}`,
		`{"header":{"task_id":"t1","event":"task-finished"},"payload":{"output":{},"usage":null}}`,
	}
	var deltas []canonical.Usage
	for _, f := range frames {
		d, ok, err := o.Observe(websocket.MessageText, []byte(f))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			deltas = append(deltas, d)
		}
	}
	if len(deltas) != 2 || deltas[0].AudioInputMillis != 3000 || deltas[1].AudioInputMillis != 2000 {
		t.Fatalf("deltas = %+v", deltas)
	}
	if total := o.Total(); total.AudioInputMillis != 5000 || total.InputTokens != 0 {
		t.Fatalf("total = %+v", total)
	}

	if _, ok, err := o.Observe(websocket.MessageBinary, []byte{0, 1, 2, 3}); ok || err != nil {
		t.Fatalf("audio frame produced usage ok=%v err=%v", ok, err)
	}
}

func TestTaskIDCarriedToFinishTask(t *testing.T) {
	up := New(nil)
	frames, err := up.EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "fun-asr-realtime"})
	if err != nil {
		t.Fatal(err)
	}
	finish, err := up.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientActivityEnd})
	if err != nil {
		t.Fatal(err)
	}
	runID, finishID := gjson.GetBytes(frames[0].Data, "header.task_id").String(), gjson.GetBytes(finish[0].Data, "header.task_id").String()
	if len(runID) != 32 || runID != finishID {
		t.Fatalf("run-task id %q, finish-task id %q", runID, finishID)
	}
	client := New(nil)
	if _, err := client.DecodeClient(websocket.MessageText, []byte(`{"header":{"action":"run-task","task_id":"client-task"},"payload":{"model":"m"}}`)); err != nil {
		t.Fatal(err)
	}
	started, err := client.EncodeServer(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionReady})
	if err != nil || gjson.GetBytes(started[0].Data, "header.task_id").String() != "client-task" {
		t.Fatalf("task-started = %s err=%v", started[0].Data, err)
	}
}

func TestHandshakeTaskIDCarriedToServerEvents(t *testing.T) {
	client := New(nil)
	r := httptest.NewRequest("GET", "/api-ws/v1/inference", nil)
	if _, _, err := client.ParseHandshake(r, []byte(`{"header":{"action":"run-task","task_id":"teapot-task","streaming":"duplex"},"payload":{"model":"fun-asr-realtime","parameters":{"format":"pcm","sample_rate":16000},"input":{}}}`)); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []canonical.RealtimeServerEvent{
		{Type: canonical.RealtimeServerSessionReady},
		{Type: canonical.RealtimeServerInputTranscriptDone, Text: "the teapot is warm"},
		{Type: canonical.RealtimeServerSessionClosed},
		{Type: canonical.RealtimeServerError, ErrorCode: "server_error", ErrorMessage: "the lamp went out"},
	} {
		frames, err := client.EncodeServer(ev)
		if err != nil || len(frames) == 0 {
			t.Fatalf("%s: frames = %d, err = %v", ev.Type, len(frames), err)
		}
		for _, f := range frames {
			if got := gjson.GetBytes(f.Data, "header.task_id").String(); got != "teapot-task" {
				t.Fatalf("%s: header.task_id = %q, want the client's task id: %s", ev.Type, got, f.Data)
			}
		}
	}
}
