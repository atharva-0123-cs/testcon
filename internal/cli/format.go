package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/atharva/pika/internal/network"
)

func imageRefParts(ref string) (repository, tag string) {
	ref = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(ref), "docker://"), "oci://")
	if ref == "" {
		return "", ""
	}
	tag = "latest"
	if i := strings.LastIndex(ref, "@"); i >= 0 {
		tag = ref[i+1:]
		ref = ref[:i]
	} else if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		tag = ref[i+1:]
		ref = ref[:i]
	}
	registry := "docker.io"
	repo := ref
	if i := strings.Index(ref, "/"); i > 0 {
		first := ref[:i]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			registry = first
			repo = ref[i+1:]
		}
	}
	if registry == "index.docker.io" || registry == "registry-1.docker.io" {
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	if strings.HasPrefix(tag, "sha256:") {
		tag = "<none>"
	}
	return registry + "/" + repo, tag
}

func formatImageRef(ref string) string {
	repository, tag := imageRefParts(ref)
	if repository == "" {
		return "-"
	}
	if tag == "<none>" {
		return repository
	}
	return repository + ":" + tag
}

func shortImageID(digest string) string {
	digest = strings.TrimPrefix(digest, "sha256:")
	if digest == "" {
		return "<none>"
	}
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return digest
}

func formatSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	value := float64(n)
	unit := 0
	for value >= 1000 && unit < len(units)-1 {
		value /= 1000
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.3g %s", value, units[unit])
}

func formatAge(t time.Time) string {
	if t.IsZero() {
		return "<none>"
	}
	return formatSpan(t) + " ago"
}

func formatUptime(t time.Time) string {
	if t.IsZero() {
		return "<none>"
	}
	return formatSpan(t)
}

func formatSpan(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return plural(int(d/time.Second), "second")
	case d < 2*time.Minute:
		return "About a minute"
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute")
	case d < 2*time.Hour:
		return "About an hour"
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour")
	case d < 14*24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day")
	case d < 60*24*time.Hour:
		return plural(int(d/(7*24*time.Hour)), "week")
	case d < 365*24*time.Hour:
		return plural(int(d/(30*24*time.Hour)), "month")
	default:
		return plural(int(d/(365*24*time.Hour)), "year")
	}
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

func formatPorts(specs []string) string {
	parts := make([]string, 0, len(specs))
	for _, spec := range specs {
		p, err := network.ParsePort(spec)
		if err != nil {
			parts = append(parts, spec)
			continue
		}
		host := p.HostIP
		if host == "" {
			host = "0.0.0.0"
		}
		parts = append(parts, fmt.Sprintf("%s:%d->%d/%s", host, p.HostPort, p.ContainerPort, p.Protocol))
	}
	return strings.Join(parts, ", ")
}
