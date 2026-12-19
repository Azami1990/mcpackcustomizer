// Package runner walks through a profile and applies it to an instance.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mcpackcustomizer/internal/edit"
	"mcpackcustomizer/internal/modfiles"
	"mcpackcustomizer/internal/profile"
)

// Modes.
const (
	ModeNew    = "new"
	ModeUpdate = "update"
)

// ErrHadErrors is returned when the run finished but some steps failed.
var ErrHadErrors = errors.New("finished with errors")

const defaultFirstStartHint = "Start the game (or server) once so it creates the missing config files. " +
	"Client: wait for the main menu, then close it. Server: wait until it has finished starting, then stop it."

// Options control a run.
type Options struct {
	ProfilePath  string
	InstancePath string
	Mode         string // ModeNew, ModeUpdate or "" to ask
	Side         string // profile.SideClient, profile.SideServer or "" to detect
	Yes          bool   // take default answers without asking
	DryRun       bool   // show what would happen, write nothing
	Reconfigure  bool   // ask optional questions again
	In           io.Reader
	Out          io.Writer
	Now          func() time.Time

	// Prompter asks the questions; nil asks on the console (In and Out).
	Prompter Prompter
	// Choices and Values answer questions from Inspect in advance, keyed by
	// Question.ID. They replace the saved answers; what is missing here is
	// asked as usual.
	Choices map[string]bool
	Values  map[string]string
}

type stats struct{ changed, unchanged, skipped, warnings, errors int }

type configJob struct {
	cfg      profile.Config
	settings []edit.Setting
}

type runner struct {
	opt       Options
	ui        Prompter
	out       io.Writer
	p         *profile.Profile
	answers   *Answers
	gameDir   string
	side      string
	mode      string
	active    map[string]bool // mod name -> selected
	mods      []profile.Mod
	toggles   []profile.Toggle
	files     []profile.File
	configs   []configJob
	backupDir string
	backedUp  map[string]bool // files already backed up in this run
	st        stats
}

// cacheDir is where downloads and manually downloaded files for a target
// folder are kept. It is a subfolder, so it never coincides with the game's
// own mods/ folder even when the profile sits inside the game folder.
func (r *runner) cacheDir(target string) string {
	return filepath.Join(r.p.Dir, "downloads", filepath.FromSlash(target))
}

// Run applies the profile at opt.ProfilePath to an instance.
func Run(opt Options) (err error) {
	if opt.In == nil {
		opt.In = os.Stdin
	}
	if opt.Out == nil {
		opt.Out = os.Stdout
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Prompter == nil {
		opt.Prompter = newUI(opt.In, opt.Out, opt.Yes)
	}
	r := &runner{opt: opt, out: opt.Out, ui: opt.Prompter, active: map[string]bool{}, backedUp: map[string]bool{}}
	defer func() {
		switch v := recover(); v.(type) {
		case nil:
		case cancelled:
			r.printf("\nCancelled. Everything done up to here is kept, the steps after it were not done.\nRun it again to finish.\n")
			r.summary()
			err = ErrCancelled
		default:
			panic(v)
		}
	}()

	p, err := profile.Load(opt.ProfilePath)
	if err != nil {
		return err
	}
	r.p = p
	r.printf("MC Pack Customizer\n")
	r.printf("Profile: %s\n", p.Name)
	if p.Pack != "" {
		r.printf("Pack:    %s\n", p.Pack)
	}
	if p.Credits != "" {
		r.printf("Credits: %s\n", p.Credits)
	}
	if opt.DryRun {
		r.printf("Dry run: nothing will be written.\n")
	}

	if err := r.chooseInstance(); err != nil {
		return err
	}
	if err := r.chooseMode(); err != nil {
		return err
	}
	if r.answers, err = loadAnswers(filepath.Join(p.Dir, "answers.json")); err != nil {
		return fmt.Errorf("reading answers.json: %w", err)
	}
	r.selectEntries()
	if !opt.DryRun {
		if err := r.answers.save(); err != nil {
			r.errorf("could not save answers.json: %v", err)
		}
	}

	// Enable first, so an enabled mod can be updated in the same run; disable
	// last, so a mod the profile installs can be disabled right away.
	r.applyToggles(true)
	r.installMods()
	r.applyToggles(false)
	r.copyFiles()
	r.applyConfigs()
	r.resetWorld()
	r.summary()
	if r.st.errors > 0 {
		return ErrHadErrors
	}
	return nil
}

// ---- output helpers ----

func (r *runner) printf(format string, a ...any) { fmt.Fprintf(r.out, format, a...) }
func (r *runner) section(title string)           { r.printf("\n== %s ==\n", title) }
func (r *runner) changedf(format string, a ...any) {
	r.st.changed++
	r.printf("  + "+format+"\n", a...)
}
func (r *runner) unchangedf(format string, a ...any) {
	r.st.unchanged++
	r.printf("  = "+format+"\n", a...)
}
func (r *runner) skippedf(format string, a ...any) {
	r.st.skipped++
	r.printf("  - "+format+"\n", a...)
}
func (r *runner) warnf(format string, a ...any) {
	r.st.warnings++
	r.printf("  ! "+format+"\n", a...)
}
func (r *runner) errorf(format string, a ...any) {
	r.st.errors++
	r.printf("  x "+format+"\n", a...)
}

// ---- setup ----

// ResolveInstance finds the game directory (the folder holding mods/ and
// config/) for a client instance or server folder and detects its side.
func ResolveInstance(dir string) (gameDir, side string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a folder", dir)
	}
	if exists(filepath.Join(dir, "server.properties")) {
		return dir, profile.SideServer, nil
	}
	for _, sub := range []string{".minecraft", "minecraft"} {
		if isDir(filepath.Join(dir, sub)) {
			return filepath.Join(dir, sub), profile.SideClient, nil
		}
	}
	if isDir(filepath.Join(dir, "mods")) || isDir(filepath.Join(dir, "config")) {
		return dir, profile.SideClient, nil
	}
	return "", "", fmt.Errorf("%s does not look like a Minecraft instance or server folder (no mods/, config/, .minecraft/ or server.properties)", dir)
}

func cleanPath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "& ") // PowerShell drag and drop
	return strings.Trim(s, `"'`)
}

func (r *runner) chooseInstance() error {
	dir := cleanPath(r.opt.InstancePath)
	if dir == "" {
		if r.opt.Yes {
			return errors.New("--path is required together with --yes")
		}
		r.printf("\n")
		dir = cleanPath(r.ui.Text("Path to your instance or server folder (you can drag the folder in here): "))
		if dir == "" {
			return errors.New("no folder given")
		}
	}
	gameDir, side, err := ResolveInstance(dir)
	if err != nil {
		return err
	}
	if r.opt.Side != "" {
		side = r.opt.Side
	}
	r.gameDir, r.side = gameDir, side
	r.printf("Folder:  %s (%s)\n", gameDir, side)
	return nil
}

func (r *runner) chooseMode() error {
	switch r.opt.Mode {
	case ModeNew, ModeUpdate:
		r.mode = r.opt.Mode
	case "":
		r.printf("\n")
		r.mode = r.ui.Choose("Is this a new setup or an update of an existing world?", []profile.Option{
			{Value: ModeNew, Label: "New setup: also applies world settings such as the level type"},
			{Value: ModeUpdate, Label: "Update: never touches world settings"},
		}, ModeUpdate)
	default:
		return fmt.Errorf("unknown mode %q (use %q or %q)", r.opt.Mode, ModeNew, ModeUpdate)
	}
	return nil
}

// ---- selection: all questions are asked up front ----

func (r *runner) selectEntries() {
	header := false
	ask := func() {
		if !header {
			r.section("Choices")
			header = true
		}
	}
	isActive := func(id, question string, e profile.Entry) bool {
		if !e.AppliesTo(r.side) {
			return false
		}
		if e.Only == profile.OnlyNew && r.mode != ModeNew {
			return false
		}
		for _, req := range e.Requires {
			if !r.active[req] {
				return false
			}
		}
		if !e.Optional {
			return true
		}
		if v, ok := r.opt.Choices[id]; ok {
			r.answers.setChoice(id, v)
			return v
		}
		def := e.DefaultOn()
		if v, ok := r.answers.Choices[id]; ok {
			if !r.opt.Reconfigure {
				return v
			}
			def = v
		}
		ask()
		if e.Description != "" {
			r.printf("\n  %s\n", e.Description)
		}
		v := r.ui.Confirm(question, def)
		r.answers.setChoice(id, v)
		return v
	}

	for _, m := range r.p.Mods {
		if isActive(m.ID(), modQuestion(m)+"?", m.Entry) {
			r.active[m.Name] = true
			r.mods = append(r.mods, m)
		}
	}
	for _, t := range r.p.Toggles {
		if isActive(t.ID(), toggleQuestion(t)+"?", t.Entry) {
			r.toggles = append(r.toggles, t)
		}
	}
	for _, f := range r.p.Files {
		if isActive(f.ID(), fileQuestion(f)+"?", f.Entry) {
			r.files = append(r.files, f)
		}
	}
	for _, c := range r.p.Configs {
		if !isActive(c.ID(), configQuestion(c)+"?", c.Entry) {
			continue
		}
		job := configJob{cfg: c}
		for _, k := range c.SettingKeys() {
			items, isList, _ := profile.SettingValue(c.Settings[k])
			s := edit.Setting{Key: k, IsList: isList}
			if isList {
				s.List = items
			} else {
				s.Value = items[0]
			}
			job.settings = append(job.settings, s)
		}
		for _, k := range c.AskKeys() {
			a := c.Ask[k]
			id := askID(c, k)
			if v, ok := optionValue(a.Options, r.opt.Values[id]); ok {
				r.answers.setValue(id, v)
				job.settings = append(job.settings, edit.Setting{Key: k, Value: v})
				continue
			}
			def := a.Default
			if v, ok := optionValue(a.Options, r.answers.Values[id]); ok {
				if !r.opt.Reconfigure {
					job.settings = append(job.settings, edit.Setting{Key: k, Value: v})
					continue
				}
				def = v
			}
			ask()
			r.printf("\n")
			v := r.ui.Choose(askQuestion(a, k), a.Options, def)
			r.answers.setValue(id, v)
			job.settings = append(job.settings, edit.Setting{Key: k, Value: v})
		}
		r.configs = append(r.configs, job)
	}
}

// ---- mods ----

func (r *runner) installMods() {
	if len(r.mods) == 0 {
		return
	}
	r.section("Mods")
	for _, m := range r.mods {
		r.installMod(m)
	}
}

func (r *runner) installMod(m profile.Mod) {
	targetDir := filepath.Join(r.gameDir, filepath.FromSlash(m.Target))
	cacheDir := r.cacheDir(m.Target)

	wantName, ok := r.wantedFile(m, cacheDir)
	if !ok {
		return
	}
	if !modfiles.Matches(m.Match, wantName) {
		r.errorf("%s: file %s does not match the pattern %s in the profile", m.Name, wantName, m.Match)
		return
	}
	wantVer, _ := modfiles.Version(m.Match, wantName)

	installed, err := modfiles.Find(targetDir, m.Match)
	if err != nil {
		r.errorf("%s: %v", m.Name, err)
		return
	}
	disabled, err := modfiles.FindDisabled(targetDir, m.Match)
	if err != nil {
		r.errorf("%s: %v", m.Name, err)
		return
	}
	var others []string
	present := false
	for _, name := range installed {
		if strings.EqualFold(name, wantName) {
			present = true
		} else {
			others = append(others, name)
		}
	}
	// Disabled files ("x.jar.disabled") are the user's choice: never install
	// the mod again next to them, and never enable them here (toggles do).
	if !present && len(disabled) > 0 {
		for _, name := range disabled {
			if strings.EqualFold(modfiles.EnabledName(name), wantName) {
				if len(others) > 0 {
					r.warnf("%s: %s is disabled, but %s is enabled. Left as it is.", m.Name, name, strings.Join(others, ", "))
				} else {
					r.unchangedf("%s: %s is installed but disabled", m.Name, wantName)
				}
				return
			}
		}
		if len(others) == 0 {
			r.skippedf("%s: disabled in this instance (%s), not installing %s. Enable or delete it to let the tool manage it.", m.Name, strings.Join(disabled, ", "), wantName)
			return
		}
	}
	if present {
		r.unchangedf("%s: %s is already installed", m.Name, wantName)
		r.removeLeftovers(m, targetDir, wantName, wantVer, others)
		return
	}

	var replace []string
	for _, name := range others {
		ver, _ := modfiles.Version(m.Match, name)
		cmp, comparable := modfiles.Compare(ver, wantVer)
		switch {
		case comparable && cmp > 0:
			r.skippedf("%s: newer version %s is installed, keeping it (profile has %s)", m.Name, name, wantName)
			return
		case comparable:
			r.printf("  %s: older version %s is installed.\n", m.Name, name)
			if !r.ui.Confirm(fmt.Sprintf("  Replace %s with %s?", name, wantName), true) {
				r.skippedf("%s: kept %s", m.Name, name)
				return
			}
		default:
			r.warnf("%s: found %s, cannot tell whether it is older or newer than %s", m.Name, name, wantName)
			if !r.ui.Confirm(fmt.Sprintf("  Replace %s with %s, which may be older?", name, wantName), false) {
				r.skippedf("%s: kept %s", m.Name, name)
				return
			}
		}
		replace = append(replace, name)
	}

	src := filepath.Join(cacheDir, wantName)
	replacing := ""
	if len(replace) > 0 {
		replacing = " (replacing " + strings.Join(replace, ", ") + ")"
	}
	if r.opt.DryRun {
		if !exists(src) {
			r.printf("  would download %s\n", m.URL)
		}
		r.changedf("%s: would install %s%s", m.Name, wantName, replacing)
		return
	}
	if !exists(src) {
		r.printf("  %s: downloading %s ...\n", m.Name, m.URL)
		if err := modfiles.Download(context.Background(), m.URL, cacheDir, wantName); err != nil {
			r.errorf("%s: %v", m.Name, err)
			return
		}
	}
	// Back up the old files and move them aside first: a file locked by a
	// running game fails here, before anything changed. Then install the new
	// file atomically and delete the moved files. Any failure restores the
	// old state.
	for _, name := range replace {
		if err := r.backup(filepath.Join(targetDir, name)); err != nil {
			r.errorf("%s: backing up %s failed, nothing changed: %v", m.Name, name, err)
			return
		}
	}
	moved, err := moveAside(targetDir, replace)
	if err != nil {
		r.errorf("%s: %v. Is the game or server still running? Nothing changed.", m.Name, err)
		return
	}
	if err := modfiles.CopyFile(src, filepath.Join(targetDir, wantName)); err != nil {
		restore(moved)
		r.errorf("%s: installing %s failed, nothing changed: %v", m.Name, wantName, err)
		return
	}
	for _, p := range moved {
		if err := os.Remove(p + asideSuffix); err != nil {
			r.warnf("%s: could not delete %s: %v. The game ignores it, delete it later.", m.Name, filepath.Base(p)+asideSuffix, err)
		}
	}
	r.changedf("%s: installed %s%s", m.Name, wantName, replacing)
}

// asideSuffix makes Forge ignore a jar while it waits to be deleted.
const asideSuffix = ".old"

// moveAside renames the named files in dir to <name>.old. On failure the
// files moved so far are renamed back. It returns the original paths.
func moveAside(dir string, names []string) ([]string, error) {
	var moved []string
	for _, name := range names {
		p := filepath.Join(dir, name)
		os.Remove(p + asideSuffix) // leftover of an earlier run
		if err := os.Rename(p, p+asideSuffix); err != nil {
			restore(moved)
			return nil, fmt.Errorf("cannot move %s aside: %w", name, err)
		}
		moved = append(moved, p)
	}
	return moved, nil
}

func restore(moved []string) {
	for _, p := range moved {
		os.Rename(p+asideSuffix, p)
	}
}

// removeLeftovers handles other versions lying next to the wanted file,
// e.g. after an earlier run could not delete them. Two versions of a mod
// crash the game, so this is an error unless they get removed.
func (r *runner) removeLeftovers(m profile.Mod, targetDir, wantName, wantVer string, others []string) {
	for _, name := range others {
		ver, _ := modfiles.Version(m.Match, name)
		cmp, comparable := modfiles.Compare(ver, wantVer)
		if !comparable || cmp >= 0 {
			r.errorf("%s: %s is installed next to %s. Two versions crash the game, remove one by hand.", m.Name, name, wantName)
			continue
		}
		if !r.ui.Confirm(fmt.Sprintf("  %s: old version %s is still installed next to %s. Remove it?", m.Name, name, wantName), true) {
			r.errorf("%s: %s and %s are both installed, this will crash the game", m.Name, name, wantName)
			continue
		}
		if r.opt.DryRun {
			r.changedf("%s: would remove %s", m.Name, name)
			continue
		}
		p := filepath.Join(targetDir, name)
		if err := r.backup(p); err != nil {
			r.errorf("%s: backing up %s failed, kept it: %v", m.Name, name, err)
			continue
		}
		if err := os.Remove(p); err != nil {
			r.errorf("%s: removing %s failed: %v. Is the game or server still running?", m.Name, name, err)
			continue
		}
		r.changedf("%s: removed old %s", m.Name, name)
	}
}

// wantedFile returns the file name the profile wants for a mod: the name in
// its download URL, or a file the user placed in the local folder.
func (r *runner) wantedFile(m profile.Mod, cacheDir string) (string, bool) {
	if m.URL != "" {
		name, err := modfiles.FileNameFromURL(m.URL)
		if err != nil {
			r.errorf("%s: %v", m.Name, err)
			return "", false
		}
		return name, true
	}
	for attempt := 0; ; attempt++ {
		local, err := modfiles.Find(cacheDir, m.Match)
		if err != nil {
			r.errorf("%s: %v", m.Name, err)
			return "", false
		}
		switch {
		case len(local) == 1:
			return local[0], true
		case len(local) > 1:
			r.errorf("%s: several files in %s match %s: %s. Keep only one.", m.Name, cacheDir, m.Match, strings.Join(local, ", "))
			return "", false
		case attempt > 0 || r.opt.DryRun || r.opt.Yes:
			r.skippedf("%s: no file matching %s in %s", m.Name, m.Match, cacheDir)
			return "", false
		}
		where := m.Page
		if where == "" {
			where = "the mod's download page"
		}
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			r.errorf("%s: %v", m.Name, err)
			return "", false
		}
		r.ui.Wait(fmt.Sprintf("  %s has no direct download. Download it from %s\n  and put the file into %s", m.Name, where, cacheDir))
	}
}

// ---- enabling and disabling mods ----

func (r *runner) applyToggles(enable bool) {
	header := false
	for _, t := range r.toggles {
		if *t.Enabled != enable {
			continue
		}
		if !header {
			if enable {
				r.section("Enable mods")
			} else {
				r.section("Disable mods")
			}
			header = true
		}
		r.applyToggle(t)
	}
}

// applyToggle renames "x.jar" to "x.jar.disabled" (or back). A rename is
// undone by the opposite toggle, so no backup is made.
func (r *runner) applyToggle(t profile.Toggle) {
	dir := filepath.Join(r.gameDir, filepath.FromSlash(t.TargetOrDefault()))
	enabled, err := modfiles.Find(dir, t.Match)
	if err != nil {
		r.errorf("%s: %v", t.Name, err)
		return
	}
	disabled, err := modfiles.FindDisabled(dir, t.Match)
	if err != nil {
		r.errorf("%s: %v", t.Name, err)
		return
	}
	want := *t.Enabled
	from, already := enabled, disabled
	verb, done := "disable", "disabled"
	if want {
		from, already = disabled, enabled
		verb, done = "enable", "enabled"
	}
	if len(from) == 0 {
		switch {
		case len(already) > 0:
			r.unchangedf("%s: %s is already %s", t.Name, strings.Join(already, ", "), done)
		case r.opt.DryRun && !want:
			r.skippedf("%s: no file matching %s in %s yet (a mod installed above would be disabled)", t.Name, t.Match, t.TargetOrDefault())
		default:
			r.skippedf("%s: no file matching %s in %s, nothing to %s", t.Name, t.Match, t.TargetOrDefault(), verb)
		}
		return
	}
	// Two enabled versions of a mod crash the game.
	if want && len(from)+len(already) > 1 {
		r.errorf("%s: enabling would leave several versions enabled (%s). Delete the ones you do not want, nothing changed.",
			t.Name, strings.Join(append(append([]string(nil), already...), from...), ", "))
		return
	}
	for _, name := range from {
		newName := name + modfiles.DisabledSuffix
		if want {
			newName = modfiles.EnabledName(name)
		}
		// os.Rename silently replaces an existing file, so check first.
		if exists(filepath.Join(dir, newName)) {
			r.errorf("%s: both %s and %s exist. Delete one of them by hand.", t.Name, name, newName)
			continue
		}
		if r.opt.DryRun {
			r.changedf("%s: would %s %s", t.Name, verb, name)
			continue
		}
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, newName)); err != nil {
			r.errorf("%s: could not %s %s: %v. Is the game or server still running? Nothing changed.", t.Name, verb, name, err)
			continue
		}
		r.changedf("%s: %s %s", t.Name, done, name)
	}
}

// ---- shipped files ----

func (r *runner) copyFiles() {
	if len(r.files) == 0 {
		return
	}
	r.section("Files")
	for _, f := range r.files {
		src := filepath.Join(r.p.Dir, filepath.FromSlash(f.Source))
		name := filepath.Base(src)
		dst := filepath.Join(r.gameDir, filepath.FromSlash(f.Target), name)
		if !exists(src) {
			r.errorf("%s: missing next to the profile (%s)", name, src)
			continue
		}
		if exists(dst) {
			same, err := modfiles.SameContent(src, dst)
			if err != nil {
				r.errorf("%s: %v", name, err)
				continue
			}
			if same {
				r.unchangedf("%s is already in place", name)
				continue
			}
			if !r.ui.Confirm(fmt.Sprintf("  %s already exists and is different. Overwrite it (a backup is kept)?", name), false) {
				r.skippedf("%s: kept your version", name)
				continue
			}
			if !r.opt.DryRun {
				if err := r.backup(dst); err != nil {
					r.errorf("%s: backup failed, nothing changed: %v", name, err)
					continue
				}
			}
		}
		if r.opt.DryRun {
			r.changedf("would copy %s to %s", name, f.Target)
			continue
		}
		if err := modfiles.CopyFile(src, dst); err != nil {
			r.errorf("%s: %v", name, err)
			continue
		}
		r.changedf("copied %s to %s", name, f.Target)
	}
}

// ---- configs ----

func (r *runner) resolveConfig(c profile.Config) ([]string, error) {
	return fs.Glob(os.DirFS(r.gameDir), c.File)
}

func (r *runner) applyConfigs() {
	if len(r.configs) == 0 {
		return
	}
	var missing []string
	for _, job := range r.configs {
		if m, err := r.resolveConfig(job.cfg); err == nil && len(m) == 0 {
			missing = append(missing, job.cfg.File)
		}
	}
	if len(missing) > 0 {
		r.section("First start needed")
		r.printf("These config files do not exist yet:\n")
		for _, f := range missing {
			r.printf("  %s\n", f)
		}
		hint := r.p.FirstStartHint
		if hint == "" {
			hint = defaultFirstStartHint
		}
		if r.opt.DryRun {
			r.printf("%s\n(dry run: not waiting)\n", hint)
		} else {
			r.ui.Wait(hint)
		}
	}

	r.section("Configs")
	for _, job := range r.configs {
		r.applyConfig(job)
	}
}

func (r *runner) applyConfig(job configJob) {
	c := job.cfg
	matches, err := r.resolveConfig(c)
	if err != nil {
		r.errorf("%s: %v", c.File, err)
		return
	}
	var rel string
	switch len(matches) {
	case 0:
		r.skippedf("%s: still missing, skipped", c.File)
		return
	case 1:
		rel = matches[0]
	default:
		rel = r.pickNewest(c.File, matches)
	}
	file := filepath.Join(r.gameDir, filepath.FromSlash(rel))
	data, err := os.ReadFile(file)
	if err != nil {
		r.errorf("%s: %v", rel, err)
		return
	}

	var out string
	var results []edit.Result
	switch c.FormatOrDefault() {
	case profile.FormatForge:
		out, results = edit.Forge(string(data), job.settings)
	case profile.FormatRanks:
		out, results = edit.Ranks(string(data), c.Ranks, job.settings)
	default:
		out, results = edit.Properties(string(data), job.settings)
	}

	r.printf("  %s\n", rel)
	for _, res := range results {
		switch res.Status {
		case edit.Changed:
			r.changedf("  %s: %s -> %s", res.Key, res.Old, res.New)
		case edit.Added:
			r.changedf("  %s: added %s", res.Key, res.New)
		case edit.Unchanged:
			r.unchangedf("  %s: %s", res.Key, res.Old)
		case edit.NotFound:
			detail := res.Detail
			if detail == "" {
				detail = "setting not found (renamed in this pack version, or the file has a different format?)"
			}
			r.warnf("  %s: %s", res.Key, detail)
		case edit.Ambiguous:
			r.errorf("  %s: %s", res.Key, res.Detail)
		}
	}
	if !edit.Modified(results) || r.opt.DryRun {
		return
	}
	if err := r.backup(file); err != nil {
		r.errorf("%s: backup failed, file not changed: %v", rel, err)
		return
	}
	if err := modfiles.WriteFile(file, []byte(out)); err != nil {
		r.errorf("%s: %v", rel, err)
	}
}

func (r *runner) pickNewest(pattern string, matches []string) string {
	sort.Slice(matches, func(i, j int) bool {
		return modTime(filepath.Join(r.gameDir, matches[i])).After(modTime(filepath.Join(r.gameDir, matches[j])))
	})
	opts := make([]profile.Option, len(matches))
	for i, m := range matches {
		opts[i] = profile.Option{Value: m}
	}
	r.printf("  %s matches several files.\n", pattern)
	return r.ui.Choose("  "+pattern+": which one should be changed?", opts, matches[0])
}

// ---- world ----

func (r *runner) resetWorld() {
	if r.mode != ModeNew || r.side != profile.SideServer || !r.p.NewSetup.DeleteServerWorld {
		return
	}
	data, err := os.ReadFile(filepath.Join(r.gameDir, "server.properties"))
	if err != nil {
		return
	}
	level, ok := edit.PropertyValue(string(data), "level-name")
	level = strings.TrimSpace(level)
	if !ok || level == "" {
		level = "world" // Minecraft's default
	}
	world := filepath.Join(r.gameDir, level)
	if !isDir(world) {
		return
	}
	r.section("World")
	if reason := r.unsafeWorld(level, world); reason != "" {
		r.warnf("not offering to delete world folder %q: %s. Delete it by hand if needed.", level, reason)
		return
	}
	if r.st.errors > 0 {
		r.warnf("not offering to delete the world because errors happened above. Fix them and run again.")
		return
	}
	r.printf("  The server already created the world folder %q with the old settings.\n", level)
	if r.opt.DryRun {
		r.printf("  (dry run: would ask whether to delete it)\n")
		return
	}
	if !r.ui.Confirm(fmt.Sprintf("  Delete %q so the server creates a new world with the new settings?", level), false) {
		r.skippedf("kept world folder %q", level)
		return
	}
	if err := os.RemoveAll(world); err != nil {
		r.errorf("deleting %s: %v", world, err)
		return
	}
	r.changedf("deleted world folder %q", level)
}

// unsafeWorld returns why a world folder must not be deleted, or "".
func (r *runner) unsafeWorld(level, world string) string {
	clean := filepath.Clean(filepath.FromSlash(level))
	switch {
	case !filepath.IsLocal(clean) || clean == "." || strings.ContainsAny(clean, `/\`):
		return "level-name is not a plain folder name"
	case !exists(filepath.Join(world, "level.dat")):
		return "it has no level.dat, so it does not look like a world"
	case exists(filepath.Join(world, "server.properties")) || isDir(filepath.Join(world, "mods")) || isDir(filepath.Join(world, "config")):
		return "it contains server files"
	}
	if rel, err := filepath.Rel(world, r.p.Dir); err == nil && filepath.IsLocal(rel) {
		return "the profile is stored inside it"
	}
	return ""
}

// ---- backups and summary ----

// backup copies a file from the game folder into a timestamped folder next
// to the profile, keeping its relative path. Each file is backed up only
// once per run, so the backup always holds the original content.
func (r *runner) backup(file string) error {
	rel, err := filepath.Rel(r.gameDir, file)
	if err != nil || !filepath.IsLocal(rel) {
		rel = filepath.Base(file)
	}
	if r.backedUp[rel] {
		return nil
	}
	if r.backupDir == "" {
		r.backupDir = filepath.Join(r.p.Dir, "backups", r.opt.Now().Format("2006-01-02_15-04-05")+"_"+r.side)
	}
	dst := filepath.Join(r.backupDir, rel)
	if !exists(dst) { // a run in the same second already saved an older copy
		if err := modfiles.CopyFile(file, dst); err != nil {
			return err
		}
	}
	r.backedUp[rel] = true
	return nil
}

func (r *runner) summary() {
	r.section("Summary")
	verb := "changed"
	if r.opt.DryRun {
		verb = "would change"
	}
	r.printf("  %d %s, %d already up to date, %d skipped, %d warnings, %d errors\n",
		r.st.changed, verb, r.st.unchanged, r.st.skipped, r.st.warnings, r.st.errors)
	if r.backupDir != "" {
		r.printf("  Backups of replaced and changed files: %s\n", r.backupDir)
	}
	if r.opt.DryRun {
		r.printf("  Dry run: nothing was written.\n")
	}
}

// ---- small helpers ----

// optionValue returns v the way the profile spells it, and whether it is one
// of the options.
func optionValue(opts []profile.Option, v string) (string, bool) {
	for _, o := range opts {
		if strings.EqualFold(o.Value, v) {
			return o.Value, true
		}
	}
	return "", false
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func modTime(p string) time.Time {
	info, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
