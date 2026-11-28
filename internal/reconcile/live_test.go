package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wickfleet/internal/registry"
	"wickfleet/internal/replay"
)

type fakeReplays map[string]replay.Job // owner + "|" + settings; only passed ones

func (f fakeReplays) Passed(owner, settings string, _ time.Duration) (replay.Job, bool) {
	j, ok := f[owner+"|"+settings]
	return j, ok
}

func liveSetup(t *testing.T) (*Reconciler, *fakeEngine, string) {
	t.Helper()
	r, f, root := setup(t)
	keys := filepath.Join(root, "keys")
	os.MkdirAll(keys, 0o700)
	os.WriteFile(filepath.Join(keys, "trend.json"), []byte(`{"key":"k","secret":"s"}`), 0o600)
	r.Cfg.Live, r.Cfg.KeysDir = true, keys
	return r, f, root
}

func liveBot() registry.Bot {
	b := bot("trend")
	f := false
	b.DryRun = &f
	return b
}

func passing(b registry.Bot) fakeReplays {
	return fakeReplays{b.Owner + "|" + replay.SettingsHash(b): {Robust: &replay.Robustness{Pass: true}, Bias: clean}}
}

var clean = &replay.Bias{Lookahead: "clean", Recursive: "clean"}

func configOnDisk(t *testing.T, root string) string {
	t.Helper()
	raw, _ := os.ReadFile(filepath.Join(root, "state", "bots", "trend", "config.json"))
	return string(raw)
}

func TestLiveBotWithoutAPassingReplayDoesNotStart(t *testing.T) {
	b := liveBot()
	key := b.Owner + "|" + replay.SettingsHash(b)
	fq := liveBot()
	fq.FreqaiModel, fq.Image = "LightGBMRegressor", "freqtrade_freqai"
	pass := &replay.Robustness{Pass: true}
	cases := []struct {
		name string
		bot  registry.Bot
		rep  Replays
		want string
	}{
		{"replay off", b, nil, "live trading needs"},
		{"no replay", b, fakeReplays{}, "live trading needs"},
		{"another owner's replay", b, fakeReplays{"bob|" + replay.SettingsHash(b): {Robust: pass, Bias: clean}}, "live trading needs"},
		{"clean, no verdict", b, fakeReplays{key: {Bias: clean}}, "robustness verdict"},
		{"verdict fails", b, fakeReplays{key: {Robust: &replay.Robustness{Pass: false}, Bias: clean}}, "robustness verdict"},
		{"inconclusive lookahead", b, fakeReplays{key: {Robust: pass, Bias: &replay.Bias{Lookahead: "inconclusive"}}}, "lookahead result of clean"},
		{"FreqAI, skipped checks", fq, fakeReplays{fq.Owner + "|" + replay.SettingsHash(fq): {Robust: pass, Bias: &replay.Bias{Lookahead: "skipped", Recursive: "skipped"}}}, "FreqAI bots need the FreqAI live rule, not built yet"},
	}
	for _, c := range cases {
		r, f, root := liveSetup(t)
		r.Replays = c.rep
		res := r.Run(context.Background(), []registry.Bot{c.bot})
		if !strings.Contains(res.Errors["trend"], c.want) || len(f.ctrs) != 0 || len(res.Created) != 0 {
			t.Errorf("%s: %+v, containers %d", c.name, res, len(f.ctrs))
		}
		if configOnDisk(t, root) != "" {
			t.Errorf("%s: a refused live config must not reach the disk", c.name)
		}
	}
}

func TestLiveBotWithAPassingReplayGoesLive(t *testing.T) {
	r, f, root := liveSetup(t)
	b := liveBot()
	r.Replays = passing(b)
	res := r.Run(context.Background(), []registry.Bot{b})
	if len(res.Errors) != 0 || len(res.Created) != 1 || len(f.ctrs) != 1 {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(configOnDisk(t, root), `"dry_run": false`) {
		t.Fatalf("config: %s", configOnDisk(t, root))
	}
}

func TestLiveGateKeepsTheDryContainer(t *testing.T) {
	r, f, root := liveSetup(t)
	r.Replays = fakeReplays{}
	r.Run(context.Background(), []registry.Bot{bot("trend")})
	if len(f.ctrs) != 1 {
		t.Fatal("dry bot must start without a replay gate")
	}
	res := r.Run(context.Background(), []registry.Bot{liveBot()})
	if res.Errors["trend"] == "" || len(f.ctrs) != 1 || len(res.Replaced) != 0 {
		t.Fatalf("an unreplayed switch to live must keep the dry container: %+v", res)
	}
	if !strings.Contains(configOnDisk(t, root), `"dry_run": true`) {
		t.Fatalf("the dry container's config must stay dry: %s", configOnDisk(t, root))
	}
}

func TestRunningLiveBotIsNotRecheckedWhileUnchanged(t *testing.T) {
	r, f, _ := liveSetup(t)
	b := liveBot()
	r.Replays = passing(b)
	r.Run(context.Background(), []registry.Bot{b})
	r.Replays = fakeReplays{} // the replay aged out of the window
	res := r.Run(context.Background(), []registry.Bot{b})
	if len(res.Errors) != 0 || len(res.Unchanged) != 1 || len(f.ctrs) != 1 {
		t.Fatalf("unchanged live bot: %+v", res)
	}
}
