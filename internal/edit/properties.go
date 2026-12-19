package edit

import (
	"regexp"
	"strings"
)

// key=value (or key: value) lines as used by server.properties, shader
// option files and shaders.properties.
var reProp = regexp.MustCompile(`^(\s*)([^#!\s=:][^=:]*?)(\s*[=:]\s*)(.*?)(\s*)$`)

// continues reports whether a properties line continues on the next line
// (an odd number of trailing backslashes).
func continues(line string) bool {
	line = strings.TrimRight(line, "\r")
	n := len(line) - len(strings.TrimRight(line, `\`))
	return n%2 == 1
}

// forEachProperty calls fn for every key=value line, skipping comments and
// continuation lines of multi-line values. m holds the reProp submatches.
func forEachProperty(lines []string, fn func(i int, m []string)) {
	inValue := false
	for i, line := range lines {
		wasContinued := inValue
		inValue = continues(line)
		if wasContinued {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			inValue = false
			continue
		}
		if m := reProp.FindStringSubmatch(line); m != nil {
			fn(i, m)
		}
	}
}

// Properties applies settings to a key=value file. Every occurrence of a key
// is updated. A key that does not exist is appended at the end of the file.
func Properties(content string, settings []Setting) (string, []Result) {
	d := splitLines(content)
	results := make([]Result, 0, len(settings))
	for _, s := range settings {
		if s.IsList {
			results = append(results, listOnlyForge(s, s.Key))
			continue
		}
		r := Result{Key: s.Key, New: s.Value, Status: Unchanged}
		// Find all occurrences first, so a key is either changed everywhere
		// or nowhere.
		type hit struct {
			i int
			m []string
		}
		var hits []hit
		multiLine := false
		forEachProperty(d.lines, func(i int, m []string) {
			if m[2] == s.Key {
				hits = append(hits, hit{i, m})
				multiLine = multiLine || continues(d.lines[i])
			}
		})
		switch {
		case multiLine:
			r.Status = Ambiguous
			r.Detail = "value spans several lines, not changed"
		case len(hits) > 0:
			for _, h := range hits {
				r.Old = h.m[4]
				if !sameValue(h.m[4], s.Value) {
					d.lines[h.i] = h.m[1] + h.m[2] + h.m[3] + s.Value + h.m[5]
					r.Status = Changed
				}
			}
		default:
			at := appendIndex(d.lines, 0, len(d.lines))
			if at > 0 && continues(d.lines[at-1]) {
				d.insert(at, "")
				at++
			}
			d.insert(at, s.Key+"="+s.Value)
			r.Status = Added
		}
		results = append(results, r)
	}
	return d.String(), results
}
