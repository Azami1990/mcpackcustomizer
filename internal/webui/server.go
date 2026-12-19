// Package webui shows the customizer as a page in the local web browser. It
// is an alternative to the console: the page collects the options and the
// runner package does the work.
package webui

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"mcpackcustomizer/internal/profile"
	"mcpackcustomizer/internal/runner"
)

//go:embed index.html
var indexHTML []byte

const (
	// The program ends this long after the last browser page was closed. Long
	// enough to survive a reload or a restarted browser.
	closedPageTimeout = 2 * time.Minute
	// The same while a question is open: starting a big pack for the first
	// time takes a while, and the browser may be closed to free memory.
	openQuestionTimeout = 2 * time.Hour
	// The program ends if its browser page never showed up.
	noPageTimeout = 15 * time.Minute
)

// Config sets up the page.
type Config struct {
	Version     string
	Defaults    runner.Options // preselected path, profile, mode and side
	OpenBrowser bool
	Out         io.Writer // console messages
}

// Server holds the state of the page. There is one run at a time, and every
// open page shows the same one.
type Server struct {
	cfg   Config
	token string

	mu       sync.Mutex
	news     chan struct{} // closed and replaced whenever something below changes
	runID    int
	status   string
	dryRun   bool
	log      []byte
	prompt   *prompt
	promptID int
	pages    int       // open event streams
	lastPage time.Time // when the last one closed
	started  time.Time
	quitting bool
	quit     chan struct{}
}

// Serve starts the page and returns when the user quits it.
func Serve(cfg Config) error {
	// Only reachable from this computer.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	s, err := newServer(cfg)
	if err != nil {
		return err
	}
	// The token is in the fragment, which browsers do not send to servers.
	url := fmt.Sprintf("http://%s/#%s", ln.Addr(), s.token)
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	defer srv.Close()

	fmt.Fprintf(cfg.Out, "MC Pack Customizer %s\n\nThe page is open at:\n  %s\n\nKeep this window open while you use it. Use -cli for the console version.\n", cfg.Version, url)
	if cfg.OpenBrowser {
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(cfg.Out, "Could not start a browser (%v). Open the address above yourself.\n", err)
		}
	}

	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-failed:
			return err
		case <-s.quit:
			s.finish()
			time.Sleep(200 * time.Millisecond) // let the page get its reply
			return nil
		case now := <-tick.C:
			if s.abandoned(now) {
				s.finish()
				fmt.Fprintf(cfg.Out, "\nNo page is open any more, stopping.\n%s", s.log)
				return nil
			}
		}
	}
}

func newServer(cfg Config) (*Server, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg, token: hex.EncodeToString(b), status: statusIdle, started: time.Now(),
		news: make(chan struct{}), quit: make(chan struct{}),
	}, nil
}

// abandoned reports whether the page was closed some time ago, or never came
// up. A run that is working is always finished first.
func (s *Server) abandoned(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	since, limit := s.lastPage, closedPageTimeout
	switch {
	case s.pages > 0 || s.status == statusRunning:
		return false
	case s.lastPage.IsZero():
		if !s.cfg.OpenBrowser { // the user opens the address when they want
			return false
		}
		since, limit = s.started, noPageTimeout
	case s.status == statusWaiting:
		limit = openQuestionTimeout
	}
	if now.Sub(since) < limit {
		return false
	}
	s.quitting = true
	return true
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	api := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("X-Token")
			if token == "" && pattern == "GET /api/events" {
				token = r.URL.Query().Get("token") // EventSource cannot send headers
			}
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
				fail(w, http.StatusForbidden, "this page belongs to an earlier start of the program, use the address it shows now")
				return
			}
			h(w, r)
		})
	}
	api("GET /api/start", s.handleStart)
	api("GET /api/list", s.handleList)
	api("GET /api/events", s.handleEvents)
	api("POST /api/inspect", s.handleInspect)
	api("POST /api/run", s.handleRun)
	api("POST /api/answer", s.handleAnswer)
	api("POST /api/quit", s.handleQuit)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A website could point its own host name at 127.0.0.1; its requests
		// still carry that name.
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	d := s.cfg.Defaults
	if d.InstancePath != "" { // the folder browser needs full paths
		if abs, err := filepath.Abs(d.InstancePath); err == nil {
			d.InstancePath = abs
		}
	}
	reply(w, map[string]any{
		"version":   s.cfg.Version,
		"instances": findInstances(),
		"profiles":  findProfiles(d.ProfilePath),
		"path":      d.InstancePath,
		"profile":   d.ProfilePath,
		"mode":      d.Mode,
		"side":      d.Side,
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	l, err := listDir(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	reply(w, l)
}

// request holds the options chosen on the page.
type request struct {
	Profile string            `json:"profile"`
	Path    string            `json:"path"`
	Mode    string            `json:"mode"`
	Side    string            `json:"side"`
	DryRun  bool              `json:"dryRun"`
	Choices map[string]bool   `json:"choices"`
	Values  map[string]string `json:"values"`
}

func (q request) options() (runner.Options, error) {
	if q.Path == "" || q.Profile == "" {
		return runner.Options{}, fmt.Errorf("choose a folder and a profile first")
	}
	if q.Mode != runner.ModeNew && q.Mode != runner.ModeUpdate {
		return runner.Options{}, fmt.Errorf("unknown mode %q", q.Mode)
	}
	if q.Side != "" && q.Side != profile.SideClient && q.Side != profile.SideServer {
		return runner.Options{}, fmt.Errorf("unknown side %q", q.Side)
	}
	return runner.Options{
		ProfilePath: q.Profile, InstancePath: q.Path, Mode: q.Mode, Side: q.Side,
		DryRun: q.DryRun, Choices: q.Choices, Values: q.Values,
	}, nil
}

func (s *Server) handleInspect(w http.ResponseWriter, r *http.Request) {
	var q request
	if !decode(w, r, &q) {
		return
	}
	opt, err := q.options()
	if err == nil {
		var info *runner.Info
		if info, err = runner.Inspect(opt); err == nil {
			reply(w, info)
			return
		}
	}
	fail(w, http.StatusBadRequest, err.Error())
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	var q request
	if !decode(w, r, &q) {
		return
	}
	opt, err := q.options()
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.startRun(opt) {
		fail(w, http.StatusConflict, "another run is still going")
		return
	}
	reply(w, struct{}{})
}

func (s *Server) handleAnswer(w http.ResponseWriter, r *http.Request) {
	var q struct {
		ID     int    `json:"id"`
		Value  string `json:"value"`
		Cancel bool   `json:"cancel"`
	}
	if !decode(w, r, &q) {
		return
	}
	if err := s.answer(q.ID, answer{value: q.Value, cancel: q.Cancel}); err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	reply(w, struct{}{})
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == statusRunning {
		fail(w, http.StatusConflict, "a run is still going, wait until it is done")
		return
	}
	if !s.quitting {
		s.quitting = true
		close(s.quit)
	}
	reply(w, struct{}{})
}

// event is one message to the page. Text continues the log at offset From;
// the page starts over when Run changes or From is 0.
type event struct {
	Run    int     `json:"run"`
	Status string  `json:"status"`
	DryRun bool    `json:"dryRun"`
	From   int     `json:"from"`
	Text   string  `json:"text"`
	Prompt *prompt `json:"prompt"`
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	s.mu.Lock()
	s.pages++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.pages--
		s.lastPage = time.Now()
		s.mu.Unlock()
	}()

	alive := time.NewTicker(15 * time.Second)
	defer alive.Stop()
	run, sent := -1, 0
	for {
		s.mu.Lock()
		if s.runID != run {
			run, sent = s.runID, 0
		}
		e := event{Run: run, Status: s.status, DryRun: s.dryRun, From: sent, Text: string(s.log[sent:]), Prompt: s.prompt}
		sent = len(s.log)
		news := s.news
		s.mu.Unlock()

		data, err := json.Marshal(e)
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flusher.Flush()
	wait:
		select {
		case <-news:
		case <-r.Context().Done():
			return
		case <-s.quit:
			return
		case <-alive.C:
			if _, err := io.WriteString(w, ": alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
			goto wait
		}
	}
}
