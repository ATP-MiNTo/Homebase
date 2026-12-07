//go:build e2e

package main

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/fake"
	"github.com/ATP-MiNTo/HomeBase/server/internal/netguard"
	"github.com/ATP-MiNTo/HomeBase/server/internal/secrets"
)

// The --fake flags, read by startFakes.
var fakeFlags struct {
	on    bool
	repos string
}

func init() {
	extraFlags = func(fs *flag.FlagSet, _ *options) {
		fs.BoolVar(&fakeFlags.on, "fake", false, "use the fake GitHub and an in-memory vault (e2e build only)")
		fs.StringVar(&fakeFlags.repos, "fake-repos", "", "folder of <owner>/<name>.git bare repositories for --fake")
	}
	startFakes = func(_ options, g *netguard.Guard) (*fakes, error) {
		if !fakeFlags.on {
			return nil, nil
		}
		if fakeFlags.repos == "" {
			return nil, errors.New("--fake needs --fake-repos")
		}
		repos, err := filepath.Abs(fakeFlags.repos)
		if err != nil {
			return nil, err
		}
		addr, err := fake.Start(repos)
		if err != nil {
			return nil, err
		}
		g.AllowLoopback(addr, netguard.GitHub)
		base := "http://" + addr
		return &fakes{
			secrets:   secrets.NewMemory(),
			apiBase:   base,
			endpoints: auth.Endpoints{Authorize: base + "/login/oauth/authorize", Token: base + "/login/oauth/access_token"},
			cloneBase: filepath.ToSlash(repos) + "/",
		}, nil
	}
}
