// Package modfiles finds installed mod files by name pattern, compares the
// versions embedded in their file names, downloads new files and writes
// files safely.
package modfiles

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Matches reports whether name fits pattern, ignoring case. The pattern
// contains exactly one '*' (any text); every other character is literal, so
// names like "[1.7.10]journeymap-*.jar" work. Mods name their files
// inconsistently (e.g. "flashbacknh-0.4.0.jar"), hence the case folding.
func Matches(pattern, name string) bool {
	prefix, suffix, ok := strings.Cut(asciiLower(pattern), "*")
	if !ok || strings.Contains(suffix, "*") {
		return asciiLower(pattern) == asciiLower(name)
	}
	n := asciiLower(name)
	return len(n) >= len(prefix)+len(suffix) && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix)
}

// asciiLower lowercases only A-Z, so byte offsets stay the same and
// Version can slice the original name safely.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// Version returns the part of name that stands where the single '*' is in
// pattern, e.g. Version("rwg2-*.jar", "rwg2-2.0.9.jar") == "2.0.9".
func Version(pattern, name string) (string, bool) {
	prefix, suffix, ok := strings.Cut(pattern, "*")
	if !ok || strings.Contains(suffix, "*") || !Matches(pattern, name) {
		return "", false
	}
	return name[len(prefix) : len(name)-len(suffix)], true
}

var reNumeric = regexp.MustCompile(`^(\D*)(\d+(?:\.\d+)*)`)

// Compare compares two versions taken from file names by their first dotted
// number ("r5.9.3" -> 5.9.3, "upstream-preview8-x" -> 8). ok is false when
// the versions differ but cannot be ordered: different text before the
// number ("2.3.6" vs "upstream-preview8"), equal numbers with different
// suffixes, or no number at all.
func Compare(a, b string) (cmp int, ok bool) {
	if strings.EqualFold(a, b) {
		return 0, true
	}
	ma, mb := reNumeric.FindStringSubmatch(a), reNumeric.FindStringSubmatch(b)
	if ma == nil || mb == nil || !strings.EqualFold(ma[1], mb[1]) {
		return 0, false
	}
	pa, pb := strings.Split(ma[2], "."), strings.Split(mb[2], ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, false
}

// Find lists the enabled files in dir that match pattern, sorted by name. A
// missing dir yields no files and no error.
func Find(dir, pattern string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		// Disabled files never count as installed, even for a pattern
		// ending in '*' ("foo-*" matches "foo-1.jar.disabled").
		if !e.IsDir() && !IsDisabledName(e.Name()) && Matches(pattern, e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// DisabledSuffix is what launchers such as Prism and MultiMC append to a mod
// file to disable it. Forge only loads .jar and .zip files, so it skips
// "x.jar.disabled".
const DisabledSuffix = ".disabled"

// IsDisabledName reports whether name ends in DisabledSuffix (any case).
func IsDisabledName(name string) bool {
	return len(name) > len(DisabledSuffix) && asciiLower(name[len(name)-len(DisabledSuffix):]) == DisabledSuffix
}

// EnabledName returns name without DisabledSuffix.
func EnabledName(name string) string {
	if IsDisabledName(name) {
		return name[:len(name)-len(DisabledSuffix)]
	}
	return name
}

// FindDisabled lists the disabled files in dir whose enabled name matches
// pattern, e.g. "lootgamesolver-3.1.1.jar.disabled" for
// "lootgamesolver-*.jar". The names are returned as they are on disk.
func FindDisabled(dir, pattern string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && IsDisabledName(e.Name()) && Matches(pattern, EnabledName(e.Name())) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// FileNameFromURL returns the last path element of a download URL.
func FileNameFromURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	name := path.Base(u.Path) // u.Path is already decoded
	if name == "" || name == "." || name == "/" || name == ".." || strings.ContainsAny(name, `/\:`) {
		return "", fmt.Errorf("no usable file name in URL %s", raw)
	}
	return name, nil
}

// Download fetches raw into dir/name. The file is written under a temporary
// name first, so an interrupted download never leaves a broken jar behind.
func Download(ctx context.Context, raw, dir, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mcpackcustomizer")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", raw, resp.Status)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Leftovers of earlier interrupted downloads.
	if old, _ := filepath.Glob(filepath.Join(dir, escapeGlob(name)+".*.part")); len(old) > 0 {
		for _, o := range old {
			os.Remove(o)
		}
	}
	if err := writeAtomic(filepath.Join(dir, name), func(w io.Writer) error {
		_, err := io.Copy(w, resp.Body)
		return err
	}); err != nil {
		return fmt.Errorf("download %s: %w", raw, err)
	}
	return nil
}

// CopyFile copies src to dst atomically: dst either keeps its old content or
// gets the complete new content. Copying a file onto itself is an error.
func CopyFile(src, dst string) error {
	if si, err := os.Stat(src); err != nil {
		return err
	} else if di, err := os.Stat(dst); err == nil && os.SameFile(si, di) {
		return fmt.Errorf("refusing to copy %s onto itself", src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeAtomic(dst, func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
}

// WriteFile writes data to path atomically.
func WriteFile(path string, data []byte) error {
	return writeAtomic(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// writeAtomic writes to a temporary file next to dst, syncs it and renames
// it over dst.
func writeAtomic(dst string, fill func(io.Writer) error) error {
	// Write through symlinks (e.g. configs shared between instances).
	if real, err := filepath.EvalSymlinks(dst); err == nil {
		dst = real
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// CreateTemp makes 0600 files; keep the target's permissions instead, so
	// a server running as another user can still read edited files.
	mode := os.FileMode(0o644)
	info, statErr := os.Stat(dst)
	if statErr == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(dst)+".*.part")
	if err != nil {
		return err
	}
	err = fill(tmp)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil && statErr == nil {
		keepOwner(tmp, info) // best effort, Unix only
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func escapeGlob(s string) string {
	r := strings.NewReplacer(`[`, `[[]`, `*`, `[*]`, `?`, `[?]`)
	if filepath.Separator == '/' {
		r = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `*`, `\*`, `?`, `\?`)
	}
	return r.Replace(s)
}

// SameContent reports whether two files have identical bytes.
func SameContent(a, b string) (bool, error) {
	da, err := os.ReadFile(a)
	if err != nil {
		return false, err
	}
	db, err := os.ReadFile(b)
	if err != nil {
		return false, err
	}
	return string(da) == string(db), nil
}
