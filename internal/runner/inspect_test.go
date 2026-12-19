package runner

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mcpackcustomizer/internal/profile"
)

// recorder is a Prompter that takes defaults and remembers the questions.
type recorder struct {
	asked  []string
	cancel string // cancel at the question containing this text
}

func (p *recorder) see(q string) {
	p.asked = append(p.asked, q)
	if p.cancel != "" && strings.Contains(q, p.cancel) {
		Cancel()
	}
}
func (p *recorder) Confirm(q string, def bool) bool { p.see(q); return def }
func (p *recorder) Choose(q string, o []profile.Option, def string) string {
	p.see(q)
	return def
}
func (p *recorder) Text(q string) string { p.see(q); return "" }
func (p *recorder) Wait(q string)        { p.see(q) }

func inspectSetup(t *testing.T) Options {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "srv", "server.properties"), "level-type=x\n")
	write(t, filepath.Join(root, "srv", "config", "a.cfg"), "a {\n    I:n=1\n}\n")
	write(t, filepath.Join(root, "p", "f.txt"), "f")
	write(t, filepath.Join(root, "p", "profile.json"), `{
  "mods": [
    { "name": "A", "version": "1", "target": "mods", "match": "a-*.jar", "optional": true, "description": "About A" },
    { "name": "B", "target": "mods", "match": "b-*.jar", "requires": ["A"] },
    { "name": "C", "target": "mods", "match": "c-*.jar", "optional": true, "default": false, "requires": ["B"] },
    { "name": "Client", "target": "mods", "match": "d-*.jar", "optional": true, "side": "client" },
    { "name": "E", "target": "mods", "match": "e-*.jar", "optional": true, "requires": ["Client"] }
  ],
  "toggles": [ { "name": "T", "match": "t-*.jar", "enabled": false, "optional": true } ],
  "files": [ { "source": "f.txt", "target": "extra", "optional": true } ],
  "configs": [
    { "file": "config/a.cfg", "optional": true, "requires": ["C"], "settings": { "n": 2 } },
    { "file": "server.properties", "only": "new", "ask": { "level-type": { "options": [ { "value": "X1" }, { "value": "X2" } ], "default": "x2" } } }
  ]
}`)
	return Options{ProfilePath: filepath.Join(root, "p", "profile.json"), InstancePath: filepath.Join(root, "srv"), Mode: ModeNew}
}

func question(t *testing.T, info *Info, id string) Question {
	t.Helper()
	for _, q := range info.Questions {
		if q.ID == id {
			return q
		}
	}
	t.Fatalf("no question %q in %+v", id, info.Questions)
	return Question{}
}

func TestInspect(t *testing.T) {
	opt := inspectSetup(t)
	info, err := Inspect(opt)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, q := range info.Questions {
		ids = append(ids, q.ID)
	}
	want := []string{"mod:A", "mod:C", "toggle:T", "file:f.txt", "config:config/a.cfg", "ask:server.properties:level-type"}
	if !slices.Equal(ids, want) || info.Side != "server" {
		t.Errorf("side %s, ids %v, want %v", info.Side, ids, want)
	}
	if q := question(t, info, "mod:A"); !q.Checked || q.Label != "Install A 1" || q.Description != "About A" {
		t.Errorf("A: %+v", q)
	}
	// C needs the mandatory B, which needs the optional A.
	if q := question(t, info, "mod:C"); q.Checked || !slices.Equal(q.Needs, []string{"mod:A"}) {
		t.Errorf("C: %+v", q)
	}
	if q := question(t, info, "config:config/a.cfg"); !slices.Equal(q.Needs, []string{"mod:A", "mod:C"}) {
		t.Errorf("a.cfg: %+v", q)
	}
	if q := question(t, info, "ask:server.properties:level-type"); q.Value != "X2" || len(q.Options) != 2 {
		t.Errorf("level-type: %+v", q)
	}
	opt.Mode = ModeUpdate
	if info, _ = Inspect(opt); len(info.Questions) != 5 {
		t.Errorf("update mode lists world settings: %+v", info.Questions)
	}

	// Saved answers are preselected.
	write(t, filepath.Join(filepath.Dir(opt.ProfilePath), "answers.json"), `{"choices":{"mod:A":false},"values":{"ask:server.properties:level-type":"x1"}}`)
	opt.Mode = ModeNew
	info, _ = Inspect(opt)
	if question(t, info, "mod:A").Checked || question(t, info, "ask:server.properties:level-type").Value != "X1" {
		t.Errorf("saved answers ignored: %+v", info.Questions)
	}
}

// Answering everything Inspect lists must leave no question for the start of
// the run, in the test profile and in all shipped ones.
func TestInspectCoversAllQuestions(t *testing.T) {
	base := inspectSetup(t)
	profiles, _ := filepath.Glob("../../profiles/*/profile.json")
	for _, p := range append(profiles, base.ProfilePath) {
		for _, side := range []string{"client", "server"} {
			for _, mode := range []string{ModeNew, ModeUpdate} {
				for _, on := range []bool{true, false} {
					// A copy of the profile alone, so no saved answers hide questions.
					opt := base
					data, err := os.ReadFile(p)
					if err != nil {
						t.Fatal(err)
					}
					opt.ProfilePath = filepath.Join(t.TempDir(), "profile.json")
					write(t, opt.ProfilePath, string(data))
					if _, err := profile.Load(opt.ProfilePath); err != nil {
						t.Logf("skipped: %v", err) // TestShippedProfilesLoad reports it
						continue
					}
					opt.Side, opt.Mode, opt.DryRun = side, mode, true
					info, err := Inspect(opt)
					if err != nil {
						t.Fatal(err)
					}
					opt.Choices, opt.Values = map[string]bool{}, map[string]string{}
					for _, q := range info.Questions {
						if q.Options == nil {
							opt.Choices[q.ID] = on
						} else {
							opt.Values[q.ID] = q.Value
						}
					}
					rec := &recorder{}
					opt.Prompter = rec
					out, _ := runOnce(t, opt)
					if strings.Contains(out, "== Choices ==") {
						t.Errorf("%s %s %s %v: still asked %q", p, side, mode, on, rec.asked)
					}
				}
			}
		}
	}
}

func TestChoicesAreUsedAndSaved(t *testing.T) {
	opt := inspectSetup(t)
	opt.Choices = map[string]bool{"mod:A": false, "file:f.txt": true, "toggle:T": false}
	opt.Values = map[string]string{"ask:server.properties:level-type": "X1"}
	rec := &recorder{}
	opt.Prompter = rec
	out, err := runOnce(t, opt)
	if err != nil || len(rec.asked) != 0 {
		t.Fatalf("%v, asked %q\n%s", err, rec.asked, out)
	}
	if got := read(t, filepath.Join(opt.InstancePath, "server.properties")); got != "level-type=X1\n" {
		t.Errorf("server.properties = %q", got)
	}
	saved, err := loadAnswers(filepath.Join(filepath.Dir(opt.ProfilePath), "answers.json"))
	if err != nil || saved.Choices["mod:A"] || !saved.Choices["file:f.txt"] || saved.Values["ask:server.properties:level-type"] != "X1" {
		t.Errorf("saved answers: %+v, %v", saved, err)
	}
	// A value that is not an option is asked instead of written.
	opt.Values = map[string]string{"ask:server.properties:level-type": "evil"}
	os.Remove(filepath.Join(filepath.Dir(opt.ProfilePath), "answers.json"))
	if out, _ := runOnce(t, opt); len(rec.asked) != 1 {
		t.Errorf("asked %q\n%s", rec.asked, out)
	}
}

func TestCancel(t *testing.T) {
	opt := inspectSetup(t)
	opt.Choices = map[string]bool{"mod:A": false, "file:f.txt": true, "toggle:T": false}
	write(t, filepath.Join(opt.InstancePath, "extra", "f.txt"), "mine")
	opt.Prompter = &recorder{cancel: "Overwrite it"}
	out, err := runOnce(t, opt)
	if !errors.Is(err, ErrCancelled) || !strings.Contains(out, "Cancelled") || !strings.Contains(out, "== Summary ==") {
		t.Errorf("%v\n%s", err, out)
	}
	if read(t, filepath.Join(opt.InstancePath, "extra", "f.txt")) != "mine" || read(t, filepath.Join(opt.InstancePath, "server.properties")) != "level-type=x\n" {
		t.Error("changed something after cancelling")
	}
}
