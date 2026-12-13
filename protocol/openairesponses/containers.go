package openairesponses

import (
	"github.com/tidwall/gjson"
)

type AutoContainer struct {
	Tool string

	MemoryLimit string
}

// AutoContainers handles auto containers.
func AutoContainers(body []byte) []AutoContainer {
	return AutoContainersOf(gjson.GetBytes(body, "tools"))
}

// AutoContainersOf reads the auto containers from the tools member of a Responses request, for callers that
// already located the member and must not scan the request body again.
func AutoContainersOf(tools gjson.Result) []AutoContainer {
	if !tools.IsArray() {
		return nil
	}
	var out []AutoContainer
	tools.ForEach(func(_, tool gjson.Result) bool {
		switch tool.Get("type").String() {
		case "code_interpreter":
			if container := tool.Get("container"); container.IsObject() {
				out = append(out, AutoContainer{Tool: "code_interpreter", MemoryLimit: container.Get("memory_limit").String()})
			}
		case "shell":
			if env := tool.Get("environment"); env.IsObject() && env.Get("type").String() == "container_auto" {
				out = append(out, AutoContainer{Tool: "shell", MemoryLimit: env.Get("memory_limit").String()})
			}
		}
		return true
	})
	return out
}
