package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestFingerprint(t *testing.T) {
	base := Input{ID: "a", Origin: "https://github.com/o/a.git", Command: []string{"sh", "start.sh"}}
	fp := Fingerprint(base)
	if len(fp) != 64 || fp != Fingerprint(base) {
		t.Fatalf("not stable: %s", fp)
	}
	changes := []Input{
		{ID: "b", Origin: base.Origin, Command: base.Command},
		{ID: "a", Origin: "https://github.com/o/b.git", Command: base.Command},
		{ID: "a", Origin: base.Origin, Command: []string{"sh", "evil.sh"}},
		{ID: "a", Origin: base.Origin, Command: []string{"sh start.sh"}},
		{ID: "a", Origin: base.Origin, Command: base.Command, Port: 4317},
		{ID: "a", Folder: "/apps/other", Origin: base.Origin, Command: base.Command},
	}
	for _, c := range changes {
		if Fingerprint(c) == fp {
			t.Errorf("%+v has the same fingerprint", c)
		}
	}
	n := &Notifications{Accepts: []string{"alert"}, Webhook: "/n", From: []string{"b"}}
	with := base
	with.Notifications = n
	if Fingerprint(with) == fp {
		t.Error("notifications do not change the fingerprint")
	}
	for _, c := range []*Notifications{
		{Accepts: []string{"alert", "x"}, Webhook: "/n", From: []string{"b"}},
		{Accepts: []string{"alert"}, Webhook: "/m", From: []string{"b"}},
		{Accepts: []string{"alert"}, Webhook: "/n", From: []string{"b", "c"}},
		{Accepts: []string{"alert"}, Webhook: "/n", From: []string{"*"}},
	} {
		changed := base
		changed.Notifications = c
		if Fingerprint(changed) == Fingerprint(with) {
			t.Errorf("%+v has the same fingerprint", c)
		}
	}
	if Fingerprint(Input{ID: "a"}) != Fingerprint(Input{ID: "a", Command: []string{}}) {
		t.Fatal("nil and empty command differ")
	}
	if !Approved(fp, fp) || Approved("", "") || Approved(fp, Fingerprint(changes[0])) {
		t.Fatal("Approved")
	}
}

// TestFingerprintWithoutNotificationsIsUnchanged pins the hash of an app without notifications,
// so approvals made before the field existed stay valid.
func TestFingerprintWithoutNotificationsIsUnchanged(t *testing.T) {
	in := Input{ID: "a", Folder: "/apps/a", Origin: "https://github.com/o/a.git", Command: []string{"sh", "start.sh"}, Port: 4317}
	const old = `{"id":"a","folder":"/apps/a","origin":"https://github.com/o/a.git","command":["sh","start.sh"],"port":4317}`
	sum := sha256.Sum256([]byte(old))
	if got, want := Fingerprint(in), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("fingerprint changed for an app without notifications: %s != %s", got, want)
	}
}

// The health and open paths of homebase.json are not approved: Input has no field for them, so
// changing them keeps the approval.
func TestInputHasNoHealthOrOpen(t *testing.T) {
	typ := reflect.TypeFor[Input]()
	for _, name := range []string{"Health", "Open"} {
		if _, ok := typ.FieldByName(name); ok {
			t.Errorf("Input has a field %s", name)
		}
	}
}

// TestFingerprintPinned pins literal hashes computed before the desktop field existed, so an
// approval stored by an earlier HomeBase stays valid for an app without a desktop path.
func TestFingerprintPinned(t *testing.T) {
	in := Input{ID: "a", Folder: "/apps/a", Origin: "https://github.com/o/a.git", Command: []string{"sh", "start.sh"}, Port: 4317}
	if got, want := Fingerprint(in), "a9796465fb63cfb92b3d128b619e5b95c60b0706249c1f2f414e7a8e7914e6e4"; got != want {
		t.Fatalf("plain app: %s != %s", got, want)
	}
	in.Notifications = &Notifications{Accepts: []string{"alert"}, Webhook: "/n", From: []string{"b"}}
	if got, want := Fingerprint(in), "baf238b828b7a4c2bb16294e0e5e713a2825b7d24b3920b70b74bbeb609c738d"; got != want {
		t.Fatalf("with notifications: %s != %s", got, want)
	}
}

func TestFingerprintDesktop(t *testing.T) {
	base := Input{ID: "a", Folder: "/apps/a", Origin: "o", Command: []string{"sh", "start.sh"}}
	win := base
	win.Desktop = `%LOCALAPPDATA%\Programs\A\a.exe`
	other := base
	other.Desktop = `%LOCALAPPDATA%\Programs\A\b.exe`
	lin := base
	lin.Desktop = "/opt/A/a"
	n := base
	n.Notifications = &Notifications{Accepts: []string{"alert"}, Webhook: "/n", From: []string{"b"}}
	n.Desktop = win.Desktop
	fps := map[string]bool{}
	for _, in := range []Input{base, win, other, lin, n} {
		fp := Fingerprint(in)
		if fps[fp] {
			t.Fatalf("%+v repeats a fingerprint", in)
		}
		fps[fp] = true
	}
	// Desktop sits before notifications in the JSON, so the order is fixed.
	b, _ := json.Marshal(n)
	if i, j := strings.Index(string(b), `"desktop"`), strings.Index(string(b), `"notifications"`); i < 0 || j < i {
		t.Fatalf("order: %s", b)
	}
}

func TestFingerprintDesktopUpdate(t *testing.T) {
	base := Input{ID: "a", Folder: "/apps/a", Origin: "o", Command: []string{"sh", "start.sh"}, Desktop: "/opt/A/a"}
	on := base
	on.DesktopUpdate = true
	if Fingerprint(base) == Fingerprint(on) {
		t.Fatal("opting in does not change the fingerprint")
	}
	b, _ := json.Marshal(base)
	if strings.Contains(string(b), "desktop_update") {
		t.Fatalf("false is not omitted: %s", b)
	}
	// Desktop and its update flag sit before notifications.
	on.Notifications = &Notifications{Accepts: []string{"x"}, Webhook: "/n", From: []string{"b"}}
	b, _ = json.Marshal(on)
	d, u, n := strings.Index(string(b), `"desktop"`), strings.Index(string(b), `"desktop_update"`), strings.Index(string(b), `"notifications"`)
	if d < 0 || u < d || n < u {
		t.Fatalf("order: %s", b)
	}
}
