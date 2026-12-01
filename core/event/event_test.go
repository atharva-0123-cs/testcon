package event

import (
	"testing"
	"time"
)

func TestAppendAndRead(t *testing.T) {
	root := t.TempDir()
	code := 7
	if err := Append(root, Event{Action: "create", ID: "abc", Name: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := Append(root, Event{Action: "die", ID: "abc", ExitCode: &code}); err != nil {
		t.Fatal(err)
	}
	list, err := Read(root, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Action != "create" || list[1].ExitCode == nil || *list[1].ExitCode != 7 {
		t.Fatalf("events = %+v", list)
	}
	future := time.Now().Add(time.Hour)
	list, err = Read(root, future, time.Time{})
	if err != nil || len(list) != 0 {
		t.Fatalf("since filter = %+v, %v", list, err)
	}
}
