package settings

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/store"
)

// Settings of the types no real setting uses yet, declared for these tests
// only.
var (
	groupTest  = group("test", "Test")
	testSecret = declare(decl{
		Key: "test.api_key", Type: typeSecret, Group: groupTest, Label: "API key", Env: "PHINEMA_TEST_API_KEY",
	}, "")
	testEnum = declare(decl{
		Key: "test.quality", Type: typeEnum, Group: groupTest, Label: "Quality", Env: "PHINEMA_TEST_QUALITY",
		Options: []Option{{"low", "Low"}, {"high", "High"}},
	}, "high")
)

var quiet = slog.New(slog.DiscardHandler)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "phinema.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func envOf(pairs ...string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		for i := 0; i+1 < len(pairs); i += 2 {
			if pairs[i] == key {
				return pairs[i+1], true
			}
		}
		return "", false
	}
}

// load builds Settings over db with the given environment.
func load(t *testing.T, db *store.Store, env ...string) *Settings {
	t.Helper()
	s, err := New(envOf(env...))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Load(db, quiet); err != nil {
		t.Fatal(err)
	}
	return s
}

func save(t *testing.T, db *store.Store, kv ...string) {
	t.Helper()
	changes := map[string]*string{}
	for i := 0; i+1 < len(kv); i += 2 {
		changes[kv[i]] = &kv[i+1]
	}
	if err := db.UpdateSettings(changes); err != nil {
		t.Fatal(err)
	}
}

func update(s *Settings, body string) error {
	var changes map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &changes); err != nil {
		panic(err)
	}
	return s.Update(changes)
}

func entry(t *testing.T, s *Settings, key string) Entry {
	t.Helper()
	for _, g := range s.Snapshot().Groups {
		for _, e := range g.Settings {
			if e.Key == key {
				return e
			}
		}
	}
	t.Fatalf("no setting %q", key)
	return Entry{}
}

func TestPrecedence(t *testing.T) {
	db := openStore(t)
	save(t, db, "cache.limit_gb", "30", "torrent.upload_limit_kbps", "100", "server.listen", ":1")
	s := load(t, db,
		"PHINEMA_CACHE_LIMIT_GB", "50",
		"PHINEMA_ALLOWED_HOSTS", "", // empty counts as unset
		"PHINEMA_DATA", "/srv/phinema")

	cases := []struct {
		key    string
		got    any
		want   any
		source Source
	}{
		{"cache.limit_gb", Get(s, CacheLimitGB), 50.0, fromEnv},
		{"torrent.upload_limit_kbps", Get(s, UploadLimitKBps), 100, fromSaved},
		{"torrent.download_limit_kbps", Get(s, DownloadLimitKBps), 0, fromDefault},
		{"server.allowed_hosts", Get(s, AllowedHosts), "", fromDefault},
		{"server.data_dir", Get(s, DataDir), "/srv/phinema", fromEnv},
		// Env-only settings ignore anything saved.
		{"server.listen", Get(s, Listen), ":8080", fromDefault},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.key, c.got, c.want)
		}
		e := entry(t, s, c.key)
		if e.Source != c.source || e.Value != c.want || e.Locked != (c.source == fromEnv) {
			t.Errorf("%s entry = %+v, want source %s", c.key, e, c.source)
		}
	}
}

func TestEnvOnlyBeforeLoad(t *testing.T) {
	s, err := New(envOf("PHINEMA_LISTEN", "127.0.0.1:9000", "PHINEMA_OFFLINE", "true"))
	if err != nil {
		t.Fatal(err)
	}
	if Get(s, Listen) != "127.0.0.1:9000" || Get(s, DataDir) != "data" || !Get(s, Offline) {
		t.Fatalf("listen %q, data %q, offline %v", Get(s, Listen), Get(s, DataDir), Get(s, Offline))
	}
	if err := update(s, `{"cache.limit_gb": 5}`); err == nil {
		t.Fatal("Update before Load succeeded")
	}
}

func TestInvalidEnvNamesTheVariable(t *testing.T) {
	_, err := New(envOf(
		"PHINEMA_PEER_PORT", "http",
		"PHINEMA_SEED", "maybe",
		"PHINEMA_CACHE_LIMIT_GB", "0.5",
		"PHINEMA_TEST_QUALITY", "medium",
		"PHINEMA_UPLOAD_LIMIT_KBPS", "100", // valid
	))
	if err == nil {
		t.Fatal("invalid environment accepted")
	}
	for _, want := range []string{
		`PHINEMA_PEER_PORT="http": must be a whole number from 0 to 65535`,
		`PHINEMA_SEED="maybe": must be true or false`,
		`PHINEMA_CACHE_LIMIT_GB="0.5": must be a number of at least 1`,
		`PHINEMA_TEST_QUALITY="medium": must be one of low, high`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "UPLOAD") {
		t.Errorf("error %q names a valid variable", err)
	}
}

func TestValidation(t *testing.T) {
	s := load(t, openStore(t))
	cases := []struct {
		key, value string
		ok         bool
	}{
		{"cache.limit_gb", `1`, true},
		{"cache.limit_gb", `2.5`, true},
		{"cache.limit_gb", `0.99`, false},
		{"cache.limit_gb", `"20"`, false},
		{"cache.limit_gb", `true`, false},
		{"torrent.peer_port", `0`, true},
		{"torrent.peer_port", `65535`, true},
		{"torrent.peer_port", `65536`, false},
		{"torrent.peer_port", `-1`, false},
		{"torrent.peer_port", `1.5`, false},
		{"torrent.peer_port", `1e30`, false},
		{"torrent.seed", `false`, true},
		{"torrent.seed", `"false"`, false},
		{"torrent.seed", `0`, false},
		{"server.allowed_hosts", `"a.example.org,b.example.org"`, true},
		{"server.allowed_hosts", `""`, true},
		{"server.allowed_hosts", `5`, false},
		{"test.quality", `"low"`, true},
		{"test.quality", `"medium"`, false},
		{"test.api_key", `"k-123"`, true},
		{"test.api_key", `123`, false},
		{"metadata.language", `"pt-BR"`, true},
		{"metadata.language", `"de"`, true},
		{"metadata.language", `"en_US"`, false},
		{"metadata.language", `"en-us"`, true},
		{"metadata.language", `""`, false},
		{"metadata.language", `"en-US; DROP"`, false},
	}
	for _, c := range cases {
		err := update(s, `{"`+c.key+`": `+c.value+`}`)
		if (err == nil) != c.ok {
			t.Errorf("%s = %s: error %v, want ok=%v", c.key, c.value, err, c.ok)
		}
	}
	if msg := update(s, `{"metadata.language": "en_US"}`); msg == nil ||
		!strings.Contains(msg.Error(), "must be a language tag such as en-US or pt-BR") {
		t.Errorf("language error = %v", msg)
	}
	if Get(s, MetadataLanguage) != "en-US" { // the last valid one, "en-us", normalised
		t.Errorf("language %q", Get(s, MetadataLanguage))
	}
	if Get(s, CacheLimitGB) != 2.5 || Get(s, Seed) != true || Get(s, testEnum) != "low" {
		t.Errorf("cache %v, seed %v, quality %v", Get(s, CacheLimitGB), Get(s, Seed), Get(s, testEnum))
	}
}

func TestLanguageTags(t *testing.T) {
	const (
		subs  = "playback.subtitle_language"
		audio = "playback.audio_language"
		meta  = "metadata.language"
	)
	cases := []struct {
		key, value string
		want       string // the stored value when accepted
		refused    string // part of the message when refused
	}{
		{subs, "en", "en", ""},
		{subs, "pt-br", "pt-BR", ""},
		{subs, "PT-BR", "pt-BR", ""},
		{subs, "EN", "en", ""},
		{subs, " pt-BR ", "pt-BR", ""},
		{subs, "zh-hant-tw", "zh-Hant-TW", ""},
		{subs, "es-419", "es-419", ""}, // UN M.49 Latin America
		{subs, "", "", ""},
		{subs, "pt-EN", "", `"EN" is not a country or region code`},
		{subs, "pt-AA", "", `"AA" is not a country or region code`},
		{subs, "es-999", "", `"999" is not a country or region code`},
		// Reserved or withdrawn, not current ISO 3166-1.
		{subs, "en-UN", "", `"UN" is not a country or region code`},
		{subs, "en-EZ", "", `"EZ" is not a country or region code`},
		{subs, "ru-SU", "", `"SU" is not a country or region code`},
		{subs, "en-UK", "", `"UK" is not a country or region code`},
		{subs, "sr-YU", "", `"YU" is not a country or region code`},
		{subs, "en-GB", "en-GB", ""},
		// User-assigned, but in wide use for Kosovo.
		{subs, "sq-XK", "sq-XK", ""},
		{subs, "sr-xk", "sr-XK", ""},
		{meta, "en-UN", "", `"UN" is not a country or region code`},
		{subs, "xx", "", "must be a language code such as en or pt-BR"},
		{subs, "e", "", "must be a language code"},
		{subs, "english", "", "must be a language code"},
		{subs, "pt_BR", "", "must be a language code"},
		{subs, "pt-", "", "must be a language code"},
		{subs, "pt-BR-x-foo", "", "must be a language code"},
		{subs, "en-US-u-ca-gregory", "", "must be a language code"},
		{audio, "JA", "ja", ""},
		{audio, "deu", "de", ""}, // the code media info gives the same language
		{audio, "", "", ""},
		{audio, "ja jp", "", "must be a language code such as en or ja"},
		{meta, "de-de", "de-DE", ""},
		{meta, "fr", "fr", ""},
		{meta, "deu", "de", ""},
		{meta, "pt-EN", "", `"EN" is not a country or region code`},
		{meta, "es-419", "", "must be a language tag such as en-US or pt-BR"},
		{meta, "zh-Hant-TW", "", "must be a language tag"},
		{meta, "", "", "must be a language tag"},
		{meta, "en-US; DROP", "", "must be a language tag"},
	}
	for _, c := range cases {
		t.Run(c.key+"="+c.value, func(t *testing.T) {
			s := load(t, openStore(t))
			body, _ := json.Marshal(map[string]string{c.key: c.value})
			err := update(s, string(body))
			if c.refused != "" {
				if err == nil || !strings.Contains(err.Error(), c.refused) {
					t.Fatalf("error %v, want one saying %q", err, c.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := entry(t, s, c.key).Value; got != c.want {
				t.Errorf("value %q, want %q", got, c.want)
			}
		})
	}
}

func TestSavedLanguageLoads(t *testing.T) {
	cases := []struct {
		key, saved string
		want       string
		source     Source
	}{
		{"playback.subtitle_language", "pt-br", "pt-BR", fromSaved},
		{"playback.subtitle_language", "en", "en", fromSaved},
		// A real language with a made-up region keeps the language.
		{"playback.subtitle_language", "pt-EN", "pt", fromSaved},
		{"playback.audio_language", "ja-XX", "ja", fromSaved},
		{"metadata.language", "pt-EN", "pt", fromSaved},
		{"metadata.language", "zh-Hant-TW", "zh", fromSaved},
		// Nothing worth keeping: the default applies.
		{"playback.audio_language", "not a tag", "", fromDefault},
		{"playback.subtitle_language", "xx-EN", "", fromDefault},
		{"metadata.language", "en_US", "en-US", fromDefault},
	}
	for _, c := range cases {
		t.Run(c.key+"="+c.saved, func(t *testing.T) {
			db := openStore(t)
			save(t, db, c.key, c.saved)
			s := load(t, db)
			if e := entry(t, s, c.key); e.Value != c.want || e.Source != c.source {
				t.Errorf("value %q from %s, want %q from %s", e.Value, e.Source, c.want, c.source)
			}
		})
	}
}

func TestLanguageEnv(t *testing.T) {
	s, err := New(envOf("PHINEMA_SUBTITLE_LANGUAGE", "pt-br"))
	if err != nil {
		t.Fatal(err)
	}
	if Get(s, subtitleLanguage) != "pt-BR" {
		t.Errorf("subtitles %q, want pt-BR", Get(s, subtitleLanguage))
	}
	for _, bad := range []string{"ja_JP", "pt-EN"} {
		if _, err := New(envOf("PHINEMA_AUDIO_LANGUAGE", bad)); err == nil {
			t.Errorf("invalid language %q in the environment accepted", bad)
		}
	}
}

func TestLockedAndEnvOnlyRefused(t *testing.T) {
	db := openStore(t)
	s := load(t, db, "PHINEMA_UPLOAD_LIMIT_KBPS", "64")
	err := update(s, `{"torrent.upload_limit_kbps": 10, "server.data_dir": "/tmp", "no.such": 1}`)
	verr, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("error %v, want a ValidationError", err)
	}
	want := map[string]string{
		"torrent.upload_limit_kbps": "set by PHINEMA_UPLOAD_LIMIT_KBPS",
		"server.data_dir":           "can only be set with PHINEMA_DATA",
		"no.such":                   "unknown setting",
	}
	if len(verr.Fields) != len(want) {
		t.Errorf("fields = %v", verr.Fields)
	}
	for k, v := range want {
		if verr.Fields[k] != v {
			t.Errorf("fields[%q] = %q, want %q", k, verr.Fields[k], v)
		}
	}
	// Resetting a locked key is a write too.
	if err := update(s, `{"torrent.upload_limit_kbps": null}`); err == nil {
		t.Error("reset of a locked key accepted")
	}
	if e := entry(t, s, "torrent.upload_limit_kbps"); !e.Locked || e.Env != "PHINEMA_UPLOAD_LIMIT_KBPS" || e.Value != 64 {
		t.Errorf("entry = %+v", e)
	}
}

func TestAtomicUpdate(t *testing.T) {
	db := openStore(t)
	s := load(t, db)
	var notified []float64
	Watch(s, CacheLimitGB, func(v float64) { notified = append(notified, v) })

	err := update(s, `{"cache.limit_gb": 40, "torrent.seed": false, "torrent.peer_port": "x"}`)
	if verr, ok := err.(*ValidationError); !ok || len(verr.Fields) != 1 || verr.Fields["torrent.peer_port"] == "" {
		t.Fatalf("error %v, want one field error for torrent.peer_port", err)
	}
	stored, err := db.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 0 {
		t.Errorf("a refused update saved %v", stored)
	}
	if Get(s, CacheLimitGB) != 20 || entry(t, s, "torrent.seed").Value != true || len(notified) != 0 {
		t.Errorf("a refused update changed values: cache %v, notified %v", Get(s, CacheLimitGB), notified)
	}

	if err := update(s, `{"cache.limit_gb": 40, "torrent.seed": false}`); err != nil {
		t.Fatal(err)
	}
	stored, _ = db.Settings()
	if stored["cache.limit_gb"] != "40" || stored["torrent.seed"] != "false" || len(stored) != 2 {
		t.Errorf("stored = %v", stored)
	}
	if len(notified) != 1 || notified[0] != 40 {
		t.Errorf("notified = %v", notified)
	}
	// Saving the same value again does not notify.
	if err := update(s, `{"cache.limit_gb": 40}`); err != nil || len(notified) != 1 {
		t.Errorf("same value: err %v, notified %v", err, notified)
	}
}

func TestResetToDefault(t *testing.T) {
	db := openStore(t)
	save(t, db, "torrent.download_limit_kbps", "800")
	s := load(t, db)
	var notified []int
	Watch(s, DownloadLimitKBps, func(v int) { notified = append(notified, v) })

	if e := entry(t, s, "torrent.download_limit_kbps"); e.Source != fromSaved || e.Value != 800 {
		t.Fatalf("before reset: %+v", e)
	}
	if err := update(s, `{"torrent.download_limit_kbps": null}`); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, s, "torrent.download_limit_kbps"); e.Source != fromDefault || e.Value != 0 || Get(s, DownloadLimitKBps) != 0 {
		t.Errorf("after reset: %+v", e)
	}
	if stored, _ := db.Settings(); len(stored) != 0 {
		t.Errorf("saved value not deleted: %v", stored)
	}
	if len(notified) != 1 || notified[0] != 0 {
		t.Errorf("notified = %v", notified)
	}
}

func TestSecretNeverLeaks(t *testing.T) {
	const value = "s3cr3t-value"
	db := openStore(t)
	s := load(t, db)

	snapJSON := func() string {
		b, err := json.Marshal(s.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if e := entry(t, s, "test.api_key"); e.Set == nil || *e.Set || e.Value != nil || e.Default != nil {
		t.Fatalf("unset secret entry = %+v", e)
	}

	if err := update(s, `{"test.api_key": "`+value+`"}`); err != nil {
		t.Fatal(err)
	}
	if Get(s, testSecret) != value {
		t.Errorf("Get = %q", Get(s, testSecret))
	}
	if e := entry(t, s, "test.api_key"); e.Set == nil || !*e.Set || e.Source != fromSaved {
		t.Errorf("set secret entry = %+v", e)
	}
	js := snapJSON()
	if strings.Contains(js, value) {
		t.Fatalf("snapshot leaks the secret: %s", js)
	}
	if !strings.Contains(js, `{"key":"test.api_key","type":"secret","label":"API key","set":true,"source":"saved","env":"PHINEMA_TEST_API_KEY","locked":false}`) {
		t.Errorf("secret entry JSON not as expected in %s", js)
	}

	// An empty string clears it, like null.
	if err := update(s, `{"test.api_key": ""}`); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, s, "test.api_key"); *e.Set || e.Source != fromDefault || Get(s, testSecret) != "" {
		t.Errorf("cleared secret entry = %+v", e)
	}

	// Pinned by the environment: locked, and still not reported.
	s = load(t, db, "PHINEMA_TEST_API_KEY", value)
	if e := entry(t, s, "test.api_key"); !*e.Set || !e.Locked || e.Source != fromEnv {
		t.Errorf("env secret entry = %+v", e)
	}
	if js := snapJSON(); strings.Contains(js, value) {
		t.Fatalf("snapshot leaks the env secret: %s", js)
	}
}

func TestPendingRestart(t *testing.T) {
	db := openStore(t)
	s := load(t, db)
	if err := update(s, `{"torrent.peer_port": 6881}`); err != nil {
		t.Fatal(err)
	}
	// The process keeps the port it started with.
	if Get(s, PeerPort) != 42069 {
		t.Errorf("Get = %d, want the starting value", Get(s, PeerPort))
	}
	e := entry(t, s, "torrent.peer_port")
	if e.Value != 6881 || e.Source != fromSaved || e.PendingRestart == nil || !*e.PendingRestart {
		t.Errorf("after change: %+v", e)
	}
	// Live settings never report it.
	if e := entry(t, s, "cache.limit_gb"); e.PendingRestart != nil {
		t.Errorf("live setting has pendingRestart: %+v", e)
	}

	// Setting it back to the running value clears it.
	if err := update(s, `{"torrent.peer_port": 42069}`); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, s, "torrent.peer_port"); *e.PendingRestart {
		t.Errorf("back to the starting value: %+v", e)
	}

	// After a restart the saved value is the one in effect.
	if err := update(s, `{"torrent.peer_port": 6881}`); err != nil {
		t.Fatal(err)
	}
	s = load(t, db)
	if e := entry(t, s, "torrent.peer_port"); Get(s, PeerPort) != 6881 || *e.PendingRestart {
		t.Errorf("after restart: Get %d, entry %+v", Get(s, PeerPort), e)
	}
}

func TestWatchRefusesRestartSettings(t *testing.T) {
	s := load(t, openStore(t))
	defer func() {
		if recover() == nil {
			t.Error("Watch on a restart-required setting did not panic")
		}
	}()
	Watch(s, PeerPort, func(int) {})
}

func TestMigrateLegacyCacheLimit(t *testing.T) {
	cases := []struct {
		name  string
		saved []string
		want  string
	}{
		{"bytes become GB", []string{"cache_limit_bytes", "5368709120"}, "5"},
		{"fractions are kept", []string{"cache_limit_bytes", "3000000000"}, "2.794"},
		{"below the minimum is raised to it", []string{"cache_limit_bytes", "536870912"}, "1"},
		{"a new value wins", []string{"cache_limit_bytes", "5368709120", "cache.limit_gb", "8"}, "8"},
		{"garbage is dropped", []string{"cache_limit_bytes", "lots"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := openStore(t)
			save(t, db, c.saved...)
			s := load(t, db)
			stored, err := db.Settings()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := stored["cache_limit_bytes"]; ok {
				t.Error("old key not removed")
			}
			if stored["cache.limit_gb"] != c.want {
				t.Errorf("cache.limit_gb saved as %q, want %q", stored["cache.limit_gb"], c.want)
			}
			want := c.want
			if want == "" {
				want = "20" // the default
			}
			if got := format(Get(s, CacheLimitGB)); got != want {
				t.Errorf("Get = %s, want %s", got, want)
			}
		})
	}
}

func TestInvalidSavedValueIgnored(t *testing.T) {
	db := openStore(t)
	save(t, db, "torrent.peer_port", "99999", "test.quality", "medium")
	s := load(t, db)
	if Get(s, PeerPort) != 42069 || Get(s, testEnum) != "high" {
		t.Errorf("port %d, quality %q: want the defaults", Get(s, PeerPort), Get(s, testEnum))
	}
	if e := entry(t, s, "torrent.peer_port"); e.Source != fromDefault {
		t.Errorf("entry = %+v", e)
	}
}

func TestSnapshotShape(t *testing.T) {
	s := load(t, openStore(t))
	snap := s.Snapshot()
	var ids []string
	for _, g := range snap.Groups {
		ids = append(ids, g.ID)
	}
	if strings.Join(ids, ",") != "playback,cache,metadata,torrent,server,test" {
		t.Errorf("groups = %v", ids)
	}
	b, _ := json.Marshal(entry(t, s, "torrent.peer_port"))
	want := `{"key":"torrent.peer_port","type":"int","label":"Peer port","help":"Forward it on your router for more peers. 0 picks a random port.","min":0,"max":65535,"step":1,"default":42069,"value":42069,"source":"default","env":"PHINEMA_PEER_PORT","locked":false,"restart":true,"pendingRestart":false}`
	if string(b) != want {
		t.Errorf("peer port entry\n got %s\nwant %s", b, want)
	}
	b, _ = json.Marshal(entry(t, s, "test.quality"))
	if !strings.Contains(string(b), `"options":[{"value":"low","label":"Low"},{"value":"high","label":"High"}]`) {
		t.Errorf("enum entry = %s", b)
	}
	b, _ = json.Marshal(entry(t, s, "server.offline"))
	if !strings.Contains(string(b), `"default":false,"value":false`) || !strings.Contains(string(b), `"envOnly":true`) {
		t.Errorf("offline entry = %s", b)
	}
}
