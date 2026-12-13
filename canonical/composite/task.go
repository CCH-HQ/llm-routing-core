// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"errors"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

type MediaTask struct {
	Task          ext.MediaTask
	Status        ext.TaskStatus
	Assets        []ext.MediaAsset
	LowPolyFailed bool `json:"-"`

	Params map[string]any `json:"-"`
}

// Validate validates validate invariants.
func (t *MediaTask) Validate() error {
	if t == nil {
		return nil
	}
	if err := check("task", &t.Task); err != nil {
		return err
	}
	if err := check("task.status", &t.Status); err != nil {
		return err
	}
	return checkEach("task.assets", t.Assets)
}

// Task handles task.
func (e *ResponseExt) Task() (MediaTask, bool, error) {
	if e == nil || e.MediaTask == nil && e.TaskStatus == nil {
		return MediaTask{}, false, nil
	}
	if e.MediaTask == nil || e.TaskStatus == nil {
		return MediaTask{}, false, errors.New("response ext: MediaTask and TaskStatus must be set together")
	}
	return MediaTask{
		Task:   deepCopy(*e.MediaTask),
		Status: deepCopy(*e.TaskStatus),
		Assets: deepCopy(e.MediaAsset),
	}, true, nil
}

// SetTask handles set task.
func (e *ResponseExt) SetTask(t MediaTask) {
	task, status := deepCopy(t.Task), deepCopy(t.Status)
	e.MediaTask, e.TaskStatus = &task, &status
	e.MediaAsset = deepCopy(t.Assets)
}

type Measured struct {
	Width          *int64
	Height         *int64
	FPS            *int64
	DurationMillis *int64
	HasAudio       *bool
}

// ApplyMeasured handles apply measured.
func ApplyMeasured(a *ext.MediaAsset, m Measured) {
	upstream, probe := ext.MeasureSourceUpstream, ext.MeasureSourceProbe
	fillInt := func(v **int64, src **ext.MeasureSource, measured *int64) {
		switch {
		case *v != nil:
			if *src == nil {
				*src = &upstream
			}
		case measured != nil:
			x := *measured
			*v, *src = &x, &probe
		}
	}
	fillInt(&a.Width, &a.WidthSource, m.Width)
	fillInt(&a.Height, &a.HeightSource, m.Height)
	fillInt(&a.Fps, &a.FpsSource, m.FPS)
	fillInt(&a.DurationMillis, &a.DurationMillisSource, m.DurationMillis)
	switch {
	case a.HasAudio != nil:
		if a.HasAudioSource == nil {
			a.HasAudioSource = &upstream
		}
	case m.HasAudio != nil:
		x := *m.HasAudio
		a.HasAudio, a.HasAudioSource = &x, &probe
	}
}
