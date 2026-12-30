package provider

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// searchPath reads PATH from the registry as well, so that a tool installed a
// moment ago is found without restarting the app.
func searchPath() string {
	parts := []string{os.Getenv("PATH")}
	for _, k := range []struct {
		root registry.Key
		path string
	}{
		{registry.CURRENT_USER, `Environment`},
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	} {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if v, _, err := key.GetStringValue("Path"); err == nil {
			if x, err := registry.ExpandString(v); err == nil {
				v = x
			}
			parts = append(parts, v)
		}
		key.Close()
	}
	return strings.Join(parts, ";")
}
