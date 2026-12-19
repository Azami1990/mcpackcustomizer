// Package profile defines the JSON profile format that describes which mods,
// files and config changes the customizer applies to a Minecraft instance.
package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"mcpackcustomizer/internal/modfiles"
)

// Sides an entry can apply to.
const (
	SideClient = "client"
	SideServer = "server"
	SideBoth   = "both"
)

// OnlyNew marks entries that are applied only when setting up a new world.
const OnlyNew = "new"

// Config file formats understood by the editor.
const (
	FormatForge      = "forge"
	FormatProperties = "properties"
	FormatRanks      = "ranks"
)

// Entry holds the fields shared by mods, files and config changes.
type Entry struct {
	Side        string   `json:"side"`
	Optional    bool     `json:"optional"`
	Default     *bool    `json:"default"`
	Requires    []string `json:"requires"`
	Only        string   `json:"only"`
	Description string   `json:"description"`
}

// AppliesTo reports whether the entry is meant for the given side.
func (e Entry) AppliesTo(side string) bool {
	return e.Side == "" || e.Side == SideBoth || e.Side == side
}

// DefaultOn reports whether an optional entry is selected by default.
func (e Entry) DefaultOn() bool { return e.Default == nil || *e.Default }

// Mod is a jar (or shader zip) that is installed into a target folder.
type Mod struct {
	Entry
	Name    string `json:"name"`
	Version string `json:"version"`
	Target  string `json:"target"`
	Page    string `json:"page"`
	URL     string `json:"url"`
	// Match is a file name pattern with exactly one '*', which marks where
	// the version sits in the file name, e.g. "rwg2-*.jar".
	Match string `json:"match"`
}

// ID identifies the mod in the answers file.
func (m Mod) ID() string { return "mod:" + m.Name }

// Option is one choice of an Ask.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Ask is a setting whose value is chosen by the user when the tool runs.
type Ask struct {
	Question string   `json:"question"`
	Options  []Option `json:"options"`
	Default  string   `json:"default"`
}

// Config is a set of changes to one config file.
type Config struct {
	Entry
	File     string         `json:"file"`
	Format   string         `json:"format"`
	Ranks    []string       `json:"ranks"`
	Settings map[string]any `json:"settings"`
	Ask      map[string]Ask `json:"ask"`
}

// ID identifies the config change in the answers file.
func (c Config) ID() string { return "config:" + c.File }

// FormatOrDefault returns the explicit format or guesses it from the file name.
func (c Config) FormatOrDefault() string {
	if c.Format != "" {
		return c.Format
	}
	switch strings.ToLower(filepath.Ext(c.File)) {
	case ".cfg":
		return FormatForge
	default:
		return FormatProperties
	}
}

// SettingKeys returns the setting keys in a stable order.
func (c Config) SettingKeys() []string {
	keys := make([]string, 0, len(c.Settings))
	for k := range c.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// AskKeys returns the ask keys in a stable order.
func (c Config) AskKeys() []string {
	keys := make([]string, 0, len(c.Ask))
	for k := range c.Ask {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// File is a file shipped with the profile and copied unchanged.
type File struct {
	Entry
	Source string `json:"source"`
	Target string `json:"target"`
}

// ID identifies the file in the answers file.
func (f File) ID() string { return "file:" + f.Source }

// Toggle enables or disables mod files that are already in the instance by
// renaming "x.jar" to "x.jar.disabled" and back, the way launchers such as
// Prism and MultiMC do it.
type Toggle struct {
	Entry
	Name   string `json:"name"`
	Target string `json:"target"` // folder, default "mods"
	// Match is the file name of the enabled file, either exact or with one
	// '*' for the version, e.g. "defaultserverlist-*.jar".
	Match   string `json:"match"`
	Enabled *bool  `json:"enabled"`
}

// ID identifies the toggle in the answers file.
func (t Toggle) ID() string { return "toggle:" + t.Name }

// TargetOrDefault returns the folder the toggle works in.
func (t Toggle) TargetOrDefault() string {
	if t.Target == "" {
		return "mods"
	}
	return t.Target
}

// NewSetup holds actions that only happen when setting up a new world.
type NewSetup struct {
	DeleteServerWorld bool `json:"deleteServerWorld"`
}

// Profile is the whole description loaded from JSON.
type Profile struct {
	Name           string   `json:"name"`
	Credits        string   `json:"credits"`
	Pack           string   `json:"pack"`
	FirstStartHint string   `json:"firstStartHint"`
	NewSetup       NewSetup `json:"newSetup"`
	Mods           []Mod    `json:"mods"`
	Toggles        []Toggle `json:"toggles"`
	Configs        []Config `json:"configs"`
	Files          []File   `json:"files"`

	// Dir is the folder containing the profile. Local mod caches, shipped
	// files, answers and backups live there.
	Dir string `json:"-"`
}

// Load reads and validates a profile.
func Load(path string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	var p Profile
	if err := dec.Decode(&p); err != nil {
		if line := errorLine(data, err); line > 0 {
			return nil, fmt.Errorf("%s, line %d: %w", path, line, err)
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p.Dir = filepath.Dir(abs)
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &p, nil
}

// errorLine returns the line a JSON error points at, or 0 if it has none.
func errorLine(data []byte, err error) int {
	var offset int64
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		offset = syntax.Offset
	case errors.As(err, &typ):
		offset = typ.Offset
	}
	if offset < 1 || offset > int64(len(data)) {
		return 0
	}
	return 1 + bytes.Count(data[:offset-1], []byte("\n"))
}

// Validate checks the profile for mistakes that would only show up later.
func (p *Profile) Validate() error {
	var errs []error
	checkEntry := func(what string, e Entry) {
		switch e.Side {
		case "", SideClient, SideServer, SideBoth:
		default:
			errs = append(errs, fmt.Errorf("%s: unknown side %q", what, e.Side))
		}
		if e.Only != "" && e.Only != OnlyNew {
			errs = append(errs, fmt.Errorf("%s: unknown only %q (allowed: %q)", what, e.Only, OnlyNew))
		}
	}
	modIndex := map[string]int{}
	for i, m := range p.Mods {
		what := fmt.Sprintf("mods[%d] %q", i, m.Name)
		checkEntry(what, m.Entry)
		if m.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is required", what))
		}
		if _, dup := modIndex[m.Name]; dup {
			errs = append(errs, fmt.Errorf("%s: duplicate name", what))
		}
		if m.Target == "" {
			errs = append(errs, fmt.Errorf("%s: target is required", what))
		} else if err := checkRelPath(m.Target); err != nil {
			errs = append(errs, fmt.Errorf("%s: target: %w", what, err))
		}
		if strings.Count(m.Match, "*") != 1 {
			errs = append(errs, fmt.Errorf("%s: match must contain exactly one '*' marking the version", what))
		}
		for _, r := range m.Requires {
			if j, ok := modIndex[r]; !ok || j >= i {
				errs = append(errs, fmt.Errorf("%s: requires %q, which must be a mod listed before it", what, r))
			}
		}
		modIndex[m.Name] = i
	}
	checkRequires := func(what string, e Entry) {
		for _, r := range e.Requires {
			if _, ok := modIndex[r]; !ok {
				errs = append(errs, fmt.Errorf("%s: requires unknown mod %q", what, r))
			}
		}
	}
	// Answers are stored per file ("config:<file>", "ask:<file>:<key>"), so
	// several entries for one file may not ask anything.
	entriesForFile := map[string]int{}
	for _, c := range p.Configs {
		entriesForFile[c.File]++
	}
	for i, c := range p.Configs {
		what := fmt.Sprintf("configs[%d] %q", i, c.File)
		checkEntry(what, c.Entry)
		checkRequires(what, c.Entry)
		if entriesForFile[c.File] > 1 && (c.Optional || len(c.Ask) > 0) {
			errs = append(errs, fmt.Errorf("%s: the file has several entries, so this one cannot be optional or use ask (answers are saved per file)", what))
		}
		if c.File == "" {
			errs = append(errs, fmt.Errorf("%s: file is required", what))
		} else if err := checkRelPath(c.File); err != nil {
			errs = append(errs, fmt.Errorf("%s: file: %w", what, err))
		}
		switch c.FormatOrDefault() {
		case FormatForge, FormatProperties:
		case FormatRanks:
			if len(c.Ranks) == 0 {
				errs = append(errs, fmt.Errorf("%s: format ranks needs \"ranks\", e.g. [\"*\"]", what))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unknown format %q", what, c.Format))
		}
		if len(c.Settings) == 0 && len(c.Ask) == 0 {
			errs = append(errs, fmt.Errorf("%s: needs settings or ask", what))
		}
		for k, v := range c.Settings {
			if _, isList, err := SettingValue(v); err != nil {
				errs = append(errs, fmt.Errorf("%s: setting %q: %w", what, k, err))
			} else if isList && c.FormatOrDefault() != FormatForge {
				errs = append(errs, fmt.Errorf("%s: setting %q: list values only work in Forge .cfg files", what, k))
			}
		}
		for k, a := range c.Ask {
			if len(a.Options) == 0 {
				errs = append(errs, fmt.Errorf("%s: ask %q has no options", what, k))
			}
			if a.Default != "" && !slices.ContainsFunc(a.Options, func(o Option) bool { return strings.EqualFold(o.Value, a.Default) }) {
				errs = append(errs, fmt.Errorf("%s: ask %q: default %q is not one of the options", what, k, a.Default))
			}
		}
	}
	filesFromSource := map[string]int{}
	for _, f := range p.Files {
		filesFromSource[f.Source]++
	}
	for i, f := range p.Files {
		what := fmt.Sprintf("files[%d] %q", i, f.Source)
		checkEntry(what, f.Entry)
		checkRequires(what, f.Entry)
		if filesFromSource[f.Source] > 1 && f.Optional {
			errs = append(errs, fmt.Errorf("%s: the source has several entries, so this one cannot be optional (answers are saved per source)", what))
		}
		if f.Source == "" || f.Target == "" {
			errs = append(errs, fmt.Errorf("%s: source and target are required", what))
			continue
		}
		if err := checkRelPath(f.Source); err != nil {
			errs = append(errs, fmt.Errorf("%s: source: %w", what, err))
		}
		if err := checkRelPath(f.Target); err != nil {
			errs = append(errs, fmt.Errorf("%s: target: %w", what, err))
		}
	}
	toggleNames := map[string]bool{}
	for i, t := range p.Toggles {
		what := fmt.Sprintf("toggles[%d] %q", i, t.Name)
		checkEntry(what, t.Entry)
		checkRequires(what, t.Entry)
		if t.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is required", what))
		}
		if toggleNames[t.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name", what))
		}
		toggleNames[t.Name] = true
		if t.Enabled == nil {
			errs = append(errs, fmt.Errorf("%s: enabled (true or false) is required", what))
		}
		if err := checkRelPath(t.TargetOrDefault()); err != nil {
			errs = append(errs, fmt.Errorf("%s: target: %w", what, err))
		}
		switch {
		case t.Match == "":
			errs = append(errs, fmt.Errorf("%s: match is required", what))
		case strings.Count(t.Match, "*") > 1:
			errs = append(errs, fmt.Errorf("%s: match may contain at most one '*'", what))
		case strings.ContainsAny(t.Match, `/\`):
			errs = append(errs, fmt.Errorf("%s: match is a file name, not a path (use target for the folder)", what))
		case modfiles.IsDisabledName(t.Match):
			errs = append(errs, fmt.Errorf("%s: match is the name of the enabled file, without %s", what, modfiles.DisabledSuffix))
		}
	}
	return errors.Join(errs...)
}

// checkRelPath makes sure a path from the profile stays inside the folder it
// is relative to, so a shared profile cannot write elsewhere.
func checkRelPath(p string) error {
	if strings.Contains(p, `\`) {
		return fmt.Errorf("%q: use forward slashes", p)
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return fmt.Errorf("%q must be a relative path inside the folder", p)
	}
	return nil
}

// FormatValue turns a JSON setting value into the text written to a config.
func FormatValue(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case bool:
		if t {
			return "true", nil
		}
		return "false", nil
	case json.Number:
		return t.String(), nil
	default:
		return "", fmt.Errorf("unsupported value type %T (use string, number or boolean)", v)
	}
}

// SettingValue turns a JSON setting value into config text: a single value,
// or for a JSON array the entries of a Forge list.
func SettingValue(v any) (items []string, isList bool, err error) {
	arr, ok := v.([]any)
	if !ok {
		s, err := FormatValue(v)
		return []string{s}, false, err
	}
	items = make([]string, 0, len(arr))
	for i, e := range arr {
		s, err := FormatValue(e)
		if err != nil {
			return nil, true, fmt.Errorf("list entry %d: %w", i, err)
		}
		if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\r\n") {
			return nil, true, fmt.Errorf("list entry %d must be one non-empty line", i)
		}
		if strings.TrimSpace(s) == ">" {
			return nil, true, fmt.Errorf("list entry %d: \">\" ends a Forge list and cannot be an entry", i)
		}
		items = append(items, s)
	}
	return items, true, nil
}
