package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

// pauseCmd runs `ngitool <args>` with the terminal handed over (tea.Exec),
// then says how it ended and waits for a key, so its last lines can be read
// before the dashboard draws over them.
type pauseCmd struct {
	cmd   *exec.Cmd
	ascii bool
	in    io.Reader
	out   io.Writer
}

func (p *pauseCmd) SetStdin(r io.Reader) {
	p.in = r
	p.cmd.Stdin = r
}

func (p *pauseCmd) SetStdout(w io.Writer) {
	p.out = w
	p.cmd.Stdout = w
}

func (p *pauseCmd) SetStderr(w io.Writer) { p.cmd.Stderr = w }

func (p *pauseCmd) Run() error {
	if p.out == nil {
		p.out = os.Stdout
	}
	if p.in == nil {
		p.in = os.Stdin
	}
	args := strings.Join(p.cmd.Args[1:], " ")
	// A clean screen per command, so its output is all that is there.
	fmt.Fprintf(p.out, "\x1b[H\x1b[2J$ ngitool %s\n\n", args)
	err := p.cmd.Run()
	mark, back := "✔", "press any key to return to the dashboard"
	if p.ascii {
		mark = "ok"
	}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		mark = "✖ exit " + fmt.Sprint(ee.ExitCode())
		if p.ascii {
			mark = "x exit " + fmt.Sprint(ee.ExitCode())
		}
	case err != nil:
		mark = "✖ " + err.Error()
	}
	fmt.Fprintf(p.out, "\n%s  ngitool %s — %s ", mark, args, back)
	waitKey(p.in)
	fmt.Fprintln(p.out)
	return err
}

// waitKey reads one key in raw mode (a line off a terminal).
func waitKey(r io.Reader) {
	if f, ok := r.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if old, err := term.MakeRaw(int(f.Fd())); err == nil {
			defer term.Restore(int(f.Fd()), old)
		}
	}
	var b [16]byte
	_, _ = r.Read(b[:])
}
