// Command homebase lists the owner's web apps and starts any of them in one click. It serves its
// page, its API and a proxy in front of every app on 127.0.0.1:4300 only.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/secrets"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tray"
)

var version = "dev"

const defaultDataDir = "~/.homebase"

// The tray runs its event loop on the main goroutine, and macOS needs that to be the main thread.
func init() { runtime.LockOSThread() }

func main() {
	if isAskpass(os.Args[1:], os.Getenv("HOMEBASE_GIT_TOKEN")) {
		os.Exit(askpass(os.Args[1:], os.Stdout))
	}
	detachConsole()
	opts, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, opts, env{
		stdout:  os.Stdout,
		stderr:  os.Stderr,
		open:    openBrowser,
		clock:   time.Now,
		rand:    rand.Reader,
		version: version,
		prompt:  secrets.TerminalPrompter(os.Stdin, os.Stderr),
	}, tray.NewHost(), run)
	stop()
	os.Exit(code)
}

type options struct {
	dataDir   string
	appsDir   string
	noBrowser bool
	noTray    bool
}

// extraFlags registers build-specific flags. The e2e build adds --fake.
var extraFlags func(fs *flag.FlagSet, o *options)

func parseFlags(args []string, out io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("homebase", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&o.dataDir, "data-dir", defaultDataDir, "directory for the lock, token, database and logs")
	fs.StringVar(&o.appsDir, "apps-dir", "", "apps folder used until one is saved in Settings (default ~/HomeBase/apps)")
	fs.BoolVar(&o.noBrowser, "no-browser", false, "print the launch URL instead of opening the browser")
	fs.BoolVar(&o.noTray, "no-tray", false, "do not show the system tray or menu bar icon")
	if extraFlags != nil {
		extraFlags(fs, &o)
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(out, "unexpected argument %q\n", fs.Arg(0))
		return o, errors.New("unexpected argument")
	}
	return o, nil
}

// isAskpass reports whether git started this process as its GIT_ASKPASS helper: the token variable
// is set and the only argument is one of git's two credential prompts. A user with the variable in
// their shell can still run `homebase --no-browser`.
func isAskpass(args []string, token string) bool {
	return token != "" && len(args) == 1 &&
		(strings.HasPrefix(args[0], "Username for ") || strings.HasPrefix(args[0], "Password for "))
}

// askpass answers git's credential prompts for one command (TECH_SPEC 7.5): x-access-token for
// the username, the token from HOMEBASE_GIT_TOKEN for the password, and nothing for any other
// prompt. It never prints the token anywhere but stdout, which git reads.
func askpass(args []string, out io.Writer) int {
	if len(args) != 1 {
		return 1
	}
	answer, ok := askpassAnswer(args[0], os.Getenv("HOMEBASE_GIT_TOKEN"))
	if !ok {
		return 1
	}
	fmt.Fprintln(out, answer)
	return 0
}

// askpassAnswer matches git's two prompts for github.com exactly, closing quote included, so a
// look-alike host (github.com.evil.com), another port or plain http gets nothing.
func askpassAnswer(prompt, token string) (string, bool) {
	if token == "" {
		return "", false
	}
	switch strings.TrimSpace(prompt) {
	case "Username for 'https://github.com':":
		return "x-access-token", true
	case "Password for 'https://x-access-token@github.com':":
		return token, true
	}
	return "", false
}
