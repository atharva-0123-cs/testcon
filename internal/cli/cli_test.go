package cli

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atharva/pika/internal/spec"
	"github.com/atharva/pika/internal/state"
	"github.com/atharva/pika/internal/storage"
)

func TestExpandShortFlags(t *testing.T) {
	fs := newFlagSet("test")
	var interactive, tty, detach bool
	fs.BoolVar(&interactive, "i", false, "")
	fs.BoolVar(&tty, "t", false, "")
	fs.BoolVar(&detach, "d", false, "")
	var env stringList
	fs.Var(&env, "e", "")

	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"combined bools", []string{"-it"}, []string{"-i", "-t"}},
		{"three bools", []string{"-dit"}, []string{"-d", "-i", "-t"}},
		{"long flag untouched", []string{"--name", "x"}, []string{"--name", "x"}},
		{"attached value", []string{"-eFOO=bar"}, []string{"-e", "FOO=bar"}},
		{"value after combined", []string{"-ie", "FOO=bar"}, []string{"-i", "-e", "FOO=bar"}},
		{"stop at positional", []string{"alpine", "-it"}, []string{"alpine", "-it"}},
		{"stop at terminator", []string{"--", "-it"}, []string{"--", "-it"}},
		{"unknown short untouched", []string{"-ix"}, []string{"-ix"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := expandShortFlags(fs.FlagSet, tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("expandShortFlags(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestFlagSetParseCombinedShortFlags(t *testing.T) {
	fs := newFlagSet("test")
	var interactive, tty bool
	fs.BoolVar(&interactive, "i", false, "")
	fs.BoolVar(&tty, "t", false, "")
	if err := fs.Parse([]string{"-it", "alpine"}); err != nil {
		t.Fatal(err)
	}
	if !interactive || !tty {
		t.Fatalf("interactive=%v tty=%v, want both true", interactive, tty)
	}
	if got := fs.Args(); !reflect.DeepEqual(got, []string{"alpine"}) {
		t.Fatalf("args = %v, want [alpine]", got)
	}
}

func TestUserNeedsMappedIDs(t *testing.T) {
	for _, tc := range []struct {
		user string
		want bool
	}{
		{"", false},
		{"0", false},
		{"0:0", false},
		{"1000", true},
		{"0:1000", true},
		{"1000:1000", true},
		{"nobody", false},
	} {
		if got := userNeedsMappedIDs(tc.user); got != tc.want {
			t.Errorf("userNeedsMappedIDs(%q) = %v, want %v", tc.user, got, tc.want)
		}
	}
}

func TestVolumeListParse(t *testing.T) {
	var vols volumeList
	if err := vols.Set("data:/data"); err != nil {
		t.Fatal(err)
	}
	if err := vols.Set("/host:/host:ro"); err != nil {
		t.Fatal(err)
	}
	if err := vols.Set("./rel:/rel"); err != nil {
		t.Fatal(err)
	}
	if len(vols) != 3 {
		t.Fatalf("got %d volumes", len(vols))
	}
	if vols[0].Volume != "data" || vols[0].Source != "" {
		t.Fatalf("named volume = %+v", vols[0])
	}
	if vols[1].Volume != "" || vols[1].Source != "/host" || !vols[1].ReadOnly {
		t.Fatalf("bind mount = %+v", vols[1])
	}
	if vols[2].Volume != "" || vols[2].Source != "./rel" {
		t.Fatalf("relative bind mount = %+v", vols[2])
	}
	for _, spec := range []string{"data", ":data", "data:rel", "bad/name:/data", "data:/data:rw"} {
		var bad volumeList
		if err := bad.Set(spec); err == nil {
			t.Errorf("Set(%q) succeeded, want error", spec)
		}
	}
}

func TestResolveMounts(t *testing.T) {
	store := storage.New(t.TempDir())
	var binds mountList
	var vols volumeList
	if err := vols.Set("data:/data:ro"); err != nil {
		t.Fatal(err)
	}
	mounts, err := resolveMounts(store, &binds, &vols)
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 {
		t.Fatalf("got %d mounts", len(mounts))
	}
	m := mounts[0]
	if m.Volume != "data" || m.Source != store.VolumePath("data") || !m.ReadOnly {
		t.Fatalf("mount = %+v", m)
	}
	if _, err := os.Stat(m.Source); err != nil {
		t.Fatalf("volume data missing: %v", err)
	}
	var dup volumeList
	if err := dup.Set("data:/data"); err != nil {
		t.Fatal(err)
	}
	if err := dup.Set("/host:/data"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveMounts(store, &binds, &dup); err == nil {
		t.Fatal("duplicate destination accepted")
	}
}

func TestShouldRestart(t *testing.T) {
	cases := []struct {
		policy string
		max    int
		count  int
		code   int
		want   bool
	}{
		{"no", 0, 0, 1, false},
		{"always", 0, 99, 0, true},
		{"unless-stopped", 0, 0, 1, true},
		{"on-failure", 0, 0, 1, true},
		{"on-failure", 0, 0, 0, false},
		{"on-failure", 2, 0, 1, true},
		{"on-failure", 2, 2, 1, false},
	}
	for _, tc := range cases {
		c := &spec.Config{RestartPolicy: tc.policy, RestartMax: tc.max, RestartCount: tc.count}
		if got := shouldRestart(c, tc.code); got != tc.want {
			t.Errorf("shouldRestart(%+v, %d) = %v, want %v", tc, tc.code, got, tc.want)
		}
	}
}

func TestSystemdUnit(t *testing.T) {
	root := "/run/user/1000/pika"
	st := &state.State{ID: "abc", Name: "demo"}
	c := &spec.Config{StopTimeout: 5, RestartPolicy: "on-failure"}
	unit := systemdUnit("/usr/bin/pika", root, st, c, "demo")
	for _, want := range []string{"ExecStart=", "start \"demo\"", "PIDFile=", "WantedBy=", "KillMode=none"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
}

func TestUsageDocumentsImplementedCommands(t *testing.T) {
	var b strings.Builder
	usage(&b)
	out := b.String()
	for _, want := range []string{
		"pika inspect [-f TEMPLATE] ID",
		"pika kill [-s SIGNAL] ID",
		"pika rmi [-f] IMAGE",
		"pika container ps|ls|list [-a]",
		"pika container inspect [-f TEMPLATE] ID",
		"pika container attach [-i] ID",
		"pika image ls|list",
		"pika image inspect IMAGE",
		"pika image pull [-f] IMAGE",
		"pika image rm|remove [-f] IMAGE...",
		"pika image prune [-a]",
		"pika help",
		"--rootfs PATH",
		"requires rootless --net bridge",
		"remove the foreground container when it exits",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("usage missing %q", want)
		}
	}
	if strings.Contains(out, "show all images") {
		t.Error("usage still advertises unsupported images -a")
	}
}

func TestContainerUsageDocumentsSubcommands(t *testing.T) {
	var b strings.Builder
	containerUsage(&b)
	out := b.String()
	for _, want := range []string{
		"Manage containers",
		"pika container [command]",
		"Available Commands:",
		"attach      Attach to a running container",
		"create      Create but do not start a container",
		"exec        Run a process in a running container",
		"inspect     Display the configuration of a container",
		"kill        Kill one or more running containers",
		"list        List containers",
		"logs        Fetch the logs",
		"ps          List containers",
		"restart     Restart one or more containers",
		"rm          Remove one or more containers",
		"run         Run a command in a new container",
		"start       Start one or more containers",
		"stats       Display a live stream",
		"stop        Stop one or more containers",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("container usage missing %q", want)
		}
	}
}

func TestImageUsageDocumentsSubcommands(t *testing.T) {
	var b strings.Builder
	imageUsage(&b)
	out := b.String()
	for _, want := range []string{
		"Manage images",
		"pika image [command]",
		"Available Commands:",
		"import      Import a tarball",
		"inspect     Display the configuration of an image",
		"list        List images in local storage",
		"prune       Remove unused images",
		"pull        Pull an image from a registry",
		"rm          Remove one or more images",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("image usage missing %q", want)
		}
	}
}

func TestImageDisplayFormatting(t *testing.T) {
	cases := []struct {
		ref, repo, tag, full string
	}{
		{"alpine:3.20", "docker.io/library/alpine", "3.20", "docker.io/library/alpine:3.20"},
		{"alpine", "docker.io/library/alpine", "latest", "docker.io/library/alpine:latest"},
		{"ghcr.io/foo/bar:v1", "ghcr.io/foo/bar", "v1", "ghcr.io/foo/bar:v1"},
		{"localhost/import/demo", "localhost/import/demo", "latest", "localhost/import/demo:latest"},
		{"registry.example.com/a/b@sha256:abc", "registry.example.com/a/b", "<none>", "registry.example.com/a/b"},
	}
	for _, c := range cases {
		repo, tag := imageRefParts(c.ref)
		if repo != c.repo || tag != c.tag {
			t.Errorf("imageRefParts(%q) = %q %q, want %q %q", c.ref, repo, tag, c.repo, c.tag)
		}
		if got := formatImageRef(c.ref); got != c.full {
			t.Errorf("formatImageRef(%q) = %q, want %q", c.ref, got, c.full)
		}
	}
	if got := shortImageID("sha256:c64c687cbea9300178b30c95835354e34c4e4febc4badfe27102879de0483b5e"); got != "c64c687cbea9" {
		t.Errorf("shortImageID = %q", got)
	}
	if got := formatSize(3630321); got != "3.63 MB" {
		t.Errorf("formatSize = %q", got)
	}
	if got := formatAge(time.Now().Add(-14 * 24 * time.Hour)); got != "2 weeks ago" {
		t.Errorf("formatAge = %q", got)
	}
}
