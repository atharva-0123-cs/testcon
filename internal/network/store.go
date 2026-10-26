package network

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/atharva/pika/internal/storage"
)

// Definition is a named rootless pasta network profile.
type Definition struct {
	Name    string    `json:"name"`
	Driver  string    `json:"driver"`
	DNS     []string  `json:"dns,omitempty"`
	Created time.Time `json:"created"`
}

// NetworksDir returns the persistent network definition directory.
func NetworksDir() string {
	return filepath.Join(storage.DefaultRoot(), "networks")
}

func definitionPath(name string) string {
	return filepath.Join(NetworksDir(), name+".json")
}

// ValidName reports whether name can be used for a user-defined network.
func ValidName(name string) bool {
	switch name {
	case "", "bridge", "host", "none":
		return false
	}
	return storage.ValidVolumeName(name)
}

// ValidateDNS checks that every entry is an IP address.
func ValidateDNS(servers []string) error {
	for _, s := range servers {
		if net.ParseIP(s) == nil {
			return fmt.Errorf("invalid DNS server %q", s)
		}
	}
	return nil
}

// Create writes a network definition, replacing an existing one.
func Create(name string, dns []string) (*Definition, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid or reserved network name %q", name)
	}
	if err := ValidateDNS(dns); err != nil {
		return nil, err
	}
	def := &Definition{Name: name, Driver: "pasta", DNS: append([]string{}, dns...), Created: time.Now()}
	if err := os.MkdirAll(NetworksDir(), 0o755); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(NetworksDir(), ".network-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, definitionPath(name)); err != nil {
		return nil, err
	}
	return def, nil
}

// Get loads a network definition.
func Get(name string) (*Definition, error) {
	if name == "bridge" {
		return &Definition{Name: "bridge", Driver: "pasta"}, nil
	}
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid network name %q", name)
	}
	data, err := os.ReadFile(definitionPath(name))
	if err != nil {
		return nil, fmt.Errorf("no such network %q", name)
	}
	var def Definition
	if err := json.Unmarshal(data, &def); err != nil {
		return nil, fmt.Errorf("parse network %q: %w", name, err)
	}
	return &def, nil
}

// List returns all user-defined networks plus the built-in bridge network.
func List() ([]*Definition, error) {
	out := []*Definition{{Name: "bridge", Driver: "pasta"}}
	entries, err := os.ReadDir(NetworksDir())
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		name := entry.Name()[:len(entry.Name())-len(".json")]
		def, err := Get(name)
		if err != nil {
			continue
		}
		out = append(out, def)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Remove deletes a user-defined network.
func Remove(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("cannot remove reserved or invalid network %q", name)
	}
	if err := os.Remove(definitionPath(name)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no such network %q", name)
		}
		return err
	}
	return nil
}
