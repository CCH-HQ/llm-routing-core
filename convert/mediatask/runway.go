// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const runwayMicrosPerCredit = 10_000

func init() {
	Register(&runwayVideo{Declarative: vendorDeclarative("runway.video.generate")})
}

type runwayVideo struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *runwayVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "PENDING"), nil
}

// DecodeStatus decodes status from wire format.
func (c *runwayVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	switch raw {
	case "PENDING", "THROTTLED":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "SUCCEEDED":
		var assets []ext.MediaAsset
		for _, link := range doc.Get("output").Array() {
			if link.String() != "" {
				assets = append(assets, videoAsset(link.String(), nil, 0, 0, nil, nil))
			}
		}
		if len(assets) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the task without an output"), nil
		}
		return succeededSnapshot(raw, assets, reportedCostUsage(doc.Get("cost.credits"), runwayMicrosPerCredit, 1)), nil
	case "FAILED":
		return failedSnapshot(raw, doc.Get("failureCode").String(), doc.Get("failure").String()), nil
	case "CANCELLED":
		return cancelledSnapshot(raw), nil
	}
	snap := state(ext.TaskStatusStateRunning, raw)
	snap.Status.ProgressPpm = fractionPpm(doc.Get("progress"))
	return snap, nil
}
