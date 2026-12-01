package spec

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseBytes(t *testing.T) {
	cases := map[string]int64{
		"":      0,
		"0":     0,
		"512":   512,
		"1k":    1024,
		"64m":   64 << 20,
		"1g":    1 << 30,
		"1kb":   1000,
		"2MiB":  2 << 20,
		" 3 g ": 3 << 30,
	}
	for in, want := range cases {
		got, err := ParseBytes(in)
		if err != nil {
			t.Fatalf("ParseBytes(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("ParseBytes(%q) = %d, want %d", in, got, want)
		}
	}
	for _, in := range []string{"nope", "12x"} {
		if _, err := ParseBytes(in); err == nil {
			t.Fatalf("ParseBytes(%q) should fail", in)
		}
	}
}

func TestParseUser(t *testing.T) {
	uid, gid, err := ParseUser("1000:2000")
	if err != nil || uid != 1000 || gid != 2000 {
		t.Fatalf("got %d:%d %v", uid, gid, err)
	}
	uid, gid, err = ParseUser("1000")
	if err != nil || uid != 1000 || gid != 1000 {
		t.Fatalf("got %d:%d %v", uid, gid, err)
	}
	uid, gid, err = ParseUser("")
	if err != nil || uid != 0 || gid != 0 {
		t.Fatalf("got %d:%d %v", uid, gid, err)
	}
	if _, _, err := ParseUser("root"); err == nil {
		t.Fatal("expected error for non-numeric user")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := &Config{ID: "abc", Name: "test", Image: "alpine:3.20", Rootless: true, Resources: Resources{MemoryBytes: 1024, PidsLimit: 64}}
	if err := c.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != c.ID || got.Name != c.Name || got.Image != c.Image || !got.Rootless || got.Resources.MemoryBytes != 1024 || got.Resources.PidsLimit != 64 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestParseRestartPolicy(t *testing.T) {
	cases := []struct {
		in     string
		policy string
		max    int
	}{
		{"", "no", 0},
		{"no", "no", 0},
		{"always", "always", 0},
		{"unless-stopped", "unless-stopped", 0},
		{"on-failure", "on-failure", 0},
		{"on-failure:3", "on-failure", 3},
	}
	for _, tc := range cases {
		policy, max, err := ParseRestartPolicy(tc.in)
		if err != nil || policy != tc.policy || max != tc.max {
			t.Errorf("ParseRestartPolicy(%q) = %q, %d, %v", tc.in, policy, max, err)
		}
	}
	for _, in := range []string{"sometimes", "always:2", "on-failure:-1", "on-failure:x"} {
		if _, _, err := ParseRestartPolicy(in); err == nil {
			t.Errorf("ParseRestartPolicy(%q) succeeded", in)
		}
	}
}
