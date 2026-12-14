package env

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Stringify renders a JSON-able value (as produced by encoding/json with or without
// UseNumber, or by the script bridge) the way ijhttp substitutes it into a request:
// strings verbatim, numbers/bools as literals, null as "null", objects and arrays as
// Jackson default-pretty-printed JSON (`{\n  "x" : 1\n}`, `[ 1, 2 ]`).
func Stringify(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil, bool, json.Number, float64, float32, int, int64, int32, uint, uint64:
		return scalar(v)
	}
	var sb strings.Builder
	pretty(&sb, v, 0)
	return sb.String()
}

func scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		b, _ := json.Marshal(t)
		return string(b)
	case bool:
		return strconv.FormatBool(t)
	case json.Number:
		return t.String()
	case float64:
		return formatFloat(t)
	case float32:
		return formatFloat(float64(t))
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case uint:
		return strconv.FormatUint(uint64(t), 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func formatFloat(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func pretty(sb *strings.Builder, v any, depth int) {
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			sb.WriteString("{ }")
			return
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		sb.WriteString("{\n")
		for i, k := range keys {
			sb.WriteString(strings.Repeat("  ", depth+1))
			sb.WriteString(scalar(k))
			sb.WriteString(" : ")
			pretty(sb, t[k], depth+1)
			if i < len(keys)-1 {
				sb.WriteString(",")
			}
			sb.WriteString("\n")
		}
		sb.WriteString(strings.Repeat("  ", depth))
		sb.WriteString("}")
	case []any:
		if len(t) == 0 {
			sb.WriteString("[ ]")
			return
		}
		sb.WriteString("[ ")
		for i, e := range t {
			if i > 0 {
				sb.WriteString(", ")
			}
			pretty(sb, e, depth)
		}
		sb.WriteString(" ]")
	default:
		sb.WriteString(scalar(v))
	}
}
