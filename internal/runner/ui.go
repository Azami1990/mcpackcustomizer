package runner

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"mcpackcustomizer/internal/profile"
)

// Prompter asks the user questions during a run. UI does it on the console;
// the browser page has its own.
type Prompter interface {
	// Confirm asks a yes/no question.
	Confirm(question string, def bool) bool
	// Choose returns the Value of the picked option.
	Choose(question string, options []profile.Option, def string) string
	// Text asks for a line of free text.
	Text(question string) string
	// Wait shows a message and returns when the user wants to go on.
	Wait(message string)
}

// ErrCancelled is returned by Run when a Prompter called Cancel.
var ErrCancelled = errors.New("cancelled")

type cancelled struct{}

// Cancel ends the current Run with ErrCancelled. A Prompter calls it instead
// of returning an answer. Questions are only asked before a file is touched,
// so no single mod or config is left half done; the steps after the question
// are missing until the next run.
func Cancel() { panic(cancelled{}) }

// UI asks questions on the console. With yes set, every question takes its
// default answer without waiting, which makes unattended runs possible.
type UI struct {
	in  *bufio.Reader
	out io.Writer
	yes bool
	eof bool
}

func newUI(in io.Reader, out io.Writer, yes bool) *UI {
	return &UI{in: bufio.NewReader(in), out: out, yes: yes}
}

func (u *UI) readLine() (string, bool) {
	if u.eof {
		return "", false
	}
	line, err := u.in.ReadString('\n')
	if err != nil {
		u.eof = true
		if line == "" {
			return "", false
		}
	}
	return strings.TrimSpace(line), true
}

// Confirm asks a yes/no question.
func (u *UI) Confirm(question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	if u.yes {
		fmt.Fprintf(u.out, "%s %s %s\n", question, hint, yesNo(def))
		return def
	}
	for {
		fmt.Fprintf(u.out, "%s %s ", question, hint)
		line, ok := u.readLine()
		if !ok {
			fmt.Fprintln(u.out)
			return def
		}
		switch strings.ToLower(line) {
		case "":
			return def
		case "y", "yes", "j", "ja":
			return true
		case "n", "no", "nein":
			return false
		}
		fmt.Fprintln(u.out, "Please answer y or n.")
	}
}

// Choose lets the user pick one option by number.
func (u *UI) Choose(question string, options []profile.Option, def string) string {
	defIndex := 0
	for i, o := range options {
		if strings.EqualFold(o.Value, def) {
			defIndex = i
		}
	}
	fmt.Fprintln(u.out, question)
	for i, o := range options {
		label := o.Value
		if o.Label != "" {
			label = o.Label + " (" + o.Value + ")"
		}
		marker := " "
		if i == defIndex {
			marker = "*"
		}
		fmt.Fprintf(u.out, "  %s %d) %s\n", marker, i+1, label)
	}
	if u.yes {
		fmt.Fprintf(u.out, "Choice [%d]: %d\n", defIndex+1, defIndex+1)
		return options[defIndex].Value
	}
	for {
		fmt.Fprintf(u.out, "Choice [%d]: ", defIndex+1)
		line, ok := u.readLine()
		if !ok {
			fmt.Fprintln(u.out)
			return options[defIndex].Value
		}
		if line == "" {
			return options[defIndex].Value
		}
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
			return options[n-1].Value
		}
		fmt.Fprintf(u.out, "Please enter a number from 1 to %d.\n", len(options))
	}
}

// Text asks for a line of free text. Returns "" in unattended mode.
func (u *UI) Text(question string) string {
	fmt.Fprint(u.out, question)
	if u.yes {
		fmt.Fprintln(u.out)
		return ""
	}
	line, _ := u.readLine()
	return line
}

// Wait shows a message and waits for Enter.
func (u *UI) Wait(message string) {
	fmt.Fprintln(u.out, message)
	if u.yes {
		return
	}
	fmt.Fprint(u.out, "Press Enter to continue...")
	u.readLine()
	fmt.Fprintln(u.out)
}

func yesNo(b bool) string {
	if b {
		return "y"
	}
	return "n"
}
