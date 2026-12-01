// Package seccomp provides Pika's default seccomp policy.
package seccomp

import (
	oci "github.com/opencontainers/runtime-spec/specs-go"
)

// Denied syscalls are high-risk operations that containers should not need.
// The default action is allow, so this policy narrows the attack surface
// without maintaining a full per-architecture allowlist.
var denied = []string{
	"acct",
	"add_key",
	"adjtimex",
	"bpf",
	"clock_settime",
	"create_module",
	"delete_module",
	"finit_module",
	"fsconfig",
	"fsmount",
	"fsopen",
	"fspick",
	"init_module",
	"io_uring_enter",
	"io_uring_register",
	"io_uring_setup",
	"ioperm",
	"iopl",
	"kcmp",
	"kexec_file_load",
	"kexec_load",
	"keyctl",
	"lookup_dcookie",
	"mount",
	"mount_setattr",
	"move_mount",
	"name_to_handle_at",
	"nfsservctl",
	"open_by_handle_at",
	"open_tree",
	"perf_event_open",
	"pidfd_getfd",
	"pivot_root",
	"process_vm_readv",
	"process_vm_writev",
	"ptrace",
	"quotactl",
	"reboot",
	"request_key",
	"setdomainname",
	"sethostname",
	"setns",
	"settimeofday",
	"swapoff",
	"swapon",
	"syslog",
	"umount",
	"umount2",
	"unshare",
	"userfaultfd",
	"vm86",
	"vm86old",
}

// namespace flags are blocked for clone(2). clone3(2) is rejected with ENOSYS
// so libc and language runtimes fall back to clone, where the flags are visible.
var cloneNamespaceFlags = []uint64{
	0x00000080, // CLONE_NEWTIME
	0x00020000, // CLONE_NEWNS
	0x02000000, // CLONE_NEWCGROUP
	0x04000000, // CLONE_NEWUTS
	0x08000000, // CLONE_NEWIPC
	0x10000000, // CLONE_NEWUSER
	0x20000000, // CLONE_NEWPID
	0x40000000, // CLONE_NEWNET
}

// Default returns the seccomp policy applied to containers unless disabled.
func Default() *oci.LinuxSeccomp {
	perm := uint(1)     // EPERM
	missing := uint(38) // ENOSYS
	rules := []oci.LinuxSyscall{{
		Names:    []string{"clone3"},
		Action:   oci.ActErrno,
		ErrnoRet: &missing,
	}}
	for _, flag := range cloneNamespaceFlags {
		rules = append(rules, oci.LinuxSyscall{
			Names:  []string{"clone"},
			Action: oci.ActErrno,
			Args: []oci.LinuxSeccompArg{{
				Index:    0,
				Value:    flag,
				ValueTwo: flag,
				Op:       oci.OpMaskedEqual,
			}},
			ErrnoRet: &perm,
		})
	}
	rules = append(rules, oci.LinuxSyscall{
		Names:    denied,
		Action:   oci.ActErrno,
		ErrnoRet: &perm,
	})
	return &oci.LinuxSeccomp{
		DefaultAction: oci.ActAllow,
		Syscalls:      rules,
	}
}
