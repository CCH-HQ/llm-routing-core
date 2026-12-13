// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&aliyunYikeTask{Declarative: vendorDeclarative("aliyun_yike.video.generate"), isVideo: true})
	Register(&aliyunYikeTask{Declarative: vendorDeclarative("aliyun_yike.image.generate"), isVideo: false})
}

type aliyunYikeTask struct {
	*Declarative
	isVideo bool
}

// DecodeSubmit decodes SubmitVideoGenerationJob / SubmitImageGenerationJob responses.
func (c *aliyunYikeTask) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if code := strings.TrimSpace(doc.Get("Code").String()); code != "" && scalar(doc.Get("JobId")) == "" {
		msg := strings.TrimSpace(doc.Get("Message").String())
		return "", Snapshot{}, fmt.Errorf("%w: %s: %s %s", ErrSubmitRejected, c.submit.Key, code, msg)
	}
	id := scalar(doc.Get("JobId"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "Created"), nil
}

// DecodeStatus decodes GetVideoGenerationJob / GetImageGenerationJob responses.
func (c *aliyunYikeTask) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	jobField := "ImageGenerationJob"
	if c.isVideo {
		jobField = "VideoGenerationJob"
	}
	job := doc.Get(jobField)
	if code := strings.TrimSpace(doc.Get("Code").String()); code != "" && !job.Exists() {
		return failedSnapshot("", code, doc.Get("Message").String()), nil
	}
	raw := strings.TrimSpace(job.Get("Status").String())
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, jobField+".Status")
	}

	switch raw {
	case "Created", "Queuing", "Queued", "Pending":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "Executing", "Running", "Processing":
		return state(ext.TaskStatusStateRunning, raw), nil
	case "Finished", "Succeeded", "Success":
		urls := aliyunYikeOutputURLs(job.Get("Output"))
		if len(urls) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the job without media output"), nil
		}
		if c.isVideo {
			millis := secondsMillis(job.Get("Duration"))
			w, h := aliyunYikeVideoSize(job.Get("Resolution").String(), job.Get("AspectRatio").String())
			assets := make([]ext.MediaAsset, 0, len(urls))
			for _, u := range urls {
				assets = append(assets, videoAsset(u, millis, w, h, nil, nil))
			}
			return succeededSnapshot(raw, assets, videoUsage(segmentsOf(assets)...)), nil
		}
		return succeededSnapshot(raw, imageAssets(urls), imageUsage(len(urls))), nil
	case "Failed", "Fail":
		errMsg := strings.TrimSpace(job.Get("ErrorMessage").String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(doc.Get("Message").String())
		}
		return failedSnapshot(raw, job.Get("ErrorCode").String(), errMsg), nil
	case "Canceled", "Cancelled":
		return cancelledSnapshot(raw), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

func aliyunYikeOutputURLs(output gjson.Result) []string {
	if !output.Exists() || output.Type == gjson.Null {
		return nil
	}
	doc := output
	if output.Type == gjson.String {
		s := strings.TrimSpace(output.Str)
		if s == "" || !gjson.Valid(s) {
			return nil
		}
		doc = gjson.Parse(s)
	}
	var urls []string
	for _, m := range doc.Get("Medias").Array() {
		link := strings.TrimSpace(m.Get("OutputUrl").String())
		if link == "" {
			link = strings.TrimSpace(m.Get("Url").String())
		}
		if link == "" {
			link = strings.TrimSpace(m.Get("URL").String())
		}
		if link != "" {
			urls = append(urls, link)
		}
	}
	return urls
}

func aliyunYikeVideoSize(resolution, aspectRatio string) (int64, int64) {
	if w, h, ok := mediashape.ParseSize(resolution); ok {
		return w, h
	}
	if edge, ok := mediashape.TierEdge(resolution); ok && edge > 0 {
		return mediashape.SizeFromShortEdge(edge, aspectRatio)
	}
	return 0, 0
}
