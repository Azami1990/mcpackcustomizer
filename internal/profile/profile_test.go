package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shipped profiles must always load.
func TestShippedProfilesLoad(t *testing.T) {
	paths, _ := filepath.Glob("../../profiles/*/profile.json")
	if len(paths) == 0 {
		t.Fatal("no profiles found")
	}
	for _, p := range paths {
		if _, err := Load(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestValidateCatchesMistakes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.json")
	os.WriteFile(path, []byte(`{
  "mods": [
    { "name": "A", "target": "mods", "match": "a.jar", "requires": ["B"] },
    { "name": "B", "target": "mods", "match": "b-*.jar", "side": "everywhere" }
  ],
  "configs": [
    { "file": "x.cfg", "format": "ranks", "settings": { "k": [1], "o": {"a": 1} } },
    { "file": "server.properties", "settings": { "l": ["a"] } },
    { "file": "y.cfg", "settings": { "l": ["a", ""], "m": [">"] } },
    { "file": "z.cfg", "settings": { "a": 1 } },
    { "file": "z.cfg", "optional": true, "settings": { "b": 1 } }
  ],
  "toggles": [
    { "name": "T", "match": "t-*.jar" },
    { "name": "T", "match": "*-*.jar", "enabled": false },
    { "name": "U", "match": "u.jar.disabled", "enabled": true },
    { "name": "V", "match": "mods/v.jar", "enabled": true, "requires": ["Nope"] }
  ]
}`), 0o644)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{
		"exactly one '*'", "must be a mod listed before it", "unknown side", "needs \"ranks\"",
		"unsupported value type", `"server.properties": setting "l": list values only work in Forge`,
		"must be one non-empty line", "ends a Forge list", `configs[4] "z.cfg": the file has several entries`,
		`toggles[0] "T": enabled (true or false) is required`, `toggles[1] "T": duplicate name`,
		"at most one '*'", "without .disabled", "not a path", `requires unknown mod "Nope"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	os.WriteFile(path, []byte(`{ "mods": [ { "name": "A", "target": "mods", "match": "a-*.jar", "urll": "x" } ] }`), 0o644)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "urll") {
		t.Errorf("typo not reported: %v", err)
	}
}

func TestErrorNamesLine(t *testing.T) {
	for content, want := range map[string]string{
		"{\n  \"name\": \"A\",\n}":    "line 3",
		"{\n  \"name\": 5\n}":         "line 2",
		"{\n\n\n  \"mods\": [ ! ]\n}": "line 4",
	} {
		path := filepath.Join(t.TempDir(), "p.json")
		os.WriteFile(path, []byte(content), 0o644)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want+":") {
			t.Errorf("%q: want %s, got %v", content, want, err)
		}
	}
}

func TestOptionalFilesNeedOwnSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	for optional, ok := range map[string]bool{"true": false, "false": true} {
		os.WriteFile(path, []byte(`{ "files": [ { "source": "f", "target": "a", "optional": `+optional+` }, { "source": "f", "target": "b" } ] }`), 0o644)
		if _, err := Load(path); (err == nil) != ok {
			t.Errorf("optional %s: %v", optional, err)
		}
	}
}
