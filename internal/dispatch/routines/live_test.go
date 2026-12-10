package routines

import (
	"encoding/json"
	"os"
	"testing"
)

// TestLiveFixtures replays replies recorded from the live API (ids and names replaced).
func TestLiveFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/live/trigger_get.json")
	if err != nil {
		t.Fatal(err)
	}
	var trig trigger
	if err := json.Unmarshal(raw, &trig); err != nil {
		t.Fatal(err)
	}
	if trig.ID != "trig_FIXTURE" || trig.Name != "factory-T-1-a1" {
		t.Fatalf("wrapped trigger decoded as %+v", trig)
	}
	raw, err = os.ReadFile("testdata/live/runs_list.json")
	if err != nil {
		t.Fatal(err)
	}
	var runs list[session]
	if err := json.Unmarshal(raw, &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs.Data) != 1 || runs.Data[0].ID != "cse_FIXTURE" || runs.Data[0].Status != "active" || runs.Data[0].URL == "" {
		t.Fatalf("runs decoded as %+v", runs.Data)
	}
}
