package ns

import (
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// Config controls how ns resolves network namespace names.
type Config struct {
	Directory string `yaml:"directory" default:"/run/netns" minLength:"1" pattern:"^[^\\x00]+$" description:"Directory containing named network namespaces."`
}

func (c Config) Validate() error {
	if c.Directory == "" || strings.ContainsRune(c.Directory, 0) {
		return errors.New("ns.directory must be nonempty and contain no NUL")
	}
	return nil
}
