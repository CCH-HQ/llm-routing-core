package openairesponses

import (
	"fmt"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type rawItemIDs map[int64]string

func (m rawItemIDs) fill(responseID string, index int64, itemType string) string {
	if id, ok := m[index]; ok {
		return id
	}
	id := deriveResponsesItemID(responsesOutputItemIDPrefix(itemType), responseID, int(index))
	m[index] = id
	return id
}

func patchResponseObject(data []byte, prefix, responseID, previousResponseID string, ids rawItemIDs) ([]byte, error) {
	out, err := sjson.SetBytes(data, prefix+"id", responseID)
	if err != nil {
		return nil, fmt.Errorf("rewrite %sid: %w", prefix, err)
	}
	if previousResponseID != "" {
		if out, err = sjson.SetBytes(out, prefix+"previous_response_id", previousResponseID); err != nil {
			return nil, fmt.Errorf("rewrite %sprevious_response_id: %w", prefix, err)
		}
	}
	var setErr error
	gjson.GetBytes(out, prefix+"output").ForEach(func(k, item gjson.Result) bool {
		if !item.IsObject() || item.Get("id").String() != "" {
			return true
		}
		id := ids.fill(responseID, k.Int(), item.Get("type").String())
		out, setErr = sjson.SetBytes(out, fmt.Sprintf("%soutput.%d.id", prefix, k.Int()), id)
		return setErr == nil
	})
	if setErr != nil {
		return nil, fmt.Errorf("fill %soutput item id: %w", prefix, setErr)
	}
	return out, nil
}

// PatchManagedResponseBody handles patch managed response body.
func PatchManagedResponseBody(body []byte, responseID, previousResponseID string) ([]byte, bool, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return body, false, nil
	}
	out, err := patchResponseObject(body, "", responseID, previousResponseID, rawItemIDs{})
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func patchManagedStreamFrame(data []byte, responseID, previousResponseID string, ids rawItemIDs) ([]byte, error) {
	if !gjson.ValidBytes(data) {
		return data, nil
	}
	out := data
	var err error
	if gjson.GetBytes(out, "response").IsObject() {
		if out, err = patchResponseObject(out, "response.", responseID, previousResponseID, ids); err != nil {
			return nil, err
		}
	}
	if gjson.GetBytes(out, "response_id").Exists() {
		if out, err = sjson.SetBytes(out, "response_id", responseID); err != nil {
			return nil, fmt.Errorf("rewrite response_id: %w", err)
		}
	}
	index := gjson.GetBytes(out, "output_index")
	if index.Type != gjson.Number {
		return out, nil
	}
	if item := gjson.GetBytes(out, "item"); item.IsObject() {
		if item.Get("id").String() != "" {
			return out, nil
		}
		if out, err = sjson.SetBytes(out, "item.id", ids.fill(responseID, index.Int(), item.Get("type").String())); err != nil {
			return nil, fmt.Errorf("fill item.id: %w", err)
		}
		return out, nil
	}
	id, filled := ids[index.Int()]
	if !filled || gjson.GetBytes(out, "item_id").String() != "" {
		return out, nil
	}
	if out, err = sjson.SetBytes(out, "item_id", id); err != nil {
		return nil, fmt.Errorf("fill item_id: %w", err)
	}
	return out, nil
}
