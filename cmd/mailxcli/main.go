// Command mailxcli is the MailX developer CLI, installed as `mailx`.
//
// Stage 1 (DEC-257): API-key login, send, the email and event log, and
// domain setup. Stage 2 (DEC-260): browser login. Key management and the
// full-screen app come later.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Ferousco-dev/mailx/internal/buildinfo"
)

// app carries everything a command touches, so tests can swap it.
type app struct {
	env    func(string) string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	// readSecret reads a line without echoing it when stdin is a terminal.
	readSecret func(ctx context.Context, prompt string) (string, error)
	// openBrowser shows a web page; wait sleeps unless ctx ends first.
	openBrowser func(url string) error
	wait        func(ctx context.Context, d time.Duration) error
}

const usage = `MailX: deliver your email, then forget it.

Usage:
  mailx login                     Sign in with your browser
  mailx login --no-browser        Print the sign-in link to open on any device
  mailx login --with-key          Paste an API key instead
  mailx logout                    Remove the saved key
  mailx whoami                    Show where you are signed in
  mailx balance                   Your balance and today's free emails
  mailx send --from A --to B [--subject S] (--text T | --html H)
  mailx logs [--limit N]          Recent emails and their status
  mailx logs --follow             Watch delivery results as they happen
  mailx domains list
  mailx domains add NAME          Add a domain and print its DNS records
  mailx domains verify NAME       Check the domain's DNS now
  mailx update                    Update mailx to the latest version
  mailx version

Add --help to any command for its options.
Settings: MAILX_API_KEY and MAILX_API_URL override the saved values.
`

// simpleHelp is --help for the commands that take no options.
var simpleHelp = map[string]string{
	"logout":  "Removes the saved key from this computer.",
	"whoami":  "Shows which server you're signed in to and checks the key still works.",
	"balance": "Shows your balance, today's free emails and today's limit.",
	"version": "Shows the installed version.",
}

func main() {
	a := app{env: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	a.readSecret = func(ctx context.Context, prompt string) (string, error) {
		return readSecretTerminal(ctx, prompt, os.Stdin, os.Stderr)
	}
	a.openBrowser = openBrowser
	a.wait = sleepCtx
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := a.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func (a app) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.stdout, usage)
		return 0
	}
	if len(args) == 2 && isHelp(args[1]) {
		if line, ok := simpleHelp[args[0]]; ok {
			fmt.Fprintf(a.stdout, "Usage: mailx %s\n\n%s\n", args[0], line)
			return 0
		}
	}
	var err error
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(a.stdout, usage)
		return 0
	case "version", "--version":
		bi := buildinfo.Get()
		fmt.Fprintf(a.stdout, "mailx %s (%s)\n", bi.Version, bi.Commit)
		return 0
	case "login":
		err = a.login(ctx, args[1:])
	case "logout":
		err = a.logout(args[1:])
	case "whoami":
		err = a.whoami(ctx, args[1:])
	case "balance":
		err = a.balance(ctx, args[1:])
	case "send":
		err = a.send(ctx, args[1:])
	case "logs":
		err = a.logs(ctx, args[1:])
	case "domains":
		err = a.domains(ctx, args[1:])
	case "update", "upgrade":
		err = a.update(ctx, args[1:])
	default:
		fmt.Fprintf(a.stderr, "mailx: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(a.stderr, "mailx: stopped")
		return 130
	}
	if ue, ok := err.(usageError); ok {
		fmt.Fprintf(a.stderr, "mailx: %s\n", string(ue))
		return 2
	}
	fmt.Fprintf(a.stderr, "mailx: %v\n", err)
	return 1
}

// usageError marks a mistake in how the command was typed (exit code 2).
type usageError string

func (e usageError) Error() string { return string(e) }
