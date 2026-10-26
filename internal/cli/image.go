package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/atharva/pika/internal/image"
	"github.com/atharva/pika/internal/state"
)

func cmdImage(args []string) int {
	if len(args) == 0 {
		imageUsage()
		return 2
	}
	switch args[0] {
	case "ls", "list":
		return cmdImages(args[1:])
	case "inspect":
		return cmdImageInspect(args[1:])
	case "prune":
		return cmdImagePrune(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "pika: unknown image command %q\n\n", args[0])
		imageUsage()
		return 2
	}
}

func imageUsage() {
	fmt.Fprint(os.Stderr, `Usage:
  pika image ls
  pika image inspect IMAGE
  pika image prune [-a]
`)
}

func cmdImageInspect(args []string) int {
	if len(args) != 1 {
		imageUsage()
		return 2
	}
	m, err := image.Get(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	fmt.Println(string(data))
	return 0
}

func cmdImagePrune(args []string) int {
	fs := newFlagSet("image prune")
	all := fs.Bool("a", false, "remove unused images as well")
	fs.BoolVar(all, "all", false, "remove unused images as well")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		imageUsage()
		return 2
	}
	root := state.DefaultRoot()
	if *all {
		list, err := image.List()
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		for _, m := range list {
			if imageUser(root, m.Ref) != "" {
				continue
			}
			if err := image.Remove(m.Ref); err != nil {
				fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			} else {
				fmt.Println(m.Ref)
			}
		}
	}
	if err := image.Prune(); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	return 0
}

func formatImageCreated(m *image.Meta) string {
	if m.Created.IsZero() {
		return "-"
	}
	return m.Created.Format("2006-01-02 15:04:05")
}
