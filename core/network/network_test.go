package network

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePort(t *testing.T) {
	tests := []struct {
		spec string
		want Port
	}{
		{"8080:80", Port{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		{"80", Port{HostPort: 80, ContainerPort: 80, Protocol: "tcp"}},
		{"127.0.0.1:8080:80/udp", Port{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Protocol: "udp"}},
		{":8080:80", Port{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
	}
	for _, tt := range tests {
		got, err := ParsePort(tt.spec)
		if err != nil {
			t.Fatalf("ParsePort(%q): %v", tt.spec, err)
		}
		if got != tt.want {
			t.Fatalf("ParsePort(%q) = %+v, want %+v", tt.spec, got, tt.want)
		}
	}
}

func TestParsePortInvalid(t *testing.T) {
	for _, spec := range []string{"", "0:80", "70000:80", "abc:80", "1.2.3.4:80", "[::1]:8080:80", "8080:80/sctp"} {
		if _, err := ParsePort(spec); err == nil {
			t.Fatalf("ParsePort(%q) succeeded, want error", spec)
		}
	}
}

func TestPastaCommand(t *testing.T) {
	pasta := filepath.Join(t.TempDir(), "pasta")
	if err := os.WriteFile(pasta, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIKA_PASTA", pasta)
	cmd, err := PastaCommand("/tmp/pid", "/tmp/log", []string{"8080:80", "127.0.0.1:5353:53/udp"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		pasta,
		"'--dns-forward' '169.254.1.1'",
		"'-t' '8080:80'",
		"'-u' '127.0.0.1/5353:53'",
		"'-T' 'none'",
		"'-U' 'none'",
	} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("PastaCommand missing %q:\n%s", want, cmd)
		}
	}
}

func TestValidatePorts(t *testing.T) {
	if err := ValidatePorts([]string{"8080:80", "53:53/udp"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePorts([]string{"8080:80", "bad"}); err == nil {
		t.Fatal("expected invalid port error")
	}
}
