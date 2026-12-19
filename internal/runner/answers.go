package runner

import (
	"encoding/json"
	"os"

	"mcpackcustomizer/internal/modfiles"
)

// Answers remembers what the user chose for optional entries and asked
// values, so updates to a new pack version run without questions.
type Answers struct {
	Choices map[string]bool   `json:"choices"`
	Values  map[string]string `json:"values"`

	path    string
	changed bool
}

func loadAnswers(path string) (*Answers, error) {
	a := &Answers{Choices: map[string]bool{}, Values: map[string]string{}, path: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, a); err != nil {
		return nil, err
	}
	if a.Choices == nil {
		a.Choices = map[string]bool{}
	}
	if a.Values == nil {
		a.Values = map[string]string{}
	}
	return a, nil
}

func (a *Answers) setChoice(id string, v bool) {
	if old, ok := a.Choices[id]; !ok || old != v {
		a.Choices[id] = v
		a.changed = true
	}
}

func (a *Answers) setValue(id, v string) {
	if old, ok := a.Values[id]; !ok || old != v {
		a.Values[id] = v
		a.changed = true
	}
}

func (a *Answers) save() error {
	if !a.changed {
		return nil
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return modfiles.WriteFile(a.path, append(data, '\n'))
}
