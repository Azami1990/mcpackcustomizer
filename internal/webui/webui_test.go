package webui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

type client struct {
	t   *testing.T
	s   *Server
	url string
}

func newClient(t *testing.T) *client {
	t.Helper()
	s, err := newServer(Config{Version: "test", Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)
	return &client{t, s, srv.URL}
}

func (c *client) do(method, path, token, host string, body any) (int, string) {
	c.t.Helper()
	data, _ := json.Marshal(body)
	req, err := http.NewRequest(method, c.url+path, bytes.NewReader(data))
	if err != nil {
		c.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("X-Token", token)
	}
	if host != "" {
		req.Host = host
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

func (c *client) post(path string, body any) (int, string) {
	c.t.Helper()
	return c.do("POST", path, c.s.token, "", body)
}

// page follows the event stream like the browser does.
type page struct {
	t      *testing.T
	events chan event
	log    string
	last   event
}

func (c *client) open() *page {
	c.t.Helper()
	res, err := http.Get(c.url + "/api/events?token=" + c.s.token)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { res.Body.Close() })
	p := &page{t: c.t, events: make(chan event)}
	go func() {
		defer close(p.events)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var e event
				json.Unmarshal([]byte(data), &e)
				p.events <- e
			}
		}
	}()
	return p
}

func (p *page) until(status string) event {
	p.t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case e, ok := <-p.events:
			if !ok {
				p.t.Fatalf("stream ended before %q\n%s", status, p.log)
			}
			if e.Run != p.last.Run || e.From == 0 {
				p.log = ""
			}
			if e.From != len(p.log) {
				p.t.Fatalf("event starts at %d, have %d", e.From, len(p.log))
			}
			p.log += e.Text
			p.last = e
			if e.Status == status {
				return e
			}
		case <-timeout:
			p.t.Fatalf("no %q\n%s", status, p.log)
		}
	}
}

func TestAccess(t *testing.T) {
	c := newClient(t)
	if code, body := c.do("GET", "/", "", "", nil); code != 200 || !strings.Contains(body, "MC Pack Customizer") {
		t.Errorf("index: %d", code)
	}
	for _, path := range []string{"/api/start", "/api/list", "/api/events"} {
		for _, token := range []string{"", "wrong"} {
			if code, _ := c.do("GET", path, token, "", nil); code != 403 {
				t.Errorf("%s with token %q: %d", path, token, code)
			}
		}
	}
	if code, _ := c.do("GET", "/api/start?token="+c.s.token, "", "", nil); code != 403 {
		t.Errorf("token in the address accepted outside the event stream: %d", code)
	}
	for _, path := range []string{"/api/inspect", "/api/run", "/api/answer", "/api/quit"} {
		// The token in the address is only for reading the event stream.
		if code, _ := c.do("POST", path+"?token="+c.s.token, "", "", nil); code != 403 {
			t.Errorf("%s without token header: %d", path, code)
		}
		if code, _ := c.do("GET", path, c.s.token, "", nil); code != 405 {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	if code, _ := c.do("GET", "/api/start", c.s.token, "evil.example:80", nil); code != 403 {
		t.Errorf("foreign host: %d", code)
	}
	if code, _ := c.do("GET", "/api/start", c.s.token, "localhost:1234", nil); code != 200 {
		t.Errorf("localhost: %d", code)
	}
}

func setup(t *testing.T) (server string, req request) {
	t.Helper()
	root := t.TempDir()
	server = filepath.Join(root, "srv")
	write(t, filepath.Join(server, "server.properties"), "a=1\n")
	write(t, filepath.Join(server, "extra", "f.txt"), "mine")
	write(t, filepath.Join(root, "p", "f.txt"), "new <b>ü</b>")
	write(t, filepath.Join(root, "p", "profile.json"), `{
  "name": "P",
  "files": [ { "source": "f.txt", "target": "extra" } ],
  "configs": [
    { "file": "server.properties", "optional": true, "settings": { "a": 2 } },
    { "file": "config/later.cfg", "settings": { "x": 1 } }
  ]
}`)
	return server, request{Profile: filepath.Join(root, "p", "profile.json"), Path: server, Mode: "update"}
}

func TestRun(t *testing.T) {
	c := newClient(t)
	server, req := setup(t)
	p := c.open()
	p.until("idle")

	code, body := c.post("/api/inspect", req)
	if code != 200 || !strings.Contains(body, `"id":"config:server.properties"`) || !strings.Contains(body, `"side":"server"`) {
		t.Fatalf("inspect: %d %s", code, body)
	}

	req.Choices = map[string]bool{"config:server.properties": true}
	if code, body := c.post("/api/run", req); code != 200 {
		t.Fatalf("run: %d %s", code, body)
	}
	q := p.until("waiting").Prompt
	if q == nil || q.Kind != "confirm" || q.Default != "no" || !strings.Contains(q.Text, "f.txt already exists") {
		t.Fatalf("prompt %+v", q)
	}
	if code, _ := c.post("/api/run", req); code != 409 {
		t.Errorf("second run at the same time: %d", code)
	}
	if code, _ := c.post("/api/answer", map[string]any{"id": q.ID, "value": "maybe"}); code != 409 {
		t.Errorf("bad answer: %d", code)
	}
	if code, _ := c.post("/api/answer", map[string]any{"id": q.ID + 1, "value": "yes"}); code != 409 {
		t.Errorf("answer to another question: %d", code)
	}
	// A page opened later sees the same question and the whole log.
	if e := c.open().until("waiting"); e.From != 0 || e.Text != p.log || e.Prompt.ID != q.ID {
		t.Errorf("second page: %+v", e)
	}
	if code, body := c.post("/api/answer", map[string]any{"id": q.ID, "value": "yes"}); code != 200 {
		t.Fatalf("answer: %d %s", code, body)
	}
	q = p.until("waiting").Prompt
	if q == nil || q.Kind != "wait" {
		t.Fatalf("prompt %+v", q)
	}
	c.post("/api/answer", map[string]any{"id": q.ID})
	p.until("done")
	if data, _ := os.ReadFile(filepath.Join(server, "extra", "f.txt")); string(data) != "new <b>ü</b>" {
		t.Errorf("f.txt = %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(server, "server.properties")); string(data) != "a=2\n" {
		t.Errorf("server.properties = %q", data)
	}
	if !strings.Contains(p.log, "2 changed") {
		t.Errorf("log:\n%s", p.log)
	}
}

func TestDryRunCancelAndError(t *testing.T) {
	c := newClient(t)
	server, req := setup(t)
	p := c.open()
	req.DryRun = true
	c.post("/api/run", req)
	for {
		e := p.until("waiting")
		if !e.DryRun {
			t.Error("not marked as dry run")
		}
		if strings.Contains(e.Prompt.Text, "server.properties") {
			c.post("/api/answer", map[string]any{"id": e.Prompt.ID, "value": "yes"})
			continue
		}
		c.post("/api/answer", map[string]any{"id": e.Prompt.ID, "cancel": true})
		break
	}
	p.until("cancelled")
	if data, _ := os.ReadFile(filepath.Join(server, "server.properties")); string(data) != "a=1\n" {
		t.Errorf("dry run wrote %q", data)
	}

	// The next run starts with an empty log.
	req.Path = filepath.Join(server, "extra")
	c.post("/api/run", req)
	p.until("failed")
	if !strings.Contains(p.log, "Error:") || strings.Contains(p.log, "Cancelled") {
		t.Errorf("log:\n%s", p.log)
	}
	for _, bad := range []request{{}, {Path: "x", Profile: "y"}, {Path: "x", Profile: "y", Mode: "new", Side: "z"}} {
		if code, _ := c.post("/api/run", bad); code != 400 {
			t.Errorf("%+v: %d", bad, code)
		}
	}
}

func TestQuitAndAbandoned(t *testing.T) {
	c := newClient(t)
	now := time.Now()
	later := now.Add(closedPageTimeout + time.Second)
	if c.s.abandoned(now.Add(24 * time.Hour)) {
		t.Error("-no-browser ended before a page was opened")
	}
	c.s.cfg.OpenBrowser = true
	if c.s.abandoned(later) || !c.s.abandoned(now.Add(noPageTimeout+time.Second)) {
		t.Error("wrong limit when no page shows up")
	}
	c.s.quitting = false
	c.s.lastPage, c.s.pages = now, 1
	if c.s.abandoned(later) {
		t.Error("ended with a page open")
	}
	c.s.pages = 0
	if c.s.abandoned(now.Add(time.Second)) {
		t.Error("ended right after closing")
	}
	c.s.status = statusRunning
	if code, _ := c.post("/api/quit", nil); code != 409 || c.s.abandoned(later) {
		t.Errorf("ended during a run (%d)", code)
	}
	c.s.status = statusWaiting
	if c.s.abandoned(later) {
		t.Error("ended while a question is open")
	}
	if !c.s.abandoned(now.Add(openQuestionTimeout + time.Second)) {
		t.Error("never ends")
	}
	c.s.quitting, c.s.status = false, statusDone
	for range 2 {
		if code, _ := c.post("/api/quit", struct{}{}); code != 200 {
			t.Errorf("quit: %d", code)
		}
	}
	select {
	case <-c.s.quit:
	default:
		t.Error("quit not signalled")
	}
}

func TestFindProfiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "with [brackets]")
	write(t, filepath.Join(root, "profiles", "good", "profile.json"), `{ "name": "Good" }`)
	write(t, filepath.Join(root, "profiles", "broken", "profile.json"), "{\n  \"name\": \"x\",\n}")
	write(t, filepath.Join(root, "other.json"), `{ "something": 1 }`)
	write(t, filepath.Join(root, "answers.json"), `{}`)
	got := profilesIn("", []string{root, root})
	if len(got) != 2 || got[0].Name != "broken" || !strings.Contains(got[0].Error, "line 3") || got[1].Name != "Good" || got[1].Error != "" {
		t.Errorf("%+v", got)
	}
	good := got[1].Path
	if got := profilesIn(good, []string{root}); len(got) != 2 || got[0].Path != good {
		t.Errorf("extra not first: %+v", got)
	}
}

func TestFindInstances(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("XDG_DATA_HOME", root)
	t.Setenv("HOME", root)
	prism := filepath.Join(root, "PrismLauncher")
	write(t, filepath.Join(prism, "instances", "b", "instance.cfg"), "[General]\nname=Zeta\n")
	write(t, filepath.Join(prism, "instances", "a", "instance.cfg"), "[General]\n")
	write(t, filepath.Join(prism, "instances", "nothing", "x"), "")
	got := findInstances()
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "Zeta" {
		t.Errorf("%+v", got)
	}
	moved := filepath.Join(root, "moved")
	write(t, filepath.Join(moved, "c", "instance.cfg"), "name=C\n")
	write(t, filepath.Join(prism, "prismlauncher.cfg"), "InstanceDir="+filepath.ToSlash(moved)+"\n")
	if got := findInstances(); len(got) != 1 || got[0].Path != filepath.Join(moved, "c") {
		t.Errorf("moved instances: %+v", got)
	}
}

func TestListDir(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "srv", "server.properties"), "")
	write(t, filepath.Join(root, "p.json"), "{}")
	write(t, filepath.Join(root, "p.txt"), "")
	l, err := listDir(root)
	if err != nil || len(l.Dirs) != 1 || len(l.Files) != 1 || l.Side != "" || l.Parent != filepath.Dir(root) {
		t.Errorf("%+v %v", l, err)
	}
	if l, err := listDir(filepath.Join(root, "srv")); err != nil || l.Side != "server" {
		t.Errorf("%+v %v", l, err)
	}
	if l, err := listDir(""); err != nil || len(l.Dirs) < 2 {
		t.Errorf("roots: %+v %v", l, err)
	}
	if _, err := listDir("relative"); err == nil {
		t.Error("relative path accepted")
	}
	c := newClient(t)
	if code, body := c.do("GET", "/api/list?path="+url.QueryEscape(root), c.s.token, "", nil); code != 200 || !strings.Contains(body, "srv") {
		t.Errorf("%d %s", code, body)
	}
}

// Ending the program with a question open cancels the run, takes no more
// answers and waits until the run is over.
func TestFinishCancelsOpenQuestion(t *testing.T) {
	c := newClient(t)
	server, req := setup(t)
	req.Choices = map[string]bool{"config:server.properties": true}
	p := c.open()
	c.post("/api/run", req)
	q := p.until("waiting").Prompt
	if code, _ := c.post("/api/quit", struct{}{}); code != 200 {
		t.Fatalf("quit: %d", code)
	}
	if code, _ := c.post("/api/answer", map[string]any{"id": q.ID, "value": "yes"}); code != 409 {
		t.Errorf("answer after quit: %d", code)
	}
	c.s.finish()
	if c.s.status != statusCancelled || !strings.Contains(string(c.s.log), "== Summary ==") {
		t.Errorf("status %s, log:\n%s", c.s.status, c.s.log)
	}
	if data, _ := os.ReadFile(filepath.Join(server, "extra", "f.txt")); string(data) != "mine" {
		t.Errorf("f.txt = %q", data)
	}
	if code, _ := c.post("/api/run", req); code != 409 {
		t.Errorf("run after quit: %d", code)
	}
	c.s.finish() // without a run: returns at once
}
