package server

import (
	"encoding/json"
	"testing"

	"github.com/piotutic/phinema/internal/library"
)

func TestItemJSONSwarm(t *testing.T) {
	tests := []struct {
		seeders int
		want    string
	}{
		{-1, "null"}, // no tracker has answered
		{0, "0"},
		{5, "5"},
	}
	for _, tt := range tests {
		it := library.Item{Health: "slow", Seeders: tt.seeders, SwarmAt: 1700000000, Speed: 123456}
		b, err := json.Marshal(toItemJSON(it))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{
			"seeders":        tt.want,
			"health":         `"slow"`,
			"swarmCheckedAt": "1700000000",
			"speed":          "123456",
		} {
			if string(got[key]) != want {
				t.Errorf("seeders %d: %s = %s, want %s", tt.seeders, key, got[key], want)
			}
		}
	}
}
