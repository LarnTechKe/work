package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LarnTechKe/work/webui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, name, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	return path
}

func TestLoadConfigYAML(t *testing.T) {
	path := writeConfig(t, "workspaces.yaml", `
workspaces:
  - name: production
    redis: redis://:s3cret@prod:6379
    db: 0
    namespace: work
  - name: staging
    redis: staging:6379
    password: hunter2
    db: 2
    max_idle: 5
    max_active: 10
`)

	workspaces, _, err := loadConfig(path)
	require.NoError(t, err)
	require.Len(t, workspaces, 2)

	assert.Equal(t, "production", workspaces[0].Name)
	assert.Equal(t, "redis://:s3cret@prod:6379", workspaces[0].Addr)
	assert.Equal(t, 0, workspaces[0].DB)
	assert.Equal(t, "work", workspaces[0].Namespace)

	assert.Equal(t, "hunter2", workspaces[1].Password)
	assert.Equal(t, 2, workspaces[1].DB)
	assert.Equal(t, 5, workspaces[1].MaxIdle)
	assert.Equal(t, 10, workspaces[1].MaxActive)
	// An omitted namespace falls back to the default rather than the empty one.
	assert.Equal(t, defaultNamespace, workspaces[1].Namespace)
}

func TestLoadConfigJSON(t *testing.T) {
	path := writeConfig(t, "workspaces.json",
		`{"workspaces":[{"name":"local","redis":":6379","db":1,"namespace":"work"}]}`)

	workspaces, _, err := loadConfig(path)
	require.NoError(t, err)
	require.Len(t, workspaces, 1)
	assert.Equal(t, ":6379", workspaces[0].Addr)
	assert.Equal(t, 1, workspaces[0].DB)
}

func TestLoadConfigErrors(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		contents string
		wantErr  string
	}{
		{"unsupported extension", "workspaces.toml", "", "unsupported config extension"},
		{"empty", "workspaces.yaml", "workspaces: []", "defines no workspaces"},
		{"unnamed workspace", "workspaces.yaml", "workspaces:\n  - redis: :6379\n", "has no name"},
		{"no address", "workspaces.yaml", "workspaces:\n  - name: a\n", "has no redis address"},
		{"malformed", "workspaces.yaml", "workspaces: [oops", "parse"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := loadConfig(writeConfig(t, tc.filename, tc.contents))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	_, _, err := loadConfig(filepath.Join(t.TempDir(), "absent.yaml"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// The example config shipped alongside the binary must stay loadable, given
// the environment variables it documents.
func TestExampleConfigIsValid(t *testing.T) {
	t.Setenv("REDIS_PROD_URL", "redis://prod:6379")
	t.Setenv("REDIS_STAGING_PASSWORD", "hunter2")

	workspaces, _, err := loadConfig("workspaces.example.yaml")
	require.NoError(t, err)
	assert.NotEmpty(t, workspaces)
}

func TestLoadConfigExpandsEnvVars(t *testing.T) {
	t.Setenv("TEST_REDIS_URL", "redis://:s3cret@prod:6379")
	t.Setenv("TEST_REDIS_PASSWORD", "hunter2")

	path := writeConfig(t, "workspaces.yaml", `
workspaces:
  - name: production
    redis: ${TEST_REDIS_URL}
  - name: staging
    redis: staging:6379
    password: ${TEST_REDIS_PASSWORD}
`)

	workspaces, _, err := loadConfig(path)
	require.NoError(t, err)

	// The secret lives in the environment; the file only references it.
	assert.Equal(t, "redis://:s3cret@prod:6379", workspaces[0].Addr)
	assert.Equal(t, "hunter2", workspaces[1].Password)
}

func TestLoadConfigRejectsUnsetEnvVars(t *testing.T) {
	path := writeConfig(t, "workspaces.yaml", `
workspaces:
  - name: a
    redis: ${TEST_ABSENT_URL}
    password: ${TEST_ABSENT_PASSWORD}
`)

	// Expanding to "" would connect with no password, or to the wrong host.
	_, _, err := loadConfig(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "environment variable(s) not set")
	assert.Contains(t, err.Error(), "TEST_ABSENT_PASSWORD")
	assert.Contains(t, err.Error(), "TEST_ABSENT_URL")
}

func TestExpandEnvLiteralDollar(t *testing.T) {
	t.Setenv("TEST_PRESENT", "value")

	var missing []string
	// "$$" is the escape for a password that genuinely contains a dollar sign.
	assert.Equal(t, "pa$$word", expandEnv("pa$$$$word", &missing))
	assert.Equal(t, "value", expandEnv("$TEST_PRESENT", &missing))
	assert.Empty(t, missing)
}

func TestHasInlineCredential(t *testing.T) {
	cases := map[string]struct {
		contents string
		want     bool
	}{
		"inline password": {"workspaces:\n  - name: a\n    redis: h:6379\n    password: hunter2\n", true},
		"password in url": {"workspaces:\n  - name: a\n    redis: redis://:hunter2@h:6379\n", true},
		"env password":    {"workspaces:\n  - name: a\n    redis: h:6379\n    password: ${PW}\n", false},
		"env url":         {"workspaces:\n  - name: a\n    redis: ${URL}\n", false},
		"no credential":   {"workspaces:\n  - name: a\n    redis: :6379\n", false},
		// redigo sends a lone user part as the password.
		"lone secret in url":  {"workspaces:\n  - name: a\n    redis: redis://hunter2@h:6379\n", true},
		"password in tls url": {"workspaces:\n  - name: a\n    redis: rediss://:hunter2@h:6379\n", true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, hasInlineCredential(tc.contents))
		})
	}
}

// The shipped example must never contain a real-looking secret.
func TestExampleConfigHasNoInlineCredentials(t *testing.T) {
	contents, err := os.ReadFile("workspaces.example.yaml")
	require.NoError(t, err)
	assert.False(t, hasInlineCredential(string(contents)),
		"the example config should reference credentials as ${ENV_VAR}")
}

func TestLoadConfigRestrict(t *testing.T) {
	path := writeConfig(t, "ws.yaml", "restrict: true\nworkspaces:\n  - name: a\n    redis: h:6379\n")
	_, options, err := loadConfig(path)
	require.NoError(t, err)
	assert.True(t, options.Restrict)

	path = writeConfig(t, "ws.json", `{"restrict": true, "workspaces": [{"name": "a", "redis": "h:6379"}]}`)
	_, options, err = loadConfig(path)
	require.NoError(t, err)
	assert.True(t, options.Restrict)

	// Off unless asked for, so existing files behave as before.
	path = writeConfig(t, "plain.yaml", "workspaces:\n  - name: a\n    redis: h:6379\n")
	_, options, err = loadConfig(path)
	require.NoError(t, err)
	assert.False(t, options.Restrict)
}

// A URL that cannot be parsed must stop startup without its password being
// printed.
func TestInvalidRedisURLFailsWithoutLeaking(t *testing.T) {
	path := writeConfig(t, "ws.yaml", "workspaces:\n  - name: a\n    redis: 'redis://:s3cr et@h:6379'\n")
	workspaces, options, err := loadConfig(path)
	require.NoError(t, err)

	_, err = webui.NewServerWithOptions(workspaces, ":0", options)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `workspace "a"`)
	assert.NotContains(t, err.Error(), "s3cr")
}

func TestLoadConfigAllowedHosts(t *testing.T) {
	path := writeConfig(t, "ws.yaml", "allowed_hosts:\n  - localhost\n  - jobs.example.org\nworkspaces:\n  - name: a\n    redis: h:6379\n")
	_, options, err := loadConfig(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"localhost", "jobs.example.org"}, options.AllowedHosts)

	path = writeConfig(t, "ws.json", `{"allowed_hosts": ["localhost"], "workspaces": [{"name": "a", "redis": "h:6379"}]}`)
	_, options, err = loadConfig(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"localhost"}, options.AllowedHosts)

	path = writeConfig(t, "plain.yaml", "workspaces:\n  - name: a\n    redis: h:6379\n")
	_, options, err = loadConfig(path)
	require.NoError(t, err)
	assert.Empty(t, options.AllowedHosts)
}
