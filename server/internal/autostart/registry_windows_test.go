//go:build windows

package autostart

import (
	"syscall"
	"testing"

	"golang.org/x/sys/windows/registry"
)

const testKey = `Software\HomeBaseTest\Run`

func TestRegistryBackend(t *testing.T) {
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, testKey)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\HomeBaseTest`)
	})
	item := Item{Program: `C:\Program Files\HomeBase\homebase.exe`, Args: []string{"--no-browser"}}
	m := newManager(item, newRegistryBackend(testKey))
	if st, err := m.Status(); err != nil || st != (Status{Supported: true}) {
		t.Fatalf("before: %+v %v", st, err)
	}
	if err := m.Disable(); err != nil {
		t.Fatalf("disable with no key: %v", err)
	}
	if err := m.Enable(); err != nil {
		t.Fatal(err)
	}
	if st, err := m.Status(); err != nil || st != (Status{Supported: true, Enabled: true, Current: true}) {
		t.Fatalf("after enable: %+v %v", st, err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, testKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := k.GetStringValue(RunValueName)
	k.Close()
	if err != nil || v != `"C:\Program Files\HomeBase\homebase.exe" --no-browser` {
		t.Errorf("value %q %v", v, err)
	}
	moved := newManager(Item{Program: `C:\x\homebase.exe`, Args: item.Args}, newRegistryBackend(testKey))
	if st, _ := moved.Status(); !st.Enabled || st.Current {
		t.Errorf("moved: %+v", st)
	}
	if err := m.Disable(); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.Status(); st.Enabled {
		t.Errorf("after disable: %+v", st)
	}
	if err := m.Disable(); err != nil {
		t.Errorf("second disable: %v", err)
	}
}

func TestEscapeWindowsArgMatchesSyscall(t *testing.T) {
	for _, s := range []string{``, `a`, `a b`, `a"b`, `a\`, `a b\`, `a\\"b`, "a\tb", `C:\Program Files\x\`, `"`, `\"`} {
		if got, want := EscapeWindowsArg(s), syscall.EscapeArg(s); got != want {
			t.Errorf("%q: %s, want %s", s, got, want)
		}
	}
}
