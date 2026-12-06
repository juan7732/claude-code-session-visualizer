package sync

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const keychainService = "skit-sync"

// ErrNoToken indicates no sync Bearer token is configured in the environment or Keychain.
var ErrNoToken = errors.New("no sync token found (run `skit sync setup <url>` to store it in Keychain, or set SKIT_SYNC_TOKEN)")

func accountForURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && u.Host != "" {
		return strings.ToLower(u.Host)
	}
	return strings.TrimSpace(rawURL)
}

func fallbackTokenPath(homeDir string) string {
	return filepath.Join(homeDir, "sync.token")
}

// ReadToken loads the Bearer token for `serverURL` from `$SKIT_SYNC_TOKEN`,
// macOS Keychain (`security find-generic-password -s skit-sync -a <host> -w`),
// or `<homeDir>/sync.token` (mode 0600 fallback on non-macOS systems).
func ReadToken(homeDir, serverURL string) (string, error) {
	if env := strings.TrimSpace(os.Getenv("SKIT_SYNC_TOKEN")); env != "" {
		return env, nil
	}
	acct := accountForURL(serverURL)
	if runtime.GOOS == "darwin" && acct != "" {
		cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", keychainService, "-a", acct, "-w")
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			if tok := strings.TrimSpace(out.String()); tok != "" {
				return tok, nil
			}
		}
	}
	if homeDir != "" {
		if b, err := os.ReadFile(fallbackTokenPath(homeDir)); err == nil {
			if tok := strings.TrimSpace(string(b)); tok != "" {
				return tok, nil
			}
		}
	}
	return "", ErrNoToken
}

// StoreToken saves `token` in macOS Keychain under service `skit-sync` and
// account `<host>`, falling back to `<homeDir>/sync.token` (mode 0600) when not
// on macOS or when Keychain is unavailable (e.g. headless SSH/test sessions).
func StoreToken(homeDir, serverURL, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("empty sync token")
	}
	acct := accountForURL(serverURL)
	if runtime.GOOS == "darwin" && acct != "" && os.Getenv("SKIT_SYNC_NO_KEYCHAIN") == "" {
		cmd := exec.Command("/usr/bin/security", "add-generic-password", "-U", "-s", keychainService, "-a", acct, "-w", token)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	if homeDir == "" {
		return fmt.Errorf("could not store token for %s", acct)
	}
	return writeAtomic0600(fallbackTokenPath(homeDir), []byte(token+"\n"))
}
