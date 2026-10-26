package main

import (
	"fmt"
	"os/exec"
	"time"
)

// forkhog is a test helper: it tries to create many children, tolerating
// EAGAIN, then stays alive so the cgroup can be inspected.
func main() {
	ok, failed := 0, 0
	for i := 0; i < 300; i++ {
		cmd := exec.Command("sleep", "300")
		if err := cmd.Start(); err != nil {
			failed++
		} else {
			ok++
		}
	}
	fmt.Printf("children started=%d failed=%d\n", ok, failed)
	time.Sleep(10 * time.Minute)
}
