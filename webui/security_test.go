package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serve runs one request through the full handler chain.
func serve(s *Server, r *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, r)
	return recorder
}

func errorOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]string
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
	return body["error"]
}

// A request another site can make a browser send must not change anything.
// None of these reach a handler, so no Redis is involved.
func TestWriteGuardRejectsForgeableRequests(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	const enqueue = `{"job_name":"wat","allow_unknown":true}`

	cases := []struct {
		name    string
		method  string
		path    string
		body    string
		headers map[string]string
		want    string
	}{
		{
			name: "form post with no headers", method: "POST", path: "/api/delete_all_dead_jobs",
			want: "X-Work-Workspace",
		},
		{
			name: "target chosen in the query string", method: "POST",
			path: "/api/delete_all_dead_jobs?workspace=prod&db=0&ns=work",
			want: "X-Work-Workspace",
		},
		{
			name: "json smuggled as text/plain", method: "POST", path: "/api/enqueue", body: enqueue,
			headers: map[string]string{headerWorkspace: "prod", "Content-Type": "text/plain"},
			want:    "Content-Type: application/json",
		},
		{
			name: "body with no content type", method: "POST", path: "/api/enqueue", body: enqueue,
			headers: map[string]string{headerWorkspace: "prod"},
			want:    "Content-Type: application/json",
		},
		{
			name: "form encoded body", method: "POST", path: "/api/periodic_schedules", body: enqueue,
			headers: map[string]string{headerWorkspace: "prod", "Content-Type": "application/x-www-form-urlencoded"},
			want:    "Content-Type: application/json",
		},
		{
			name: "cross-site fetch metadata", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Sec-Fetch-Site": "cross-site"},
			want:    "cross-site",
		},
		{
			name: "same-site is still another origin", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Sec-Fetch-Site": "same-site"},
			want:    "cross-site",
		},
		{
			name: "foreign origin", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Origin": "https://evil.example"},
			want:    "Origin",
		},
		{
			name: "opaque origin", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Origin": "null"},
			want:    "Origin",
		},
		{
			name: "same host on another port", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Origin": "http://example.com:8080"},
			want:    "Origin",
		},
		{
			name: "origin that is not a web page", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Origin": "chrome-extension://example.com"},
			want:    "Origin",
		},
		{
			name: "origin with a file transfer scheme", method: "POST", path: "/api/delete_all_dead_jobs",
			headers: map[string]string{headerWorkspace: "prod", "Origin": "ftp://example.com"},
			want:    "Origin",
		},
		{
			name: "delete", method: "DELETE", path: "/api/periodic_schedules/nightly",
			want: "X-Work-Workspace",
		},
		{
			name: "method the API does not use", method: "PUT", path: "/api/enqueue",
			want: "X-Work-Workspace",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// httptest.NewRequest addresses the request to example.com.
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			for name, value := range tc.headers {
				r.Header.Set(name, value)
			}

			recorder := serve(s, r)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
			assert.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
			assert.Contains(t, errorOf(t, recorder), tc.want)
		})
	}
}

func TestWriteGuardAcceptsTheUI(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	s := NewServer(schedNS, pool, ":6666")

	cases := map[string]map[string]string{
		"headers only, as curl would send":   {},
		"browser, same origin":               {"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"},
		"browser, origin host in other case": {"Origin": "http://EXAMPLE.com"},
		"typed into the address bar":         {"Sec-Fetch-Site": "none"},
		"https page, TLS ended at a proxy":   {"Sec-Fetch-Site": "same-origin", "Origin": "https://example.com"},
		"behind a proxy that rewrote Host":   {"Origin": "https://jobs.example.org", "X-Forwarded-Host": "jobs.example.org"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			// No body, as the UI sends this one.
			r := httptest.NewRequest("POST", "/api/delete_all_dead_jobs", nil)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set(headerWorkspace, "default")
			for name, value := range headers {
				r.Header.Set(name, value)
			}
			recorder := serve(s, r)
			assert.Equal(t, 200, recorder.Code, recorder.Body.String())
		})
	}

	t.Run("json body with a charset", func(t *testing.T) {
		r := httptest.NewRequest("POST", "/api/enqueue", strings.NewReader(`{"job_name":"wat","allow_unknown":true}`))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		r.Header.Set(headerWorkspace, "default")
		recorder := serve(s, r)
		assert.Equal(t, 200, recorder.Code, recorder.Body.String())
	})
}

// Reads stay as open as they were: a shared API link has no custom headers.
func TestWriteGuardLeavesReadsAlone(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	r := httptest.NewRequest("GET", "/api/contexts", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	assert.Equal(t, 200, serve(s, r).Code)

	r = httptest.NewRequest("GET", "/api/cron_preview?workspace=staging&spec=*/5+*+*+*+*", nil)
	recorder := serve(s, r)
	assert.Equal(t, 200, recorder.Code, recorder.Body.String())
	assert.Equal(t, "staging/3/staging_work", recorder.Header().Get(headerView))
}

// A write is aimed by its headers alone; the query string cannot redirect it.
func TestQuerySelectorsAreIgnoredOnWrites(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	r := httptest.NewRequest("POST", "/api/delete_all_dead_jobs?workspace=staging&db=7&ns=elsewhere", nil)
	r.Header.Set(headerWorkspace, "prod")
	v, err := s.resolve(r)
	require.NoError(t, err)
	assert.Equal(t, "prod/0/work", v.String())

	r = httptest.NewRequest("GET", "/api/queues?workspace=staging&db=7&ns=elsewhere", nil)
	v, err = s.resolve(r)
	require.NoError(t, err)
	assert.Equal(t, "staging/7/elsewhere", v.String())
}

func TestSecurityHeaders(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	rejected := httptest.NewRequest("POST", "/api/enqueue", nil)
	for name, r := range map[string]*http.Request{
		"page":     httptest.NewRequest("GET", "/", nil),
		"asset":    httptest.NewRequest("GET", "/theme.js", nil),
		"api":      httptest.NewRequest("GET", "/api/contexts", nil),
		"rejected": rejected,
	} {
		t.Run(name, func(t *testing.T) {
			h := serve(s, r).Header()
			assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
			assert.Equal(t, "DENY", h.Get("X-Frame-Options"))
			assert.Equal(t, "same-origin", h.Get("Referrer-Policy"))
			csp := h.Get("Content-Security-Policy")
			assert.Contains(t, csp, "frame-ancestors 'none'")
			assert.Contains(t, csp, "default-src 'self'")
			assert.NotContains(t, csp, "unsafe")
		})
	}
}

// The policy allows no inline script or style, so the page must have none.
func TestIndexPageFitsThePolicy(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	page := serve(s, httptest.NewRequest("GET", "/", nil)).Body.String()
	require.Contains(t, page, `<div id="root">`)
	assert.NotContains(t, page, "<style")
	assert.NotContains(t, page, " style=")
	assert.NotRegexp(t, `<script(?:[^>]*)>\s*[^<\s]`, page, "inline script")
	assert.NotRegexp(t, `(?:src|href)="(?:https?:)?//`, page, "resource from another origin")
	assert.NotRegexp(t, `\son[a-z]+=`, page, "inline event handler")
}

func TestRequestBodyIsBounded(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	huge := `{"job_name":"wat","args":{"pad":"` + strings.Repeat("x", maxBodyBytes) + `"}}`
	for _, path := range []string{"/api/enqueue", "/api/periodic_schedules"} {
		r := uiRequest("POST", path, strings.NewReader(huge))
		r.Header.Set(headerWorkspace, "prod")
		recorder := serve(s, r)
		assert.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code, path)
		assert.Contains(t, errorOf(t, recorder), "larger than")
	}

	r := uiRequest("POST", "/api/enqueue", strings.NewReader(`{"job_name":`))
	r.Header.Set(headerWorkspace, "prod")
	recorder := serve(s, r)
	assert.Equal(t, 400, recorder.Code)
	assert.Contains(t, errorOf(t, recorder), "not valid JSON")
}

func TestServerHasTimeouts(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	assert.Positive(t, s.server.ReadHeaderTimeout)
	assert.Positive(t, s.server.ReadTimeout)
	assert.Positive(t, s.server.WriteTimeout)
	assert.Positive(t, s.server.IdleTimeout)
	assert.NotNil(t, s.server.Handler)
}

// --- Selector limits ---

func TestNamespaceAndDatabaseLimits(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	good := []string{"work", "my_app:jobs", "team-a.billing/v2", "{tag}:jobs", strings.Repeat("n", maxNamespaceLength)}
	for _, ns := range good {
		r := httptest.NewRequest("GET", "/api/queues", nil)
		r.Header.Set(headerNamespace, ns)
		_, err := s.resolve(r)
		assert.NoError(t, err, ns)
	}

	bad := []string{"two words", "tab\there", "nul\x00", "del\x7f", "café", "all*", "any?", "set[ab]", `back\slash`, strings.Repeat("n", maxNamespaceLength+1)}
	for _, ns := range bad {
		_, err := s.registry.resolve("prod", -1, ns)
		require.Error(t, err, "%q", ns)
		assert.Contains(t, err.Error(), "invalid namespace", "%q", ns)
	}

	for _, db := range []string{"-1", "1024", "99999999999999999999", "1e3", "0x10"} {
		recorder := serve(s, httptest.NewRequest("GET", "/api/queues?db="+db, nil))
		assert.Equal(t, 400, recorder.Code, db)
		assert.Contains(t, errorOf(t, recorder), "invalid database", db)

		recorder = serve(s, httptest.NewRequest("GET", "/api/contexts/prod/namespaces?db="+db, nil))
		assert.Equal(t, 400, recorder.Code, db)
	}

	// A namespace the operator configured is theirs to choose.
	odd, err := newRegistry([]Workspace{{Name: "odd", Addr: "x:6379", Namespace: "has space"}}, false)
	require.NoError(t, err)
	v, err := odd.resolve("odd", -1, "")
	require.NoError(t, err)
	assert.Equal(t, "has space", v.Namespace)
}

// --- Restrict ---

func restrictedWorkspaces() []Workspace {
	return []Workspace{
		{Name: "orders", Addr: "redis://:pw@shared:6379", DB: 0, Namespace: "orders"},
		{Name: "billing", Addr: "shared:6379", DB: 1, Namespace: "billing"},
		{Name: "ledger", Addr: "SHARED:6379", DB: 1, Namespace: "ledger"},
		{Name: "other", Addr: "elsewhere:6379", DB: 0, Namespace: "work"},
	}
}

func TestRestrictLimitsSelection(t *testing.T) {
	r, err := newRegistry(restrictedWorkspaces(), true)
	require.NoError(t, err)

	allowed := []struct {
		ws   string
		db   int
		ns   string
		want string
	}{
		{"orders", -1, "", "orders/0/orders"},
		{"orders", 1, "billing", "orders/1/billing"},
		{"orders", 1, "ledger", "orders/1/ledger"},
		// Switching database without naming a namespace opens on one that
		// database allows.
		{"orders", 1, "", "orders/1/billing"},
		{"billing", 0, "", "billing/0/orders"},
		{"other", -1, "", "other/0/work"},
	}
	for _, tc := range allowed {
		v, err := r.resolve(tc.ws, tc.db, tc.ns)
		require.NoError(t, err, "%+v", tc)
		assert.Equal(t, tc.want, v.String())
	}

	refused := []struct {
		ws string
		db int
		ns string
	}{
		{"orders", 0, "billing"}, // declared, but for database 1
		{"orders", 1, "orders"},
		{"orders", 0, "secrets"},
		{"orders", 2, ""},
		{"orders", 0, "work"}, // belongs to another endpoint
		{"other", 0, "orders"},
		{"other", 1, ""},
	}
	for _, tc := range refused {
		_, err := r.resolve(tc.ws, tc.db, tc.ns)
		var forbidden *forbiddenError
		require.ErrorAs(t, err, &forbidden, "%+v", tc)
	}
}

func TestRestrictOverHTTP(t *testing.T) {
	s, err := NewServerWithOptions(restrictedWorkspaces(), ":6666", Options{Restrict: true})
	require.NoError(t, err)

	recorder := serve(s, httptest.NewRequest("GET", "/api/cron_preview?workspace=orders&ns=secrets&spec=@hourly", nil))
	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Contains(t, errorOf(t, recorder), "not available")

	recorder = serve(s, httptest.NewRequest("GET", "/api/cron_preview?workspace=orders&db=5&spec=@hourly", nil))
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	r := uiRequest("POST", "/api/delete_all_dead_jobs", nil)
	r.Header.Set(headerWorkspace, "other")
	r.Header.Set(headerNamespace, "orders")
	assert.Equal(t, http.StatusForbidden, serve(s, r).Code)

	recorder = serve(s, httptest.NewRequest("GET", "/api/cron_preview?workspace=orders&db=1&ns=ledger&spec=@hourly", nil))
	assert.Equal(t, 200, recorder.Code, recorder.Body.String())

	// Discovery answers from the configuration, without scanning Redis.
	var namespaces []string
	recorder = serve(s, httptest.NewRequest("GET", "/api/contexts/orders/namespaces?db=1", nil))
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &namespaces))
	assert.Equal(t, []string{"billing", "ledger"}, namespaces)

	recorder = serve(s, httptest.NewRequest("GET", "/api/contexts/orders/namespaces", nil))
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &namespaces))
	assert.Equal(t, []string{"orders"}, namespaces)

	recorder = serve(s, httptest.NewRequest("GET", "/api/contexts/orders/namespaces?db=2", nil))
	assert.Equal(t, http.StatusForbidden, recorder.Code)
}

func TestRestrictFiltersDatabases(t *testing.T) {
	reported := []databaseInfo{{DB: 0, Keys: 4}, {DB: 1, Keys: 9}, {DB: 2, Keys: 1}}
	assert.Equal(t,
		[]databaseInfo{{DB: 1, Keys: 9}, {DB: 20}},
		onlyDatabases(reported, map[int]bool{1: true, 20: true}))

	// Against a real server: every database is listed normally, and only the
	// declared one when restricted.
	workspaces := []Workspace{{Name: "local", Addr: ":6379", DB: 0, Namespace: schedNS}}
	list := func(options Options) []databaseInfo {
		s, err := NewServerWithOptions(workspaces, ":6666", options)
		require.NoError(t, err)
		recorder := serve(s, httptest.NewRequest("GET", "/api/contexts/local/databases", nil))
		require.Equal(t, 200, recorder.Code, recorder.Body.String())
		var dbs []databaseInfo
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &dbs))
		return dbs
	}
	assert.Greater(t, len(list(Options{})), 1)
	restricted := list(Options{Restrict: true})
	require.Len(t, restricted, 1)
	assert.Equal(t, 0, restricted[0].DB)
}

func TestWithoutRestrictEverythingStaysReachable(t *testing.T) {
	r, err := newRegistry(restrictedWorkspaces(), false)
	require.NoError(t, err)
	v, err := r.resolve("orders", 9, "anything")
	require.NoError(t, err)
	assert.Equal(t, "orders/9/anything", v.String())
}

// --- Credentials ---

func TestInvalidAddressFailsStartupWithoutLeaking(t *testing.T) {
	bad := []string{
		"redis://:s3cret pw@prod:6379",   // unescaped space
		"redis://:s3cret%zz@prod:6379",   // bad escape
		"redis://:s3cret@prod:6379/main", // database is not a number
		"redis://:s3cret@",               // no host
		"http://s3cret@prod:6379",        // not redis
		"s3cret@prod",                    // no port
	}
	for _, addr := range bad {
		_, err := NewServerWithWorkspaces([]Workspace{{Name: "prod", Addr: addr}}, ":6666")
		require.Error(t, err, addr)
		assert.Contains(t, err.Error(), `workspace "prod"`, addr)
		assert.NotContains(t, err.Error(), "s3cret", addr)
		assert.NotContains(t, err.Error(), "prod:6379", addr)
	}

	good := []string{":6379", "prod:6379", "[::1]:6379", "redis://prod", "redis://:s3cret@prod:6379/2", "rediss://user:p%40ss@prod:6380"}
	for _, addr := range good {
		_, err := NewServerWithWorkspaces([]Workspace{{Name: "prod", Addr: addr}}, ":6666")
		assert.NoError(t, err, addr)
	}
}

func TestDialFailureIsNotReturnedToClients(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	// Port 1 refuses connections, so the dial fails at once.
	s, err := NewServerWithWorkspaces([]Workspace{
		{Name: "url", Addr: "redis://admin:s3cret@127.0.0.1:1/0", Namespace: "work"},
		{Name: "plain", Addr: "127.0.0.1:1", Password: "hunter2", Namespace: "work"},
	}, ":6666")
	require.NoError(t, err)

	for _, path := range []string{
		"/api/queues?workspace=url",
		"/api/redis_info?workspace=plain",
		"/api/contexts/url/databases",
		"/api/contexts/url/namespaces?db=3",
	} {
		recorder := serve(s, httptest.NewRequest("GET", path, nil))
		assert.Equal(t, http.StatusBadGateway, recorder.Code, path)
		body := recorder.Body.String()
		assert.Contains(t, body, "cannot reach Redis for workspace", path)
		for _, secret := range []string{"s3cret", "hunter2", "admin", "127.0.0.1", "connection refused"} {
			assert.NotContains(t, body, secret, path)
		}
	}

	r := uiRequest("POST", "/api/enqueue", strings.NewReader(`{"job_name":"wat","allow_unknown":true}`))
	r.Header.Set(headerWorkspace, "url")
	recorder := serve(s, r)
	assert.Equal(t, http.StatusBadGateway, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "s3cret")

	// The operator still gets the cause, once per workspace and without the
	// credentials.
	out := logged.String()
	assert.Contains(t, out, `workspace "url"`)
	assert.Contains(t, out, "redis://redacted@127.0.0.1:1/0")
	assert.Contains(t, out, "connect")
	assert.NotContains(t, out, "s3cret")
	assert.NotContains(t, out, "hunter2")
	assert.Equal(t, 1, strings.Count(out, `workspace "url"`), "a Redis that stays down should not flood the log")
}

func TestRedactError(t *testing.T) {
	ws := &Workspace{Name: "prod", Addr: "redis://admin:p%40ss w0rd@prod:6379", Password: "hunter2"}
	err := fmt.Errorf(`parse %q: invalid userinfo; AUTH hunter2 failed for p@ss w0rd`, ws.Addr)
	msg := redactError(err, ws)
	for _, secret := range []string{"p%40ss", "w0rd", "p@ss", "hunter2"} {
		assert.NotContains(t, msg, secret)
	}
	assert.Contains(t, msg, "prod:6379")

	lone := &Workspace{Name: "prod", Addr: "redis://s3cret@prod:6379"}
	assert.NotContains(t, redactError(errors.New("dial redis://s3cret@prod:6379: s3cret rejected"), lone), "s3cret")
}

// --- Cache bounds ---

func TestPoolCacheIsBounded(t *testing.T) {
	// Nothing listens on port 1, so a pool that is asked for a connection
	// fails at once instead of looking a host name up.
	r, err := newRegistry([]Workspace{{Name: "prod", Addr: "127.0.0.1:1", Namespace: "work"}}, false)
	require.NoError(t, err)

	own, err := r.resolve("prod", -1, "")
	require.NoError(t, err)
	r.release(own)

	// Hold the first extra pool as a request in flight would.
	held, err := r.resolve("prod", 1, "work")
	require.NoError(t, err)

	for db := 2; db <= 200; db++ {
		v, err := r.resolve("prod", db, "work")
		require.NoError(t, err)
		r.release(v)
	}

	extra := 0
	for _, e := range r.pools {
		if !e.keep {
			extra++
		}
	}
	assert.Equal(t, maxExtraPools, extra)
	assert.Contains(t, r.pools, poolKey{workspace: "prod", db: 0}, "a workspace's own database is never evicted")
	assert.Contains(t, r.pools, poolKey{workspace: "prod", db: 200}, "the most recent pool stays")
	assert.NotContains(t, r.pools, poolKey{workspace: "prod", db: 1})
	assert.LessOrEqual(t, len(r.views), maxExtraPools+1, "views of an evicted pool go with it")

	// Evicted while in use: left open until the request is done with it.
	assert.True(t, held.entry.evicted)
	assert.NotEqual(t, "redigo: get on closed pool", poolState(held))
	r.release(held)
	assert.Equal(t, "redigo: get on closed pool", poolState(held))

	// Asking again builds a fresh pool rather than handing back the closed one.
	again, err := r.resolve("prod", 1, "work")
	require.NoError(t, err)
	assert.NotSame(t, held.pool, again.pool)

	// The pool an embedding program supplied is never closed.
	supplied := newTestPool("127.0.0.1:1")
	e, err := newRegistry([]Workspace{{Name: "embedded", Pool: supplied, Addr: "127.0.0.1:1", Namespace: "work"}}, false)
	require.NoError(t, err)
	for db := 1; db <= 100; db++ {
		v, err := e.resolve("embedded", db, "work")
		require.NoError(t, err)
		e.release(v)
	}
	v, err := e.resolve("embedded", 0, "work")
	require.NoError(t, err)
	assert.Same(t, supplied, v.pool)
	e.release(v)
	assert.NotEqual(t, "redigo: get on closed pool", poolState(v))
}

// poolState reports why a view's pool cannot hand out a connection. The pools
// here point at a port that refuses connections, so an open pool reports a
// dial error and a closed one says it is closed.
func poolState(v *view) string {
	conn := v.pool.Get()
	defer conn.Close()
	if err := conn.Err(); err != nil {
		return err.Error()
	}
	return "connected"
}

func TestViewCacheIsBounded(t *testing.T) {
	r, err := newRegistry(testWorkspaces(), false)
	require.NoError(t, err)

	var last *view
	for i := 0; i < maxViews*3; i++ {
		last, err = r.resolve("prod", -1, fmt.Sprintf("ns%d", i))
		require.NoError(t, err)
		r.release(last)
	}
	assert.Equal(t, maxViews, len(r.views))

	again, err := r.resolve("prod", -1, last.Namespace)
	require.NoError(t, err)
	assert.Same(t, last, again, "a recently used view is still cached")
	assert.Len(t, r.pools, 1, "namespaces in one database share its pool")
}

// --- Pool starvation ---

// together runs n requests at once and fails the test if they have not all
// answered within the limit. It returns how many got each status.
func together(t *testing.T, s *Server, n int, limit time.Duration, path string) map[int]int {
	t.Helper()
	codes := make(chan int, n)
	for i := 0; i < n; i++ {
		go func() {
			codes <- serve(s, httptest.NewRequest("GET", path, nil)).Code
		}()
	}

	counts := map[int]int{}
	deadline := time.After(limit)
	for i := 0; i < n; i++ {
		select {
		case code := <-codes:
			counts[code]++
		case <-deadline:
			t.Fatalf("%d of %d requests to %s were still waiting after %s", n-i, n, path, limit)
		}
	}
	return counts
}

// The client takes a second connection while holding one when it lists busy
// workers. Requests doing that at once used to hold every connection of a
// small pool while each waited for another, for good.
func TestConcurrentDashboardRequestsFinish(t *testing.T) {
	cleanKeyspace(schedNS, newTestPool(":6379"))

	own, err := NewServerWithWorkspaces([]Workspace{{Name: "default", Addr: ":6379", Namespace: schedNS}}, ":6666")
	require.NoError(t, err)
	// A supplied pool of three that waits, as the dashboard's own once was.
	supplied := NewServer(schedNS, newTestPool(":6379"), ":6666")

	for name, s := range map[string]*Server{"own pool": own, "supplied pool": supplied} {
		t.Run(name, func(t *testing.T) {
			for round := 0; round < 3; round++ {
				counts := together(t, s, 40, 20*time.Second, "/api/dashboard")
				assert.Equal(t, map[int]int{200: 40}, counts)
				counts = together(t, s, 40, 20*time.Second, "/api/busy_workers")
				assert.Equal(t, 40, counts[200]+counts[503], "%v", counts)
			}
			recorder := serve(s, httptest.NewRequest("GET", "/api/queues", nil))
			assert.Equal(t, 200, recorder.Code, recorder.Body.String())
		})
	}
}

// With every connection of a pool held elsewhere, requests are refused at
// once rather than left waiting, and work again when connections come back.
func TestStarvedPoolFailsFastAndRecovers(t *testing.T) {
	s, err := NewServerWithWorkspaces([]Workspace{{Name: "default", Addr: ":6379", Namespace: schedNS}}, ":6666")
	require.NoError(t, err)

	v, err := s.registry.resolve("default", -1, "")
	require.NoError(t, err)
	defer s.registry.release(v)
	require.Equal(t, defaultMaxActive, v.pool.MaxActive)

	held := make([]redis.Conn, 0, defaultMaxActive)
	for i := 0; i < defaultMaxActive; i++ {
		conn := v.pool.Get()
		_, err := conn.Do("PING")
		require.NoError(t, err)
		held = append(held, conn)
	}

	counts := together(t, s, defaultMaxActive+5, 5*time.Second, "/api/queues")
	assert.Equal(t, map[int]int{http.StatusServiceUnavailable: defaultMaxActive + 5}, counts)

	recorder := serve(s, httptest.NewRequest("GET", "/api/redis_info", nil))
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Contains(t, errorOf(t, recorder), "too many requests in progress")
	assert.NotEmpty(t, recorder.Header().Get("Retry-After"))

	for _, conn := range held {
		conn.Close()
	}
	counts = together(t, s, defaultMaxActive+5, 10*time.Second, "/api/queues")
	assert.Equal(t, map[int]int{200: defaultMaxActive + 5}, counts)
}

// Requests beyond what a pool admits wait their turn, but not for ever.
func TestBusyPoolQueuesThenGivesUp(t *testing.T) {
	defer func(d time.Duration) { poolWaitTimeout = d }(poolWaitTimeout)
	poolWaitTimeout = 150 * time.Millisecond

	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)
	v, err := s.registry.resolve("prod", -1, "")
	require.NoError(t, err)
	defer s.registry.release(v)

	// Occupy every place, as requests stuck in Redis would.
	require.Equal(t, defaultMaxActive/2, cap(v.entry.slots))
	for i := 0; i < cap(v.entry.slots); i++ {
		require.NoError(t, v.entry.enter(context.Background()))
	}

	// cron_preview is scoped to the workspace but never talks to Redis.
	const path = "/api/cron_preview?spec=@hourly"
	started := time.Now()
	counts := together(t, s, 20, 5*time.Second, path)
	assert.Equal(t, map[int]int{http.StatusServiceUnavailable: 20}, counts)
	assert.GreaterOrEqual(t, time.Since(started), poolWaitTimeout, "requests should queue before giving up")

	// A request the client has given up on stops waiting at once.
	poolWaitTimeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, v.entry.enter(ctx), errPoolBusy)

	// One place freed lets a waiting request through.
	done := make(chan int, 1)
	go func() { done <- serve(s, httptest.NewRequest("GET", path, nil)).Code }()
	time.Sleep(50 * time.Millisecond)
	v.entry.leave()
	select {
	case code := <-done:
		assert.Equal(t, 200, code)
	case <-time.After(5 * time.Second):
		t.Fatal("a queued request was not admitted when a place came free")
	}

	// Another workspace is unaffected throughout.
	assert.Equal(t, 200, serve(s, httptest.NewRequest("GET", path+"&workspace=staging", nil)).Code)
}

// --- Allowed hosts ---

func TestAllowedHosts(t *testing.T) {
	s, err := NewServerWithOptions(testWorkspaces(), ":6666", Options{
		AllowedHosts: []string{"localhost", "Dash.Example.org:8443", "::1"},
	})
	require.NoError(t, err)

	cases := []struct {
		host      string
		forwarded string
		want      int
	}{
		{"localhost", "", 200},
		{"localhost:5040", "", 200},
		{"LOCALHOST:5040", "", 200},
		{"dash.example.org:8443", "", 200},
		{"[::1]:5040", "", 200},
		// A proxy that rewrote Host: both names have to be listed.
		{"localhost:5040", "dash.example.org:8443", 200},

		// What a rebinding page sends: its own name, resolving here.
		{"evil.example:5040", "", 403},
		{"evil.example", "localhost", 403},
		{"localhost:5040", "evil.example", 403},
		{"localhost:5040", "localhost, evil.example", 403},
		{"dash.example.org", "", 403}, // listed for another port only
		{"dash.example.org:80", "", 403},
		{"127.0.0.1:5040", "", 403}, // not listed
		{"localhost.evil.example", "", 403},
		{"", "", 403},
	}
	for _, tc := range cases {
		for _, target := range []struct{ method, path string }{
			{"GET", "/"},
			{"GET", "/assets/missing.js"},
			{"GET", "/api/contexts"},
			{"POST", "/api/cron_preview"}, // refused before the write guard or the mux see it
		} {
			r := httptest.NewRequest(target.method, target.path, nil)
			r.Host = tc.host
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-Host", tc.forwarded)
			}
			recorder := serve(s, r)
			if tc.want == 403 {
				assert.Equal(t, 403, recorder.Code, "%s %s host=%q forwarded=%q", target.method, target.path, tc.host, tc.forwarded)
				assert.Contains(t, errorOf(t, recorder), "allowed_hosts")
				assert.Equal(t, "DENY", recorder.Header().Get("X-Frame-Options"))
			} else if target.method == "GET" {
				assert.Equal(t, 200, recorder.Code, "%s host=%q forwarded=%q", target.path, tc.host, tc.forwarded)
			} else {
				assert.NotContains(t, recorder.Body.String(), "allowed_hosts")
			}
		}
	}

	// Unset, as before: any host is answered.
	open, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/api/contexts", nil)
	r.Host = "evil.example:5040"
	assert.Equal(t, 200, serve(open, r).Code)
}

// --- Unknown API paths ---

func TestUnknownAPIPathIsJSONNotFound(t *testing.T) {
	s, err := NewServerWithWorkspaces(testWorkspaces(), ":6666")
	require.NoError(t, err)

	for _, target := range []struct{ method, path string }{
		{"GET", "/api/nope"},
		{"GET", "/api/"},
		{"HEAD", "/api/nope"},
		{"GET", "/api/queues/extra"},
		{"GET", "/api/contexts/prod"},
		{"GET", "/api/enqueue"}, // exists, but not for GET
		{"POST", "/api/nope"},
		{"POST", "/api/queues"},
		{"DELETE", "/api/periodic_schedules"},
		{"PUT", "/api/enqueue"},
		{"PATCH", "/api/nope/deeper/still"},
	} {
		r := uiRequest(target.method, target.path, nil)
		r.Header.Set(headerWorkspace, "prod")
		recorder := serve(s, r)
		assert.Equal(t, 404, recorder.Code, "%s %s", target.method, target.path)
		assert.Contains(t, recorder.Header().Get("Content-Type"), "application/json", "%s %s", target.method, target.path)
		if target.method != "HEAD" {
			assert.Contains(t, errorOf(t, recorder), "no API endpoint")
		}
	}

	// UI routes still get the page, and real endpoints their handlers.
	for _, path := range []string{"/", "/queues", "/schedules", "/apiary"} {
		recorder := serve(s, httptest.NewRequest("GET", path, nil))
		assert.Equal(t, 200, recorder.Code, path)
		assert.Contains(t, recorder.Header().Get("Content-Type"), "text/html", path)
	}
	for _, path := range []string{"/api/contexts", "/api/cron_preview?spec=@hourly", "/api/contexts/prod/namespaces?db=-1"} {
		recorder := serve(s, httptest.NewRequest("GET", path, nil))
		assert.NotEqual(t, 404, recorder.Code, path)
	}
}

// The routes whose last segment is a job ID, which may contain slashes, must
// still win over the catch-all.
func TestJobIDRoutesStillMatch(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	s := NewServer(schedNS, pool, ":6666")

	for _, path := range []string{
		"/api/delete_dead_job/1785479403/periodic:pos:payouts:*/5%20*%20*%20*%20*:1785479400",
		"/api/retry_dead_job/1785479403/a/b/c",
		"/api/delete_scheduled_job/1785479403/a%2Fb",
		"/api/delete_retry_job/1785479403/plain",
	} {
		code, _, raw := call(s, "POST", path, nil)
		assert.NotEqual(t, 404, code, "%s: %s", path, raw)
		assert.NotContains(t, string(raw), "no API endpoint", path)
	}

	code, body, _ := call(s, "GET", "/api/history_jobs/some-id", nil)
	assert.Equal(t, 404, code)
	assert.Equal(t, "job not found", body["error"])
}
