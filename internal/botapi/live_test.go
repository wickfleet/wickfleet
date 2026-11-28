package botapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wickfleet/internal/registry"
	"wickfleet/internal/replay"
)

const liveBody = `{"strategy":"EmaCross","strategy_file":"EmaCross.py","pairs":["BTC/USDT"],"stake_currency":"USDT","dry_run":false}`

func liveHash(t *testing.T, a API) string {
	t.Helper()
	fr := &fakeReplays{passed: map[string]bool{}}
	a.Replays = fr
	w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true)
	var out struct {
		Settings string `json:"settings"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Settings == "" {
		t.Fatalf("no settings hash: %d %s", w.Code, w.Body)
	}
	return out.Settings
}

func TestLiveRefusedOnADryInstance(t *testing.T) {
	a, st := setup(t)
	a.Replays = &fakeReplays{passed: map[string]bool{}}
	w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true)
	if w.Code < 400 || len(st.writes) != 0 || !strings.Contains(w.Body.String(), "live trading is not allowed") {
		t.Fatalf("dry instance: %d %s, writes %v", w.Code, w.Body, st.writes)
	}
}

func TestLiveNeedsReplay(t *testing.T) {
	a, st := setup(t)
	a.Live = true
	w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true)
	if w.Code != 412 || len(st.writes) != 0 {
		t.Fatalf("live without replay: %d %s", w.Code, w.Body)
	}
}

func TestLiveNeedsAPassingVerdict(t *testing.T) {
	a, st := setup(t)
	a.Live = true
	hash := liveHash(t, a)
	key := "alice|" + hash
	cases := []struct {
		name   string
		passed bool
		robust *replay.Robustness
		want   int
	}{
		{"bias checks only, no verdict", true, nil, 412},
		{"verdict fails", true, &replay.Robustness{Pass: false, Reasons: []string{"loses vs hold"}}, 412},
		{"verdict passes", true, &replay.Robustness{Pass: true}, 202},
	}
	for _, c := range cases {
		fr := &fakeReplays{passed: map[string]bool{key: c.passed}, robust: map[string]*replay.Robustness{key: c.robust}}
		a.Replays = fr
		w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true)
		if w.Code != c.want {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	if !strings.Contains(st.writes["bots/live.yaml"], "dry_run: false") {
		t.Fatalf("live bot file: %q", st.writes["bots/live.yaml"])
	}
}

func TestInconclusiveLookaheadBlocksLiveOnly(t *testing.T) {
	a, st := setup(t)
	a.Live = true
	inc := &replay.Bias{Lookahead: "inconclusive", Recursive: "clean"}
	key := "alice|" + liveHash(t, a)
	a.Replays = &fakeReplays{passed: map[string]bool{key: true},
		robust: map[string]*replay.Robustness{key: {Pass: true}}, bias: map[string]*replay.Bias{key: inc}}
	w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true)
	if w.Code != 412 || !strings.Contains(w.Body.String(), "lookahead result of clean") || len(st.writes) != 0 {
		t.Fatalf("inconclusive live: %d %s", w.Code, w.Body)
	}
	dryBody := strings.Replace(liveBody, `,"dry_run":false`, "", 1)
	a.Replays = &fakeReplays{passed: map[string]bool{}}
	var out struct {
		Settings string `json:"settings"`
	}
	json.Unmarshal(do(t, a, "PUT", "/hub/api/bots/dry", "alice", "trade_operators", dryBody, true).Body.Bytes(), &out)
	dk := "alice|" + out.Settings
	a.Replays = &fakeReplays{passed: map[string]bool{dk: true}, bias: map[string]*replay.Bias{dk: inc}}
	if w := do(t, a, "PUT", "/hub/api/bots/dry", "alice", "trade_operators", dryBody, true); w.Code != 202 {
		t.Fatalf("inconclusive must stay a warning for a dry bot: %d %s", w.Code, w.Body)
	}
}

// The reconciler checks the committed file again, so both must hash the same.
func TestSavedLiveBotHashesAsTheReconcilerLoadsIt(t *testing.T) {
	a, st := setup(t)
	a.Live = true
	hash := liveHash(t, a)
	key := "alice|" + hash
	a.Replays = &fakeReplays{passed: map[string]bool{key: true}, robust: map[string]*replay.Robustness{key: {Pass: true}}}
	if w := do(t, a, "PUT", "/hub/api/bots/live", "alice", "trade_operators", liveBody, true); w.Code != 202 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "bots"), 0o700)
	d, _ := os.ReadFile(filepath.Join(a.RegistryDir, "defaults.yaml"))
	os.WriteFile(filepath.Join(repo, "defaults.yaml"), d, 0o600)
	os.WriteFile(filepath.Join(repo, "bots", "live.yaml"), []byte(st.writes["bots/live.yaml"]), 0o600)
	bots, err := registry.LoadWith(repo, registry.Policy{AllowLive: true})
	if err != nil || len(bots) != 1 || replay.SettingsHash(bots[0]) != hash {
		t.Fatalf("reconciler view %+v %v, want settings %s", bots, err, hash)
	}
}

func TestDryBotUnchangedOnALiveInstance(t *testing.T) {
	a, _ := setup(t)
	a.Live = true
	body := `{"strategy":"EmaCross","strategy_file":"EmaCross.py","pairs":["BTC/USDT"],"stake_currency":"USDT"}`
	if w := do(t, a, "PUT", "/hub/api/bots/trend", "alice", "trade_operators", body, true); w.Code != 202 {
		t.Fatalf("dry edit on a live instance: %d %s", w.Code, w.Body)
	}
}

func TestListingCarriesNoKeys(t *testing.T) {
	a, _ := setup(t)
	f := false
	a.Bots = func() []registry.Bot { return []registry.Bot{{Name: "live", Owner: "alice", DryRun: &f}} }
	w := do(t, a, "GET", "/hub/api/bots", "alice", "trade_operators", "", false)
	if w.Code != 200 || strings.Contains(strings.ToLower(w.Body.String()), "secret") || strings.Contains(w.Body.String(), `"key"`) {
		t.Fatalf("listing: %d %s", w.Code, w.Body)
	}
}
