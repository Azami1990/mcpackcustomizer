package runner

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// setup creates a server folder, a profile folder and a download server.
func setup(t *testing.T) (server, profilePath string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("new jar"))
	}))
	t.Cleanup(srv.Close)

	root := t.TempDir()
	server = filepath.Join(root, "server")
	write(t, filepath.Join(server, "server.properties"), "level-name=World\nlevel-type=rwg\n")
	write(t, filepath.Join(server, "mods", "rwg2-2.0.6.jar"), "old jar")
	write(t, filepath.Join(server, "mods", "RWG-alpha-1.5.3.jar"), "other mod")
	write(t, filepath.Join(server, "config", "enderio", "EnderIO.cfg"),
		"teleport {\r\n    I:travelAnchorCooldown=40\r\n}\r\n")
	write(t, filepath.Join(server, "World", "level.dat"), "x")

	profileDir := filepath.Join(root, "profile")
	profilePath = filepath.Join(profileDir, "profile.json")
	write(t, filepath.Join(profileDir, "notes.txt"), "shipped")
	write(t, profilePath, `{
  "name": "test",
  "newSetup": { "deleteServerWorld": true },
  "mods": [
    { "name": "RWG2", "target": "mods", "match": "rwg2-*.jar", "url": "`+srv.URL+`/rwg2-2.0.9.jar" },
    { "name": "Shader", "target": "shaderpacks", "side": "client", "match": "s_*.zip", "url": "`+srv.URL+`/s_1.zip" },
    { "name": "Opt", "target": "mods", "optional": true, "default": false, "match": "opt-*.jar", "url": "`+srv.URL+`/opt-1.jar" }
  ],
  "files": [ { "source": "notes.txt", "target": "extra" } ],
  "configs": [
    { "file": "config/enderio/EnderIO.cfg", "settings": { "travelAnchorCooldown": 10 } },
    { "file": "config/later.cfg", "settings": { "x": 1 } },
    { "file": "server.properties", "side": "server", "only": "new",
      "ask": { "level-type": { "options": [ { "value": "RWG2_CONTINENTS" }, { "value": "RWG2" } ], "default": "RWG2_CONTINENTS" } } }
  ]
}`)
	return server, profilePath
}

func runOnce(t *testing.T, opt Options) (string, error) {
	t.Helper()
	var out bytes.Buffer
	opt.Out = &out
	if opt.In == nil {
		opt.In = strings.NewReader("")
	}
	opt.Now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
	err := Run(opt)
	return out.String(), err
}

func TestNewSetupThenIdempotent(t *testing.T) {
	server, profilePath := setup(t)
	opt := Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeNew, Yes: true}

	out, err := runOnce(t, opt)
	if err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	mods := filepath.Join(server, "mods")
	if _, err := os.Stat(filepath.Join(mods, "rwg2-2.0.6.jar")); !os.IsNotExist(err) {
		t.Errorf("old rwg2 still there\n%s", out)
	}
	if got := read(t, filepath.Join(mods, "rwg2-2.0.9.jar")); got != "new jar" {
		t.Errorf("new rwg2 content %q", got)
	}
	if read(t, filepath.Join(mods, "RWG-alpha-1.5.3.jar")) != "other mod" {
		t.Error("unrelated mod touched")
	}
	if _, err := os.Stat(filepath.Join(mods, "opt-1.jar")); !os.IsNotExist(err) {
		t.Error("optional mod with default false was installed")
	}
	if _, err := os.Stat(filepath.Join(server, "shaderpacks")); !os.IsNotExist(err) {
		t.Error("client-only mod installed on server")
	}
	if got := read(t, filepath.Join(server, "config", "enderio", "EnderIO.cfg")); got != "teleport {\r\n    I:travelAnchorCooldown=10\r\n}\r\n" {
		t.Errorf("EnderIO.cfg = %q", got)
	}
	if got := read(t, filepath.Join(server, "server.properties")); got != "level-name=World\nlevel-type=RWG2_CONTINENTS\n" {
		t.Errorf("server.properties = %q", got)
	}
	if read(t, filepath.Join(server, "extra", "notes.txt")) != "shipped" {
		t.Error("shipped file not copied")
	}
	// --yes keeps the default "no" for deleting the world.
	if _, err := os.Stat(filepath.Join(server, "World", "level.dat")); err != nil {
		t.Error("world deleted without explicit confirmation")
	}
	backups := filepath.Join(filepath.Dir(profilePath), "backups", "2026-11-30_12-00-00_server")
	if read(t, filepath.Join(backups, "mods", "rwg2-2.0.6.jar")) != "old jar" {
		t.Error("old jar not backed up")
	}
	if !strings.Contains(read(t, filepath.Join(backups, "config", "enderio", "EnderIO.cfg")), "=40") {
		t.Error("config not backed up before change")
	}
	if !strings.Contains(out, "config/later.cfg: still missing") {
		t.Errorf("missing config not reported\n%s", out)
	}
	if !strings.Contains(read(t, filepath.Join(filepath.Dir(profilePath), "answers.json")), `"mod:Opt": false`) {
		t.Error("answer not saved")
	}

	// Second run: nothing may change.
	out, err = runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeUpdate, Yes: true})
	if err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	if !strings.Contains(out, " 0 changed,") {
		t.Errorf("second run changed something:\n%s", out)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	server, profilePath := setup(t)
	before := read(t, filepath.Join(server, "config", "enderio", "EnderIO.cfg"))
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeNew, Yes: true, DryRun: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if read(t, filepath.Join(server, "config", "enderio", "EnderIO.cfg")) != before {
		t.Error("dry run changed a config")
	}
	if _, err := os.Stat(filepath.Join(server, "mods", "rwg2-2.0.9.jar")); !os.IsNotExist(err) {
		t.Error("dry run installed a mod")
	}
	for _, p := range []string{"answers.json", "backups", "mods"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(profilePath), p)); !os.IsNotExist(err) {
			t.Errorf("dry run created %s next to the profile", p)
		}
	}
}

func TestNewerVersionIsKeptAndWorldDeletedOnConfirm(t *testing.T) {
	server, profilePath := setup(t)
	os.Rename(filepath.Join(server, "mods", "rwg2-2.0.6.jar"), filepath.Join(server, "mods", "rwg2-2.1.0.jar"))
	// Answers in order: optional mod (Enter = default no), level type (Enter =
	// default), first start hint (Enter), delete world (y).
	in := strings.NewReader("\n\n\ny\n")
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeNew, In: in})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(server, "mods", "rwg2-2.1.0.jar")); err != nil {
		t.Error("newer version was removed")
	}
	if _, err := os.Stat(filepath.Join(server, "mods", "rwg2-2.0.9.jar")); !os.IsNotExist(err) {
		t.Error("downgrade happened")
	}
	if _, err := os.Stat(filepath.Join(server, "World")); !os.IsNotExist(err) {
		t.Errorf("world not deleted after confirmation\n%s", out)
	}
}

func TestResolveInstanceClient(t *testing.T) {
	root := t.TempDir()
	mc := filepath.Join(root, "GT New Horizons", ".minecraft")
	os.MkdirAll(filepath.Join(mc, "mods"), 0o755)
	gameDir, side, err := ResolveInstance(filepath.Join(root, "GT New Horizons"))
	if err != nil || gameDir != mc || side != "client" {
		t.Errorf("got %q %q %v", gameDir, side, err)
	}
	if _, _, err := ResolveInstance(root); err == nil {
		t.Error("empty folder accepted as instance")
	}
}

func TestProfileInsideGameFolder(t *testing.T) {
	server, profilePath := setup(t)
	// Move the profile into the server folder, next to mods/.
	inside := filepath.Join(server, "profile.json")
	os.Rename(profilePath, inside)
	write(t, filepath.Join(server, "notes.txt"), "shipped")
	out, err := runOnce(t, Options{ProfilePath: inside, InstancePath: server, Mode: ModeUpdate, Yes: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := read(t, filepath.Join(server, "mods", "rwg2-2.0.9.jar")); got != "new jar" {
		t.Errorf("installed jar content %q\n%s", got, out)
	}
}

func TestUnsafeWorldNotOffered(t *testing.T) {
	server, profilePath := setup(t)
	write(t, filepath.Join(server, "server.properties"), "level-name=.\nlevel-type=rwg\n")
	write(t, filepath.Join(server, "level.dat"), "x")
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeNew, In: strings.NewReader("\n\n\ny\ny\ny\n")})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(server, "mods")); err != nil {
		t.Fatalf("server folder damaged\n%s", out)
	}
	if !strings.Contains(out, "not a plain folder name") {
		t.Errorf("no warning\n%s", out)
	}
}

func TestBackupKeepsOriginalWhenFileEditedTwice(t *testing.T) {
	server, profilePath := setup(t)
	p := read(t, profilePath)
	p = strings.Replace(p, `"configs": [`, `"configs": [
    { "file": "config/enderio/EnderIO.cfg", "description": "second entry", "settings": { "travelAnchorCooldown": 5 } },`, 1)
	write(t, profilePath, p)
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeUpdate, Yes: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	backup := filepath.Join(filepath.Dir(profilePath), "backups", "2026-11-30_12-00-00_server", "config", "enderio", "EnderIO.cfg")
	if !strings.Contains(read(t, backup), "=40") {
		t.Errorf("backup lost the original: %q", read(t, backup))
	}
}

func TestLockedOldJarChangesNothing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("open files only block renames on Windows")
	}
	server, profilePath := setup(t)
	old := filepath.Join(server, "mods", "rwg2-2.0.6.jar")
	f, err := os.Open(old) // like a running server holding the jar
	if err != nil {
		t.Fatal(err)
	}
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeUpdate, Yes: true})
	f.Close()
	if err == nil {
		t.Errorf("expected an error\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(server, "mods", "rwg2-2.0.9.jar")); !os.IsNotExist(err) {
		t.Errorf("new jar installed next to the locked old one\n%s", out)
	}
	if read(t, old) != "old jar" {
		t.Error("old jar changed")
	}
}

func TestLeftoverOldVersionRemoved(t *testing.T) {
	server, profilePath := setup(t)
	write(t, filepath.Join(server, "mods", "rwg2-2.0.9.jar"), "new jar")
	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: server, Mode: ModeUpdate, Yes: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(server, "mods", "rwg2-2.0.6.jar")); !os.IsNotExist(err) {
		t.Errorf("leftover old version not removed\n%s", out)
	}
}

// toggleSetup creates a client instance with a few mods and a profile that
// installs one mod and enables/disables others.
func toggleSetup(t *testing.T) (client, profilePath string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("solver"))
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	client = filepath.Join(root, "inst", ".minecraft")
	mods := filepath.Join(client, "mods")
	write(t, filepath.Join(mods, "defaultserverlist-1.7.4.jar"), "dsl")
	write(t, filepath.Join(mods, "wanted-2.0.jar.disabled"), "w")
	write(t, filepath.Join(client, "config", "x.cfg"), "general {\n    S:servers <\n        a|A\n     >\n}\n")
	profilePath = filepath.Join(root, "profile", "profile.json")
	write(t, profilePath, `{
  "name": "toggles",
  "mods": [ { "name": "Solver", "target": "mods", "side": "client", "match": "lootgamesolver-*.jar", "url": "`+srv.URL+`/lootgamesolver-3.1.1.jar" } ],
  "toggles": [
    { "name": "DefaultServerList", "match": "defaultserverlist-*.jar", "enabled": false },
    { "name": "Solver off", "match": "lootgamesolver-*.jar", "enabled": false, "requires": ["Solver"] },
    { "name": "Wanted", "match": "wanted-*.jar", "enabled": true },
    { "name": "Missing", "match": "missing-*.jar", "enabled": false },
    { "name": "ServerOnly", "side": "server", "match": "wanted-*.jar", "enabled": false }
  ],
  "configs": [ { "file": "config/x.cfg", "settings": { "servers": [] } } ]
}`)
	return client, profilePath
}

func TestToggles(t *testing.T) {
	client, profilePath := toggleSetup(t)
	mods := filepath.Join(client, "mods")
	opt := Options{ProfilePath: profilePath, InstancePath: filepath.Dir(client), Mode: ModeUpdate, Yes: true}

	// Dry run renames nothing.
	dry := opt
	dry.DryRun = true
	if out, err := runOnce(t, dry); err != nil || !strings.Contains(out, "would disable defaultserverlist-1.7.4.jar") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if !exists(filepath.Join(mods, "defaultserverlist-1.7.4.jar")) {
		t.Fatal("dry run renamed a file")
	}

	out, err := runOnce(t, opt)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	for _, name := range []string{"defaultserverlist-1.7.4.jar.disabled", "lootgamesolver-3.1.1.jar.disabled", "wanted-2.0.jar"} {
		if !exists(filepath.Join(mods, name)) {
			t.Errorf("%s missing\n%s", name, out)
		}
	}
	for _, name := range []string{"defaultserverlist-1.7.4.jar", "lootgamesolver-3.1.1.jar", "wanted-2.0.jar.disabled"} {
		if exists(filepath.Join(mods, name)) {
			t.Errorf("%s still there\n%s", name, out)
		}
	}
	if !strings.Contains(out, "Missing: no file matching") || strings.Contains(out, "ServerOnly") {
		t.Errorf("missing/server-only toggle output wrong\n%s", out)
	}
	if got := read(t, filepath.Join(client, "config", "x.cfg")); got != "general {\n    S:servers <\n     >\n}\n" {
		t.Errorf("x.cfg = %q", got)
	}

	// Second run: the disabled solver is not installed again, nothing changes.
	out, err = runOnce(t, opt)
	if err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	if !strings.Contains(out, "0 changed") {
		t.Errorf("second run changed something\n%s", out)
	}
	if !strings.Contains(out, "lootgamesolver-3.1.1.jar is installed but disabled") {
		t.Errorf("disabled mod not recognised\n%s", out)
	}
	if exists(filepath.Join(mods, "lootgamesolver-3.1.1.jar")) {
		t.Error("disabled mod installed a second time")
	}
}

func TestToggleConflictAndDisabledOlderVersion(t *testing.T) {
	client, profilePath := toggleSetup(t)
	mods := filepath.Join(client, "mods")
	// Both names exist: the toggle must not overwrite either.
	write(t, filepath.Join(mods, "defaultserverlist-1.7.4.jar.disabled"), "other")
	// An older, disabled version of the profile's mod: not installed again.
	write(t, filepath.Join(mods, "lootgamesolver-3.0.0.jar.disabled"), "old")

	out, err := runOnce(t, Options{ProfilePath: profilePath, InstancePath: filepath.Dir(client), Mode: ModeUpdate, Yes: true})
	if err == nil || !strings.Contains(out, "both defaultserverlist-1.7.4.jar and defaultserverlist-1.7.4.jar.disabled exist") {
		t.Errorf("conflict not reported: %v\n%s", err, out)
	}
	if read(t, filepath.Join(mods, "defaultserverlist-1.7.4.jar")) != "dsl" || read(t, filepath.Join(mods, "defaultserverlist-1.7.4.jar.disabled")) != "other" {
		t.Error("conflicting files changed")
	}
	if !strings.Contains(out, "disabled in this instance (lootgamesolver-3.0.0.jar.disabled)") || exists(filepath.Join(mods, "lootgamesolver-3.1.1.jar")) {
		t.Errorf("disabled older version not respected\n%s", out)
	}
}

func TestToggleGuards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x2")) }))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	client := filepath.Join(root, ".minecraft")
	mods := filepath.Join(client, "mods")
	// Two disabled versions: enabling both would crash the game.
	write(t, filepath.Join(mods, "two-1.jar.disabled"), "")
	write(t, filepath.Join(mods, "two-2.jar.disabled"), "")
	// Disabled old version of a mod the profile updates and enables.
	write(t, filepath.Join(mods, "upd-1.jar.disabled"), "old")
	// Pattern ending in '*': the disabled file must not count as enabled.
	write(t, filepath.Join(mods, "star-1.jar.disabled"), "")
	profilePath := filepath.Join(root, "p", "profile.json")
	write(t, profilePath, `{
  "name": "guards",
  "mods": [ { "name": "Upd", "target": "mods", "match": "upd-*.jar", "url": "`+srv.URL+`/upd-2.jar" } ],
  "toggles": [
    { "name": "Two", "match": "two-*.jar", "enabled": true },
    { "name": "Upd on", "match": "upd-*.jar", "enabled": true },
    { "name": "Star off", "match": "star-*", "enabled": false }
  ]
}`)
	opt := Options{ProfilePath: profilePath, InstancePath: client, Side: "client", Mode: ModeUpdate, Yes: true}
	out, err := runOnce(t, opt)
	if err == nil || !strings.Contains(out, "several versions enabled") {
		t.Errorf("multi-enable not refused: %v\n%s", err, out)
	}
	if !exists(filepath.Join(mods, "two-1.jar.disabled")) || !exists(filepath.Join(mods, "two-2.jar.disabled")) {
		t.Error("multi-enable renamed files")
	}
	// Enabled before the install, so the update happens in the same run.
	if read(t, filepath.Join(mods, "upd-2.jar")) != "x2" || exists(filepath.Join(mods, "upd-1.jar")) {
		t.Errorf("upd not updated in one run\n%s", out)
	}
	if !exists(filepath.Join(mods, "star-1.jar.disabled")) || exists(filepath.Join(mods, "star-1.jar.disabled.disabled")) {
		t.Errorf("star toggle renamed a disabled file again\n%s", out)
	}
	if !strings.Contains(out, "Star off: star-1.jar.disabled is already disabled") {
		t.Errorf("star toggle output\n%s", out)
	}
}
