package caps

import (
	"reflect"
	"testing"
)

func TestResolveDefaults(t *testing.T) {
	got, err := Resolve(nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, Default) {
		t.Fatalf("got %v, want %v", got, Default)
	}
	got, err = Resolve(nil, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("non-root should have no caps, got %v", got)
	}
}

func TestResolveAddDrop(t *testing.T) {
	got, err := Resolve([]string{"CAP_SYS_ADMIN"}, []string{"CAP_NET_RAW"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c == names["NET_RAW"] {
			t.Fatal("CAP_NET_RAW should have been dropped")
		}
	}
	found := false
	for _, c := range got {
		if c == names["SYS_ADMIN"] {
			found = true
		}
	}
	if !found {
		t.Fatal("CAP_SYS_ADMIN should have been added")
	}
	if _, err := Resolve([]string{"NOPE"}, nil, 0); err == nil {
		t.Fatal("expected unknown capability error")
	}
	all, err := Resolve(nil, []string{"ALL"}, 0)
	if err != nil || len(all) != 0 {
		t.Fatalf("drop all: %v %v", all, err)
	}
	all, err = Resolve([]string{"ALL"}, nil, 1000)
	if err != nil || len(all) != lastCap+1 {
		t.Fatalf("add all: %d %v", len(all), err)
	}
}
