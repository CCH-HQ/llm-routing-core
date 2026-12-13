package rawview

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// ObjectChars handles object chars.
func ObjectChars(obj gjson.Result) int64 {
	if !obj.IsObject() {
		return 0
	}
	n := rawValueChars(obj, "", false)
	if n <= 2 {
		return 0
	}
	return n
}

// SchemaChars handles schema chars.
func SchemaChars(obj gjson.Result) int64 {
	if !obj.IsObject() {
		return 0
	}
	n := rawValueChars(obj, "", true)
	if n <= 2 {
		return 0
	}
	return n
}

// MapChars handles map chars.
func MapChars(m map[string]any) int64 {
	if len(m) == 0 {
		return 0
	}
	return mapValueChars(m)
}

func rawValueChars(v gjson.Result, key string, lowercaseType bool) int64 {
	switch v.Type {
	case gjson.Null:
		return 4
	case gjson.False:
		return 5
	case gjson.True:
		return 4
	case gjson.Number:
		return floatChars(v.Float())
	case gjson.String:
		s := v.String()
		if lowercaseType && key == "type" {
			s = strings.TrimSpace(s)
		}
		return int64(utf8.RuneCountInString(s)) + 2
	}
	if v.IsArray() {
		n, count := int64(2), int64(0)
		v.ForEach(func(_, elem gjson.Result) bool {

			n += rawValueChars(elem, key, lowercaseType)
			count++
			return true
		})
		if count > 1 {
			n += count - 1
		}
		return n
	}

	byKey := map[string]int64{}
	v.ForEach(func(k, child gjson.Result) bool {
		name := k.String()
		byKey[name] = int64(utf8.RuneCountInString(name)) + 3 + rawValueChars(child, name, lowercaseType)
		return true
	})
	n := int64(2)
	for _, c := range byKey {
		n += c
	}
	if len(byKey) > 1 {
		n += int64(len(byKey) - 1)
	}
	return n
}

func mapValueChars(m map[string]any) int64 {
	n := int64(2)
	for k, child := range m {
		n += int64(utf8.RuneCountInString(k)) + 3 + anyValueChars(child)
	}
	if len(m) > 1 {
		n += int64(len(m) - 1)
	}
	return n
}

func anyValueChars(v any) int64 {
	switch typed := v.(type) {
	case nil:
		return 4
	case bool:
		if typed {
			return 4
		}
		return 5
	case string:
		return int64(utf8.RuneCountInString(typed)) + 2
	case float64:
		return floatChars(typed)
	case float32:
		return floatChars(float64(typed))
	case int:
		return floatChars(float64(typed))
	case int64:
		return floatChars(float64(typed))
	case json.Number:
		f, err := typed.Float64()
		if err != nil {
			panic(fmt.Sprintf("rawview: tool schema number %q is not a float64: %v", typed.String(), err))
		}
		return floatChars(f)
	case map[string]any:
		return mapValueChars(typed)
	case []any:
		n := int64(2)
		for _, elem := range typed {
			n += anyValueChars(elem)
		}
		if len(typed) > 1 {
			n += int64(len(typed) - 1)
		}
		return n
	case []string:
		n := int64(2)
		for _, elem := range typed {
			n += int64(utf8.RuneCountInString(elem)) + 2
		}
		if len(typed) > 1 {
			n += int64(len(typed) - 1)
		}
		return n
	default:
		panic(fmt.Sprintf("rawview: tool schema holds a %T value, which JSON decoding never produces", v))
	}
}

func floatChars(f float64) int64 {
	if f == 0 {

		f = 0
	}
	var buf [32]byte
	return int64(len(strconv.AppendFloat(buf[:0], f, 'g', -1, 64)))
}
