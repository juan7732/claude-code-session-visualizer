package home

import (
	"encoding/json"
	"os"
	"strings"
)

// LocalHost returns the short device name for sessions originating on this
// machine: $SKIT_ORIGIN when set, else `device` from <home>/sync.json when
// configured, else os.Hostname() stripped of domain suffixes (.home, .local,
// .jojos.local).
func LocalHost(dir string) string {
	if v := strings.TrimSpace(os.Getenv("SKIT_ORIGIN")); v != "" {
		return NormalizeHost(v)
	}
	if dir != "" {
		if b, err := os.ReadFile(SyncConfigPath(dir)); err == nil {
			var aux struct {
				Device string `json:"device"`
			}
			if json.Unmarshal(b, &aux) == nil && strings.TrimSpace(aux.Device) != "" {
				return NormalizeHost(aux.Device)
			}
		}
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return NormalizeHost(h)
	}
	return ""
}

// NormalizeHost strips local mDNS/LAN suffixes and lowercases the short host label.
func NormalizeHost(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}
