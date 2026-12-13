// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

type Elapsed struct {
	QueueMillis *int64
	RunMillis   *int64
	TotalMillis *int64
}

// ElapsedReader defines the interface for elapsed reader.
type ElapsedReader interface {
	UpstreamElapsed(resp Response) Elapsed
}

func elapsedOf(created, started, ended *time.Time) Elapsed {
	return Elapsed{QueueMillis: between(created, started), RunMillis: between(started, ended), TotalMillis: between(created, ended)}
}

func between(from, to *time.Time) *int64 {
	if from == nil || to == nil || to.Before(*from) {
		return nil
	}
	ms := to.Sub(*from).Milliseconds()
	return &ms
}

func endedIf(terminal bool, updated *time.Time) *time.Time {
	if !terminal {
		return nil
	}
	return updated
}

func dashscopeTime(r gjson.Result) *time.Time {
	if r.Type != gjson.String {
		return nil
	}
	t, err := time.ParseInLocation(dashscopeTimeLayout, strings.TrimSpace(r.Str), dashscopeZone)
	if err != nil {
		return nil
	}
	return &t
}

func elapsedDoc(resp Response) gjson.Result {
	if !gjson.ValidBytes(resp.Body) {
		return gjson.Result{}
	}
	return gjson.ParseBytes(resp.Body)
}

// UpstreamElapsed handles upstream elapsed.
func (c *openAIVideo) UpstreamElapsed(resp Response) Elapsed {
	doc := elapsedDoc(resp)
	return elapsedOf(unixTime(doc.Get("created_at")), nil, unixTime(doc.Get("completed_at")))
}

// UpstreamElapsed handles upstream elapsed.
func (c *arkVideo) UpstreamElapsed(resp Response) Elapsed {
	doc := elapsedDoc(resp)
	terminal := arkSnapshot(doc).Terminal()
	return elapsedOf(unixTime(doc.Get("created_at")), nil, endedIf(terminal, unixTime(doc.Get("updated_at"))))
}

// UpstreamElapsed handles upstream elapsed.
func (c *dashscopeVideo) UpstreamElapsed(resp Response) Elapsed {
	out := elapsedDoc(resp).Get("output")
	return elapsedOf(dashscopeTime(out.Get("submit_time")), dashscopeTime(out.Get("scheduled_time")), dashscopeTime(out.Get("end_time")))
}

// UpstreamElapsed handles upstream elapsed.
func (c *klingVideo) UpstreamElapsed(resp Response) Elapsed {
	data := elapsedDoc(resp).Get("data")
	terminal := klingSnapshot(data).Terminal()
	return elapsedOf(unixTime(data.Get("created_at")), nil, endedIf(terminal, unixTime(data.Get("updated_at"))))
}

// UpstreamElapsed handles upstream elapsed.
func (c *meshyModel3D) UpstreamElapsed(resp Response) Elapsed {
	doc := elapsedDoc(resp)
	return elapsedOf(unixTime(doc.Get("created_at")), unixTime(doc.Get("started_at")), unixTime(doc.Get("finished_at")))
}

// UpstreamElapsed handles upstream elapsed.
func (c *minimaxV2) UpstreamElapsed(resp Response) Elapsed {
	task := elapsedDoc(resp).Get("task")
	terminal := false
	switch task.Get("status").String() {
	case "succeeded", "failed", "cancelled", "canceled":
		terminal = true
	}
	return elapsedOf(unixTime(task.Get("created_at")), nil, endedIf(terminal, unixTime(task.Get("updated_at"))))
}

// UpstreamElapsed handles upstream elapsed.
func (c *replicatePrediction) UpstreamElapsed(resp Response) Elapsed {
	doc := elapsedDoc(resp)
	return elapsedOf(rfc3339(doc.Get("created_at")), rfc3339(doc.Get("started_at")), rfc3339(doc.Get("completed_at")))
}
