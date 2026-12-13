package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests exercise context resolution and discovery parsing only, so they
// do not need a running Redis: pools are built lazily and never dialed.

func testWorkspaces() []Workspace {
	return []Workspace{
		{Name: "prod", Addr: "prod:6379", DB: 0, Namespace: "work"},
		{Name: "staging", Addr: "staging:6379", DB: 3, Namespace: "staging_work"},
	}
}

func TestNewRegistryValidation(t *testing.T) {
	pool := &redis.Pool{}

	cases := []struct {
		name       string
		workspaces []Workspace
		wantErr    string
	}{
		{"no workspaces", nil, "at least one workspace"},
		{"missing name", []Workspace{{Addr: "x:6379"}}, "has no name"},
		{
			"duplicate name",
			[]Workspace{{Name: "a", Addr: "x:6379"}, {Name: "a", Addr: "y:6379"}},
			"duplicate workspace name",
		},
		{"no endpoint", []Workspace{{Name: "a"}}, "either an address or a pool"},
		{"negative db", []Workspace{{Name: "a", Addr: "x:6379", DB: -1}}, "negative database"},
		{"pool only is valid", []Workspace{{Name: "a", Pool: pool}}, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newRegistry(tc.workspaces, false)
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestRegistryResolveDefaults(t *testing.T) {
	r, err := newRegistry(testWorkspaces(), false)
	require.NoError(t, err)

	// An empty selection lands on the first workspace's own defaults.
	v, err := r.resolve("", -1, "")
	require.NoError(t, err)
	assert.Equal(t, "prod", v.Workspace)
	assert.Equal(t, 0, v.DB)
	assert.Equal(t, "work", v.Namespace)

	// Naming a workspace takes that workspace's defaults, not the first one's.
	v, err = r.resolve("staging", -1, "")
	require.NoError(t, err)
	assert.Equal(t, "staging", v.Workspace)
	assert.Equal(t, 3, v.DB)
	assert.Equal(t, "staging_work", v.Namespace)

	// Explicit components win over the defaults.
	v, err = r.resolve("staging", 7, "other")
	require.NoError(t, err)
	assert.Equal(t, 7, v.DB)
	assert.Equal(t, "other", v.Namespace)
}

func TestRegistryDefaultsToDatabaseInURL(t *testing.T) {
	cases := []struct {
		name string
		addr string
		db   int
		want int
	}{
		{"url path is the default", "redis://:pw@host:6379/1", 0, 1},
		{"rediss url path", "rediss://host:6379/7", 0, 7},
		{"explicit db wins over url path", "redis://host:6379/1", 4, 4},
		{"url without path", "redis://host:6379", 0, 0},
		{"url with bare slash", "redis://host:6379/", 0, 0},
		{"plain host:port", "host:6379", 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := newRegistry([]Workspace{{Name: "a", Addr: tc.addr, DB: tc.db, Namespace: "work"}}, false)
			require.NoError(t, err)

			v, err := r.resolve("", -1, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, v.DB)
		})
	}
}

func TestRegistryResolveUnknownWorkspace(t *testing.T) {
	r, err := newRegistry(testWorkspaces(), false)
	require.NoError(t, err)

	_, err = r.resolve("nope", -1, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown workspace "nope"`)
}

func TestRegistryCachesViewsAndPools(t *testing.T) {
	r, err := newRegistry(testWorkspaces(), false)
	require.NoError(t, err)

	first, err := r.resolve("prod", 2, "ns")
	require.NoError(t, err)
	again, err := r.resolve("prod", 2, "ns")
	require.NoError(t, err)
	assert.Same(t, first, again, "the same context should reuse its client")

	other, err := r.resolve("prod", 2, "different")
	require.NoError(t, err)
	assert.NotSame(t, first, other)
	assert.Same(t, first.pool, other.pool, "namespaces in one database share a pool")

	otherDB, err := r.resolve("prod", 5, "ns")
	require.NoError(t, err)
	assert.NotSame(t, first.pool, otherDB.pool, "each database needs its own pool")
}

func TestRegistrySuppliedPoolIsPinnedToItsDatabase(t *testing.T) {
	pool := &redis.Pool{}
	r, err := newRegistry([]Workspace{{Name: "embedded", Pool: pool, DB: 0, Namespace: "work"}}, false)
	require.NoError(t, err)

	v, err := r.resolve("embedded", 0, "work")
	require.NoError(t, err)
	assert.Same(t, pool, v.pool)

	_, err = r.resolve("embedded", 1, "work")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no redis address configured")
}

func TestServerResolveFromRequest(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	t.Run("headers", func(t *testing.T) {
		r := httptest.NewRequest("GET", "/api/queues", nil)
		r.Header.Set(headerWorkspace, "staging")
		r.Header.Set(headerDB, "4")
		r.Header.Set(headerNamespace, "custom")

		v, err := s.resolve(r)
		require.NoError(t, err)
		assert.Equal(t, "staging/4/custom", v.String())
	})

	t.Run("query parameters", func(t *testing.T) {
		r := httptest.NewRequest("GET", "/api/queues?workspace=staging&db=4&ns=custom", nil)

		v, err := s.resolve(r)
		require.NoError(t, err)
		assert.Equal(t, "staging/4/custom", v.String())
	})

	t.Run("headers take precedence over query parameters", func(t *testing.T) {
		r := httptest.NewRequest("GET", "/api/queues?workspace=prod&db=1&ns=fromquery", nil)
		r.Header.Set(headerWorkspace, "staging")

		v, err := s.resolve(r)
		require.NoError(t, err)
		// The workspace came from the header; db and ns still come from the query.
		assert.Equal(t, "staging/1/fromquery", v.String())
	})

	t.Run("no selection falls back to the first workspace", func(t *testing.T) {
		v, err := s.resolve(httptest.NewRequest("GET", "/api/queues", nil))
		require.NoError(t, err)
		assert.Equal(t, "prod/0/work", v.String())
	})

	t.Run("invalid database", func(t *testing.T) {
		r := httptest.NewRequest("GET", "/api/queues?db=abc", nil)
		_, err := s.resolve(r)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid database")
	})
}

func TestBadSelectorIsClientError(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	request, _ := http.NewRequest("GET", "/api/queues?workspace=missing", nil)
	s.ServeHTTP(recorder, request)

	assert.Equal(t, 400, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "unknown workspace")
}

func TestContextsEndpoint(t *testing.T) {
	workspaces := append(testWorkspaces(), Workspace{
		Name:      "embedded",
		Pool:      &redis.Pool{},
		Namespace: "work",
	})
	workspaces[0].Addr = "redis://user:hunter2@prod:6379"

	s, err := NewServerWithWorkspaces(workspaces, ":6666")
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	request, _ := http.NewRequest("GET", "/api/contexts", nil)
	s.ServeHTTP(recorder, request)
	require.Equal(t, 200, recorder.Code)

	var resp contextsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Len(t, resp.Workspaces, 3)

	// Configuration order is preserved: the UI opens on the first workspace.
	assert.Equal(t, "prod", resp.Workspaces[0].Name)
	assert.Equal(t, "redis://redacted@prod:6379", resp.Workspaces[0].Address)
	assert.True(t, resp.Workspaces[0].DBSwitchable)

	assert.Equal(t, 3, resp.Workspaces[1].DB)
	assert.Equal(t, "staging_work", resp.Workspaces[1].Namespace)

	// A workspace built from a supplied pool cannot change database.
	assert.False(t, resp.Workspaces[2].DBSwitchable)
	assert.Empty(t, resp.Workspaces[2].Address)
}

func TestNewServerStaysSingleWorkspace(t *testing.T) {
	s := NewServer("legacy_ns", &redis.Pool{}, ":6666")

	v, err := s.resolve(httptest.NewRequest("GET", "/api/queues", nil))
	require.NoError(t, err)
	assert.Equal(t, "default/0/legacy_ns", v.String())
}

func TestRedactAddr(t *testing.T) {
	cases := map[string]string{
		"prod:6379":                       "prod:6379",
		":6379":                           ":6379",
		"redis://prod:6379":               "redis://prod:6379",
		"redis://prod:6379/2":             "redis://prod:6379/2",
		"redis://:hunter2@prod:6379":      "redis://redacted@prod:6379",
		"rediss://user:hunter2@prod:6379": "rediss://redacted@prod:6379",
		// redigo sends a lone user part as the password.
		"redis://hunter2@prod:6379":   "redis://redacted@prod:6379",
		"redis://hunter2@prod:6379/3": "redis://redacted@prod:6379/3",
		// Not parseable as URLs: an unescaped space, and a bad escape.
		"redis://:hun ter2@prod:6379":   "redis://redacted@prod:6379",
		"redis://:hun%zzter2@prod:6379": "redis://redacted@prod:6379",
		"redis://hun ter2":              "redis://(unparseable)",
		"hunter2@prod:6379":             "redacted@prod:6379",
	}

	for addr, want := range cases {
		got := RedactAddress(addr)
		assert.Equal(t, want, got, addr)
		if addr != "redis://hun ter2" {
			assert.NotContains(t, got, "ter2", addr)
		}
	}
}

func TestParseKeyspace(t *testing.T) {
	info := "# Keyspace\r\ndb0:keys=12,expires=3,avg_ttl=0\r\ndb5:keys=7,expires=0,avg_ttl=0\r\n"

	parsed := parseKeyspace(info)
	require.Len(t, parsed, 2)
	assert.Equal(t, databaseInfo{DB: 0, Keys: 12, Expires: 3}, parsed[0])
	assert.Equal(t, databaseInfo{DB: 5, Keys: 7}, parsed[5])

	// Databases absent from INFO hold no keys.
	_, ok := parsed[1]
	assert.False(t, ok)
}

func TestNamespaceFromKey(t *testing.T) {
	assert.Equal(t, "work", namespaceFromKey("work:known_jobs", "known_jobs"))
	assert.Equal(t, "my:app", namespaceFromKey("my:app:worker_pools", "worker_pools"))
	// A namespace of "" has no useful representation in the switcher.
	assert.Equal(t, "", namespaceFromKey("known_jobs", "known_jobs"))
}
