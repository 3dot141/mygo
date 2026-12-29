//go:build mygo_noinspector

package automation

import (
	"errors"
	"os"
)

// Available reports whether UI automation is compiled into this build.
func Available() bool { return false }

// Start is a no-op error in builds without the inspector (-tags mygo_noinspector).
func Start(path, token string) (string, error) {
	return "", errors.New("automation is disabled in this build (mygo_noinspector)")
}

// Stop is a no-op in builds without the inspector.
func Stop() error { return nil }

// Status reports false in builds without the inspector.
func Status() (bool, string) { return false, "" }

// Builds without the inspector leave the plugin out, as they are the
// app's release: it says so rather than leave a test runner waiting.
func init() {
	if os.Getenv("MYGO_AUTOMATION") != "" {
		os.Stderr.WriteString("mygo: MYGO_AUTOMATION is ignored: this build leaves automation out (mygo_noinspector)\n")
	}
}
