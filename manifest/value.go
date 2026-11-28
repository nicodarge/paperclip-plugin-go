package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// object is a decoded JSON object that remembers the order of its keys, which decides the order of unrecognized-key
// reports. A decoded value is nil, a bool, a float64, a string, a []any or an *object.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) get(key string) (value any, present bool) {
	value, present = o.values[key]
	return value, present
}

// with is a copy of o where key holds value, at its place if o has the key and last otherwise.
func (o *object) with(key string, value any) *object {
	out := &object{keys: append([]string(nil), o.keys...), values: make(map[string]any, len(o.values)+1)}
	for k, v := range o.values {
		out.values[k] = v
	}
	if _, present := out.values[key]; !present {
		out.keys = append(out.keys, key)
	}
	out.values[key] = value
	return out
}

func parse(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	value, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data after the JSON value")
	}
	return value, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("read JSON: %w", err)
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	if delim == '[' {
		array := []any{}
		for dec.More() {
			item, itemErr := parseValue(dec)
			if itemErr != nil {
				return nil, itemErr
			}
			array = append(array, item)
		}
		_, err = dec.Token()
		return array, err
	}
	out := &object{values: map[string]any{}}
	for dec.More() {
		keyToken, keyErr := dec.Token()
		if keyErr != nil {
			return nil, fmt.Errorf("read JSON: %w", keyErr)
		}
		key, _ := keyToken.(string)
		value, valueErr := parseValue(dec)
		if valueErr != nil {
			return nil, valueErr
		}
		if _, seen := out.values[key]; !seen {
			out.keys = append(out.keys, key)
		}
		out.values[key] = value
	}
	_, err = dec.Token()
	return out, err
}

// typeName is the name zod 4 gives an input in "expected X, received Y".
func typeName(value any, present bool) string {
	if !present {
		return "undefined"
	}
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	}
	return "object"
}

// jsString is String(value) for a decoded value, as a template literal prints it.
func jsString(value any, present bool) string {
	if !present {
		return "undefined"
	}
	switch v := value.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1e21 {
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return strconv.FormatFloat(v, 'g', -1, 64)
	case string:
		return v
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			if item != nil {
				parts[i] = jsString(item, true)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// quote is JSON.stringify of a string.
func quote(s string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(s); err != nil {
		return strconv.Quote(s)
	}
	return strings.TrimSuffix(out.String(), "\n")
}
