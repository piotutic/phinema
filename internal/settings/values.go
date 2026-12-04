package settings

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// ValidationError lists the keys of an update that were refused, with a
// message for each.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(e.Fields)) {
		parts = append(parts, k+": "+e.Fields[k])
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// parse reads a value from its text form, as found in the environment or
// the database. It returns a message saying what is wrong when it is invalid.
func (d *decl) parse(raw string) (any, string) {
	var v any
	switch d.Type {
	case typeBool:
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return nil, "must be true or false"
		}
		v = b
	case typeInt:
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return nil, d.rangeText()
		}
		v = n
	case typeNumber:
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil {
			return nil, d.rangeText()
		}
		v = f
	default:
		str, msg := d.normalize(raw)
		if msg != "" {
			return nil, msg
		}
		v = str
	}
	if msg := d.validate(v); msg != "" {
		return nil, msg
	}
	return v, ""
}

// decode reads a value sent to the API. nil means reset to the default.
func (d *decl) decode(raw json.RawMessage) (any, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var v any
	switch d.Type {
	case typeBool:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, "must be true or false"
		}
		v = b
	case typeInt:
		var f float64
		if json.Unmarshal(raw, &f) != nil || f != math.Trunc(f) || math.Abs(f) > math.MaxInt32 {
			return nil, d.rangeText()
		}
		v = int(f)
	case typeNumber:
		var f float64
		if json.Unmarshal(raw, &f) != nil {
			return nil, d.rangeText()
		}
		v = f
	default:
		var str string
		if json.Unmarshal(raw, &str) != nil {
			return nil, "must be text"
		}
		if d.Type == typeSecret && str == "" {
			return nil, ""
		}
		str, msg := d.normalize(str)
		if msg != "" {
			return nil, msg
		}
		v = str
	}
	if msg := d.validate(v); msg != "" {
		return nil, msg
	}
	return v, ""
}

// normalize reads a string value with the setting's parser, if it has one.
func (d *decl) normalize(s string) (string, string) {
	if d.Parse == nil {
		return s, ""
	}
	return d.Parse(s)
}

// validate checks a value of the right Go type against the declared limits.
func (d *decl) validate(v any) string {
	switch d.Type {
	case typeInt, typeNumber:
		var f float64
		if n, ok := v.(int); ok {
			f = float64(n)
		} else {
			f = v.(float64)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) ||
			(d.Min != nil && f < *d.Min) || (d.Max != nil && f > *d.Max) {
			return d.rangeText()
		}
	case typeEnum:
		for _, o := range d.Options {
			if o.Value == v {
				return ""
			}
		}
		values := make([]string, len(d.Options))
		for i, o := range d.Options {
			values[i] = o.Value
		}
		return "must be one of " + strings.Join(values, ", ")
	case typeString:
		if d.pattern != nil && !d.pattern.MatchString(v.(string)) {
			return "must be " + d.Format
		}
		if d.Parse != nil {
			if _, msg := d.Parse(v.(string)); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// rangeText describes the values an int or number setting accepts.
func (d *decl) rangeText() string {
	what := "a number"
	if d.Type == typeInt {
		what = "a whole number"
	}
	num := func(f *float64) string { return strconv.FormatFloat(*f, 'f', -1, 64) }
	switch {
	case d.Min != nil && d.Max != nil:
		return fmt.Sprintf("must be %s from %s to %s", what, num(d.Min), num(d.Max))
	case d.Min != nil:
		return fmt.Sprintf("must be %s of at least %s", what, num(d.Min))
	case d.Max != nil:
		return fmt.Sprintf("must be %s of at most %s", what, num(d.Max))
	}
	return "must be " + what
}

// format writes a value in the text form parse reads.
func format(v any) string {
	switch v := v.(type) {
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return v.(string)
	}
}
