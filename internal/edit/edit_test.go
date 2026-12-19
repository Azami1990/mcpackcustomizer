package edit

import (
	"strings"
	"testing"
)

const forgeSample = `# Configuration file

afk {
    B:enabled=true
}

ranks {
    # Enables Ranks. [default: true]
    B:enabled=false
}

tasks {
    cleanup {
        B:enabled=false
    }
}

backups {
    S:backup_timer=30m
    S:times <
        B:enabled=true
     >
}

"Pollution Settings" {
    B:"Activate Pollution"=true
    I:travelAnchorCooldown = 40
}
`

func resultByKey(t *testing.T, rs []Result, key string) Result {
	t.Helper()
	for _, r := range rs {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no result for %q in %+v", key, rs)
	return Result{}
}

func TestForgeCategoryPathAndQuotes(t *testing.T) {
	out, rs := Forge(forgeSample, []Setting{
		{Key: "ranks/enabled", Value: "true"},
		{Key: "Activate Pollution", Value: "false"},
		{Key: "travelAnchorCooldown", Value: "10"},
		{Key: "backup_timer", Value: "10m"},
		{Key: "cleanup/enabled", Value: "true"},
	})
	for _, r := range rs {
		if r.Status != Changed {
			t.Errorf("%s: status %v, want changed (%s)", r.Key, r.Status, r.Detail)
		}
	}
	for _, want := range []string{
		"ranks {\n    # Enables Ranks. [default: true]\n    B:enabled=true\n}",
		"afk {\n    B:enabled=true\n}",
		`    B:"Activate Pollution"=false`,
		"    I:travelAnchorCooldown = 10",
		"    S:backup_timer=10m",
		"    cleanup {\n        B:enabled=true\n",
		// list content must stay untouched
		"    S:times <\n        B:enabled=true\n     >",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n---\n%s", want, out)
		}
	}
	if got := resultByKey(t, rs, "ranks/enabled").Old; got != "false" {
		t.Errorf("old value %q, want false", got)
	}
}

func TestForgeAmbiguousAndMissing(t *testing.T) {
	out, rs := Forge(forgeSample, []Setting{{Key: "enabled", Value: "true"}, {Key: "doesNotExist", Value: "1"}})
	if out != forgeSample {
		t.Errorf("content changed although nothing should be written")
	}
	amb := resultByKey(t, rs, "enabled")
	if amb.Status != Ambiguous || !strings.Contains(amb.Detail, "ranks/enabled") {
		t.Errorf("enabled: got %v %q", amb.Status, amb.Detail)
	}
	if r := resultByKey(t, rs, "doesNotExist"); r.Status != NotFound {
		t.Errorf("doesNotExist: got %v", r.Status)
	}
}

func TestForgeUnchangedIsCaseInsensitive(t *testing.T) {
	out, rs := Forge("general {\n    S:collisionMode=none\n}\n", []Setting{{Key: "collisionMode", Value: "NONE"}})
	if rs[0].Status != Unchanged || Modified(rs) {
		t.Errorf("got %v, want unchanged", rs[0].Status)
	}
	if !strings.Contains(out, "collisionMode=none") {
		t.Errorf("value rewritten: %s", out)
	}
}

func TestForgeKeepsCRLF(t *testing.T) {
	in := "general {\r\n    I:a=1\r\n}\r\n"
	out, _ := Forge(in, []Setting{{Key: "a", Value: "2"}})
	if out != "general {\r\n    I:a=2\r\n}\r\n" {
		t.Errorf("got %q", out)
	}
}

func TestProperties(t *testing.T) {
	in := "#Minecraft server properties\nlevel-name=World\nlevel-type=rwg2_continents\nmotd=a=b\n"
	out, rs := Properties(in, []Setting{
		{Key: "level-type", Value: "RWG2_CONTINENTS"},
		{Key: "level-name", Value: "Main"},
		{Key: "separateAo", Value: "false"},
	})
	if r := resultByKey(t, rs, "level-type"); r.Status != Unchanged {
		t.Errorf("level-type: %v, want unchanged (case-insensitive)", r.Status)
	}
	if r := resultByKey(t, rs, "level-name"); r.Status != Changed || r.Old != "World" {
		t.Errorf("level-name: %+v", r)
	}
	if r := resultByKey(t, rs, "separateAo"); r.Status != Added {
		t.Errorf("separateAo: %v", r.Status)
	}
	want := "#Minecraft server properties\nlevel-name=Main\nlevel-type=rwg2_continents\nmotd=a=b\nseparateAo=false\n"
	if out != want {
		t.Errorf("got\n%q\nwant\n%q", out, want)
	}
}

const ranksSample = `// For more info visit https://github.com/GTNewHorizons/ServerUtilities

[player]
default_player_rank: true
serverutilities.claims.max_chunks: 100

[vip]
power: 20
serverutilities.claims.max_chunks: 500

[admin]
serverutilities.claims.max_chunks: 2000
`

func TestRanksAllRanks(t *testing.T) {
	out, rs := Ranks(ranksSample, []string{"*"}, []Setting{
		{Key: "serverutilities.claims.max_chunks", Value: "2000"},
		{Key: "serverutilities.chunkloader.max_chunks", Value: "2000"},
	})
	if r := resultByKey(t, rs, "player/serverutilities.claims.max_chunks"); r.Status != Changed || r.Old != "100" {
		t.Errorf("player claims: %+v", r)
	}
	if r := resultByKey(t, rs, "admin/serverutilities.claims.max_chunks"); r.Status != Unchanged {
		t.Errorf("admin claims: %+v", r)
	}
	if r := resultByKey(t, rs, "vip/serverutilities.chunkloader.max_chunks"); r.Status != Added {
		t.Errorf("vip chunkloader: %+v", r)
	}
	want := `// For more info visit https://github.com/GTNewHorizons/ServerUtilities

[player]
default_player_rank: true
serverutilities.claims.max_chunks: 2000
serverutilities.chunkloader.max_chunks: 2000

[vip]
power: 20
serverutilities.claims.max_chunks: 2000
serverutilities.chunkloader.max_chunks: 2000

[admin]
serverutilities.claims.max_chunks: 2000
serverutilities.chunkloader.max_chunks: 2000
`
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

func TestRanksUnknownRank(t *testing.T) {
	out, rs := Ranks(ranksSample, []string{"moderator"}, []Setting{{Key: "power", Value: "50"}})
	if out != ranksSample || rs[0].Status != NotFound {
		t.Errorf("got %v, content changed: %v", rs[0].Status, out != ranksSample)
	}
}

func TestMixedLineEndingsKept(t *testing.T) {
	in := "a=1\r\nb=2\nc=3\r\n"
	out, _ := Properties(in, []Setting{{Key: "b", Value: "5"}})
	if out != "a=1\r\nb=5\nc=3\r\n" {
		t.Errorf("got %q", out)
	}
	out, _ = Properties("a=1\r\nb=2", []Setting{{Key: "c", Value: "3"}})
	if out != "a=1\r\nb=2\r\nc=3" {
		t.Errorf("append without trailing newline: %q", out)
	}
}

func TestPropertiesContinuation(t *testing.T) {
	bs := `\`
	in := "screen=A B " + bs + "\n  C D\nprofile.X=1 " + bs + "\n"
	out, rs := Properties(in, []Setting{{Key: "C", Value: "9"}, {Key: "screen", Value: "x"}})
	if r := resultByKey(t, rs, "C"); r.Status != Added {
		t.Errorf("continuation line parsed as key: %v", r.Status)
	}
	if r := resultByKey(t, rs, "screen"); r.Status != Ambiguous {
		t.Errorf("multi-line value changed: %v", r.Status)
	}
	if !strings.Contains(out, "profile.X=1 "+bs+"\n\nC=9") {
		t.Errorf("appended key joined a continued value: %q", out)
	}
}

func TestRanksEmptyAndParent(t *testing.T) {
	_, rs := Ranks("// nothing\n", []string{"*"}, []Setting{{Key: "power", Value: "1"}})
	if len(rs) != 1 || rs[0].Status != NotFound {
		t.Errorf("empty file: %+v", rs)
	}
	out, rs := Ranks("[vip < player]\npower: 20\n", []string{"vip"}, []Setting{{Key: "power", Value: "30"}})
	if rs[0].Status != Changed || out != "[vip < player]\npower: 30\n" {
		t.Errorf("parent header: %+v %q", rs, out)
	}
}

func TestPropertyValue(t *testing.T) {
	if v, ok := PropertyValue("#x\nlevel-name = My World\n", "level-name"); !ok || v != "My World" {
		t.Errorf("got %q %v", v, ok)
	}
}

func TestPropertiesDuplicateWithMultiLine(t *testing.T) {
	bs := `\`
	in := "a=1\na=2 " + bs + "\n  3\nb=1\n"
	out, rs := Properties(in, []Setting{{Key: "a", Value: "9"}, {Key: "b", Value: "5"}})
	if r := resultByKey(t, rs, "a"); r.Status != Ambiguous {
		t.Errorf("a: %v", r.Status)
	}
	if out != "a=1\na=2 "+bs+"\n  3\nb=5\n" {
		t.Errorf("a touched although reported unchanged: %q", out)
	}
}

func TestForgeList(t *testing.T) {
	in := "backups {\r\n    S:retention_policy <\r\n     >\r\n    S:backup_timer=30m\r\n    S:excluded <\r\n        a\r\n        b\r\n     >\r\n}\r\n"
	out, rs := Forge(in, []Setting{
		{Key: "retention_policy", IsList: true, List: []string{"6h:all", "2d:1h"}},
		{Key: "backups/excluded", IsList: true, List: []string{"a", "b"}},
		{Key: "backup_timer", Value: "10m"},
	})
	want := "backups {\r\n    S:retention_policy <\r\n        6h:all\r\n        2d:1h\r\n     >\r\n    S:backup_timer=10m\r\n    S:excluded <\r\n        a\r\n        b\r\n     >\r\n}\r\n"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
	if r := resultByKey(t, rs, "retention_policy"); r.Status != Changed || r.Old != "[]" || r.New != "[6h:all, 2d:1h]" {
		t.Errorf("retention_policy: %+v", r)
	}
	if r := resultByKey(t, rs, "backups/excluded"); r.Status != Unchanged {
		t.Errorf("excluded: %+v", r)
	}

	// Emptying a list keeps the list itself.
	out, _ = Forge("x {\n    S:l <\n        a\n        b\n     >\n    I:n=1\n}\n", []Setting{{Key: "l", IsList: true, List: []string{}}, {Key: "n", Value: "2"}})
	if out != "x {\n    S:l <\n     >\n    I:n=2\n}\n" {
		t.Errorf("empty list: %q", out)
	}
}

func TestForgeListTypeMismatch(t *testing.T) {
	in := "x {\n    S:l <\n        a\n     >\n    I:n=1\n}\n"
	out, rs := Forge(in, []Setting{{Key: "l", Value: "b"}, {Key: "n", IsList: true, List: []string{"2"}}})
	if out != in {
		t.Errorf("file changed: %q", out)
	}
	for _, k := range []string{"l", "n"} {
		if r := resultByKey(t, rs, k); r.Status != Ambiguous {
			t.Errorf("%s: %+v", k, r)
		}
	}
	// Two keys for the same list: the second one is refused.
	out, rs = Forge(in, []Setting{{Key: "l", IsList: true, List: []string{"b"}}, {Key: "x/l", IsList: true, List: []string{"c"}}})
	if out != "x {\n    S:l <\n        b\n     >\n    I:n=1\n}\n" || resultByKey(t, rs, "x/l").Status != Ambiguous {
		t.Errorf("double edit: %q %+v", out, rs)
	}
	// An unterminated list is not touched.
	broken := "x {\n    S:l <\n        a\n"
	out, rs = Forge(broken, []Setting{{Key: "l", IsList: true, List: []string{"b"}}})
	if out != broken || rs[0].Status != NotFound {
		t.Errorf("unterminated: %q %+v", out, rs)
	}
}

func TestForgeListLineEndingFromOpenLine(t *testing.T) {
	// CRLF file whose closing ">" is the last line without a newline.
	out, _ := Forge("x {\r\n    S:l <\r\n     >", []Setting{{Key: "l", IsList: true, List: []string{"a"}}})
	if out != "x {\r\n    S:l <\r\n        a\r\n     >" {
		t.Errorf("got %q", out)
	}
}

func TestListOnlyInForge(t *testing.T) {
	s := []Setting{{Key: "a", IsList: true, List: []string{"x"}}}
	if out, rs := Properties("a=1\n", s); out != "a=1\n" || rs[0].Status != Ambiguous {
		t.Errorf("properties: %q %+v", out, rs)
	}
	if out, rs := Ranks("[player]\na: 1\n", []string{"player"}, s); out != "[player]\na: 1\n" || rs[0].Status != Ambiguous {
		t.Errorf("ranks: %q %+v", out, rs)
	}
}
