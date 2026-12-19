package webui

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"mcpackcustomizer/internal/profile"
	"mcpackcustomizer/internal/runner"
)

// item is a profile or instance the page offers.
type item struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

// findProfiles lists the profiles near the program and the current folder:
// *.json files in them and profiles/*/profile.json below them. extra, if
// set, comes first.
func findProfiles(extra string) []item {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		dirs = append(dirs, dir, filepath.Dir(dir)) // the program may be in dist/ or bin/
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	return profilesIn(extra, dirs)
}

func profilesIn(extra string, dirs []string) []item {
	items := []item{}
	seen := map[string]bool{}
	add := func(path string, certain bool) {
		abs, err := filepath.Abs(path)
		if err != nil || seen[abs] {
			return
		}
		seen[abs] = true
		p, err := profile.Load(abs)
		switch {
		case err == nil:
			name := p.Name
			if name == "" {
				name = filepath.Base(filepath.Dir(abs))
			}
			items = append(items, item{Name: name, Path: abs})
		case certain: // any other .json file is simply not a profile
			items = append(items, item{Name: filepath.Base(filepath.Dir(abs)), Path: abs, Error: err.Error()})
		}
	}
	if extra != "" {
		add(extra, true)
	}
	for _, dir := range dirs {
		for _, pattern := range []string{"profile.json", "*.json", "profiles/*/profile.json"} {
			// Glob on a DirFS: the folder itself may contain [ or *.
			matches, _ := globIn(dir, pattern)
			for _, m := range matches {
				if strings.EqualFold(filepath.Base(m), "answers.json") {
					continue
				}
				add(m, filepath.Base(m) == "profile.json")
			}
		}
	}
	return items
}

// findInstances lists the Prism Launcher instances of the current user.
func findInstances() []item {
	items := []item{}
	seen := map[string]bool{}
	for _, data := range prismFolders() {
		dir := prismInstanceDir(data)
		entries, err := os.ReadDir(dir)
		if err != nil || seen[dir] {
			continue
		}
		seen[dir] = true
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			cfg := filepath.Join(path, "instance.cfg")
			if _, err := os.Stat(cfg); err != nil {
				continue
			}
			name := iniValue(cfg, "name")
			if name == "" {
				name = e.Name()
			}
			items = append(items, item{Name: name, Path: path})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	return items
}

// prismFolders returns where Prism Launcher may keep its data.
func prismFolders() []string {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("APPDATA"); dir != "" {
			return []string{filepath.Join(dir, "PrismLauncher")}
		}
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return []string{
		filepath.Join(data, "PrismLauncher"),
		filepath.Join(home, ".var", "app", "org.prismlauncher.PrismLauncher", "data", "PrismLauncher"), // Flatpak
	}
}

// prismInstanceDir reads the instance folder from Prism's settings.
func prismInstanceDir(data string) string {
	dir := filepath.FromSlash(iniValue(filepath.Join(data, "prismlauncher.cfg"), "InstanceDir"))
	if dir == "" {
		dir = "instances"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(data, dir)
	}
	return dir
}

// iniValue returns the first value of key in a simple key=value file.
func iniValue(file, key string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// listing is one folder in the page's folder browser. An empty Path stands
// for the list of drives and the home folder.
type listing struct {
	Path   string `json:"path"`
	Parent string `json:"parent"`
	Dirs   []item `json:"dirs"`
	Files  []item `json:"files"` // .json files, to pick a profile
	Side   string `json:"side"`  // set if this folder is an instance or server
}

func listDir(path string) (*listing, error) {
	l := &listing{Dirs: []item{}, Files: []item{}}
	if path == "" {
		if home, err := os.UserHomeDir(); err == nil {
			l.Dirs = append(l.Dirs, item{Name: home, Path: home})
		}
		for _, d := range drives() {
			l.Dirs = append(l.Dirs, item{Name: d, Path: d})
		}
		return l, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("not a full path: " + path)
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	l.Path = path
	if parent := filepath.Dir(path); parent != path {
		l.Parent = parent
	}
	if _, side, err := runner.ResolveInstance(path); err == nil {
		l.Side = side
	}
	for _, e := range entries {
		full := filepath.Join(path, e.Name())
		dir := e.IsDir()
		if !dir && !e.Type().IsRegular() { // follow links
			info, err := os.Stat(full)
			dir = err == nil && info.IsDir()
		}
		if dir {
			l.Dirs = append(l.Dirs, item{Name: e.Name(), Path: full})
		} else if strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			l.Files = append(l.Files, item{Name: e.Name(), Path: full})
		}
	}
	return l, nil
}

func globIn(dir, pattern string) ([]string, error) {
	matches, err := fs.Glob(os.DirFS(dir), pattern)
	for i, m := range matches {
		matches[i] = filepath.Join(dir, filepath.FromSlash(m))
	}
	return matches, err
}

// HasDesktop reports whether a browser can be expected to open: not in an
// SSH session, and on Linux only with a graphical session.
func HasDesktop() bool {
	for _, v := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if os.Getenv(v) != "" {
			return false
		}
	}
	return runtime.GOOS == "windows" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func openBrowser(url string) error {
	cmd := exec.Command("xdg-open", url)
	if runtime.GOOS == "windows" {
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
