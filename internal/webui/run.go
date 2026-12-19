package webui

import (
	"fmt"
	"strings"

	"mcpackcustomizer/internal/profile"
	"mcpackcustomizer/internal/runner"
)

// Run states shown on the page.
const (
	statusIdle      = "idle"
	statusRunning   = "running"
	statusWaiting   = "waiting" // a question is open
	statusDone      = "done"
	statusFailed    = "failed"
	statusCancelled = "cancelled"
)

// prompt is a question the current run is waiting for.
type prompt struct {
	ID      int              `json:"id"`
	Kind    string           `json:"kind"` // confirm, choose or wait
	Text    string           `json:"text"`
	Options []profile.Option `json:"options,omitempty"`
	Default string           `json:"default,omitempty"`

	reply chan answer
}

type answer struct {
	value  string
	cancel bool
}

// accepts reports whether value is a possible answer.
func (p *prompt) accepts(value string) bool {
	switch p.Kind {
	case "confirm":
		return value == "yes" || value == "no"
	case "choose":
		for _, o := range p.Options {
			if o.Value == value {
				return true
			}
		}
		return false
	}
	return true
}

// changed wakes everybody waiting for news. The caller holds s.mu.
func (s *Server) changed() {
	close(s.news)
	s.news = make(chan struct{})
}

// Write appends to the log of the current run.
func (s *Server) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, p...)
	s.changed()
	return len(p), nil
}

// startRun runs the profile in the background. It returns false if another
// run is still going.
func (s *Server) startRun(opt runner.Options) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active() || s.quitting {
		return false
	}
	s.runID++
	s.status, s.dryRun, s.log = statusRunning, opt.DryRun, nil
	s.changed()
	opt.Out, opt.Prompter = s, s
	go s.run(opt)
	return true
}

// active reports whether a run is going. The caller holds s.mu.
func (s *Server) active() bool {
	return s.status == statusRunning || s.status == statusWaiting
}

func (s *Server) run(opt runner.Options) {
	status := statusFailed
	defer func() {
		if v := recover(); v != nil {
			fmt.Fprintf(s, "\nInternal error: %v\n", v)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.status = status
		s.changed()
	}()
	switch err := runner.Run(opt); err {
	case nil:
		status = statusDone
	case runner.ErrCancelled:
		status = statusCancelled
	case runner.ErrHadErrors:
	default:
		fmt.Fprintf(s, "\nError: %v\n", err)
	}
}

// ask shows a question on the page and waits for the answer.
func (s *Server) ask(p prompt) string {
	p.Text = strings.TrimSpace(p.Text)
	p.reply = make(chan answer, 1)
	s.mu.Lock()
	s.promptID++
	p.ID = s.promptID
	s.prompt, s.status = &p, statusWaiting
	s.changed()
	s.mu.Unlock()

	a := <-p.reply
	if a.cancel {
		runner.Cancel()
	}
	return a.value
}

// answer passes an answer on to the waiting run.
func (s *Server) answer(id int, a answer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prompt
	if s.quitting {
		return fmt.Errorf("the program is ending")
	}
	if p == nil || p.ID != id {
		return fmt.Errorf("this question is no longer open")
	}
	if !a.cancel && !p.accepts(a.value) {
		return fmt.Errorf("%q is not a possible answer", a.value)
	}
	s.prompt, s.status = nil, statusRunning
	s.changed()
	p.reply <- a
	return nil
}

// finish ends the run if it waits for an answer, and returns once it is over.
// The program must not exit while the run still changes files.
func (s *Server) finish() {
	s.mu.Lock()
	s.quitting = true // no new run, no more answers
	for s.active() {
		if p := s.prompt; p != nil {
			s.prompt, s.status = nil, statusRunning
			s.changed()
			p.reply <- answer{cancel: true}
		}
		news := s.news
		s.mu.Unlock()
		<-news
		s.mu.Lock()
	}
	s.mu.Unlock()
}

// ---- runner.Prompter ----

func (s *Server) Confirm(question string, def bool) bool {
	d := "no"
	if def {
		d = "yes"
	}
	v := s.ask(prompt{Kind: "confirm", Text: question, Default: d})
	fmt.Fprintf(s, "%s %s\n", question, v)
	return v == "yes"
}

func (s *Server) Choose(question string, options []profile.Option, def string) string {
	d := options[0].Value
	for _, o := range options {
		if strings.EqualFold(o.Value, def) {
			d = o.Value
		}
	}
	v := s.ask(prompt{Kind: "choose", Text: question, Options: options, Default: d})
	fmt.Fprintf(s, "%s %s\n", question, v)
	return v
}

// Text is only used to ask for the instance folder, which the page always
// sends along.
func (s *Server) Text(string) string { return "" }

func (s *Server) Wait(message string) {
	fmt.Fprintln(s, message)
	s.ask(prompt{Kind: "wait", Text: message})
}
