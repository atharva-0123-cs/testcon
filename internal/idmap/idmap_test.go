package idmap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atharva/pika/internal/spec"
)

func TestParse(t *testing.T) {
	maps, err := Parse([]string{"0:1000:1", "1:524288:65535"})
	if err != nil {
		t.Fatal(err)
	}
	if len(maps) != 2 || maps[1] != (spec.IDMap{ContainerID: 1, HostID: 524288, Size: 65535}) {
		t.Fatalf("maps = %+v", maps)
	}
	for _, bad := range []string{"0:1000", "a:1:1", "0:1:0", "4294967295:0:2"} {
		if _, err := Parse([]string{bad}); err == nil {
			t.Errorf("Parse(%q) succeeded", bad)
		}
	}
}

func TestCovers(t *testing.T) {
	maps := []spec.IDMap{{ContainerID: 10, HostID: 100, Size: 5}}
	for _, tc := range []struct {
		id   uint32
		want bool
	}{{9, false}, {10, true}, {14, true}, {15, false}} {
		if got := Covers(maps, tc.id); got != tc.want {
			t.Errorf("Covers(%d) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	ranges := [][2]uint32{{524288, 65536}}
	maps := []spec.IDMap{
		{ContainerID: 0, HostID: 1000, Size: 1},
		{ContainerID: 1, HostID: 524288, Size: 1000},
	}
	out, err := Translate(maps, 1000, ranges)
	if err != nil {
		t.Fatal(err)
	}
	want := []spec.IDMap{
		{ContainerID: 0, HostID: 0, Size: 1},
		{ContainerID: 1, HostID: 1, Size: 1000},
	}
	for i := range want {
		if out[i] != want[i] {
			t.Errorf("out[%d] = %+v, want %+v", i, out[i], want[i])
		}
	}
	bad := []spec.IDMap{{ContainerID: 0, HostID: 2000, Size: 1}}
	if _, err := Translate(bad, 1000, ranges); err == nil {
		t.Error("Translate accepted an unmapped host ID")
	}
	spanning := []spec.IDMap{{ContainerID: 0, HostID: 1000, Size: 2}}
	if _, err := Translate(spanning, 1000, ranges); err == nil {
		t.Error("Translate accepted a range spanning root and subids")
	}
}

func TestSubRanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subuid")
	data := "other:100000:65536\n1000:524288:65536\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	ranges, err := SubRanges(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 1 || ranges[0] != [2]uint32{524288, 65536} {
		t.Fatalf("ranges = %v", ranges)
	}
	start, size, ok := FindSubRange(ranges, 524290)
	if !ok || start != 524288 || size != 65536 {
		t.Fatalf("FindSubRange = %d, %d, %v", start, size, ok)
	}
}
