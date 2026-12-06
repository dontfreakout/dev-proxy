package versions

import "testing"

func TestIsPlain(t *testing.T) {
	cases := map[string]bool{
		"1.3.0": true, "1.10.12": true, "0.0.0": true,
		"": false, "latest": false, "dev": false, "1.3.0-dev.2": false,
		"1.2": false, "1.2.3.4": false, "v1.2.3": false, ".1.2": false,
		"1.2.": false, "1..2": false, "1.2.x": false,
	}
	for in, want := range cases {
		if got := IsPlain(in); got != want {
			t.Errorf("IsPlain(%q) = %v, want %v", in, got, want)
		}
	}
}

// Cases of test_is_newer_version and the update-check tests of bash 1.3.0.
func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.3.0", "1.3.0-dev.2", 1},
		{"1.3.1", "1.3.0", 1},
		{"1.3.0", "1.3.0", 0},
		{"1.2.12", "1.3.0-dev.2", -1},
		{"1.4.0", "1.3.0-dev.2", 1},
		{"1.3.0-dev.1", "1.3.0", -1},
		{"1.3.0-dev.1", "1.2.9", 1},
		{"1.3.0-dev.1", "1.3.0-dev.2", -1},
		{"1.3.0-dev.10", "1.3.0-dev.9", 1},
		{"1.3.0-dev.2", "1.3.0-dev.2", 0},
		{"1.10.0", "1.9.9", 1},
		{"1.2", "1.2.0", 0},
		{"1", "0.9.9", 1},
		{"garbage", "0.0.0", 0},
		{"garbage", "0.0.1", -1},
		{"", "0.0.0", 0},
		{"1.2.3", "garbage", 1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := Compare(c.b, c.a); got != -c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

func TestNewestStableIgnoresPrereleases(t *testing.T) {
	in := `{"results":[{"name":"latest"},{"name":"dev"},{"name":"1.3.0-dev.2"},{"name":"1.2.12"},{"name":"1.3.0"}]}`
	if got := NewestStable([]byte(in)); got != "1.3.0" {
		t.Errorf("got %q, want 1.3.0", got)
	}
}

func TestNewestStableWithoutRelease(t *testing.T) {
	in := `{"results":[{"name":"1.3.0-dev.2"},{"name":"1.2.12"},{"name":"1.2.9"}]}`
	if got := NewestStable([]byte(in)); got != "1.2.12" {
		t.Errorf("got %q, want 1.2.12", got)
	}
}

func TestNewestStableEdgeCases(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"numeric order and X.Y.Z only", `{"results":[{"name": "1.9.9"},{"name": "1.10.0"},{"name":"1.2"},{"name":"1.2.3.4"},{"name":"v1.11.0"}]}`, "1.10.0"},
		{"no stable tag", `{"results":[{"name":"latest"},{"name":"1.4.0-dev.1"}]}`, ""},
		{"empty input", ``, ""},
		{"invalid JSON", `{"results":[`, ""},
		{"no results", `{}`, ""},
	}
	for _, c := range cases {
		if got := NewestStable([]byte(c.in)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
