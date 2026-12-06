package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
)

func TestCheckCachesAndRetriesFailures(t *testing.T) {
	outputs := map[string]string{"git": "git version 2.47.0.windows.1", "node": "v20.1.0"}
	calls := map[string]int{}
	c := New(func(_ context.Context, name string, _ ...string) (string, error) {
		calls[name]++
		if out, ok := outputs[name]; ok {
			return out, nil
		}
		return "", errors.New("not found")
	})
	ctx := context.Background()
	v := func(major, minor int) manifest.Version { return manifest.Version{Major: major, Minor: minor} }

	if err := c.Check(ctx, []manifest.Requirement{{Tool: "git", Version: v(2, 40)}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Check(ctx, []manifest.Requirement{{Tool: "git", Version: v(2, 0)}}); err != nil || calls["git"] != 1 {
		t.Fatalf("cache: %v %d", err, calls["git"])
	}

	err := c.Check(ctx, []manifest.Requirement{{Tool: "node", Version: v(22, 0)}})
	var te *Error
	if !errors.As(err, &te) || te.Code != CodeTooOld || te.Found != "20.1.0" || !strings.Contains(err.Error(), "nodejs.org") {
		t.Fatalf("too old: %v", err)
	}
	if calls["node"] != 2 {
		t.Fatalf("a failing tool is detected again: %d", calls["node"])
	}
	outputs["node"] = "v22.12.0"
	if err := c.Check(ctx, []manifest.Requirement{{Tool: "node", Version: v(22, 0)}}); err != nil {
		t.Fatalf("after update: %v", err)
	}

	err = c.Check(ctx, []manifest.Requirement{{Tool: "pnpm", Version: v(10, 0)}})
	if !errors.As(err, &te) || te.Code != CodeMissing || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing: %v", err)
	}

	list := c.List(ctx)
	if len(list) != 4 || list[0].Name != "git" || list[0].Version != "2.47.0" || list[3].Name != "pnpm" || list[3].Version != "" {
		t.Fatalf("list %+v", list)
	}
}

func TestRealRunner(t *testing.T) {
	if _, err := run(context.Background(), "definitely-not-a-tool-hb"); err == nil {
		t.Fatal("missing tool ran")
	}
	if New(nil).run == nil {
		t.Fatal("default runner")
	}
}
