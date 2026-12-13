// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

var taskFormats = map[string]bool{
	"luma": true, "meshy": true, "tripo": true, "hunyuan3d": true, "rodin": true,
	"ark": false, "dashscope": false, "fal": false, "kling": false, "minimax": false, "replicate": false, "runway": false, "stability": false,
	"aliyun_yike":         false,
	"google_interactions": false,
}

func TaskEndpointType(endpointType string) bool {
	return endpointType == "video" || endpointType == "model3d"
}

func ChecksTaskResponse(endpoint string) bool {
	_, ok := taskEndpoint(endpoint)
	return ok
}

func taskEndpoint(endpoint string) (*catgen.Endpoint, bool) {
	ep, ok := catalog.EndpointByID(endpoint)
	if !ok || !TaskEndpointType(ep.EndpointType) {
		return nil, false
	}
	if _, ok := taskFormats[ep.Format]; !ok {
		return nil, false
	}
	return ep, true
}

// CheckTaskResponse handles check task response.
func CheckTaskResponse(endpoint string, body []byte) error {
	ep, ok := taskEndpoint(endpoint)
	if !ok {
		return fmt.Errorf("mediatask: endpoint %q is not a video or 3D endpoint of a vendor task format", endpoint)
	}
	if !taskFormats[ep.Format] && ep.AsyncTask == nil {
		return nil
	}
	if !gjson.ValidBytes(body) || !gjson.Parse(jsonview.Of(body)).IsObject() {
		return fmt.Errorf("%s decode response: body is not a JSON object", ep.Format)
	}
	return nil
}
