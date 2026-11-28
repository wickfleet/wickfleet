package replay

import (
	"strings"
	"testing"
	"time"
)

type fakePasses map[string]Job // owner + "|" + settings

func (f fakePasses) Passed(owner, settings string, _ time.Duration) (Job, bool) {
	j, ok := f[owner+"|"+settings]
	return j, ok
}

func TestLiveCheck(t *testing.T) {
	b := trendBot()
	key := "alice|" + SettingsHash(b)
	pass := &Robustness{Pass: true}
	fq := trendBot()
	fq.FreqaiModel = "LightGBMRegressor"
	fqKey := "alice|" + SettingsHash(fq)
	clean := &Bias{Lookahead: "clean", Recursive: "clean"}
	cases := []struct {
		name string
		fq   bool
		reps fakePasses
		want string // "" passes, else part of the refusal
	}{
		{"clean and verdict passed", false, fakePasses{key: {Bias: clean, Robust: pass}}, ""},
		{"recursive variance is a warning", false, fakePasses{key: {Bias: &Bias{Lookahead: "clean", Recursive: "variance"}, Robust: pass}}, ""},
		{"no replay", false, fakePasses{}, "replay of these settings"},
		{"another user's replay", false, fakePasses{"bob|" + SettingsHash(b): {Bias: clean, Robust: pass}}, "replay of these settings"},
		{"inconclusive lookahead", false, fakePasses{key: {Bias: &Bias{Lookahead: "inconclusive", Recursive: "clean"}, Robust: pass}}, `lookahead result of clean, this replay's is "inconclusive"`},
		{"no bias result", false, fakePasses{key: {Robust: pass}}, "lookahead result of clean"},
		{"verdict fails", false, fakePasses{key: {Bias: clean, Robust: &Robustness{Pass: false}}}, "robustness verdict"},
		{"no verdict", false, fakePasses{key: {Bias: clean}}, "robustness verdict"},
		{"FreqAI, skipped checks", true, fakePasses{fqKey: {Bias: &Bias{Lookahead: "skipped", Recursive: "skipped"}, Robust: pass}}, "FreqAI bots need the FreqAI live rule, not built yet"},
		{"FreqAI, no replay", true, fakePasses{}, "FreqAI bots need the FreqAI live rule, not built yet"},
	}
	for _, c := range cases {
		bot := b
		if c.fq {
			bot = fq
		}
		err := LiveCheck(c.reps, "alice", bot)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}
