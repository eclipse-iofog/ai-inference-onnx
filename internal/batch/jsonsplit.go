package batch

import (
	"bytes"
	"encoding/json"
)

// maxParameterBytes is the largest JSON text of one parameters object.
const maxParameterBytes = 64 << 10

// jsonMark holds the bytes that jsonItems acts on. Most bytes of a large tensor are digits, and one lookup passes over them.
var jsonMark = [256]bool{'"': true, '[': true, '{': true, ']': true, '}': true, ',': true}

// jsonItems calls each with every element of the array or member of the object in raw, until each returns false.
// The items share memory with raw. raw must be one valid JSON array or object without space around it.
func jsonItems(raw []byte, each func(item []byte) bool) {
	body := raw[1 : len(raw)-1]
	depth, start := 0, 0
	for i := 0; i < len(body); i++ {
		if !jsonMark[body[i]] {
			continue
		}
		switch body[i] {
		case '"':
			i += stringEnd(body[i:])
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth > 0 {
				continue
			}
			if !each(bytes.TrimSpace(body[start:i])) {
				return
			}
			start = i + 1
		default:
		}
	}
	if last := bytes.TrimSpace(body[start:]); len(last) > 0 {
		each(last)
	}
}

// stringEnd returns the index of the quote that ends the JSON string at the start of raw.
func stringEnd(raw []byte) int {
	for i := 1; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '"':
			return i
		default:
		}
	}
	return len(raw) - 1
}

// jsonObject returns the members of the object in raw that are named in keys. Other members are ignored.
// The last of two members with one name wins. The values share memory with raw, which must be valid JSON.
func jsonObject(raw []byte, keys ...string) (map[string]json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil, false
	}
	m := make(map[string]json.RawMessage, len(keys))
	jsonItems(raw, func(member []byte) bool {
		end := stringEnd(member)
		key, ok := jsonString(member[:end+1])
		if !ok {
			return true
		}
		for _, want := range keys {
			if key == want {
				value := bytes.TrimSpace(member[end+1:])
				m[want] = json.RawMessage(bytes.TrimSpace(value[1:]))
			}
		}
		return true
	})
	return m, true
}

// jsonArray returns the elements of the array in raw. It stops after limit elements and one more,
// so the caller sees that there are too many. The elements share memory with raw, which must be valid JSON.
func jsonArray(raw []byte, limit int) ([]json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var a []json.RawMessage
	jsonItems(raw, func(item []byte) bool {
		a = append(a, json.RawMessage(item))
		return len(a) <= limit
	})
	return a, true
}
