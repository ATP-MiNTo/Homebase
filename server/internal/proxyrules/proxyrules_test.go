package proxyrules

import "testing"

func TestAppHost(t *testing.T) {
	if AppHost("a") != "a.localhost:4300" || AppAddress("a", 0) != "http://a.localhost:4300" || AppAddress("a", 4317) != "http://127.0.0.1:4317" {
		t.Fatal("address")
	}
	good := map[string]string{"illusion.localhost:4300": "illusion", "A-1.LOCALHOST:4300": "a-1"}
	for in, want := range good {
		if got, ok := ParseAppHost(in); !ok || got != want {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"homebase.localhost:4300", ".localhost:4300", "a.b.localhost:4300", "-a.localhost:4300", "a-.localhost:4300",
		"a.localhost:4301", "a.localhost", "evil.com", "a_b.localhost:4300", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.localhost:4300"} {
		if id, ok := ParseAppHost(in); ok {
			t.Errorf("%s accepted as %q", in, id)
		}
	}
}

func TestToApp(t *testing.T) {
	r := ToApp("ill", 5000, "http://ill.localhost:4300", "http://ill.localhost:4300/a/b?c=d")
	if r.Host != "127.0.0.1:5000" || r.XForwardedHost != "ill.localhost:4300" || r.XForwardedProt != "http" ||
		r.Origin != "http://127.0.0.1:5000" || r.Referer != "http://127.0.0.1:5000/a/b?c=d" {
		t.Fatalf("%+v", r)
	}
	other := ToApp("ill", 5000, "http://evil.example", "https://evil.example/x")
	if other.Origin != "http://evil.example" || other.Referer != "https://evil.example/x" {
		t.Fatalf("%+v", other)
	}
	for _, ref := range []string{"", "http://other.localhost:4300/", "http://u@ill.localhost:4300/", "::bad"} {
		if got := ToApp("ill", 5000, "", ref).Referer; got != ref {
			t.Errorf("%q became %q", ref, got)
		}
	}
	if ToApp("ill", 5000, "null", "").Origin != "null" {
		t.Fatal("null origin")
	}
}

func TestLocation(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:5000/x?y": "http://ill.localhost:4300/x?y",
		"http://localhost:5000/":    "http://ill.localhost:4300/",
		"/relative":                 "/relative",
		"http://127.0.0.1:5001/x":   "http://127.0.0.1:5001/x",
		"https://127.0.0.1:5000/x":  "https://127.0.0.1:5000/x",
		"https://github.com/login":  "https://github.com/login",
		"http://u@127.0.0.1:5000/":  "http://u@127.0.0.1:5000/",
		"::bad":                     "::bad",
	}
	for in, want := range cases {
		if got := Location(in, "ill", 5000); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestSetCookie(t *testing.T) {
	cases := map[string]string{
		"a=1; Path=/; Domain=127.0.0.1; HttpOnly": "a=1; Path=/; HttpOnly",
		"a=1; domain=localhost":                   "a=1",
		"a=1":                                     "a=1",
		"a=1; Path=/":                             "a=1; Path=/",
	}
	for in, want := range cases {
		if got := SetCookie(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
