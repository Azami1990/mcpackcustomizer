// Package edit changes single settings in config files while keeping
// everything else (comments, order, indentation, line endings) untouched.
package edit

import "strings"

// Status describes what happened to one setting.
type Status int

const (
	Unchanged Status = iota // already had the wanted value
	Changed                 // value was replaced
	Added                   // key did not exist and was appended
	NotFound                // key (or section) does not exist
	Ambiguous               // key exists more than once, nothing written
)

func (s Status) String() string {
	switch s {
	case Unchanged:
		return "unchanged"
	case Changed:
		return "changed"
	case Added:
		return "added"
	case NotFound:
		return "not found"
	case Ambiguous:
		return "ambiguous"
	}
	return "unknown"
}

// Setting is one key and the value it should get. A list setting (IsList)
// replaces the entries of a Forge list ("S:name <" ... ">") with List.
type Setting struct {
	Key    string
	Value  string
	List   []string
	IsList bool
}

// Display returns the value as shown in messages.
func (s Setting) Display() string {
	if s.IsList {
		return FormatList(s.List)
	}
	return s.Value
}

// FormatList shows list entries in messages, e.g. "[6h:all, 2d:1h]".
func FormatList(items []string) string {
	return "[" + strings.Join(items, ", ") + "]"
}

// listOnlyForge is the result for a list setting in a file format that has
// no lists.
func listOnlyForge(s Setting, key string) Result {
	return Result{Key: key, New: s.Display(), Status: Ambiguous, Detail: "list values only work in Forge .cfg files"}
}

// Result reports what happened to one setting.
type Result struct {
	Key    string
	Old    string
	New    string
	Status Status
	Detail string
}

// Modified reports whether any result changed the file.
func Modified(results []Result) bool {
	for _, r := range results {
		if r.Status == Changed || r.Status == Added {
			return true
		}
	}
	return false
}

// sameValue compares config values. Case is ignored because Minecraft and
// most mods parse booleans, enums and level types case-insensitively.
func sameValue(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// doc is a file split at "\n". Each line keeps its own "\r", so files with
// CRLF or mixed line endings are written back exactly as they were. The
// patterns used on lines end in `\s*$`, which takes the "\r" as trailing
// whitespace and puts it back unchanged.
type doc struct {
	lines []string
	crlf  bool // use CRLF for inserted lines
}

func splitLines(content string) doc {
	return doc{
		lines: strings.Split(content, "\n"),
		crlf:  strings.Count(content, "\r\n")*2 > strings.Count(content, "\n"),
	}
}

func (d doc) String() string { return strings.Join(d.lines, "\n") }

// insert adds a new line before index i.
func (d *doc) insert(i int, line string) {
	if i == len(d.lines) && i > 0 {
		// The file has no trailing newline: the new line becomes the last
		// line, so the previous line now needs its line ending.
		if d.crlf {
			d.lines[i-1] += "\r"
		}
	} else if d.crlf {
		line += "\r"
	}
	d.lines = append(d.lines, "")
	copy(d.lines[i+1:], d.lines[i:])
	d.lines[i] = line
}

// PropertyValue returns the value of key in a key=value file such as
// server.properties.
func PropertyValue(content, key string) (string, bool) {
	value, found := "", false
	forEachProperty(splitLines(content).lines, func(_ int, m []string) {
		if m[2] == key {
			value, found = m[4], true
		}
	})
	return value, found
}

// appendIndex returns where a new line should go so that it lands after the
// last non-empty line in lines[start:end].
func appendIndex(lines []string, start, end int) int {
	i := end
	for i > start && strings.TrimSpace(lines[i-1]) == "" {
		i--
	}
	return i
}
