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
	"math"
	"strconv"
	"sync"
)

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
