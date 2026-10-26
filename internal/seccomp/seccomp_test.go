package seccomp

import (
	"testing"

	oci "github.com/opencontainers/runtime-spec/specs-go"
)

func TestDefaultPolicy(t *testing.T) {
	p := Default()
	if p.DefaultAction != oci.ActAllow {
		t.Fatalf("default action = %q, want allow", p.DefaultAction)
	}
	foundMount := false
	foundClone := false
	foundClone3 := false
	for _, rule := range p.Syscalls {
		for _, name := range rule.Names {
			switch name {
			case "mount":
				foundMount = rule.Action == oci.ActErrno
			case "clone":
				foundClone = rule.Action == oci.ActErrno && len(rule.Args) == 1 && rule.Args[0].Op == oci.OpMaskedEqual
			case "clone3":
				foundClone3 = rule.Action == oci.ActErrno && rule.ErrnoRet != nil && *rule.ErrnoRet == 38
			}
		}
	}
	if !foundMount {
		t.Error("mount is not denied")
	}
	if !foundClone {
		t.Error("clone namespace flags are not denied")
	}
	if !foundClone3 {
		t.Error("clone3 is not rejected with ENOSYS")
	}
}
