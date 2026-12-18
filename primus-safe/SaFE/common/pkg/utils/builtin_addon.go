package utils

// BuiltinAddon is a platform singleton installed from the bundled source Chart.
// The URL is an identifier, never an arbitrary filesystem path or command.
// ManualBuiltinInstallAnnotation records an explicit, component-scoped deploy request.
// It never enables the imported cluster default-addon bootstrap controller.
const ManualBuiltinInstallAnnotation = "primus-safe.hygon.com/manual-platform-install"

type BuiltinAddon struct{ Component, Namespace, Template, Version string }

func LookupBuiltinAddon(url string) (BuiltinAddon, bool) {
	switch url {
	case "builtin://node-agent":
		return BuiltinAddon{"node-agent", "primus-safe", "node-agent.0.2.0", "0.2.0"}, true
	case "builtin://training-analysis":
		return BuiltinAddon{"training-analysis", "primus-safe", "training-analysis.0.1.0", "0.1.0"}, true
	case "builtin://training-notification":
		return BuiltinAddon{"training-notification", "training-notification-system", "training-notification.0.1.0", "0.1.0"}, true
	}
	return BuiltinAddon{}, false
}
