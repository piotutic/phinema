// Package settings is Phinema's configuration. Every setting is declared once,
// in schema.go, with its type, default, limits, environment variable and UI
// text; environment handling, validation, persistence and the settings API
// all follow from that declaration.
//
// A setting's value comes from its environment variable when that is set (the
// setting is then locked), otherwise from the value saved in the database,
// otherwise from its default.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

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

// Source says where a setting's current value comes from.
type Source string

// The value sources, in order of precedence.
const (
	fromEnv     Source = "env"
	fromSaved   Source = "saved"
	fromDefault Source = "default"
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

// Store persists saved values.
type Store interface {
	Settings() (map[string]string, error)
	// UpdateSettings applies all changes in one transaction; a nil value
	// deletes the key.
	UpdateSettings(changes map[string]*string) error
}

// Settings holds the resolved value of every declared setting.
type Settings struct {
	// writeMu serialises updates, including their change notifications.
	writeMu sync.Mutex

	mu      sync.RWMutex
	store   Store
	env     map[string]bool // keys pinned by the environment
	saved   map[string]any  // values saved in the database, by key
	current map[string]any  // the configured value: env, saved or default
	// active is the value in effect. It differs from current only for a
	// restart-required setting changed since Load.
	active   map[string]any
	watchers map[string][]func(any)
}

// New resolves every setting from the environment and the defaults. Settings
// that are not env-only are read from the database once Load is called.
// lookupEnv is normally os.LookupEnv. An empty variable counts as unset; an
// invalid one is an error that names it.
func New(lookupEnv func(string) (string, bool)) (*Settings, error) {
	s := &Settings{
		env:      map[string]bool{},
		saved:    map[string]any{},
		current:  map[string]any{},
		active:   map[string]any{},
		watchers: map[string][]func(any){},
	}
	var errs []error
	for _, d := range defs {
		s.current[d.Key] = d.def
		raw, ok := lookupEnv(d.Env)
		if !ok || raw == "" {
			continue
		}
		v, msg := d.parse(raw)
		if msg != "" {
			errs = append(errs, fmt.Errorf("%s=%q: %s", d.Env, raw, msg))
			continue
		}
		s.env[d.Key] = true
		s.current[d.Key] = v
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	for k, v := range s.current {
		s.active[k] = v
	}
	return s, nil
}

// legacyCacheLimit is where the cache limit was kept, in bytes, before
// settings were declared.
const legacyCacheLimit = "cache_limit_bytes"

// Load reads saved values from the store, migrating old keys first. The values
// in effect at the end of Load are the ones restart-required settings keep
// until the process restarts. A saved value that is no longer valid is
// ignored and logged. Call Load once.
func (s *Settings) Load(st Store, log *slog.Logger) error {
	if err := migrate(st, log); err != nil {
		return fmt.Errorf("migrate settings: %w", err)
	}
	stored, err := st.Settings()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = st
	for _, d := range defs {
		raw, ok := stored[d.Key]
		if !ok || d.EnvOnly {
			continue
		}
		v, msg := d.parse(raw)
		if msg != "" && d.Repair != nil {
			if fixed, ok := d.Repair(raw); ok {
				if v, msg = d.parse(fixed); msg == "" {
					log.Warn("saved setting no longer valid; keeping what it can", "key", d.Key, "saved", raw, "using", v)
				}
			}
		}
		if msg != "" {
			log.Warn("ignoring invalid saved setting", "key", d.Key, "error", msg)
			continue
		}
		s.saved[d.Key] = v
		if !s.env[d.Key] {
			s.current[d.Key] = v
		}
	}
	for k, v := range s.current {
		s.active[k] = v
	}
	return nil
}

// migrate moves the cache limit from its old byte-valued key to
// cache.limit_gb, unless that is already saved, and removes the old key.
func migrate(st Store, log *slog.Logger) error {
	stored, err := st.Settings()
	if err != nil {
		return err
	}
	old, ok := stored[legacyCacheLimit]
	if !ok {
		return nil
	}
	changes := map[string]*string{legacyCacheLimit: nil}
	bytes, err := strconv.ParseInt(old, 10, 64)
	if _, saved := stored[CacheLimitGB.def.Key]; !saved && err == nil && bytes > 0 {
		gb := math.Round(float64(bytes)/(1<<30)*1000) / 1000
		gb = max(gb, *CacheLimitGB.def.Min)
		v := format(gb)
		changes[CacheLimitGB.def.Key] = &v
		log.Info("migrated cache limit setting", "bytes", bytes, "gb", gb)
	}
	return st.UpdateSettings(changes)
}

// Get returns the value of a setting that is in effect: for a
// restart-required setting, the value the process started with.
func Get[T Value](s *Settings, k Key[T]) T {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.active[k.def.Key].(T)
}

// Watch calls fn with the new value whenever a live setting changes. It runs
// on the goroutine that made the change and must not call Update. Watching a
// restart-required or env-only setting is a mistake and panics.
func Watch[T Value](s *Settings, k Key[T], fn func(T)) {
	if k.def.Restart || k.def.EnvOnly {
		panic("settings: " + k.def.Key + " does not change while running")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.watchers[k.def.Key] = append(s.watchers[k.def.Key], func(v any) { fn(v.(T)) })
}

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

// Update saves new values given as JSON, keyed by setting key. A JSON null,
// or an empty string for a secret, deletes the saved value so the default
// applies again. Either every change is saved or, when any key is unknown,
// locked or invalid, none is and the error is a *ValidationError. Live
// settings take effect before Update returns.
func (s *Settings) Update(changes map[string]json.RawMessage) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	fields := map[string]string{}
	values := map[string]any{} // nil means reset
	s.mu.RLock()
	loaded := s.store != nil
	for key, raw := range changes {
		d := byKey[key]
		switch {
		case d == nil:
			fields[key] = "unknown setting"
		case d.EnvOnly:
			fields[key] = "can only be set with " + d.Env
		case s.env[key]:
			fields[key] = "set by " + d.Env
		default:
			v, msg := d.decode(raw)
			if msg != "" {
				fields[key] = msg
				continue
			}
			values[key] = v
		}
	}
	s.mu.RUnlock()
	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	if !loaded {
		return errors.New("settings: Update called before Load")
	}

	writes := map[string]*string{}
	for key, v := range values {
		if v == nil {
			writes[key] = nil
			continue
		}
		str := format(v)
		writes[key] = &str
	}
	if err := s.store.UpdateSettings(writes); err != nil {
		return err
	}

	type change struct {
		watchers []func(any)
		value    any
	}
	var notify []change
	s.mu.Lock()
	for key, v := range values {
		d := byKey[key]
		if v == nil {
			delete(s.saved, key)
			v = d.def
		} else {
			s.saved[key] = v
		}
		s.current[key] = v
		if d.Restart || s.active[key] == v {
			continue
		}
		s.active[key] = v
		notify = append(notify, change{s.watchers[key], v})
	}
	s.mu.Unlock()
	for _, c := range notify {
		for _, fn := range c.watchers {
			fn(c.value)
		}
	}
	return nil
}

// Snapshot is every setting with its declaration and current value, grouped
// as declared. It is the settings API's response body.
type Snapshot struct {
	Groups []GroupSnapshot `json:"groups"`
}

// GroupSnapshot is one section of a Snapshot.
type GroupSnapshot struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Settings []Entry `json:"settings"`
}

// Entry describes one setting. Fields that do not apply are left out of the
// JSON: a secret has Set instead of Default and Value, and only
// restart-required settings report PendingRestart.
type Entry struct {
	Key            string   `json:"key"`
	Type           Type     `json:"type"`
	Label          string   `json:"label"`
	Help           string   `json:"help,omitempty"`
	Unit           string   `json:"unit,omitempty"`
	Min            *float64 `json:"min,omitempty"`
	Max            *float64 `json:"max,omitempty"`
	Step           *float64 `json:"step,omitempty"`
	Options        []Option `json:"options,omitempty"`
	Default        any      `json:"default,omitempty"`
	Value          any      `json:"value,omitempty"`
	Set            *bool    `json:"set,omitempty"`
	Source         Source   `json:"source"`
	Env            string   `json:"env,omitempty"`
	Locked         bool     `json:"locked"`
	EnvOnly        bool     `json:"envOnly,omitempty"`
	Restart        bool     `json:"restart,omitempty"`
	PendingRestart *bool    `json:"pendingRestart,omitempty"`
}

// Snapshot returns every setting's declaration and current value.
func (s *Settings) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Snapshot{Groups: make([]GroupSnapshot, 0, len(groups))}
	for _, g := range groups {
		gs := GroupSnapshot{ID: g.ID, Label: g.Label, Settings: []Entry{}}
		for _, d := range defs {
			if d.Group == g.ID {
				gs.Settings = append(gs.Settings, s.entry(d))
			}
		}
		out.Groups = append(out.Groups, gs)
	}
	return out
}

func (s *Settings) entry(d *decl) Entry {
	e := Entry{
		Key: d.Key, Type: d.Type, Label: d.Label, Help: d.Help, Unit: d.Unit,
		Min: d.Min, Max: d.Max, Step: d.Step, Options: d.Options,
		Env: d.Env, EnvOnly: d.EnvOnly, Restart: d.Restart,
		Source: fromDefault,
	}
	e.Locked = s.env[d.Key]
	if _, ok := s.saved[d.Key]; ok {
		e.Source = fromSaved
	}
	if e.Locked {
		e.Source = fromEnv
	}
	v := s.current[d.Key]
	if d.Type == typeSecret {
		set := v != ""
		e.Set = &set
	} else {
		e.Default, e.Value = d.def, v
	}
	if d.Restart {
		pending := v != s.active[d.Key]
		e.PendingRestart = &pending
	}
	return e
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
