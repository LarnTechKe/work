package webui

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LarnTechKe/work"
	"github.com/gomodule/redigo/redis"
)

// Workspace describes one Redis endpoint the Web UI can browse.
//
// A workspace pins the connection and its credentials; DB and Namespace are
// only the starting point the UI opens on. Both can be switched at runtime per
// request, so a single workspace covers every database and every work
// namespace reachable on that endpoint.
type Workspace struct {
	// Name identifies the workspace in the API and the UI. Required, unique.
	Name string

	// Addr is either "host:port" or a "redis://" / "rediss://" URL. It may be
	// empty only when Pool is supplied, in which case the workspace is pinned
	// to that pool's database.
	Addr string

	// Password authenticates plain host:port connections. Credentials embedded
	// in a redis:// URL take precedence.
	Password string

	// DB and Namespace are the workspace's defaults, used when a request does
	// not select otherwise.
	//
	// When DB is zero and Addr is a URL naming a database in its path
	// ("redis://host:6379/1"), that database is the default instead. To open
	// on database 0 of such an endpoint, drop the path from the URL.
	DB        int
	Namespace string

	MaxIdle   int
	MaxActive int

	// Pool, when set, is used verbatim for DB. It lets an embedding program
	// hand the UI a pool it already owns. Reaching any other database
	// additionally requires Addr.
	Pool *redis.Pool
}

// DefaultDB is the database the workspace opens on: DB, or the one named in
// Addr's URL path when DB is zero.
func (ws Workspace) DefaultDB() int {
	if ws.DB != 0 {
		return ws.DB
	}
	return urlDatabase(ws.Addr)
}

const (
	defaultMaxIdle   = 3
	defaultMaxActive = 3
)

type poolKey struct {
	workspace string
	db        int
}

type viewKey struct {
	workspace string
	db        int
	namespace string
}

// view is the resolved (workspace, database, namespace) triple that a single
// request reads and writes through.
type view struct {
	Workspace string `json:"workspace"`
	DB        int    `json:"db"`
	Namespace string `json:"namespace"`

	pool     *redis.Pool
	client   *work.Client
	enqueuer *work.Enqueuer
}

func (v *view) String() string {
	return fmt.Sprintf("%s/%d/%s", v.Workspace, v.DB, v.Namespace)
}

// registry owns the configured workspaces and lazily builds one connection
// pool per (workspace, database) and one client per (workspace, database,
// namespace). Both are cached for the life of the server: a UI that switches
// context repeatedly reuses connections instead of reopening them.
type registry struct {
	mu     sync.Mutex
	order  []string
	byName map[string]*Workspace
	pools  map[poolKey]*redis.Pool
	views  map[viewKey]*view
}

func newRegistry(workspaces []Workspace) (*registry, error) {
	if len(workspaces) == 0 {
		return nil, fmt.Errorf("webui: at least one workspace is required")
	}

	r := &registry{
		byName: make(map[string]*Workspace, len(workspaces)),
		pools:  make(map[poolKey]*redis.Pool),
		views:  make(map[viewKey]*view),
	}

	for i := range workspaces {
		ws := workspaces[i]
		if ws.Name == "" {
			return nil, fmt.Errorf("webui: workspace %d has no name", i)
		}
		if _, dup := r.byName[ws.Name]; dup {
			return nil, fmt.Errorf("webui: duplicate workspace name %q", ws.Name)
		}
		if ws.Addr == "" && ws.Pool == nil {
			return nil, fmt.Errorf("webui: workspace %q needs either an address or a pool", ws.Name)
		}
		if ws.DB < 0 {
			return nil, fmt.Errorf("webui: workspace %q has a negative database index", ws.Name)
		}
		ws.DB = ws.DefaultDB()
		if ws.MaxIdle <= 0 {
			ws.MaxIdle = defaultMaxIdle
		}
		if ws.MaxActive <= 0 {
			ws.MaxActive = defaultMaxActive
		}
		r.order = append(r.order, ws.Name)
		r.byName[ws.Name] = &ws
	}

	return r, nil
}

// workspace returns the named workspace, or the first configured one when name
// is empty.
func (r *registry) workspace(name string) (*Workspace, error) {
	if name == "" {
		return r.byName[r.order[0]], nil
	}
	ws, ok := r.byName[name]
	if !ok {
		return nil, fmt.Errorf("unknown workspace %q", name)
	}
	return ws, nil
}

// pool returns the connection pool for a workspace's database, building it on
// first use.
func (r *registry) pool(ws *Workspace, db int) (*redis.Pool, error) {
	if ws.Pool != nil && db == ws.DB {
		return ws.Pool, nil
	}
	if ws.Addr == "" {
		return nil, fmt.Errorf("workspace %q has no redis address configured, so only database %d is reachable", ws.Name, ws.DB)
	}
	if db < 0 {
		return nil, fmt.Errorf("invalid database index %d", db)
	}

	key := poolKey{workspace: ws.Name, db: db}

	r.mu.Lock()
	defer r.mu.Unlock()

	if pool, ok := r.pools[key]; ok {
		return pool, nil
	}

	pool := &redis.Pool{
		MaxActive:   ws.MaxActive,
		MaxIdle:     ws.MaxIdle,
		IdleTimeout: 240 * time.Second,
		Wait:        true,
		Dial:        func() (redis.Conn, error) { return dial(ws, db) },
	}
	r.pools[key] = pool

	return pool, nil
}

// resolve turns a (workspace, database, namespace) selection into the client
// and enqueuer that serve it. Empty or negative components fall back to the
// selected workspace's own defaults.
func (r *registry) resolve(name string, db int, namespace string) (*view, error) {
	ws, err := r.workspace(name)
	if err != nil {
		return nil, err
	}
	if db < 0 {
		db = ws.DB
	}
	if namespace == "" {
		namespace = ws.Namespace
	}

	key := viewKey{workspace: ws.Name, db: db, namespace: namespace}

	r.mu.Lock()
	if v, ok := r.views[key]; ok {
		r.mu.Unlock()
		return v, nil
	}
	r.mu.Unlock()

	pool, err := r.pool(ws, db)
	if err != nil {
		return nil, err
	}

	v := &view{
		Workspace: ws.Name,
		DB:        db,
		Namespace: namespace,
		pool:      pool,
		client:    work.NewClient(namespace, pool),
		enqueuer:  work.NewEnqueuer(namespace, pool),
	}

	r.mu.Lock()
	// Another request may have raced us here; either view is equivalent, so
	// keep whichever landed first and let this one be collected.
	if existing, ok := r.views[key]; ok {
		v = existing
	} else {
		r.views[key] = v
	}
	r.mu.Unlock()

	return v, nil
}

func dial(ws *Workspace, db int) (redis.Conn, error) {
	var (
		conn redis.Conn
		err  error
	)

	if isRedisURL(ws.Addr) {
		conn, err = redis.DialURL(ws.Addr)
	} else if ws.Password != "" {
		conn, err = redis.Dial("tcp", ws.Addr, redis.DialPassword(ws.Password))
	} else {
		conn, err = redis.Dial("tcp", ws.Addr)
	}
	if err != nil {
		return nil, err
	}

	// A redis:// URL may carry its own database in the path, which DialURL
	// selects. SELECT unconditionally so the requested database always wins,
	// including a switch back to 0.
	if _, err := conn.Do("SELECT", db); err != nil {
		conn.Close()
		return nil, fmt.Errorf("select database %d: %w", db, err)
	}

	return conn, nil
}

// urlDatabase returns the database a redis:// URL names in its path, or 0 when
// addr is not a URL or names none.
func urlDatabase(addr string) int {
	if !isRedisURL(addr) {
		return 0
	}
	u, err := url.Parse(addr)
	if err != nil {
		return 0
	}
	db, err := strconv.Atoi(strings.Trim(u.Path, "/"))
	if err != nil || db < 0 {
		return 0
	}
	return db
}

func isRedisURL(addr string) bool {
	return strings.HasPrefix(addr, "redis://") || strings.HasPrefix(addr, "rediss://")
}

// RedactAddress strips the password from a redis address so it is safe to
// display or log.
func RedactAddress(addr string) string {
	if !isRedisURL(addr) {
		return addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "redis://(unparseable)"
	}
	if u.User != nil {
		// url.UserPassword percent-encodes its argument, so use a placeholder
		// that survives encoding unchanged.
		if _, hasPassword := u.User.Password(); hasPassword {
			u.User = url.UserPassword(u.User.Username(), "redacted")
		}
	}
	return u.String()
}

// --- Discovery ---

type databaseInfo struct {
	DB      int   `json:"db"`
	Keys    int64 `json:"keys"`
	Expires int64 `json:"expires"`
}

// maxDatabases bounds the list the UI is offered when a server reports an
// unusually large `databases` setting.
const maxDatabases = 64

// listDatabases reports every database on the endpoint along with its key
// count, so the UI can show which ones actually hold data. INFO keyspace omits
// empty databases, so the count of configured databases is read separately.
func listDatabases(pool *redis.Pool) ([]databaseInfo, error) {
	conn := pool.Get()
	defer conn.Close()

	info, err := redis.String(conn.Do("INFO", "keyspace"))
	if err != nil {
		return nil, err
	}

	populated := parseKeyspace(info)

	// CONFIG GET is disabled on some managed Redis providers; 16 is the
	// server default and a safe floor when it is unavailable.
	count := 16
	if values, err := redis.StringMap(conn.Do("CONFIG", "GET", "databases")); err == nil {
		if n, err := strconv.Atoi(values["databases"]); err == nil && n > 0 {
			count = n
		}
	}
	if count > maxDatabases {
		count = maxDatabases
	}

	dbs := make([]databaseInfo, 0, count)
	seen := make(map[int]bool, count)
	for db := 0; db < count; db++ {
		seen[db] = true
		entry, ok := populated[db]
		if !ok {
			entry = databaseInfo{DB: db}
		}
		dbs = append(dbs, entry)
	}
	// Surface any populated database beyond the reported range rather than
	// hiding data the user can see in redis-cli.
	extra := make([]int, 0)
	for db := range populated {
		if !seen[db] {
			extra = append(extra, db)
		}
	}
	sort.Ints(extra)
	for _, db := range extra {
		dbs = append(dbs, populated[db])
	}

	return dbs, nil
}

// parseKeyspace reads the "db0:keys=1,expires=0,avg_ttl=0" lines of INFO.
func parseKeyspace(info string) map[int]databaseInfo {
	out := make(map[int]databaseInfo)

	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		name, values, ok := strings.Cut(line, ":")
		if !ok || !strings.HasPrefix(name, "db") {
			continue
		}
		db, err := strconv.Atoi(strings.TrimPrefix(name, "db"))
		if err != nil {
			continue
		}

		entry := databaseInfo{DB: db}
		for _, field := range strings.Split(values, ",") {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				continue
			}
			switch key {
			case "keys":
				entry.Keys = n
			case "expires":
				entry.Expires = n
			}
		}
		out[db] = entry
	}

	return out
}

// namespaceMarkers are key suffixes that every live work namespace writes: the
// first on enqueue, the second when a worker pool starts. Scanning for both
// finds namespaces that have only ever produced jobs as well as ones that have
// only ever consumed them.
var namespaceMarkers = []string{"known_jobs", "worker_pools"}

// maxScanIterations bounds namespace discovery so a huge keyspace degrades to
// a partial list instead of a hung request.
const maxScanIterations = 500

// listNamespaces discovers the work namespaces present in a database by
// scanning for the marker keys that work itself writes.
func listNamespaces(pool *redis.Pool) ([]string, error) {
	conn := pool.Get()
	defer conn.Close()

	found := make(map[string]struct{})
	for _, marker := range namespaceMarkers {
		if err := scanNamespaces(conn, marker, found); err != nil {
			return nil, err
		}
	}

	namespaces := make([]string, 0, len(found))
	for ns := range found {
		namespaces = append(namespaces, ns)
	}
	sort.Strings(namespaces)

	return namespaces, nil
}

func scanNamespaces(conn redis.Conn, marker string, found map[string]struct{}) error {
	cursor := 0

	for i := 0; i < maxScanIterations; i++ {
		values, err := redis.Values(conn.Do("SCAN", cursor, "MATCH", "*"+marker, "COUNT", 500))
		if err != nil {
			return err
		}

		var keys []string
		if _, err := redis.Scan(values, &cursor, &keys); err != nil {
			return err
		}

		for _, key := range keys {
			if ns := namespaceFromKey(key, marker); ns != "" {
				found[ns] = struct{}{}
			}
		}

		if cursor == 0 {
			break
		}
	}

	return nil
}

// namespaceFromKey turns "myapp:known_jobs" into "myapp". It returns "" for
// the unnamespaced key, which the UI has no useful way to present.
func namespaceFromKey(key, marker string) string {
	return strings.TrimSuffix(strings.TrimSuffix(key, marker), ":")
}
