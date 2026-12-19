package modfiles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestVersion(t *testing.T) {
	cases := []struct{ pattern, name, want string }{
		{"rwg2-*.jar", "rwg2-2.0.6.jar", "2.0.6"},
		{"flashbacknh-*.jar", "FlashbackNH-0.4.0.jar", "0.4.0"},
		{"BetterFoliage-LegacyEdition-*.jar", "BetterFoliage-LegacyEdition-1.2.4.jar", "1.2.4"},
		{"DistantHorizons-*.jar", "DistantHorizons-upstream-preview8-rple-biomes.jar", "upstream-preview8-rple-biomes"},
		{"ComplementaryUnbound_*.zip", "ComplementaryUnbound_r5.9.3.zip", "r5.9.3"},
		{"EuphoriaPatcher-*-forge1.7.10.jar", "EuphoriaPatcher-1.10.5-r5.9.3-forge1.7.10.jar", "1.10.5-r5.9.3"},
	}
	for _, c := range cases {
		got, ok := Version(c.pattern, c.name)
		if !ok || got != c.want {
			t.Errorf("Version(%q, %q) = %q, %v; want %q", c.pattern, c.name, got, ok, c.want)
		}
	}
	if _, ok := Version("rwg2-*.jar", "RWG-alpha-1.5.3.jar"); ok {
		t.Error("RWG-alpha must not match rwg2-*.jar")
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		cmp  int
		ok   bool
	}{
		{"2.0.6", "2.0.9", -1, true},
		{"2.0.10", "2.0.9", 1, true},
		{"r5.9.3", "r5.10", -1, true},
		{"1.10.5-r5.9.3", "1.11.2-r5.10", -1, true},
		{"2.0", "2.0.0", 0, false},
		{"upstream-preview8-rple-biomes", "upstream-preview9", -1, true},
		{"upstream-preview8-rple-biomes", "upstream-preview8-other", 0, false},
		{"same", "SAME", 0, true},
		{"abc", "def", 0, false},
	}
	for _, c := range cases {
		cmp, ok := Compare(c.a, c.b)
		if cmp != c.cmp || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", c.a, c.b, cmp, ok, c.cmp, c.ok)
		}
	}
}

func TestFileNameFromURL(t *testing.T) {
	got, err := FileNameFromURL("https://example.com/a/b/My%20Mod-1.0.jar?x=1")
	if err != nil || got != "My Mod-1.0.jar" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestDownloadAndFind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rwg2-2.0.9.jar" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("jar"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := Download(context.Background(), srv.URL+"/rwg2-2.0.9.jar", dir, "rwg2-2.0.9.jar"); err != nil {
		t.Fatal(err)
	}
	if err := Download(context.Background(), srv.URL+"/missing.jar", dir, "missing.jar"); err == nil {
		t.Error("expected error for 404")
	}
	os.WriteFile(filepath.Join(dir, "RWG-alpha-1.5.3.jar"), nil, 0o644)
	names, err := Find(dir, "rwg2-*.jar")
	if err != nil || len(names) != 1 || names[0] != "rwg2-2.0.9.jar" {
		t.Errorf("Find = %v, %v (leftover .part files?)", names, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "rwg2-2.0.9.jar")); string(data) != "jar" {
		t.Errorf("content %q", data)
	}
	if names, err := Find(filepath.Join(dir, "nope"), "*.jar"); err != nil || names != nil {
		t.Errorf("missing dir: %v, %v", names, err)
	}
}

func TestReviewRegressions(t *testing.T) {
	// Different text before the number: cannot be ordered.
	if _, ok := Compare("2.3.6", "upstream-preview8-rple-biomes"); ok {
		t.Error("release vs preview must not be comparable")
	}
	if _, ok := Compare("compat-1.0", "2.0.9"); ok {
		t.Error("rwg2-compat-1.0 must not count as an older rwg2")
	}
	// Brackets are literal, not glob syntax.
	if !Matches("[1.7.10]journeymap-*.jar", "[1.7.10]JourneyMap-5.2.jar") {
		t.Error("bracket pattern does not match")
	}
	if v, _ := Version("[1.7.10]journeymap-*.jar", "[1.7.10]journeymap-5.2.jar"); v != "5.2" {
		t.Errorf("version %q", v)
	}
	// Names are not decoded twice.
	if got, err := FileNameFromURL("https://x/a/100%25-mod.jar"); err != nil || got != "100%-mod.jar" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := FileNameFromURL("https://x/a/..%5Cevil.jar"); err == nil {
		t.Error("backslash in file name accepted")
	}
	// Copying a file onto itself must fail instead of truncating it.
	dir := t.TempDir()
	f := filepath.Join(dir, "a.jar")
	os.WriteFile(f, []byte("content"), 0o644)
	if err := CopyFile(f, f); err == nil {
		t.Error("self copy allowed")
	}
	if data, _ := os.ReadFile(f); string(data) != "content" {
		t.Errorf("file damaged: %q", data)
	}
}

func TestWriteKeepsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions only")
	}
	dir := t.TempDir()
	existing := filepath.Join(dir, "server.properties")
	os.WriteFile(existing, []byte("a=1"), 0o664)
	os.Chmod(existing, 0o664)
	if err := WriteFile(existing, []byte("a=2")); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(existing); info.Mode().Perm() != 0o664 {
		t.Errorf("existing file mode %v, want 0664", info.Mode().Perm())
	}
	fresh := filepath.Join(dir, "new.jar")
	if err := WriteFile(fresh, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(fresh); info.Mode().Perm() != 0o644 {
		t.Errorf("new file mode %v, want 0644", info.Mode().Perm())
	}
}

func TestVersionNonASCIINoPanic(t *testing.T) {
	if v, ok := Version("kelvin-*.jar", "Kelvin-1.0.jar"); !ok || v != "1.0" {
		t.Errorf("got %q %v", v, ok)
	}
	Version("K-*.j", "k-1.j") // must not panic
	if Matches("kelvin-*.jar", "Kelvin-1.0.jar") {
		t.Error("Kelvin sign folded to k")
	}
}

func TestFindDisabled(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"lootgamesolver-3.1.1.jar.disabled", "lootgamesolver-3.2.0.jar", "Other-1.jar.DISABLED", "x.disabled"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	got, err := FindDisabled(dir, "lootgamesolver-*.jar")
	if err != nil || len(got) != 1 || got[0] != "lootgamesolver-3.1.1.jar.disabled" {
		t.Errorf("FindDisabled = %v, %v", got, err)
	}
	if got, _ := FindDisabled(dir, "other-*.jar"); len(got) != 1 {
		t.Errorf("upper-case suffix not found: %v", got)
	}
	if EnabledName("a.jar.DISABLED") != "a.jar" || EnabledName("a.jar") != "a.jar" || IsDisabledName(".disabled") {
		t.Error("EnabledName/IsDisabledName")
	}
	if got, _ := Find(dir, "lootgamesolver-*"); len(got) != 1 || got[0] != "lootgamesolver-3.2.0.jar" {
		t.Errorf("Find lists disabled files: %v", got)
	}
	if got, _ := FindDisabled(filepath.Join(dir, "missing"), "*.jar"); got != nil {
		t.Errorf("missing dir: %v", got)
	}
}
