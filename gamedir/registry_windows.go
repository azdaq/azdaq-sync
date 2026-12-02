//go:build windows

package gamedir

import (
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// registryRoots returns install folders the game's launcher recorded in the registry.
// InstallPath usually points at one flavor folder (…\World of Warcraft\_forever_\), so
// its parent is offered too.
func registryRoots() []string {
	var out []string
	for _, key := range []string{
		`SOFTWARE\WOW6432Node\Blizzard Entertainment\World of Warcraft`,
		`SOFTWARE\Blizzard Entertainment\World of Warcraft`,
	} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if p, _, err := k.GetStringValue("InstallPath"); err == nil && p != "" {
			p = filepath.Clean(p)
			out = append(out, p, filepath.Dir(p))
		}
		k.Close()
	}
	return out
}
