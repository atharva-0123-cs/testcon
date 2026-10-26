package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// memhog is a test helper that allocates and touches N MiB of memory.
func main() {
	mib := 64
	if len(os.Args) > 1 {
		if n, err := strconv.Atoi(os.Args[1]); err == nil {
			mib = n
		}
	}
	fmt.Printf("allocating %d MiB\n", mib)
	buf := make([]byte, mib*1024*1024)
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = byte(i)
	}
	fmt.Println("allocation succeeded")
	time.Sleep(time.Second)
}
