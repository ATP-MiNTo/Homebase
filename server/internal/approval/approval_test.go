package approval

import "testing"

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
	if Fingerprint(Input{ID: "a"}) != Fingerprint(Input{ID: "a", Command: []string{}}) {
		t.Fatal("nil and empty command differ")
	}
	if !Approved(fp, fp) || Approved("", "") || Approved(fp, Fingerprint(changes[0])) {
		t.Fatal("Approved")
	}
}
