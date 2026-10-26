package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/atharva/pika/internal/network"
	"github.com/atharva/pika/internal/spec"
	"github.com/atharva/pika/internal/state"
)

func cmdNetwork(args []string) int {
	if len(args) == 0 {
		networkUsage()
		return 2
	}
	switch args[0] {
	case "create":
		return cmdNetworkCreate(args[1:])
	case "ls", "list":
		return cmdNetworkList(args[1:])
	case "inspect":
		return cmdNetworkInspect(args[1:])
	case "rm", "remove":
		return cmdNetworkRm(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "pika: unknown network command %q\n\n", args[0])
		networkUsage()
		return 2
	}
}

func networkUsage() {
	fmt.Fprint(os.Stderr, `Usage:
  pika network create [--dns IP] NAME
  pika network ls
  pika network inspect NAME
  pika network rm [-f] NAME...
`)
}

func cmdNetworkCreate(args []string) int {
	fs := newFlagSet("network create")
	var dns stringList
	fs.Var(&dns, "dns", "DNS server")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		networkUsage()
		return 2
	}
	name := fs.Arg(0)
	if _, err := network.Get(name); err == nil {
		fmt.Fprintf(os.Stderr, "pika: network %q already exists\n", name)
		return 1
	}
	if _, err := network.Create(name, dns); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	fmt.Println(name)
	return 0
}

func cmdNetworkList(args []string) int {
	if len(args) != 0 {
		networkUsage()
		return 2
	}
	list, err := network.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tDRIVER\tDNS\tCREATED")
	for _, def := range list {
		created := "-"
		if !def.Created.IsZero() {
			created = def.Created.Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", def.Name, def.Driver, strings.Join(def.DNS, ","), created)
	}
	w.Flush()
	return 0
}

func cmdNetworkInspect(args []string) int {
	if len(args) != 1 {
		networkUsage()
		return 2
	}
	def, err := network.Get(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	path := ""
	if def.Name != "bridge" {
		path = network.NetworksDir() + "/" + def.Name + ".json"
	}
	out := map[string]any{
		"Name":    def.Name,
		"Driver":  def.Driver,
		"DNS":     def.DNS,
		"Created": def.Created,
		"Builtin": def.Name == "bridge",
		"Path":    path,
	}
	data, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(data))
	return 0
}

func cmdNetworkRm(args []string) int {
	fs := newFlagSet("network rm")
	force := fs.Bool("f", false, "ignore missing networks")
	fs.BoolVar(force, "force", false, "ignore missing networks")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		networkUsage()
		return 2
	}
	root := state.DefaultRoot()
	code := 0
	for _, name := range fs.Args() {
		if name == "bridge" {
			fmt.Fprintln(os.Stderr, "pika: cannot remove the built-in bridge network")
			code = 1
			continue
		}
		if users := networkUsers(root, name); len(users) > 0 {
			fmt.Fprintf(os.Stderr, "pika: network %q is in use by container %s\n", name, users[0])
			code = 1
			continue
		}
		if err := network.Remove(name); err != nil {
			if *force && strings.Contains(err.Error(), "no such network") {
				continue
			}
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
			continue
		}
		fmt.Println(name)
	}
	return code
}

func networkUsers(root, name string) []string {
	list, err := state.List(root)
	if err != nil {
		return nil
	}
	var users []string
	for _, st := range list {
		c, err := spec.Load(state.Dir(root, st.ID))
		if err != nil {
			continue
		}
		if c.Network == name {
			users = append(users, st.ID)
		}
	}
	return users
}
