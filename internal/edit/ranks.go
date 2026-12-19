package edit

import (
	"regexp"
	"strings"
)

// ServerUtilities ranks.txt syntax:
//
//	// comment
//	[player]
//	power: 1
//	serverutilities.claims.max_chunks: 100
var (
	reRankHeader = regexp.MustCompile(`^\s*\[([^\]]+)\]\s*$`)
	reRankEntry  = regexp.MustCompile(`^(\s*)([^\s:#/\[][^:]*?)(\s*:\s*)(.*?)(\s*)$`)
)

// rankName returns the name in a header such as "[vip]" or "[vip < player]".
func rankName(header string) string {
	name, _, _ := strings.Cut(header, "<")
	return strings.TrimSpace(name)
}

// rankSections returns the rank names in file order.
func rankSections(lines []string) []string {
	var names []string
	for _, l := range lines {
		if m := reRankHeader.FindStringSubmatch(l); m != nil {
			names = append(names, rankName(m[1]))
		}
	}
	return names
}

// rankBounds returns the line range [start, end) of the section body.
func rankBounds(lines []string, rank string) (int, int, bool) {
	start := -1
	for i, l := range lines {
		m := reRankHeader.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if start >= 0 {
			return start, i, true
		}
		if strings.EqualFold(rankName(m[1]), rank) {
			start = i + 1
		}
	}
	if start < 0 {
		return 0, 0, false
	}
	return start, len(lines), true
}

// Ranks applies settings to the given ranks of a ServerUtilities ranks.txt.
// ranks may contain "*" for all ranks in the file. A key that a rank does not
// have yet is added at the end of that rank's section. Result keys have the
// form "rank/key".
func Ranks(content string, ranks []string, settings []Setting) (string, []Result) {
	d := splitLines(content)
	var targets []string
	for _, r := range ranks {
		if r == "*" {
			targets = append(targets, rankSections(d.lines)...)
		} else {
			targets = append(targets, r)
		}
	}
	if len(targets) == 0 {
		return content, []Result{{Key: "*", Status: NotFound, Detail: "the file contains no [rank] sections"}}
	}
	var results []Result
	for _, rank := range targets {
		for _, s := range settings {
			if s.IsList {
				results = append(results, listOnlyForge(s, rank+"/"+s.Key))
				continue
			}
			r := Result{Key: rank + "/" + s.Key, New: s.Value}
			start, end, ok := rankBounds(d.lines, rank)
			if !ok {
				r.Status = NotFound
				r.Detail = "rank [" + rank + "] does not exist"
				results = append(results, r)
				continue
			}
			found := false
			r.Status = Unchanged
			for i := start; i < end; i++ {
				m := reRankEntry.FindStringSubmatch(d.lines[i])
				if m == nil || m[2] != s.Key {
					continue
				}
				found = true
				r.Old = m[4]
				if !sameValue(m[4], s.Value) {
					d.lines[i] = m[1] + m[2] + m[3] + s.Value + m[5]
					r.Status = Changed
				}
			}
			if !found {
				d.insert(appendIndex(d.lines, start, end), s.Key+": "+s.Value)
				r.Status = Added
			}
			results = append(results, r)
		}
	}
	return d.String(), results
}
