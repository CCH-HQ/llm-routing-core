// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

//go:build stress

package bridge

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type costStep struct {
	elapsed  time.Duration
	alloc    uint64
	mallocs  uint64
	retained int64
}

func (s costStep) String() string {
	return fmt.Sprintf("%7.1fms %8.1fMiB %8dk %7.1fMiB", float64(s.elapsed.Microseconds())/1000, mibf(s.alloc), s.mallocs/1000, float64(s.retained)/(1<<20))
}

func mibf(v uint64) float64 { return float64(v) / (1 << 20) }

func measureStep(name string, f func() any) (costStep, any) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	profileDir := os.Getenv("CCHP_BRIDGE_COST_PROFILE_DIR")
	if profileDir != "" {
		runtime.MemProfileRate = 4096
	}
	started := time.Now()
	keep := f()
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	if profileDir != "" {
		file, err := os.Create(filepath.Join(profileDir, name+".allocs.pprof"))
		if err == nil {
			_ = pprof.Lookup("allocs").WriteTo(file, 0)
			_ = file.Close()
		}
	}
	runtime.GC()
	var settled runtime.MemStats
	runtime.ReadMemStats(&settled)
	step := costStep{
		elapsed:  elapsed,
		alloc:    after.TotalAlloc - before.TotalAlloc,
		mallocs:  after.Mallocs - before.Mallocs,
		retained: int64(settled.HeapAlloc) - int64(before.HeapAlloc),
	}
	return step, keep
}

func TestBridgeCost(t *testing.T) {
	size := 16 << 20
	if v := os.Getenv("CCHP_BRIDGE_COST_BYTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		size = n
	}
	shapes := []string{"text", "session", "media"}
	if v := os.Getenv("CCHP_BRIDGE_COST_SHAPE"); v != "" {
		shapes = strings.Split(v, ",")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(100))
	for _, shape := range shapes {
		bodies := costBodies(t, costAnthropicBody(shape, size))
		t.Logf("shape=%s sizes: anthropic=%.1fMiB chat=%.1fMiB responses=%.1fMiB gemini=%.1fMiB", shape,
			mibf(uint64(len(bodies[costFormats[0]]))), mibf(uint64(len(bodies[costFormats[1]]))),
			mibf(uint64(len(bodies[costFormats[2]]))), mibf(uint64(len(bodies[costFormats[3]]))))
		t.Logf("%-22s %-10s %9s %11s %9s %10s", "path", "step", "time", "alloc", "mallocs", "retained")
		for _, in := range costFormats {
			client := bindFormat(t, adapterOfFormat[in](), in)
			body := bodies[in]
			for _, out := range costFormats {
				if in == out {
					continue
				}
				upstream := bindFormat(t, adapterOfFormat[out](), out)
				path := costShortName[in] + "→" + costShortName[out]
				decode, kept := measureStep(shape+"."+path+".decode", func() any {
					req, err := client.DecodeRequest(body, http.Header{})
					if err != nil {
						t.Fatalf("%s decode: %v", path, err)
					}
					return req
				})
				req := kept.(*canonical.Request)
				encode, wire := measureStep(shape+"."+path+".encode", func() any {
					wire, err := upstream.EncodeRequest(req)
					if err != nil {
						t.Fatalf("%s encode: %v", path, err)
					}
					return wire
				})
				t.Logf("%-22s %-10s %s", path, "decode", decode)
				t.Logf("%-22s %-10s %s", path, "encode", encode)
				t.Logf("%-22s %-10s ratio decode alloc %.1fx encode alloc %.1fx (of %0.1f MiB body); upstream body %.1f MiB",
					path, "", mibf(decode.alloc)/mibf(uint64(len(body))), mibf(encode.alloc)/mibf(uint64(len(body))),
					mibf(uint64(len(body))), mibf(uint64(len(wire.([]byte)))))
				runtime.KeepAlive(req)
			}
		}
	}
}

var _ = structure.Call{}
var _ protocol.Adapter = (*Adapter)(nil)

func processCPU() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func TestBridgeCostPhases(t *testing.T) {
	size := 4 << 20
	if v := os.Getenv("CCHP_BRIDGE_COST_BYTES"); v != "" {
		size, _ = strconv.Atoi(v)
	}
	shape := "session"
	if v := os.Getenv("CCHP_BRIDGE_COST_SHAPE"); v != "" {
		shape = v
	}
	pair := []string{"chat", "anthropic"}
	if v := os.Getenv("CCHP_BRIDGE_COST_PAIR"); v != "" {
		pair = strings.Split(v, ",")
	}
	formatOf := map[string]string{}
	for f, n := range costShortName {
		formatOf[n] = f
	}
	in, out := formatOf[pair[0]], formatOf[pair[1]]
	body := costBodies(t, costAnthropicBody(shape, size))[in]
	client := bindFormat(t, adapterOfFormat[in](), in)
	upstream := bindFormat(t, adapterOfFormat[out](), out)
	codec, _ := client.bound()
	upCodec, _ := upstream.bound()

	var old *canonical.Request
	report := func(name string, f func()) {
		var cpu time.Duration
		f()
		r := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			started := processCPU()
			for range b.N {
				f()
			}
			cpu = (processCPU() - started) / time.Duration(b.N)
		})
		t.Logf("%-34s %8.1fms/op cpu %8.1fms/op %8.1fMiB/op (%5.1fx body) %7d allocs/op", name, float64(r.NsPerOp())/1e6,
			float64(cpu.Microseconds())/1000, float64(r.AllocedBytesPerOp())/(1<<20), float64(r.AllocedBytesPerOp())/float64(len(body)), r.AllocsPerOp())
	}
	t.Logf("pair %s→%s shape %s body %.1f MiB", pair[0], pair[1], shape, mibf(uint64(len(body))))
	report("old adapter DecodeRequest", func() {
		var err error
		if old, err = client.inner.DecodeRequest(body, http.Header{}); err != nil {
			t.Fatal(err)
		}
	})
	var decoded any
	report("engine DecodeRequest", func() {
		creq, _, err := codec.DecodeRequest(client.call(old.Model, old.Stream, codec.ID()), &structure.Wire{Body: body, Header: http.Header{}})
		if err != nil {
			t.Fatal(err)
		}
		decoded = creq
	})
	report("bridge DecodeRequest (total)", func() {
		var err error
		if old, err = client.DecodeRequest(body, http.Header{}); err != nil {
			t.Fatal(err)
		}
	})
	report("OldRequestToComposite", func() {
		if _, err := OldRequestToComposite(old); err != nil {
			t.Fatal(err)
		}
	})
	creq, err := OldRequestToComposite(old)
	if err != nil {
		t.Fatal(err)
	}
	report("composite MarshalPayload", func() {
		if _, err := creq.MarshalPayload(); err != nil {
			t.Fatal(err)
		}
	})
	report("engine EncodeRequest", func() {
		call := upstream.call(old.Model, old.Stream, upstream.clientCodec(old.ClientFormat, upCodec))
		if _, _, err := upCodec.EncodeRequest(call, creq); err != nil {
			t.Fatal(err)
		}
	})
	report("bridge EncodeRequest (total)", func() {
		if _, err := upstream.EncodeRequest(old); err != nil {
			t.Fatal(err)
		}
	})
	runtime.KeepAlive(decoded)
}

func TestBridgeCostStreams(t *testing.T) {
	streams := map[string]responseBody{}
	for _, sb := range snapshotStreams(t) {
		if _, ok := adapterOfFormat[sb.format]; !ok || !strings.HasPrefix(sb.name, "wire/") || !strings.Contains(sb.name, "happy") {
			continue
		}
		if _, seen := streams[sb.format]; !seen {
			streams[sb.format] = sb
		}
	}
	for _, in := range costFormats {
		sb, ok := streams[in]
		if !ok {
			t.Logf("no happy stream for %s", costShortName[in])
			continue
		}
		frames := sseFrames(sb.body)

		var long [][2]string
		if len(frames) > 4 {
			long = append(long, frames[:2]...)
			middle := frames[2 : len(frames)-2]
			for len(long) < 4000 {
				long = append(long, middle...)
			}
			long = append(long, frames[len(frames)-2:]...)
		} else {
			long = frames
		}
		upstream := bindFormat(t, adapterOfFormat[in](), in)
		for _, out := range costFormats {
			client := bindFormat(t, adapterOfFormat[out](), out)
			run := func() int {
				dec := upstream.NewStreamDecoder()
				enc := client.NewStreamEncoder()
				written := 0
				for _, f := range long {
					events, err := dec.DecodeStreamEvent(f[0], []byte(f[1]))
					if err != nil {
						t.Fatalf("%s decode: %v", sb.name, err)
					}
					for _, evt := range events {
						encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
						if err != nil {
							t.Fatalf("%s→%s encode: %v", costShortName[in], costShortName[out], err)
						}
						for _, e := range encoded {
							written += len(e.Data)
						}
					}
				}
				return written
			}
			run()
			var cpu time.Duration
			written := 0
			r := testing.Benchmark(func(b *testing.B) {
				b.ReportAllocs()
				started := processCPU()
				for range b.N {
					written = run()
				}
				cpu = (processCPU() - started) / time.Duration(b.N)
			})
			perFrame := float64(len(long))
			t.Logf("stream %-9s→%-9s %5d frames  cpu %6.2fµs/frame  %7.0fB/frame  %5.1f allocs/frame  out %4.0fB/frame",
				costShortName[in], costShortName[out], len(long), float64(cpu.Nanoseconds())/1000/perFrame,
				float64(r.AllocedBytesPerOp())/perFrame, float64(r.AllocsPerOp())/perFrame, float64(written)/perFrame)
		}
	}
}

func TestBridgeCostThroughput(t *testing.T) {
	pair := []string{"chat", "anthropic"}
	if v := os.Getenv("CCHP_BRIDGE_COST_PAIR"); v != "" {
		pair = strings.Split(v, ",")
	}
	formatOf := map[string]string{}
	for f, n := range costShortName {
		formatOf[n] = f
	}
	in, out := formatOf[pair[0]], formatOf[pair[1]]
	for _, size := range []int{64 << 10, 512 << 10, 4 << 20} {
		body := costBodies(t, costAnthropicBody("session", size))[in]
		var done atomic.Int64
		workers := runtime.GOMAXPROCS(0)
		started, cpuStarted := time.Now(), processCPU()
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				client := bindFormat(t, adapterOfFormat[in](), in)
				upstream := bindFormat(t, adapterOfFormat[out](), out)
				for time.Since(started) < 5*time.Second {
					req, err := client.DecodeRequest(body, http.Header{})
					if err != nil {
						t.Error(err)
						return
					}
					if _, err := upstream.EncodeRequest(req); err != nil {
						t.Error(err)
						return
					}
					done.Add(1)
				}
			})
		}
		wg.Wait()
		cpu := processCPU() - cpuStarted
		n := done.Load()
		t.Logf("throughput %s→%s body %7.0f KiB: %6.0f req in 5s on %d workers, cpu %7.2fms/req, %6.1f req per cpu-second",
			pair[0], pair[1], float64(len(body))/1024, float64(n), workers, float64(cpu.Microseconds())/1000/float64(n), float64(n)/cpu.Seconds())
	}
}

func TestBridgeCostResponses(t *testing.T) {
	seen := map[string]bool{}
	for _, rb := range corpusResponses(t) {
		if _, ok := adapterOfFormat[rb.format]; !ok || seen[rb.format] || !strings.HasPrefix(rb.name, "wire/") {
			continue
		}
		upstream := bindFormat(t, adapterOfFormat[rb.format](), rb.format)
		if !upstream.conversationResponse(rb.body) {
			continue
		}

		long := strings.Repeat("lorem ipsum \"dolor\" sit amet <tag> 中文\n", (256<<10)/44)
		body, done := []byte(nil), false
		for _, path := range []string{"content.0.text", "choices.0.message.content", "output.0.content.0.text", "candidates.0.content.parts.0.text"} {
			if gjson.GetBytes(rb.body, path).Type == gjson.String {
				var err error
				if body, err = sjson.SetBytes(rb.body, path, long); err != nil {
					t.Fatal(err)
				}
				done = true
				break
			}
		}
		if !done {
			continue
		}
		seen[rb.format] = true
		for _, out := range costFormats {
			client := bindFormat(t, adapterOfFormat[out](), out)
			run := func() {
				resp, err := upstream.DecodeResponse(body, http.Header{})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := client.EncodeResponse(resp); err != nil {
					t.Fatal(err)
				}
			}
			run()
			var cpu time.Duration
			r := testing.Benchmark(func(b *testing.B) {
				b.ReportAllocs()
				started := processCPU()
				for range b.N {
					run()
				}
				cpu = (processCPU() - started) / time.Duration(b.N)
			})
			t.Logf("response %-9s→%-9s body %4.0f KiB: cpu %6.2fms  %6.1fMiB (%4.1fx body)  %6d allocs",
				costShortName[rb.format], costShortName[out], float64(len(body))/1024, float64(cpu.Microseconds())/1000,
				float64(r.AllocedBytesPerOp())/(1<<20), float64(r.AllocedBytesPerOp())/float64(len(body)), r.AllocsPerOp())
		}
	}
}
