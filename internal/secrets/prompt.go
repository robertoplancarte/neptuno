package secrets

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mattn/go-isatty"
	"golang.org/x/term"
)

// ErrCancelled is returned when the user ends input, as with Ctrl-D.
var ErrCancelled = errors.New("cancelled")

// Interactive reports whether Neptuno can ask questions: stdin and stderr
// are terminals.
func Interactive() bool {
	return isTTY(os.Stdin) && isTTY(os.Stderr)
}

func isTTY(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

// TerminalPrompter asks in a terminal: In is read a byte at a time, so it
// never reads past the line it needs, and Out gets the questions.
type TerminalPrompter struct {
	In  *os.File
	Out io.Writer
}

// NewTerminalPrompter asks on stdin and stderr.
func NewTerminalPrompter() *TerminalPrompter {
	return &TerminalPrompter{In: os.Stdin, Out: os.Stderr}
}

func (t *TerminalPrompter) readLine() (string, error) {
	var b []byte
	buf := make([]byte, 1)
	for {
		n, err := t.In.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				return strings.TrimRight(string(b), "\r"), nil
			}
			b = append(b, buf[0])
			continue
		}
		if err == io.EOF {
			if len(b) > 0 {
				return string(b), nil
			}
			return "", ErrCancelled
		}
		if err != nil {
			return "", err
		}
	}
}

// Choose implements Prompter.
func (t *TerminalPrompter) Choose(question string, options []string, def int) (int, error) {
	for i, o := range options {
		fmt.Fprintf(t.Out, "  %d) %s\n", i+1, o)
	}
	for {
		fmt.Fprintf(t.Out, "%s [%d]: ", question, def+1)
		line, err := t.readLine()
		if err != nil {
			return 0, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return def, nil
		}
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		fmt.Fprintf(t.Out, "Type a number from 1 to %d.\n", len(options))
	}
}

// Confirm implements Prompter.
func (t *TerminalPrompter) Confirm(question string, def bool) (bool, error) {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	for {
		fmt.Fprintf(t.Out, "%s %s: ", question, hint)
		line, err := t.readLine()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}

// Line implements Prompter.
func (t *TerminalPrompter) Line(prompt string) (string, error) {
	fmt.Fprint(t.Out, prompt)
	line, err := t.readLine()
	return strings.TrimSpace(line), err
}

// Secret implements Prompter: it reads without echo. A value that starts
// a PEM block ("-----BEGIN ...") goes on until its "-----END ..." line, so
// a pasted private key arrives whole.
func (t *TerminalPrompter) Secret(prompt string) (string, error) {
	fmt.Fprint(t.Out, prompt)
	defer fmt.Fprintln(t.Out)
	read := func() (string, error) {
		if !term.IsTerminal(int(t.In.Fd())) {
			return t.readLine()
		}
		b, err := term.ReadPassword(int(t.In.Fd()))
		if err == io.EOF {
			err = ErrCancelled
		}
		return string(b), err
	}
	first, err := read()
	if err != nil {
		return "", err
	}
	lines := []string{first}
	if strings.HasPrefix(strings.TrimSpace(first), "-----BEGIN ") && !strings.Contains(first, "-----END ") {
		for {
			line, err := read()
			if err != nil {
				return "", err
			}
			lines = append(lines, line)
			if strings.HasPrefix(strings.TrimSpace(line), "-----END ") {
				break
			}
		}
	}
	return NormalizeValue(strings.Join(lines, "\n")), nil
}

// NormalizeValue tidies a typed or pasted value: it trims the line ends a
// paste brings, and turns the literal \n of a PEM key pasted from an env
// file back into newlines, which Neptuno writes as \n again.
func NormalizeValue(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "-----BEGIN ") && !strings.Contains(v, "\n") && strings.Contains(v, `\n`) {
		v = strings.ReplaceAll(v, `\n`, "\n")
	}
	if strings.HasPrefix(v, "-----BEGIN ") && !strings.HasSuffix(v, "\n") {
		v += "\n"
	}
	return v
}
