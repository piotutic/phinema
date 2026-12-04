package settings

import "regexp"

// Type is the kind of value a setting holds.
type Type string

// The setting types. typeBool holds a bool, typeInt an int, typeNumber a
// float64, and typeString, typeEnum and typeSecret a string. A secret's
// value is never reported, only whether it is set.
const (
	typeBool   Type = "bool"
	typeInt    Type = "int"
	typeNumber Type = "number"
	typeString Type = "string"
	typeEnum   Type = "enum"
	typeSecret Type = "secret"
)

// Value is the set of Go types a setting can hold.
type Value interface {
	bool | int | float64 | string
}

// Option is one choice of an enum setting.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// decl declares a setting. Declare one with declare in schema.go.
type decl struct {
	// Key is the dotted name used in the API and the database, such as
	// "cache.limit_gb".
	Key   string
	Type  Type
	Group string
	Label string
	Help  string
	// Unit is shown next to numeric inputs, such as "GB".
	Unit string
	// Min, Max and Step bound int and number settings; nil means unbounded.
	// Step is a hint for the UI only.
	Min, Max, Step *float64
	// Options lists the choices of an enum setting.
	Options []Option
	// Pattern is a regular expression every value of a string setting must
	// match in full; Format says what such a value looks like, for messages
	// ("a language tag such as en-US").
	Pattern string
	Format  string
	// Parse, when set, checks a string value in place of Pattern: it returns
	// the value's canonical form ("pt-br" becomes "pt-BR"), which is what is
	// stored, or a message saying what is wrong.
	Parse func(string) (string, string)
	// Repair, when set, turns a saved value Parse refuses into one it takes
	// (a language with an unknown region into the language), so a stricter
	// check does not throw a preference away on startup.
	Repair func(string) (string, bool)
	// Env is the environment variable that pins the setting.
	Env string
	// Restart says a change takes effect only after Phinema restarts.
	Restart bool
	// EnvOnly settings are needed before the database opens, so they can only
	// come from the environment.
	EnvOnly bool

	def     any // the default, of the Go type that matches Type
	pattern *regexp.Regexp
}

// Key is a typed handle to a declared setting. Read it with Get.
type Key[T Value] struct {
	def *decl
}

// section is a titled section of settings.
type section struct {
	ID    string
	Label string
}

var (
	defs   []*decl
	byKey  = map[string]*decl{}
	groups []section
)

// group registers a section; settings are shown in the order groups and
// settings are declared.
func group(id, label string) string {
	groups = append(groups, section{ID: id, Label: label})
	return id
}

// declare registers a setting with its default value. It panics on a
// declaration that does not make sense, so mistakes fail every test run.
func declare[T Value](d decl, value T) Key[T] {
	d.def = value
	switch any(value).(type) {
	case bool:
		check(&d, d.Type == typeBool, "a bool default needs type Bool")
	case int:
		check(&d, d.Type == typeInt, "an int default needs type Int")
	case float64:
		check(&d, d.Type == typeNumber, "a float64 default needs type Number")
	case string:
		check(&d, d.Type == typeString || d.Type == typeEnum || d.Type == typeSecret,
			"a string default needs type String, Enum or Secret")
	}
	check(&d, d.Key != "" && d.Label != "" && d.Env != "", "key, label and env are required")
	check(&d, byKey[d.Key] == nil, "declared twice")
	check(&d, d.Type == typeEnum || d.Options == nil, "only Enum settings have options")
	check(&d, d.Type != typeEnum || len(d.Options) > 0, "an Enum setting needs options")
	check(&d, d.Type != typeSecret || any(value) == any(""), "a Secret setting has no default")
	check(&d, d.Pattern == "" || d.Type == typeString, "only String settings have a pattern")
	check(&d, d.Parse == nil || d.Type == typeString, "only String settings have a parser")
	check(&d, d.Parse == nil || d.Pattern == "", "a parser replaces the pattern")
	check(&d, d.Repair == nil || d.Parse != nil, "a repair needs a parser")
	check(&d, (d.Pattern == "") == (d.Format == ""), "a pattern needs a format, and a format a pattern")
	if d.Pattern != "" {
		d.pattern = regexp.MustCompile(`^(?:` + d.Pattern + `)$`)
	}
	check(&d, !d.EnvOnly || !d.Restart, "an env-only setting cannot change, so it needs no restart flag")
	known := false
	for _, g := range groups {
		known = known || g.ID == d.Group
	}
	check(&d, known, "unknown group")
	check(&d, d.validate(value) == "", "default out of range")
	defs = append(defs, &d)
	byKey[d.Key] = &d
	return Key[T]{def: &d}
}

func check(d *decl, ok bool, msg string) {
	if !ok {
		panic("settings: " + d.Key + ": " + msg)
	}
}
