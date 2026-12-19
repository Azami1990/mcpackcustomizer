package runner

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"

	"mcpackcustomizer/internal/profile"
)

// Question is an optional part of a profile that can be answered before a
// run, through Options.Choices (no Options) or Options.Values (with Options).
type Question struct {
	ID          string           `json:"id"`
	Label       string           `json:"label"`
	Description string           `json:"description,omitempty"`
	Checked     bool             `json:"checked"`
	Options     []profile.Option `json:"options,omitempty"`
	Value       string           `json:"value,omitempty"`
	// Needs lists yes/no questions that all have to be answered with yes,
	// otherwise this one does not matter.
	Needs []string `json:"needs,omitempty"`
}

// Info describes what a run with the same options would work on.
type Info struct {
	GameDir   string     `json:"gameDir"`
	Side      string     `json:"side"`
	Questions []Question `json:"questions"`
}

// Inspect resolves the instance and lists the optional parts of the profile
// that apply to it, preset with the saved answers or the profile's defaults.
// It uses ProfilePath, InstancePath, Mode and Side, and writes nothing.
func Inspect(opt Options) (*Info, error) {
	dir := cleanPath(opt.InstancePath)
	if dir == "" {
		return nil, errors.New("no folder given")
	}
	p, err := profile.Load(opt.ProfilePath)
	if err != nil {
		return nil, err
	}
	gameDir, side, err := ResolveInstance(dir)
	if err != nil {
		return nil, err
	}
	if opt.Side != "" {
		side = opt.Side
	}
	answers, err := loadAnswers(filepath.Join(p.Dir, "answers.json"))
	if err != nil {
		return nil, fmt.Errorf("reading answers.json: %w", err)
	}
	return &Info{GameDir: gameDir, Side: side, Questions: questions(p, answers, side, opt.Mode)}, nil
}

// questions lists what selectEntries would ask. Both have to agree on which
// entries apply; TestInspectCoversAllQuestions checks that.
func questions(p *profile.Profile, answers *Answers, side, mode string) []Question {
	qs := []Question{}
	// For every mod that can be selected: the yes/no questions it depends on.
	modNeeds := map[string][]string{}
	add := func(id, label string, e profile.Entry) (needs []string, ok bool) {
		if !e.AppliesTo(side) || (e.Only == profile.OnlyNew && mode != ModeNew) {
			return nil, false
		}
		for _, req := range e.Requires {
			n, ok := modNeeds[req]
			if !ok {
				return nil, false
			}
			needs = append(needs, n...)
		}
		if !e.Optional {
			return needs, true
		}
		checked, saved := answers.Choices[id]
		if !saved {
			checked = e.DefaultOn()
		}
		qs = append(qs, Question{ID: id, Label: label, Description: e.Description, Checked: checked, Needs: needs})
		return append(append([]string(nil), needs...), id), true
	}
	for _, m := range p.Mods {
		if needs, ok := add(m.ID(), modQuestion(m), m.Entry); ok {
			modNeeds[m.Name] = needs
		}
	}
	for _, t := range p.Toggles {
		add(t.ID(), toggleQuestion(t), t.Entry)
	}
	for _, f := range p.Files {
		add(f.ID(), fileQuestion(f), f.Entry)
	}
	for _, c := range p.Configs {
		needs, ok := add(c.ID(), configQuestion(c), c.Entry)
		if !ok {
			continue
		}
		for _, k := range c.AskKeys() {
			a := c.Ask[k]
			v, ok := optionValue(a.Options, answers.Values[askID(c, k)])
			if !ok {
				v, ok = optionValue(a.Options, a.Default)
			}
			if !ok {
				v = a.Options[0].Value
			}
			qs = append(qs, Question{ID: askID(c, k), Label: askQuestion(a, k), Options: a.Options, Value: v, Needs: needs})
		}
	}
	return qs
}

func modQuestion(m profile.Mod) string {
	if m.Version != "" {
		return "Install " + m.Name + " " + m.Version
	}
	return "Install " + m.Name
}

func toggleQuestion(t profile.Toggle) string {
	verb := "Disable"
	if *t.Enabled {
		verb = "Enable"
	}
	return verb + " " + t.Name + " (" + t.Match + ")"
}

func fileQuestion(f profile.File) string { return "Copy " + path.Base(f.Source) }

func configQuestion(c profile.Config) string { return "Apply this change to " + c.File }

func askID(c profile.Config, key string) string { return "ask:" + c.File + ":" + key }

func askQuestion(a profile.Ask, key string) string {
	if a.Question != "" {
		return a.Question
	}
	return "Value for " + key + "?"
}
