package utils

import "testing"

func TestBuiltinCatalog(t *testing.T) {
	for _, name := range []string{"node-agent", "training-analysis", "training-notification"} {
		b, ok := LookupBuiltinAddon("builtin://" + name)
		if !ok || b.Component != name || b.Namespace == "" || b.Template == "" {
			t.Fatal(name, b, ok)
		}
	}
	for _, url := range []string{"builtin:///tmp/chart", "builtin://../node-agent", "builtin://node-agent/other", "oci://node-agent"} {
		if _, ok := LookupBuiltinAddon(url); ok {
			t.Fatal("unexpected built-in", url)
		}
	}
}
