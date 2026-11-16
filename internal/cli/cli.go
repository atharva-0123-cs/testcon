package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"text/template"
	"time"

	"github.com/atharva/pika/internal/cgroupfs"
	"github.com/atharva/pika/internal/idmap"
	"github.com/atharva/pika/internal/image"
	"github.com/atharva/pika/internal/network"
	"github.com/atharva/pika/internal/oci"
	"github.com/atharva/pika/internal/runtime"
	"github.com/atharva/pika/internal/runtime/conmon"
	"github.com/atharva/pika/internal/runtime/crun"
	"github.com/atharva/pika/internal/spec"
	"github.com/atharva/pika/internal/state"
	"github.com/atharva/pika/internal/storage"
)

// Version is the engine version.
const Version = "0.1.0"

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type volumeList []spec.Mount

func (v *volumeList) String() string { return fmt.Sprintf("%v", *v) }
func (v *volumeList) Set(s string) error {
	parts := strings.SplitN(s, ":", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("volume must be source:destination[:ro]")
	}
	mount := spec.Mount{Source: parts[0], Destination: parts[1]}
	if !strings.HasPrefix(mount.Destination, "/") {
		return fmt.Errorf("volume destination must be absolute: %s", mount.Destination)
	}
	if len(parts) == 3 {
		if parts[2] != "ro" {
			return fmt.Errorf("volume options must be ro")
		}
		mount.ReadOnly = true
	}
	if filepath.IsAbs(mount.Source) || strings.HasPrefix(mount.Source, ".") {
		// Bind mount.
	} else {
		if !storage.ValidVolumeName(mount.Source) {
			return fmt.Errorf("invalid volume name %q", mount.Source)
		}
		mount.Volume = mount.Source
		mount.Source = ""
	}
	*v = append(*v, mount)
	return nil
}

type mountList []spec.Mount

func (m *mountList) String() string { return fmt.Sprintf("%v", *m) }
func (m *mountList) Set(v string) error {
	parts := strings.SplitN(v, ":", 3)
	if len(parts) < 2 {
		return fmt.Errorf("mount must be source:destination[:ro]")
	}
	mount := spec.Mount{Source: parts[0], Destination: parts[1]}
	if len(parts) == 3 && parts[2] == "ro" {
		mount.ReadOnly = true
	}
	*m = append(*m, mount)
	return nil
}

// Run dispatches a normal CLI invocation.
func Run(args []string) int {
	return runCLI(args)
}

func usage(w io.Writer) {
	fmt.Fprint(w, `pika - a small container engine

Usage:
  pika run [options] --rootfs DIR -- COMMAND [ARGS...]
  pika run [options] IMAGE [COMMAND [ARGS...]]
  pika create [options] --rootfs DIR -- COMMAND [ARGS...]
  pika create [options] IMAGE [COMMAND [ARGS...]]
  pika start ID
  pika restart ID
  pika ps [-a]
  pika logs [-f] ID
  pika attach [-i] ID
  pika inspect [-f TEMPLATE] ID
  pika stop [-t SECONDS] ID
  pika kill [-s SIGNAL] ID
  pika rm [-f] ID
  pika exec [-it] ID -- COMMAND [ARGS...]
  pika container run [options] IMAGE [COMMAND [ARGS...]]
  pika container create [options] IMAGE [COMMAND [ARGS...]]
  pika container ps|ls|list [-a]
  pika container inspect [-f TEMPLATE] ID
  pika container start ID
  pika container restart ID
  pika container stop [-t SECONDS] ID
  pika container kill [-s SIGNAL] ID
  pika container rm [-f] ID
  pika container logs [-f] ID
  pika container exec [-it] ID -- COMMAND [ARGS...]
  pika container attach [-i] ID
  pika container stats [--no-stream] [ID...]
  pika pull [-f] IMAGE
  pika images [ls|list]
  pika image ls|list
  pika image inspect IMAGE
  pika image pull [-f] IMAGE
  pika image rm|remove [-f] IMAGE...
  pika image prune [-a]
  pika image import TARBALL [NAME]
  pika rmi [-f] IMAGE
  pika import TARBALL [NAME]
  pika volume create NAME
  pika volume ls
  pika volume inspect NAME
  pika volume rm [-f] NAME...
  pika network create [--dns IP] NAME
  pika network ls
  pika network inspect NAME
  pika network rm [-f] NAME...
  pika stats [--no-stream] [ID...]
  pika events [--since DURATION] [--until DURATION] [--follow]
  pika generate systemd [--name] [--files] ID...
  pika version
  pika help

Common run/create options:
  --rootfs PATH          use an existing rootfs instead of an image
  --name NAME            container name
  --hostname NAME        UTS hostname (default pika-<id>)
  --memory SIZE          memory limit (64m, 1g, bytes)
  --memory-swap SIZE     memory+swap limit (0 disables swap)
  --cpus FLOAT           CPU quota (0.5 = half a CPU)
  --cpu-shares N         relative CPU weight
  --pids-limit N         maximum number of processes
  --mount SRC:DST[:ro]   bind mount (repeatable)
  -v, --volume SPEC      named volume or bind mount SRC:DST[:ro] (repeatable)
  --network NAME         user-defined rootless network (implies bridge)
  --restart POLICY       no, always, unless-stopped, on-failure[:max]
  --health-cmd CMD        health check command run via /bin/sh -c
  --health-interval SEC   health check interval (default 30)
  --health-timeout SEC    health check timeout (default 30)
  --health-retries N      failures before unhealthy (default 3)
  --health-start-period SEC  health check grace period
  -e, --env KEY=VALUE    environment variable (repeatable)
  --user UID[:GID]       numeric user inside the container
  --cap-add CAP          add a capability (repeatable, ALL allowed)
  --cap-drop CAP         drop a capability (repeatable, ALL allowed)
  --security-opt OPT     security option (seccomp=unconfined)
  --oom-score-adj N      OOM killer score adjustment
  --uidmap MAP           uid mapping containerID:hostID:size (repeatable)
  --gidmap MAP           gid mapping containerID:hostID:size (repeatable)
  --cgroup-manager MGR   auto, cgroupfs, or systemd
  --net none|host|bridge network mode (default none; bridge is rootless)
  -p, --publish SPEC     publish port (repeatable; requires rootless --net bridge)
  --dns IP               nameserver (repeatable)
  --rootless             run in rootless mode
  -t, --tty              allocate a pseudo-terminal
  -i, --interactive      keep stdin attached
  -d, --detach           run in the background
  --rm                   remove the foreground container when it exits
  --read-only            remount the rootfs read-only
  --stop-timeout SECONDS graceful stop budget (default 10)
`)
}

type runOptions struct {
	rootfs            string
	name              string
	hostname          string
	memory            string
	memorySwap        string
	cpus              float64
	cpuShares         int64
	pidsLimit         int64
	mounts            mountList
	volumes           volumeList
	network           string
	restart           string
	healthCmd         string
	healthInterval    int
	healthTimeout     int
	healthRetries     int
	healthStartPeriod int
	noHealthcheck     bool
	env               stringList
	user              string
	capAdd            stringList
	capDrop           stringList
	securityOpts      stringList
	oomScoreAdj       int
	uidMaps           stringList
	gidMaps           stringList
	cgroupManager     string
	netMode           string
	ports             stringList
	dns               stringList
	rootless          bool
	tty               bool
	interactive       bool
	detach            bool
	remove            bool
	readOnly          bool
	stopTimeout       int
}

func (o *runOptions) register(fs *flagSet) {
	fs.StringVar(&o.rootfs, "rootfs", "", "root filesystem directory")
	fs.StringVar(&o.name, "name", "", "container name")
	fs.StringVar(&o.hostname, "hostname", "", "container hostname")
	fs.StringVar(&o.memory, "memory", "", "memory limit")
	fs.StringVar(&o.memorySwap, "memory-swap", "", "memory+swap limit")
	fs.Float64Var(&o.cpus, "cpus", 0, "CPU quota")
	fs.Int64Var(&o.cpuShares, "cpu-shares", 0, "CPU shares")
	fs.Int64Var(&o.pidsLimit, "pids-limit", 0, "process limit")
	fs.Var(&o.mounts, "mount", "bind mount source:destination[:ro]")
	fs.Var(&o.volumes, "volume", "volume or bind mount source:destination[:ro]")
	fs.Var(&o.volumes, "v", "volume or bind mount source:destination[:ro]")
	fs.StringVar(&o.network, "network", "", "user-defined network")
	fs.StringVar(&o.restart, "restart", "no", "restart policy")
	fs.StringVar(&o.healthCmd, "health-cmd", "", "health check command")
	fs.IntVar(&o.healthInterval, "health-interval", 30, "health check interval seconds")
	fs.IntVar(&o.healthTimeout, "health-timeout", 30, "health check timeout seconds")
	fs.IntVar(&o.healthRetries, "health-retries", 3, "health check retries")
	fs.IntVar(&o.healthStartPeriod, "health-start-period", 0, "health check start period seconds")
	fs.BoolVar(&o.noHealthcheck, "no-healthcheck", false, "disable the health check")
	fs.Var(&o.env, "env", "environment variable")
	fs.Var(&o.env, "e", "environment variable")
	fs.StringVar(&o.user, "user", "", "numeric uid[:gid]")
	fs.Var(&o.capAdd, "cap-add", "add capability")
	fs.Var(&o.capDrop, "cap-drop", "drop capability")
	fs.Var(&o.securityOpts, "security-opt", "security option")
	fs.IntVar(&o.oomScoreAdj, "oom-score-adj", 0, "OOM score adjustment")
	fs.Var(&o.uidMaps, "uidmap", "uid mapping containerID:hostID:size")
	fs.Var(&o.gidMaps, "gidmap", "gid mapping containerID:hostID:size")
	fs.StringVar(&o.cgroupManager, "cgroup-manager", "auto", "cgroup manager: auto, cgroupfs, systemd")
	fs.StringVar(&o.netMode, "net", "none", "network mode: none, host, bridge")
	fs.Var(&o.ports, "publish", "publish port [hostIP:]hostPort:containerPort[/udp]")
	fs.Var(&o.ports, "p", "publish port [hostIP:]hostPort:containerPort[/udp]")
	fs.Var(&o.dns, "dns", "nameserver")
	fs.BoolVar(&o.rootless, "rootless", false, "use a user namespace")
	fs.BoolVar(&o.tty, "tty", false, "allocate a pty")
	fs.BoolVar(&o.tty, "t", false, "allocate a pty")
	fs.BoolVar(&o.interactive, "interactive", false, "attach stdin")
	fs.BoolVar(&o.interactive, "i", false, "attach stdin")
	fs.BoolVar(&o.detach, "detach", false, "run in background")
	fs.BoolVar(&o.detach, "d", false, "run in background")
	fs.BoolVar(&o.remove, "rm", false, "remove on exit")
	fs.BoolVar(&o.readOnly, "read-only", false, "read-only rootfs")
	fs.IntVar(&o.stopTimeout, "stop-timeout", 10, "graceful stop seconds")
}

func cmdRun(args []string) int {
	var o runOptions
	fs := newFlagSet("run")
	o.register(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.remove && o.detach {
		fmt.Fprintln(os.Stderr, "pika: --rm is only supported for foreground run")
		return 2
	}
	_, dir, err := createContainer(&o, fs.Args())
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	root := filepath.Dir(dir)
	id := filepath.Base(dir)
	for {
		code, err := startContainer(root, id, !o.detach, o.detach)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			_ = destroyContainer(root, id)
			return 1
		}
		if o.detach {
			return code
		}
		c, err := spec.Load(dir)
		if err != nil || c.Remove || !shouldRestart(c, code) {
			return code
		}
		c.RestartCount++
		_ = c.Save(dir)
		recordEvent(root, "restart", &state.State{ID: id, Name: c.Name}, nil)
		if err := prepareRestart(root, id); err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
	}
}

func cmdCreate(args []string) int {
	var o runOptions
	fs := newFlagSet("create")
	o.register(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.remove {
		fmt.Fprintln(os.Stderr, "pika: --rm is only supported for foreground run")
		return 2
	}
	c, dir, err := createContainer(&o, fs.Args())
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	bundle, err := oci.Build(dir, c)
	if err != nil {
		_ = destroyContainer(state.DefaultRoot(), c.ID)
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	mon, err := startMonitor(state.DefaultRoot(), dir, c, false)
	if err != nil {
		_ = destroyContainer(state.DefaultRoot(), c.ID)
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if err := state.Update(state.DefaultRoot(), c.ID, func(s *state.State) error {
		s.Runtime = "crun"
		s.RuntimeID = c.ID
		s.Bundle = bundle
		s.PIDFile = state.PIDPath(dir)
		s.LogPath = state.LogPath(dir)
		s.InitPid = mon.PID
		s.MonitorPid = mon.ConmonPID
		s.NetNS = c.NetNSPath
		s.PastaPID = readPID(filepath.Join(dir, "pasta.pid"))
		return nil
	}); err != nil {
		mon.Release()
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	mon.Release()
	recordEvent(state.DefaultRoot(), "create", &state.State{ID: c.ID, Name: c.Name}, nil)
	ensureSupervisor(state.DefaultRoot(), c.ID, false)
	fmt.Println(c.ID)
	return 0
}

func startMonitor(root, dir string, c *spec.Config, attachStdin bool) (*conmon.Monitor, error) {
	rt, err := crun.New(root)
	if err != nil {
		return nil, err
	}
	var netOpts *conmon.NetworkOptions
	if c.NetMode == "bridge" && c.NetNSPath != "" {
		netOpts = &conmon.NetworkOptions{
			NetNSPath:    c.NetNSPath,
			PastaPIDFile: filepath.Join(dir, "pasta.pid"),
			PastaLogPath: filepath.Join(dir, "pasta.log"),
			Ports:        c.Ports,
		}
	}
	return conmon.Start(context.Background(), conmon.Options{
		Runtime:       rt.Binary(),
		RuntimeRoot:   filepath.Join(root, "crun"),
		Bundle:        oci.BundleDir(dir),
		ID:            c.ID,
		Name:          c.Name,
		PIDFile:       state.PIDPath(dir),
		ConmonPIDFile: state.ConmonPIDPath(dir),
		LogPath:       state.LogPath(dir),
		SocketDir:     state.SocketDir(dir),
		ExitDir:       state.ExitDir(dir),
		TTY:           c.TTY,
		Stdin:         c.Interactive || attachStdin,
		Network:       netOpts,
		UserNamespace: c.Rootless && (c.UID != 0 || c.GID != 0),
		SystemdCgroup: c.CgroupManager == "systemd",
	})
}

type flagSet struct {
	*flag.FlagSet
}

func (fs *flagSet) Parse(args []string) error {
	return fs.FlagSet.Parse(expandShortFlags(fs.FlagSet, args))
}

func newFlagSet(name string) *flagSet {
	fs := flag.NewFlagSet("pika "+name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: pika %s [options]\n", name)
		fs.PrintDefaults()
	}
	return &flagSet{fs}
}

// expandShortFlags splits combined single-letter flags such as -it into -i -t.
// Parsing stops at the first positional argument or --, matching flag.FlagSet.
func expandShortFlags(fs *flag.FlagSet, args []string) []string {
	out := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			return append(out, args[i:]...)
		}
		if len(arg) < 3 || arg[0] != '-' || arg[1] == '-' {
			if len(arg) > 0 && arg[0] != '-' {
				return append(out, args[i:]...)
			}
			out = append(out, arg)
			continue
		}
		var expanded []string
		ok := true
		for j := 1; j < len(arg); j++ {
			name := arg[j : j+1]
			f := fs.Lookup(name)
			if f == nil {
				ok = false
				break
			}
			isBool := false
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
				isBool = b.IsBoolFlag()
			}
			if isBool {
				expanded = append(expanded, "-"+name)
				continue
			}
			expanded = append(expanded, "-"+name)
			if rest := arg[j+1:]; rest != "" {
				expanded = append(expanded, rest)
			}
			break
		}
		if !ok {
			out = append(out, arg)
			continue
		}
		out = append(out, expanded...)
	}
	return out
}

func resolveMounts(store *storage.Store, binds *mountList, volumes *volumeList) ([]spec.Mount, error) {
	out := make([]spec.Mount, 0, len(*binds)+len(*volumes))
	seen := map[string]bool{}
	add := func(m spec.Mount) error {
		dst := filepath.Clean("/" + m.Destination)
		if seen[dst] {
			return fmt.Errorf("duplicate mount destination %s", dst)
		}
		seen[dst] = true
		out = append(out, m)
		return nil
	}
	for _, m := range *binds {
		if err := add(m); err != nil {
			return nil, err
		}
	}
	for _, m := range *volumes {
		if m.Volume != "" {
			path, err := store.CreateVolume(m.Volume)
			if err != nil {
				return nil, err
			}
			m.Source = path
		}
		if err := add(m); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func createContainer(o *runOptions, pos []string) (*spec.Config, string, error) {
	for len(pos) > 0 && pos[0] == "--" {
		pos = pos[1:]
	}
	root := state.DefaultRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, "", err
	}
	id, err := state.NewID()
	if err != nil {
		return nil, "", err
	}
	dir := state.Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	success := false
	var storageMount *storage.ContainerMount
	store := storage.New(storage.DefaultRoot())
	defer func() {
		if !success {
			if storageMount != nil {
				_ = store.RemoveContainer(id)
			}
			os.RemoveAll(dir)
		}
	}()

	rootfs := o.rootfs
	rootless := o.rootless || os.Geteuid() != 0
	imageRef := ""
	var meta *image.Meta
	var cmdArgs []string
	var env []string
	cwd := "/"
	user := o.user

	if rootfs == "" {
		if len(pos) == 0 {
			return nil, "", errors.New("either --rootfs or an image reference is required")
		}
		imageRef = pos[0]
		cmdArgs = pos[1:]
		if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
			cmdArgs = cmdArgs[1:]
		}
		meta, err = image.Resolve(imageRef)
		if err != nil {
			if !errors.Is(err, image.ErrNotFound) || image.IsID(imageRef) {
				return nil, "", err
			}
			meta, err = image.Pull(imageRef, false, os.Stderr)
			if err != nil {
				return nil, "", err
			}
		}
		imageRef = meta.Ref
		if user == "" && meta.User != "" {
			user = meta.User
		}
		mount, err := store.CreateContainer(id, meta.Digest, len(o.uidMaps) > 0)
		if err != nil {
			return nil, "", fmt.Errorf("prepare container storage: %w", err)
		}
		storageMount = mount
		rootfs = mount.Rootfs
		env = append(env, meta.Env...)
		if cwd == "/" && meta.WorkingDir != "" {
			cwd = meta.WorkingDir
		}
		if len(cmdArgs) == 0 {
			cmdArgs = append(append([]string{}, meta.Entrypoint...), meta.Cmd...)
		}
		if len(cmdArgs) == 0 {
			cmdArgs = []string{"/bin/sh"}
		}
	} else {
		abs, err := filepath.Abs(rootfs)
		if err != nil {
			return nil, "", err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return nil, "", fmt.Errorf("rootfs %s is not a directory", rootfs)
		}
		rootfs = abs
		cmdArgs = pos
		if len(cmdArgs) == 0 {
			return nil, "", errors.New("no command specified; use -- COMMAND")
		}
	}

	env = mergeEnv(env, o.env)
	uid, gid, err := spec.ParseUser(user)
	if err != nil {
		// Image metadata may contain a name; fall back to root.
		if o.user != "" {
			return nil, "", err
		}
		uid, gid = 0, 0
	}

	mem, err := spec.ParseBytes(o.memory)
	if err != nil {
		return nil, "", err
	}
	swap, err := spec.ParseBytes(o.memorySwap)
	if err != nil {
		return nil, "", err
	}
	netMode := o.netMode
	switch netMode {
	case "", "none":
		netMode = "none"
	case "host", "bridge":
	default:
		return nil, "", fmt.Errorf("invalid network mode %q", netMode)
	}
	if netMode == "bridge" && !rootless {
		return nil, "", errors.New("rootful bridge networking is not supported; use --net none or host")
	}
	if len(o.ports) > 0 && netMode != "bridge" {
		return nil, "", errors.New("publishing ports requires --net bridge")
	}
	if err := network.ValidatePorts(o.ports); err != nil {
		return nil, "", err
	}
	networkName := ""
	netNSPath := ""
	dns := []string(o.dns)
	if o.network != "" {
		if o.netMode != "" && o.netMode != "none" && o.netMode != "bridge" {
			return nil, "", errors.New("--network cannot be combined with --net " + o.netMode)
		}
		def, err := network.Get(o.network)
		if err != nil {
			return nil, "", err
		}
		if !rootless {
			return nil, "", errors.New("user-defined networks require rootless mode")
		}
		netMode = "bridge"
		networkName = o.network
		dns = append(append([]string{}, def.DNS...), dns...)
	} else if netMode == "bridge" {
		networkName = "bridge"
	}
	if netMode == "bridge" {
		dns = dedupeStrings(dns)
		if len(dns) == 0 {
			dns = []string{"169.254.1.1"}
		}
		netNSPath = state.NetNSPath(root, id)
		if err := os.MkdirAll(state.NetNSDir(root), 0o700); err != nil {
			return nil, "", err
		}
	}
	name := o.name
	if name == "" {
		name = id[:12]
	}
	list, _ := state.List(root)
	for _, st := range list {
		if st.Name == name {
			return nil, "", fmt.Errorf("container name %q already in use", name)
		}
	}
	hostname := o.hostname
	if hostname == "" {
		hostname = "pika-" + id[:12]
	}
	stopTimeout := o.stopTimeout
	if stopTimeout <= 0 {
		stopTimeout = 10
	}
	uidMaps, err := idmap.Parse(o.uidMaps)
	if err != nil {
		return nil, "", err
	}
	gidMaps, err := idmap.Parse(o.gidMaps)
	if err != nil {
		return nil, "", err
	}
	if (len(uidMaps) == 0) != (len(gidMaps) == 0) {
		return nil, "", errors.New("--uidmap and --gidmap must be used together")
	}
	if len(uidMaps) > 0 {
		if !idmap.Covers(uidMaps, uid) {
			return nil, "", fmt.Errorf("uidmap does not map container uid %d", uid)
		}
		if !idmap.Covers(gidMaps, gid) {
			return nil, "", fmt.Errorf("gidmap does not map container gid %d", gid)
		}
		wrapped := rootless && (netMode == "bridge" || uid != 0 || gid != 0)
		if wrapped {
			subuid, err := idmap.SubRanges("/etc/subuid", os.Geteuid())
			if err != nil && !os.IsNotExist(err) {
				return nil, "", err
			}
			subgid, err := idmap.SubRanges("/etc/subgid", os.Geteuid())
			if err != nil && !os.IsNotExist(err) {
				return nil, "", err
			}
			uidMaps, err = idmap.Translate(uidMaps, uint32(os.Geteuid()), subuid)
			if err != nil {
				return nil, "", err
			}
			gidMaps, err = idmap.Translate(gidMaps, uint32(os.Getegid()), subgid)
			if err != nil {
				return nil, "", err
			}
		}
	}
	cgroupManager, cgroupsPath, err := resolveCgroups(rootless, o.cgroupManager, id)
	if err != nil {
		return nil, "", err
	}
	restartPolicy, restartMax, err := spec.ParseRestartPolicy(o.restart)
	if err != nil {
		return nil, "", err
	}
	if o.remove && restartPolicy != "no" {
		return nil, "", errors.New("--rm cannot be combined with a restart policy")
	}
	var healthcheck *spec.Healthcheck
	if o.healthCmd != "" && !o.noHealthcheck {
		if o.healthInterval <= 0 || o.healthTimeout <= 0 || o.healthRetries <= 0 || o.healthStartPeriod < 0 {
			return nil, "", errors.New("health intervals and retries must be positive")
		}
		healthcheck = &spec.Healthcheck{
			Command:     o.healthCmd,
			Interval:    o.healthInterval,
			Timeout:     o.healthTimeout,
			StartPeriod: o.healthStartPeriod,
			Retries:     o.healthRetries,
		}
	}
	seccompOff := false
	for _, opt := range o.securityOpts {
		switch strings.ToLower(strings.TrimSpace(opt)) {
		case "seccomp=unconfined":
			seccompOff = true
		default:
			return nil, "", fmt.Errorf("unknown security option %q", opt)
		}
	}

	mounts, err := resolveMounts(store, &o.mounts, &o.volumes)
	if err != nil {
		return nil, "", err
	}
	cfg := &spec.Config{
		ID:            id,
		Name:          name,
		Rootfs:        rootfs,
		Args:          cmdArgs,
		Env:           env,
		Cwd:           cwd,
		Hostname:      hostname,
		User:          user,
		UID:           uid,
		GID:           gid,
		TTY:           o.tty,
		Interactive:   o.interactive,
		ReadOnly:      o.readOnly,
		Detach:        o.detach,
		Remove:        o.remove,
		Rootless:      rootless,
		CapAdd:        []string(o.capAdd),
		CapDrop:       []string(o.capDrop),
		SeccompOff:    seccompOff,
		OOMScoreAdj:   o.oomScoreAdj,
		UIDMaps:       uidMaps,
		GIDMaps:       gidMaps,
		CgroupManager: cgroupManager,
		CgroupsPath:   cgroupsPath,
		Mounts:        mounts,
		Resources: spec.Resources{
			MemoryBytes: mem,
			MemorySwap:  swap,
			CPUs:        o.cpus,
			CPUShares:   o.cpuShares,
			PidsLimit:   o.pidsLimit,
		},
		NetMode:       netMode,
		Network:       networkName,
		NetNSPath:     netNSPath,
		Ports:         []string(o.ports),
		DNS:           dns,
		Image:         imageRef,
		RestartPolicy: restartPolicy,
		RestartMax:    restartMax,
		Healthcheck:   healthcheck,
		StopTimeout:   stopTimeout,
		Created:       time.Now(),
	}
	if err := cfg.Save(dir); err != nil {
		return nil, "", err
	}
	st := &state.State{
		ID:        id,
		Name:      name,
		Status:    state.StatusCreated,
		Runtime:   "crun",
		RuntimeID: id,
		Bundle:    oci.BundleDir(dir),
		PIDFile:   state.PIDPath(dir),
		LogPath:   state.LogPath(dir),
		Created:   time.Now(),
	}
	if storageMount != nil {
		st.StorageRoot = store.Root
		st.StorageDriver = storageMount.Driver
		st.Snapshot = meta.Snapshot
	}
	if err := state.Save(dir, st); err != nil {
		return nil, "", err
	}
	recordEvent(root, "create", st, nil)
	success = true
	return cfg, dir, nil
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, value := range in {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func mergeEnv(base []string, extra []string) []string {
	order := []string{}
	values := map[string]string{}
	for _, e := range append(append([]string{}, base...), extra...) {
		kv := strings.SplitN(e, "=", 2)
		if len(kv) != 2 {
			continue
		}
		if _, ok := values[kv[0]]; !ok {
			order = append(order, kv[0])
		}
		values[kv[0]] = kv[1]
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+values[k])
	}
	return out
}

func cmdStart(args []string) int {
	fs := newFlagSet("start")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if st.Status == state.StatusRunning {
		fmt.Fprintf(os.Stderr, "pika: container %s is already running\n", st.ID)
		return 1
	}
	dir := state.Dir(root, st.ID)
	c, err := spec.Load(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if _, err := oci.Build(dir, c); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	rt, err := crun.New(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	ctx := context.Background()
	monitorPid := st.MonitorPid
	if monitorPid == 0 || !state.Alive(monitorPid) {
		stopSupervisor(root, st.ID)
		cleanupNetwork(st, dir)
		_ = os.Remove(state.NoRestartPath(dir))
		_ = rt.Delete(ctx, st.ID, true)
		_ = os.Remove(state.PIDPath(dir))
		_ = os.Remove(filepath.Join(state.ExitDir(dir), st.ID))
		c.RestartCount = 0
		_ = c.Save(dir)
		mon, err := startMonitor(root, dir, c, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		monitorPid = mon.ConmonPID
		mon.Release()
	}
	if err := rt.Start(ctx, st.ID); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	pid := state.PidFromFile(dir)
	if cur, err := rt.State(ctx, st.ID); err == nil && cur.PID > 0 {
		pid = cur.PID
	}
	_ = os.Remove(state.NoRestartPath(dir))
	_ = state.Update(root, st.ID, func(s *state.State) error {
		s.Status = state.StatusRunning
		s.Runtime = "crun"
		s.RuntimeID = st.ID
		s.Bundle = oci.BundleDir(dir)
		s.PIDFile = state.PIDPath(dir)
		s.LogPath = state.LogPath(dir)
		s.InitPid = pid
		s.MonitorPid = monitorPid
		s.NetNS = c.NetNSPath
		s.PastaPID = readPID(filepath.Join(dir, "pasta.pid"))
		s.ExitCode = 0
		s.Error = ""
		s.Started = time.Now()
		return nil
	})
	recordEvent(root, "start", &state.State{ID: st.ID, Name: st.Name}, nil)
	ensureSupervisor(root, st.ID, false)
	fmt.Printf("%s\n", st.ID)
	return 0
}

func resolveCgroups(rootless bool, manager, id string) (string, string, error) {
	switch manager {
	case "", "auto":
		if rootless && systemdAvailable() {
			manager = "systemd"
		} else {
			manager = "cgroupfs"
		}
	case "cgroupfs", "systemd":
	default:
		return "", "", fmt.Errorf("invalid cgroup manager %q", manager)
	}
	if manager == "systemd" {
		slice := "system.slice"
		if rootless {
			slice = "user.slice"
		}
		return manager, slice + ":pika:" + id, nil
	}
	if rootless {
		return manager, "", nil
	}
	return manager, "pika/" + id, nil
}

func systemdAvailable() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return false
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", os.Geteuid())
	}
	_, err := os.Stat(filepath.Join(runtimeDir, "systemd/private"))
	return err == nil
}

func userNeedsMappedIDs(user string) bool {
	uid, gid, err := spec.ParseUser(user)
	if err != nil {
		return false
	}
	return uid != 0 || gid != 0
}

// startContainer builds an OCI bundle and runs it through crun.
func startContainer(root, id string, foreground, detach bool) (int, error) {
	dir := state.Dir(root, id)
	c, err := spec.Load(dir)
	if err != nil {
		return 1, err
	}
	bundle, err := oci.Build(dir, c)
	if err != nil {
		return 1, err
	}
	ctx := context.Background()
	pidFile := state.PIDPath(dir)
	_ = os.Remove(pidFile)

	mon, err := startMonitor(root, dir, c, foreground)
	if err != nil {
		return 1, err
	}
	rt, err := crun.New(root)
	if err != nil {
		mon.Release()
		return 1, err
	}

	if detach {
		if err := rt.Start(ctx, id); err != nil {
			_ = rt.Delete(ctx, id, true)
			mon.Release()
			return 1, err
		}
		if err := state.Update(root, id, func(s *state.State) error {
			s.Status = state.StatusRunning
			s.Runtime = "crun"
			s.RuntimeID = id
			s.Bundle = bundle
			s.PIDFile = pidFile
			s.LogPath = state.LogPath(dir)
			s.InitPid = mon.PID
			s.MonitorPid = mon.ConmonPID
			s.NetNS = c.NetNSPath
			s.PastaPID = readPID(filepath.Join(dir, "pasta.pid"))
			s.ExitCode = 0
			s.Error = ""
			s.Started = time.Now()
			return nil
		}); err != nil {
			mon.Release()
			return 1, err
		}
		mon.Release()
		recordEvent(root, "start", &state.State{ID: id, Name: c.Name}, nil)
		ensureSupervisor(root, id, false)
		fmt.Println(id)
		return 0, nil
	}

	conn, err := conmon.DialAttach(mon.Bundle)
	if err != nil {
		_ = rt.Delete(ctx, id, true)
		mon.Release()
		return 1, err
	}
	if err := rt.Start(ctx, id); err != nil {
		_ = conn.Close()
		_ = rt.Delete(ctx, id, true)
		mon.Release()
		return 1, err
	}
	_ = state.Update(root, id, func(s *state.State) error {
		s.Status = state.StatusRunning
		s.Runtime = "crun"
		s.RuntimeID = id
		s.Bundle = bundle
		s.PIDFile = pidFile
		s.LogPath = state.LogPath(dir)
		s.InitPid = mon.PID
		s.MonitorPid = mon.ConmonPID
		s.NetNS = c.NetNSPath
		s.PastaPID = readPID(filepath.Join(dir, "pasta.pid"))
		s.ExitCode = 0
		s.Error = ""
		s.Started = time.Now()
		return nil
	})
	ensureSupervisor(root, id, true)
	attachErr := conmon.StreamAttach(conn, c.Interactive, os.Stdin, os.Stdout, os.Stderr)
	code, waitErr := mon.Wait()
	if waitErr != nil && code < 0 {
		code = 1
	}
	_ = state.Update(root, id, func(s *state.State) error {
		s.Status = state.StatusStopped
		s.ExitCode = code
		s.Finished = time.Now()
		if attachErr != nil {
			s.Error = attachErr.Error()
		}
		return nil
	})
	recordEvent(root, "die", &state.State{ID: id, Name: c.Name, ExitCode: code}, &code)
	stopSupervisor(root, id)
	if c.Remove {
		_ = destroyContainer(root, id)
	}
	return code, nil
}

func destroyContainer(root, id string) error {
	dir := state.Dir(root, id)
	st, loadErr := state.Load(root, id)
	cleanupNetwork(st, dir)
	if loadErr == nil {
		if err := cleanupStorage(st); err != nil {
			return fmt.Errorf("clean storage for %s: %w", id, err)
		}
	}
	if err := state.Delete(root, id); err != nil {
		return err
	}
	return os.RemoveAll(state.Dir(root, id))
}

func cleanupNetwork(st *state.State, dir string) {
	netns := ""
	if st != nil {
		netns = st.NetNS
	}
	if netns == "" {
		if c, err := spec.Load(dir); err == nil {
			netns = c.NetNSPath
		}
	}
	pidfile := filepath.Join(dir, "pasta.pid")
	pid := readPID(pidfile)
	if pid == 0 && st != nil {
		pid = st.PastaPID
	}
	if pid > 0 && pastaProcess(pid, pidfile) {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for i := 0; i < 20 && pastaProcess(pid, pidfile); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if pastaProcess(pid, pidfile) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	if netns != "" {
		_ = os.Remove(netns)
	}
}

func pastaProcess(pid int, pidfile string) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	cmdline := strings.ReplaceAll(string(data), "\x00", " ")
	return strings.Contains(cmdline, "pasta") && strings.Contains(cmdline, pidfile)
}

func cleanupStorage(st *state.State) error {
	if st == nil {
		return nil
	}
	root := st.StorageRoot
	if root == "" {
		root = storage.DefaultRoot()
	}
	return storage.New(root).RemoveContainer(st.ID)
}

func readPID(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid
}

func readExitCode(root string, st *state.State) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(state.ExitDir(state.Dir(root, st.ID)), st.ID))
	if err != nil {
		return 0, false
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, false
	}
	return code, true
}

func cmdPS(args []string) int {
	fs := newFlagSet("ps")
	all := fs.Bool("a", false, "show stopped containers")
	fs.BoolVar(all, "all", false, "show stopped containers")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root := state.DefaultRoot()
	reconcileContainers(root)
	list, err := state.List(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CONTAINER ID\tIMAGE\tCOMMAND\tCREATED\tSTATUS\tPORTS\tNAMES")
	for _, st := range list {
		if !*all && st.Status != state.StatusRunning {
			continue
		}
		imageRef := "-"
		command := "-"
		ports := ""
		created := st.Created
		if c, err := spec.Load(state.Dir(root, st.ID)); err == nil {
			if c.Image != "" {
				imageRef = formatImageRef(c.Image)
			}
			if len(c.Args) > 0 {
				command = strings.Join(c.Args, " ")
			}
			ports = formatPorts(c.Ports)
			if !c.Created.IsZero() {
				created = c.Created
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			shortID(st.ID), imageRef, command, formatAge(created), containerStatus(st), ports, st.Name)
	}
	w.Flush()
	return 0
}

func containerStatus(st *state.State) string {
	switch st.Status {
	case state.StatusRunning:
		started := st.Started
		if started.IsZero() {
			started = st.Created
		}
		status := "Up " + formatUptime(started)
		if st.Health != "" && st.Health != "none" {
			status += " (" + st.Health + ")"
		}
		return status
	case state.StatusCreated:
		return "Created"
	case state.StatusStopped:
		finished := st.Finished
		if finished.IsZero() {
			finished = st.Created
		}
		return fmt.Sprintf("Exited (%d) %s", st.ExitCode, formatAge(finished))
	default:
		return st.Status
	}
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func cmdLogs(args []string) int {
	fs := newFlagSet("logs")
	follow := fs.Bool("f", false, "follow output")
	fs.BoolVar(follow, "follow", false, "follow output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	path := state.LogPath(state.Dir(root, st.ID))
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	defer f.Close()
	_, _ = io.Copy(os.Stdout, f)
	if !*follow {
		return 0
	}
	for {
		n, _ := io.Copy(os.Stdout, f)
		if n > 0 {
			continue
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func cmdInspect(args []string) int {
	fs := newFlagSet("inspect")
	format := fs.String("format", "", "Go template for selected output")
	fs.StringVar(format, "f", "", "Go template for selected output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	reconcileContainers(root)
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	dir := state.Dir(root, st.ID)
	c, _ := spec.Load(dir)
	out := map[string]any{"State": st, "Config": c}
	if cg := readCgroup(st); len(cg) > 0 {
		out["Cgroup"] = cg
	}
	if rt, err := crun.New(root); err == nil {
		if ociState, err := rt.State(context.Background(), st.ID); err == nil {
			out["OCIRuntime"] = ociState
		}
	}
	if *format != "" {
		tmpl, err := template.New("inspect").Funcs(template.FuncMap{
			"json": func(v any) string {
				data, _ := json.Marshal(v)
				return string(data)
			},
			"join":  strings.Join,
			"lower": strings.ToLower,
			"upper": strings.ToUpper,
		}).Parse(*format)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		if err := tmpl.Execute(os.Stdout, out); err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		fmt.Println()
		return 0
	}
	data, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(data))
	return 0
}

func readCgroup(st *state.State) map[string]string {
	entries := []string{"cpu.stat", "memory.current", "memory.events", "pids.current", "pids.events"}
	if st != nil && st.InitPid > 0 {
		if out := cgroupfs.ReadFiles(st.InitPid, entries); len(out) > 0 {
			return out
		}
	}
	dir := filepath.Join("/sys/fs/cgroup", "pika", st.ID)
	out := map[string]string{}
	for _, name := range entries {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			out[name] = string(data)
		}
	}
	return out
}

func cmdStop(args []string) int {
	fs := newFlagSet("stop")
	timeout := fs.Int("t", 0, "seconds to wait before killing")
	fs.IntVar(timeout, "time", 0, "seconds to wait before killing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if st.Status != state.StatusRunning {
		fmt.Printf("%s\n", st.ID)
		return 0
	}
	grace := *timeout
	if grace <= 0 {
		grace = 10
		if c, err := spec.Load(state.Dir(root, st.ID)); err == nil && c.StopTimeout > 0 {
			grace = c.StopTimeout
		}
	}
	rt, err := crun.New(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	_ = os.WriteFile(state.NoRestartPath(state.Dir(root, st.ID)), []byte("stop\n"), 0o600)
	ctx := context.Background()
	_ = rt.Kill(ctx, st.ID, "SIGTERM")
	deadline := time.Now().Add(time.Duration(grace) * time.Second)
	stopped := false
	code, haveCode := readExitCode(root, st)
	for time.Now().Before(deadline) {
		if code, haveCode = readExitCode(root, st); haveCode {
			stopped = true
			break
		}
		if cur, err := rt.State(ctx, st.ID); err == nil && cur.Status == "stopped" {
			stopped = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !stopped {
		_ = rt.Kill(ctx, st.ID, "SIGKILL")
		killDeadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(killDeadline) {
			if code, haveCode = readExitCode(root, st); haveCode {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	_ = state.Update(root, st.ID, func(s *state.State) error {
		s.Status = state.StatusStopped
		s.Finished = time.Now()
		if haveCode {
			s.ExitCode = code
		} else if !stopped {
			s.ExitCode = 137
		}
		return nil
	})
	recordEvent(root, "stop", st, nil)
	fmt.Printf("%s\n", st.ID)
	return 0
}

func cmdKill(args []string) int {
	fs := newFlagSet("kill")
	sigStr := fs.String("s", "KILL", "signal")
	fs.StringVar(sigStr, "signal", "KILL", "signal")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	rt, err := crun.New(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	sig := normalizeSignal(*sigStr)
	if sig == "SIGKILL" || sig == "SIGTERM" || sig == "SIGINT" {
		_ = os.WriteFile(state.NoRestartPath(state.Dir(root, st.ID)), []byte("kill\n"), 0o600)
	}
	if err := rt.Kill(context.Background(), st.ID, sig); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if sig == "SIGKILL" || sig == "SIGTERM" {
		var code int
		var haveCode bool
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if code, haveCode = readExitCode(root, st); haveCode {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = state.Update(root, st.ID, func(s *state.State) error {
			s.Status = state.StatusStopped
			s.Finished = time.Now()
			if haveCode {
				s.ExitCode = code
			}
			return nil
		})
	}
	recordEvent(root, "kill", st, nil)
	return 0
}

func normalizeSignal(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !strings.HasPrefix(s, "SIG") {
		s = "SIG" + s
	}
	switch s {
	case "SIGTERM", "SIGINT", "SIGKILL", "SIGHUP", "SIGQUIT", "SIGUSR1", "SIGUSR2", "SIGSTOP", "SIGCONT":
		return s
	}
	return "SIGKILL"
}

func cmdRm(args []string) int {
	fs := newFlagSet("rm")
	force := fs.Bool("f", false, "stop a running container first")
	fs.BoolVar(force, "force", false, "stop a running container first")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	rt, err := crun.New(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	code := 0
	for _, arg := range fs.Args() {
		st, err := state.Find(root, arg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
			continue
		}
		if st.Status == state.StatusRunning && !*force {
			fmt.Fprintf(os.Stderr, "pika: container %s is running (use -f)\n", st.ID)
			code = 1
			continue
		}
		_ = os.WriteFile(state.NoRestartPath(state.Dir(root, st.ID)), []byte("remove\n"), 0o600)
		recordEvent(root, "destroy", st, nil)
		ctx := context.Background()
		if *force && st.Status == state.StatusRunning {
			_ = rt.Kill(ctx, st.ID, "SIGKILL")
		}
		_ = rt.Delete(ctx, st.ID, true)
		if err := destroyContainer(root, st.ID); err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
		}
	}
	return code
}

func cmdAttach(args []string) int {
	fs := newFlagSet("attach")
	interactive := fs.Bool("i", false, "forward stdin")
	fs.BoolVar(interactive, "stdin", false, "forward stdin")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if st.Status != state.StatusRunning {
		fmt.Fprintf(os.Stderr, "pika: container %s is not running\n", st.ID)
		return 1
	}
	if err := conmon.AttachBundle(oci.BundleDir(state.Dir(root, st.ID)), *interactive, os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	return 0
}

func cmdExec(args []string) int {
	fs := newFlagSet("exec")
	interactive := fs.Bool("i", false, "attach stdin")
	fs.BoolVar(interactive, "interactive", false, "attach stdin")
	tty := fs.Bool("t", false, "allocate a pty")
	fs.BoolVar(tty, "tty", false, "allocate a pty")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	pos := fs.Args()
	if len(pos) < 2 {
		fs.Usage()
		return 2
	}
	ident := pos[0]
	cmdArgs := pos[1:]
	if cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}
	if len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "pika: exec needs a command")
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, ident)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	rt, err := crun.New(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	if cur, err := rt.State(context.Background(), st.ID); err != nil || cur.Status != "running" {
		fmt.Fprintf(os.Stderr, "pika: container %s is not running\n", st.ID)
		return 1
	}
	c, _ := spec.Load(state.Dir(root, st.ID))
	opts := runtime.ExecOptions{
		TTY:         *tty,
		Interactive: *interactive,
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
	}
	if c != nil {
		opts.Cwd = c.Cwd
		opts.Env = c.Env
		opts.User = fmt.Sprintf("%d:%d", c.UID, c.GID)
	}
	if err := rt.Exec(context.Background(), st.ID, cmdArgs, opts); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "pika: exec: %v\n", err)
		return 1
	}
	return 0
}

func cmdPull(args []string) int {
	fs := newFlagSet("pull")
	force := fs.Bool("f", false, "force re-pull")
	fs.BoolVar(force, "force", false, "force re-pull")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	if _, err := image.Pull(fs.Arg(0), *force, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	return 0
}

func cmdRmi(args []string) int {
	fs := newFlagSet("rmi")
	force := fs.Bool("f", false, "ignore missing images")
	fs.BoolVar(force, "force", false, "ignore missing images")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	code := 0
	for _, ref := range fs.Args() {
		m, err := image.Resolve(ref)
		if err != nil {
			if *force && errors.Is(err, image.ErrNotFound) {
				continue
			}
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
			continue
		}
		if id := imageUser(root, m.Ref); id != "" {
			fmt.Fprintf(os.Stderr, "pika: image %q is in use by container %s\n", m.Ref, id)
			code = 1
			continue
		}
		if err := image.Remove(m.Ref); err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
			continue
		}
		fmt.Println(m.Ref)
	}
	if code == 0 {
		_ = image.Prune()
	}
	return code
}

func imageUser(root, ref string) string {
	m, err := image.Get(ref)
	if err != nil {
		return ""
	}
	list, err := state.List(root)
	if err != nil {
		return ""
	}
	for _, st := range list {
		c, err := spec.Load(state.Dir(root, st.ID))
		if err != nil {
			continue
		}
		if c.Image == ref || c.Image == m.Ref {
			return st.ID
		}
		if cm, err := image.Resolve(c.Image); err == nil && cm.Ref == m.Ref {
			return st.ID
		}
	}
	return ""
}

func cmdImages(args []string) int {
	fs := newFlagSet("images")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 && (fs.NArg() != 1 || (fs.Arg(0) != "ls" && fs.Arg(0) != "list")) {
		fs.Usage()
		return 2
	}
	list, err := image.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "REPOSITORY\tTAG\tIMAGE ID\tCREATED\tSIZE")
	for _, m := range list {
		repository, tag := imageRefParts(m.Ref)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", repository, tag, shortImageID(m.Digest), formatAge(m.Created), formatSize(m.Size))
	}
	w.Flush()
	return 0
}

func cmdVolume(args []string) int {
	if len(args) == 0 {
		volumeUsage()
		return 2
	}
	switch args[0] {
	case "create":
		return cmdVolumeCreate(args[1:])
	case "ls", "list":
		return cmdVolumeList(args[1:])
	case "inspect":
		return cmdVolumeInspect(args[1:])
	case "rm", "remove":
		return cmdVolumeRm(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "pika: unknown volume command %q\n\n", args[0])
		volumeUsage()
		return 2
	}
}

func volumeUsage() {
	fmt.Fprint(os.Stderr, `Usage:
  pika volume create NAME
  pika volume ls
  pika volume inspect NAME
  pika volume rm [-f] NAME...
`)
}

func cmdVolumeCreate(args []string) int {
	if len(args) != 1 {
		volumeUsage()
		return 2
	}
	store := storage.New(storage.DefaultRoot())
	if _, err := store.CreateVolume(args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	fmt.Println(args[0])
	return 0
}

func cmdVolumeList(args []string) int {
	if len(args) != 0 {
		volumeUsage()
		return 2
	}
	store := storage.New(storage.DefaultRoot())
	names, err := store.ListVolumes()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME")
	for _, name := range names {
		fmt.Fprintln(w, name)
	}
	w.Flush()
	return 0
}

func cmdVolumeInspect(args []string) int {
	if len(args) != 1 {
		volumeUsage()
		return 2
	}
	if !storage.ValidVolumeName(args[0]) {
		fmt.Fprintf(os.Stderr, "pika: invalid volume name %q\n", args[0])
		return 1
	}
	store := storage.New(storage.DefaultRoot())
	path := store.VolumePath(args[0])
	if _, err := os.Stat(path); err != nil {
		fmt.Fprintf(os.Stderr, "pika: no such volume %q\n", args[0])
		return 1
	}
	data, _ := json.MarshalIndent(map[string]any{
		"Name":       args[0],
		"Driver":     "local",
		"Mountpoint": path,
	}, "", "  ")
	fmt.Println(string(data))
	return 0
}

func cmdVolumeRm(args []string) int {
	fs := newFlagSet("volume rm")
	force := fs.Bool("f", false, "ignore missing volumes")
	fs.BoolVar(force, "force", false, "ignore missing volumes")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		volumeUsage()
		return 2
	}
	root := state.DefaultRoot()
	store := storage.New(storage.DefaultRoot())
	code := 0
	for _, name := range fs.Args() {
		if !storage.ValidVolumeName(name) {
			fmt.Fprintf(os.Stderr, "pika: invalid volume name %q\n", name)
			code = 1
			continue
		}
		if users := volumeUsers(root, store, name); len(users) > 0 {
			fmt.Fprintf(os.Stderr, "pika: volume %q is in use by container %s\n", name, users[0])
			code = 1
			continue
		}
		if _, err := os.Stat(store.VolumeDir(name)); err != nil {
			if os.IsNotExist(err) && *force {
				continue
			}
			if os.IsNotExist(err) {
				fmt.Fprintf(os.Stderr, "pika: no such volume %q\n", name)
			} else {
				fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			}
			code = 1
			continue
		}
		if err := store.RemoveVolume(name); err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			code = 1
			continue
		}
		fmt.Println(name)
	}
	return code
}

func volumeUsers(root string, store *storage.Store, name string) []string {
	list, err := state.List(root)
	if err != nil {
		return nil
	}
	path := store.VolumePath(name)
	var users []string
	for _, st := range list {
		c, err := spec.Load(state.Dir(root, st.ID))
		if err != nil {
			continue
		}
		for _, m := range c.Mounts {
			if m.Volume == name || m.Source == path {
				users = append(users, st.ID)
				break
			}
		}
	}
	return users
}

func cmdImport(args []string) int {
	fs := newFlagSet("import")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 || fs.NArg() > 2 {
		fs.Usage()
		return 2
	}
	name := ""
	if fs.NArg() == 2 {
		name = fs.Arg(1)
	}
	m, err := image.Import(fs.Arg(0), name, os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	fmt.Println(m.Ref)
	return 0
}
