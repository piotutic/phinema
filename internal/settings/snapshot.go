package settings

// Source says where a setting's current value comes from.
type Source string

// The value sources, in order of precedence.
const (
	fromEnv     Source = "env"
	fromSaved   Source = "saved"
	fromDefault Source = "default"
)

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
