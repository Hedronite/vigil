// Command oculi is a read-only terminal view of a running Vigil. It reads the
// summary and the signals with the read token, writes no file and posts
// nothing. This package is flags and wiring; see internal/oculi.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/oculi/ui"
	"github.com/Hedronite/vigil/internal/reasons"
)

// Set at link time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "v0-dev"
	commit  = ""
)

// exitInterval is the exit code for an interval under the floor.
const exitInterval = 2

const usageText = `Usage:
  oculi [flags]     show the summary and the signals until q
  oculi --once      print one frame and exit with the summary's code
  oculi version     print the version, the commit and the Go runtime

Flags:
  --url-file PATH     the base URL (default ~/.config/vigil/url)
  --token-file PATH   the read token (default ~/.config/vigil/read.token)
  --interval D        time between fetches, at least 10s (default 30s)
  --once              fetch once, print, exit
`

// host is what the command takes from the process it runs in.
type host struct {
	stdout, stderr io.Writer
	// terminal says whether stdout is one.
	terminal bool
	lookup   func(string) (string, bool)
	unset    func(string) error
	// screen runs the program until it quits.
	screen func(tea.Model) error
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], host{
		stdout:   os.Stdout,
		stderr:   os.Stderr,
		terminal: term.IsTerminal(os.Stdout.Fd()),
		lookup:   os.LookupEnv,
		unset:    os.Unsetenv,
		screen:   program,
	})
	stop()
	os.Exit(code)
}

// program runs the full-screen program. An interrupt is a way to quit.
func program(model tea.Model) error {
	_, err := tea.NewProgram(model).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

// run is the command. A panic is exit 6: left alone it would be exit 2, which
// reads as RED.
func run(ctx context.Context, args []string, h host) (code int) {
	defer func() {
		if recover() != nil {
			code = h.fail(exitcode.Internal, "internal error")
		}
	}()
	if len(args) == 1 && args[0] == "version" {
		return h.print(versionLine(), exitcode.Green)
	}
	opts, once, err := parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return h.print(usageText, exitcode.Green)
	case err != nil:
		return h.fail(exitcode.Usage, err.Error())
	}
	source, err := feed.Open(opts)
	switch {
	case errors.Is(err, feed.ErrInterval):
		return h.fail(exitInterval, err.Error())
	case err != nil:
		return h.fail(exitcode.Usage, err.Error())
	}
	if once {
		return h.once(ctx, source)
	}
	return h.watch(ctx, source)
}

var errArguments = errors.New("bad arguments; see oculi --help")

// parse reads the flags. A refusal never repeats an argument, which may be a
// token typed in the wrong place.
func parse(args []string) (opts feed.Options, once bool, err error) {
	flags := flag.NewFlagSet("oculi", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opts.URLFile, "url-file", "", "")
	flags.StringVar(&opts.TokenFile, "token-file", "", "")
	flags.DurationVar(&opts.Interval, "interval", feed.DefaultInterval, "")
	flags.BoolVar(&once, "once", false, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, once, flag.ErrHelp
		}
		return opts, once, errArguments
	}
	if flags.NArg() > 0 {
		return opts, once, errArguments
	}
	return opts, once, defaultFiles(&opts)
}

// defaultFiles names the files no flag named.
func defaultFiles(opts *feed.Options) error {
	if opts.URLFile != "" && opts.TokenFile != "" {
		return nil
	}
	urlFile, tokenFile, err := feed.DefaultFiles()
	if err != nil {
		return errors.New("no home directory; name --url-file and --token-file")
	}
	if opts.URLFile == "" {
		opts.URLFile = urlFile
	}
	if opts.TokenFile == "" {
		opts.TokenFile = tokenFile
	}
	return nil
}

func (h host) print(s string, code int) int {
	if _, err := fmt.Fprintln(h.stdout, s); err != nil {
		return h.fail(exitcode.Internal, "cannot write the output")
	}
	return code
}

// fail says why on stderr, in one line, and leaves stdout alone.
func (h host) fail(code int, why string) int {
	if _, err := fmt.Fprintln(h.stderr, "oculi: "+why); err != nil {
		return exitcode.Internal
	}
	return code
}

// colour is on for a terminal unless NO_COLOR is set, whatever it holds.
func (h host) colour() bool {
	_, off := h.lookup("NO_COLOR")
	return h.terminal && !off
}

// once fetches once and prints the frame, with the code vigil summary gives
// that document.
func (h host) once(ctx context.Context, source *feed.Feed) int {
	source.Poll(ctx)
	snap := source.Snapshot()
	if f := snap.Summary.Failure; f != nil {
		return h.fail(failureCode(*f), "summary fetch failed: "+f.String())
	}
	return h.print(ui.Frame(snap, ui.Screen{Color: h.colour()}), verdict(snap.Summary.Value))
}

// verdict is 0, 1 or 2 for the colour and 4 when there is none.
func verdict(doc *feed.Document) int {
	if doc.Overall == nil {
		return exitcode.Unavailable
	}
	code, known := exitcode.FromSeverity(*doc.Overall)
	if !known {
		return exitcode.Internal
	}
	return code
}

// failureCode follows the vigil skill: a refused token is a configuration
// error, an answer that is not a summary is internal, and anything else is no
// answer.
func failureCode(f feed.Failure) int {
	switch {
	case f.Status == 401:
		return exitcode.Usage
	case f.Reason == feed.BadDocument || f.Reason == reasons.SchemaMajor:
		return exitcode.Internal
	}
	return exitcode.Unavailable
}

// watch runs the screen. The terminal library writes a file when either of two
// variables is set, and Oculi writes none, so both are taken away first.
func (h host) watch(ctx context.Context, source *feed.Feed) int {
	if !h.terminal {
		return h.fail(exitcode.Usage, "stdout is not a terminal; use --once")
	}
	for _, name := range []string{"TEA_TRACE", "TEA_DEBUG"} {
		if err := h.unset(name); err != nil {
			return h.fail(exitcode.Internal, "cannot clear "+name)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := h.screen(ui.New(ctx, source, h.colour())); err != nil {
		return h.fail(exitcode.Internal, "the screen could not run")
	}
	return exitcode.Green
}

func versionLine() string {
	c := commit
	if c == "" {
		c = vcsRevision()
	}
	if c == "" {
		c = "unknown"
	}
	return "oculi " + version + " (commit " + c + ", " + runtime.Version() + ")"
}

func vcsRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value[:min(len(s.Value), 12)]
		}
	}
	return ""
}
