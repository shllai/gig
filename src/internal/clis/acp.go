package clis

import (
	"fmt"
	"maps"
	"slices"
)

// ACP describes how to launch a CLI's Agent Client Protocol stdio server.
type ACP struct {
	Argv    []string          `yaml:"argv" json:"argv"`
	Adapter bool              `yaml:"adapter,omitempty" json:"adapter,omitempty"`
	Env     map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

func cloneACP(a *ACP) *ACP {
	if a == nil {
		return nil
	}
	return &ACP{
		Argv:    slices.Clone(a.Argv),
		Adapter: a.Adapter,
		Env:     maps.Clone(a.Env),
	}
}

func checkACP(a *ACP) error {
	if a == nil {
		return nil
	}
	if err := checkArgvCommand("acp.argv", a.Argv); err != nil {
		return err
	}
	if err := checkNonEmpty("acp.argv", a.Argv); err != nil {
		return err
	}
	for key, val := range a.Env {
		if !IsEnvRef(val) && !IsEnvToggle(val) {
			return fmt.Errorf("acp.env %q must be a $NAME reference or boolean toggle (\"0\", \"1\", \"true\", \"false\"), not a literal value", key)
		}
	}
	return nil
}
