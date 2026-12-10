package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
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
