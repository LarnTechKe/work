package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/LarnTechKe/work/webui"
	"gopkg.in/yaml.v3"
)

// config is the on-disk shape of the workspace list. Both YAML and JSON are
// accepted; the extension picks the parser.
type config struct {
	// Restrict limits every workspace to the (db, namespace) pairs declared
	// here for its Redis endpoint, instead of every database and namespace
	// the endpoint holds.
	Restrict bool `yaml:"restrict" json:"restrict"`
	// AllowedHosts lists the host names the server answers to; see
	// webui.Options.AllowedHosts. Empty means any.
	AllowedHosts []string          `yaml:"allowed_hosts" json:"allowed_hosts"`
	Workspaces   []workspaceConfig `yaml:"workspaces" json:"workspaces"`
}

type workspaceConfig struct {
	// Name identifies the workspace in the UI's switcher. Required.
	Name string `yaml:"name" json:"name"`
	// Redis is "host:port" or a "redis://" / "rediss://" URL. It and Password
	// may reference environment variables as ${VAR}, which is how credentials
	// are meant to be supplied: it keeps the file free of secrets.
	Redis    string `yaml:"redis" json:"redis"`
	Password string `yaml:"password" json:"password"`
	// DB and Namespace are the defaults the UI opens on; both stay
	// switchable at runtime. An omitted or zero DB defers to a database named
	// in the redis:// URL path, e.g. redis://host:6379/1.
	DB        int    `yaml:"db" json:"db"`
	Namespace string `yaml:"namespace" json:"namespace"`
	MaxIdle   int    `yaml:"max_idle" json:"max_idle"`
	MaxActive int    `yaml:"max_active" json:"max_active"`
}

// loadConfig reads a workspace config file and converts it to the workspaces
// the web UI serves, along with the server options the file sets.
//
// Credentials should be referenced as ${ENV_VAR} rather than written inline, so
// the file itself holds no secrets and is safe to commit. Inline values still
// work for local development, and warnConfigPermissions flags a file that
// contains one and is readable beyond its owner.
func loadConfig(path string) ([]webui.Workspace, webui.Options, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, webui.Options{}, err
	}

	var cfg config
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".json":
		err = json.Unmarshal(data, &cfg)
	case ".yaml", ".yml":
		err = yaml.Unmarshal(data, &cfg)
	default:
		return nil, webui.Options{}, fmt.Errorf("unsupported config extension %q, expected .yaml, .yml or .json", ext)
	}
	if err != nil {
		return nil, webui.Options{}, fmt.Errorf("parse %s: %w", path, err)
	}

	if len(cfg.Workspaces) == 0 {
		return nil, webui.Options{}, fmt.Errorf("%s defines no workspaces", path)
	}

	var missing []string

	workspaces := make([]webui.Workspace, 0, len(cfg.Workspaces))
	for i, ws := range cfg.Workspaces {
		if ws.Name == "" {
			return nil, webui.Options{}, fmt.Errorf("%s: workspace %d has no name", path, i+1)
		}
		if ws.Redis == "" {
			return nil, webui.Options{}, fmt.Errorf("%s: workspace %q has no redis address", path, ws.Name)
		}
		if ws.Namespace == "" {
			ws.Namespace = defaultNamespace
		}
		workspaces = append(workspaces, webui.Workspace{
			Name:      ws.Name,
			Addr:      expandEnv(ws.Redis, &missing),
			Password:  expandEnv(ws.Password, &missing),
			DB:        ws.DB,
			Namespace: ws.Namespace,
			MaxIdle:   ws.MaxIdle,
			MaxActive: ws.MaxActive,
		})
	}

	// Refuse to start on an unset variable. Expanding it to "" would otherwise
	// mean silently connecting with no password, or to the wrong host.
	if len(missing) > 0 {
		return nil, webui.Options{}, fmt.Errorf("%s: environment variable(s) not set: %s",
			path, strings.Join(slices.Compact(slices.Sorted(slices.Values(missing))), ", "))
	}

	return workspaces, webui.Options{Restrict: cfg.Restrict, AllowedHosts: cfg.AllowedHosts}, nil
}

// expandEnv substitutes ${VAR} and $VAR references from the environment,
// recording any that are unset. A literal dollar sign is written "$$".
func expandEnv(value string, missing *[]string) string {
	return os.Expand(value, func(name string) string {
		if name == "$" {
			return "$"
		}
		resolved, ok := os.LookupEnv(name)
		if !ok {
			*missing = append(*missing, name)
			return ""
		}
		return resolved
	})
}

// warnConfigPermissions reports a config file that holds an inline credential
// while being readable by anyone other than its owner. It warns rather than
// refuses, since the file may legitimately hold no secrets at all.
func warnConfigPermissions(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if mode := info.Mode().Perm(); mode&0o077 == 0 {
		return
	}

	data, err := os.ReadFile(path)
	if err != nil || !hasInlineCredential(string(data)) {
		return
	}

	fmt.Fprintf(os.Stderr,
		"Warning: %s contains an inline credential and is readable by other users.\n"+
			"         Run 'chmod 600 %s', or reference the secret as ${ENV_VAR} instead.\n",
		path, path)
}

// hasInlineCredential reports whether the config carries a password that did
// not come from the environment.
func hasInlineCredential(contents string) bool {
	var cfg config
	if yaml.Unmarshal([]byte(contents), &cfg) != nil {
		if json.Unmarshal([]byte(contents), &cfg) != nil {
			return false
		}
	}

	for _, ws := range cfg.Workspaces {
		if ws.Password != "" && !strings.Contains(ws.Password, "$") {
			return true
		}
		// Credentials inside a URL, e.g. redis://:pw@host:6379. A user part
		// with no colon counts too: redis://pw@host:6379 sends it as the
		// password.
		if _, rest, isURL := strings.Cut(ws.Redis, "://"); isURL {
			if i := strings.LastIndex(rest, "@"); i > 0 && !strings.Contains(rest[:i], "$") {
				return true
			}
		}
	}

	return false
}
