package webui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"slices"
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
	defaultMaxIdle = 3
	// Enough for a few browser tabs polling at once: a request holds one
	// connection, and briefly two where the client nests one call in another.
	defaultMaxActive = 10
)

// Connection timeouts, so a Redis that stops answering fails the request
// instead of holding its connection for good.
const (
	redisReadTimeout  = 30 * time.Second
	redisWriteTimeout = 10 * time.Second
)

// poolWaitTimeout is how long a request waits for its turn on a busy pool
// before it is told to try again. A variable so tests can shorten it.
var poolWaitTimeout = 10 * time.Second

// errPoolBusy is what a request gets when a pool has no room for it.
var errPoolBusy = errors.New("the dashboard has too many requests in progress for this workspace; try again shortly")

type poolKey struct {
	workspace string
	db        int
}

type viewKey struct {
	workspace string
	db        int
	namespace string
}

// Cache bounds. A request may name any database and namespace, so neither
// cache can be allowed to grow with what callers ask for.
const (
	// maxExtraPools bounds the pools for databases other than each
	// workspace's own, which is always kept.
	maxExtraPools = 16
	// maxViews bounds the cached clients across all workspaces.
	maxViews = 256
)

// Limits on what a request may select, whatever the configuration.
const (
	maxNamespaceLength = 128
	maxDBIndex         = 1023
)

// forbiddenError marks a selection the configuration does not allow, as
// opposed to one that is malformed.
type forbiddenError struct{ msg string }

func (e *forbiddenError) Error() string { return e.msg }

// errRedisUnavailable is what API clients are told when a workspace's Redis
// cannot be dialed. The cause is logged, with credentials removed, instead of
// being returned: dial and URL errors can quote the address they failed on.
type errRedisUnavailable struct{ workspace string }

func (e *errRedisUnavailable) Error() string {
	return fmt.Sprintf("cannot reach Redis for workspace %q; see the server log for the cause", e.workspace)
}

// poolEntry is a cached connection pool. It is closed once it has been evicted
// and the last request using it has finished, so eviction never cuts off a
// request in flight.
type poolEntry struct {
	key  poolKey
	pool *redis.Pool
	// keep is set for a workspace's own database, which is never evicted.
	keep bool
	// external is set for a pool supplied by the embedding program, which
	// stays theirs to close.
	external bool
	refs     int
	evicted  bool
	used     uint64

	// slots admits requests to the pool, half as many as it has
	// connections: the client sometimes takes a second connection while
	// holding the first, and requests that each hold one and wait for
	// another would never finish. Nil when the pool is unlimited.
	slots chan struct{}
}

func newPoolEntry(key poolKey, pool *redis.Pool) *poolEntry {
	entry := &poolEntry{key: key, pool: pool}
	if pool.MaxActive > 0 {
		entry.slots = make(chan struct{}, max(1, pool.MaxActive/2))
	}
	return entry
}

// enter waits for room on the pool, for at most poolWaitTimeout or until the
// request is abandoned. A request that got in must call leave.
func (e *poolEntry) enter(ctx context.Context) error {
	if e.slots == nil {
		return nil
	}
	select {
	case e.slots <- struct{}{}:
		return nil
	default:
	}

	timer := time.NewTimer(poolWaitTimeout)
	defer timer.Stop()
	select {
	case e.slots <- struct{}{}:
		return nil
	case <-timer.C:
		return errPoolBusy
	case <-ctx.Done():
		return errPoolBusy
	}
}

func (e *poolEntry) leave() {
	if e.slots != nil {
		<-e.slots
	}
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

	entry *poolEntry
	used  uint64
}

func (v *view) String() string {
	return fmt.Sprintf("%s/%d/%s", v.Workspace, v.DB, v.Namespace)
}

// scope is one (database, namespace) pair a restricted server allows.
type scope struct {
	db        int
	namespace string
}

// registry owns the configured workspaces and lazily builds one connection
// pool per (workspace, database) and one client per (workspace, database,
// namespace). Both are cached, up to a bound, so a UI that switches context
// repeatedly reuses connections instead of reopening them.
type registry struct {
	mu     sync.Mutex
	order  []string
	byName map[string]*Workspace
	pools  map[poolKey]*poolEntry
	views  map[viewKey]*view
	clock  uint64

	// allowed is nil unless the server is restricted. It then lists, per
	// workspace, the scopes declared by every workspace on the same endpoint.
	allowed map[string][]scope

	// lastDialLog throttles the dial failure log, per workspace.
	lastDialLog map[string]time.Time
}

func newRegistry(workspaces []Workspace, restrict bool) (*registry, error) {
	if len(workspaces) == 0 {
		return nil, fmt.Errorf("webui: at least one workspace is required")
	}

	r := &registry{
		byName:      make(map[string]*Workspace, len(workspaces)),
		pools:       make(map[poolKey]*poolEntry),
		views:       make(map[viewKey]*view),
		lastDialLog: make(map[string]time.Time),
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
		if err := validateAddr(ws.Addr); err != nil {
			return nil, fmt.Errorf("webui: workspace %q: %w", ws.Name, err)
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

		if ws.Pool != nil {
			key := poolKey{workspace: ws.Name, db: ws.DB}
			entry := newPoolEntry(key, ws.Pool)
			entry.keep, entry.external = true, true
			r.pools[key] = entry
		}
	}

	if restrict {
		r.allowed = make(map[string][]scope, len(r.order))
		byEndpoint := make(map[string][]scope)
		for _, name := range r.order {
			ws := r.byName[name]
			ep := endpointKey(ws)
			byEndpoint[ep] = append(byEndpoint[ep], scope{db: ws.DB, namespace: ws.Namespace})
		}
		for _, name := range r.order {
			r.allowed[name] = byEndpoint[endpointKey(r.byName[name])]
		}
	}

	return r, nil
}

// validateAddr rejects an address that could never be dialed. Its errors
// deliberately leave the address out: it is where credentials live, and a URL
// that fails to parse cannot be reliably redacted.
func validateAddr(addr string) error {
	if addr == "" {
		return nil
	}
	if isRedisURL(addr) {
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" || u.Opaque != "" {
			return errors.New("the redis URL is not valid; expected redis://[user:password@]host:port[/db], with special characters in the password percent-encoded")
		}
		if path := strings.Trim(u.Path, "/"); path != "" {
			if db, err := strconv.Atoi(path); err != nil || db < 0 {
				return errors.New("the redis URL names an invalid database; expected a number after the last slash")
			}
		}
		return nil
	}
	if strings.Contains(addr, "://") {
		return errors.New("the redis address has an unsupported scheme; use host:port or a redis:// or rediss:// URL")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return errors.New("the redis address is not valid; use host:port or a redis:// or rediss:// URL")
	}
	return nil
}

// endpointKey identifies the Redis server a workspace talks to, so workspaces
// that share one can be recognised. A workspace with only a supplied pool is
// an endpoint of its own.
func endpointKey(ws *Workspace) string {
	if ws.Addr == "" {
		return "pool:" + ws.Name
	}
	host := ws.Addr
	if isRedisURL(ws.Addr) {
		if u, err := url.Parse(ws.Addr); err == nil {
			host = u.Host
			if u.Port() == "" {
				host = net.JoinHostPort(u.Hostname(), "6379")
			}
		}
	}
	return "addr:" + strings.ToLower(host)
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

// validNamespace reports whether a caller-chosen namespace is acceptable: of
// bounded length and made of printable, non-space ASCII other than the
// characters Redis treats as a key pattern.
func validNamespace(ns string) bool {
	if ns == "" || len(ns) > maxNamespaceLength {
		return false
	}
	for i := 0; i < len(ns); i++ {
		c := ns[i]
		if c <= ' ' || c >= 0x7f {
			return false
		}
		switch c {
		case '*', '?', '[', ']', '\\':
			return false
		}
	}
	return true
}

// checkDB validates a caller-chosen database index for a workspace.
func (r *registry) checkDB(ws *Workspace, db int) error {
	if db == ws.DB {
		return nil
	}
	if db < 0 || db > maxDBIndex {
		return fmt.Errorf("invalid database %d", db)
	}
	if r.allowed != nil && len(r.allowedNamespaces(ws, db)) == 0 {
		return &forbiddenError{fmt.Sprintf("database %d is not available in workspace %q", db, ws.Name)}
	}
	return nil
}

// allowedNamespaces lists the namespaces a restricted server allows in one
// database of a workspace, in the order they were declared.
func (r *registry) allowedNamespaces(ws *Workspace, db int) []string {
	var out []string
	for _, s := range r.allowed[ws.Name] {
		if s.db == db {
			out = append(out, s.namespace)
		}
	}
	return out
}

// allowedDatabases lists the databases a restricted server allows in a
// workspace.
func (r *registry) allowedDatabases(ws *Workspace) map[int]bool {
	out := make(map[int]bool)
	for _, s := range r.allowed[ws.Name] {
		out[s.db] = true
	}
	return out
}

// acquirePool returns the connection pool for a workspace's database, building
// it on first use. The caller must hand it back with releasePool.
func (r *registry) acquirePool(ws *Workspace, db int) (*poolEntry, error) {
	if err := r.checkDB(ws, db); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	return r.acquirePoolLocked(ws, db)
}

func (r *registry) acquirePoolLocked(ws *Workspace, db int) (*poolEntry, error) {
	key := poolKey{workspace: ws.Name, db: db}

	entry, ok := r.pools[key]
	if !ok {
		if ws.Addr == "" {
			return nil, fmt.Errorf("workspace %q has no redis address configured, so only database %d is reachable", ws.Name, ws.DB)
		}
		entry = newPoolEntry(key, &redis.Pool{
			MaxActive:   ws.MaxActive,
			MaxIdle:     ws.MaxIdle,
			IdleTimeout: 240 * time.Second,
			// Never wait inside the pool: redigo's wait has no time limit,
			// so a pool whose connections are all held would hang every
			// later request. Requests queue in poolEntry.enter instead,
			// and a pool that is exhausted all the same reports an error.
			Wait: false,
			Dial: func() (redis.Conn, error) { return r.dial(ws, db) },
		})
		entry.keep = db == ws.DB
		r.pools[key] = entry
		r.evictPoolsLocked(entry)
	}

	r.clock++
	entry.used = r.clock
	entry.refs++
	return entry, nil
}

// evictPoolsLocked drops the least recently used pools once there are more
// than maxExtraPools beyond the workspaces' own, sparing the one just added.
func (r *registry) evictPoolsLocked(added *poolEntry) {
	for {
		var (
			extra  int
			oldest *poolEntry
		)
		for _, e := range r.pools {
			if e.keep {
				continue
			}
			extra++
			if e != added && (oldest == nil || e.used < oldest.used) {
				oldest = e
			}
		}
		if extra <= maxExtraPools || oldest == nil {
			return
		}

		delete(r.pools, oldest.key)
		for key, v := range r.views {
			if v.entry == oldest {
				delete(r.views, key)
			}
		}
		oldest.evicted = true
		if oldest.refs == 0 {
			oldest.pool.Close()
		}
	}
}

// releasePool ends one use of a pool. An evicted pool is closed when its last
// user lets go.
func (r *registry) releasePool(entry *poolEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if entry.refs > 0 {
		entry.refs--
	}
	if entry.evicted && entry.refs == 0 && !entry.external {
		entry.pool.Close()
	}
}

// resolve turns a (workspace, database, namespace) selection into the client
// and enqueuer that serve it. Empty or negative components fall back to the
// selected workspace's own defaults. The caller must hand the view back with
// release.
func (r *registry) resolve(name string, db int, namespace string) (*view, error) {
	ws, err := r.workspace(name)
	if err != nil {
		return nil, err
	}
	if db < 0 {
		db = ws.DB
	}
	if err := r.checkDB(ws, db); err != nil {
		return nil, err
	}

	if namespace == "" {
		namespace = ws.Namespace
		// The workspace's own namespace may not be one this database allows;
		// open on one that is rather than refusing the switch.
		if r.allowed != nil {
			if allowed := r.allowedNamespaces(ws, db); len(allowed) > 0 && !slices.Contains(allowed, namespace) {
				namespace = allowed[0]
			}
		}
	}
	if r.allowed != nil {
		if !slices.Contains(r.allowedNamespaces(ws, db), namespace) {
			return nil, &forbiddenError{fmt.Sprintf("that namespace in database %d is not available in workspace %q", db, ws.Name)}
		}
	} else if namespace != ws.Namespace && !validNamespace(namespace) {
		return nil, fmt.Errorf("invalid namespace: use at most %d printable characters, without spaces or any of * ? [ ] \\", maxNamespaceLength)
	}

	key := viewKey{workspace: ws.Name, db: db, namespace: namespace}

	r.mu.Lock()
	defer r.mu.Unlock()

	entry, err := r.acquirePoolLocked(ws, db)
	if err != nil {
		return nil, err
	}

	v, ok := r.views[key]
	if !ok {
		v = &view{
			Workspace: ws.Name,
			DB:        db,
			Namespace: namespace,
			pool:      entry.pool,
			client:    work.NewClient(namespace, entry.pool),
			enqueuer:  work.NewEnqueuer(namespace, entry.pool),
			entry:     entry,
		}
		r.views[key] = v
		r.evictViewsLocked(v)
	}
	v.used = r.clock

	return v, nil
}

// evictViewsLocked drops the least recently used views beyond maxViews. A
// request still holding one keeps working: only the cache forgets it.
func (r *registry) evictViewsLocked(added *view) {
	for len(r.views) > maxViews {
		var (
			oldestKey viewKey
			oldest    *view
		)
		for key, v := range r.views {
			if v != added && (oldest == nil || v.used < oldest.used) {
				oldestKey, oldest = key, v
			}
		}
		if oldest == nil {
			return
		}
		delete(r.views, oldestKey)
	}
}

// release ends a request's use of a view obtained from resolve.
func (r *registry) release(v *view) {
	r.releasePool(v.entry)
}

// dialConnectTimeout bounds how long a request waits on an unreachable Redis.
const dialConnectTimeout = 10 * time.Second

// dialLogInterval spaces out the log lines of a Redis that stays down.
const dialLogInterval = 30 * time.Second

// dial opens a connection for a workspace. A failure is logged with the
// credentials removed and reported to the caller in general terms only.
func (r *registry) dial(ws *Workspace, db int) (redis.Conn, error) {
	conn, err := dial(ws, db)
	if err == nil {
		return conn, nil
	}

	var selectErr *selectError
	if errors.As(err, &selectErr) {
		// The server answered; the database is simply not one it has.
		return nil, err
	}

	r.mu.Lock()
	quiet := time.Since(r.lastDialLog[ws.Name]) < dialLogInterval
	if !quiet {
		r.lastDialLog[ws.Name] = time.Now()
	}
	r.mu.Unlock()
	if !quiet {
		log.Printf("webui: workspace %q: cannot connect to redis at %s: %s",
			ws.Name, RedactAddress(ws.Addr), redactError(err, ws))
	}

	return nil, &errRedisUnavailable{workspace: ws.Name}
}

// selectError reports a database the server refused to select.
type selectError struct {
	db  int
	err error
}

func (e *selectError) Error() string {
	return fmt.Sprintf("select database %d: %v", e.db, e.err)
}

// redactError renders a dial error without the workspace's credentials, which
// URL parse errors quote in full.
func redactError(err error, ws *Workspace) string {
	msg := err.Error()
	if ws.Addr != "" {
		msg = strings.ReplaceAll(msg, ws.Addr, RedactAddress(ws.Addr))
	}
	for _, secret := range addrSecrets(ws) {
		msg = strings.ReplaceAll(msg, secret, "redacted")
	}
	return msg
}

// addrSecrets lists the credential strings a workspace carries, both as
// written and as decoded.
func addrSecrets(ws *Workspace) []string {
	var secrets []string
	add := func(s string) {
		if s != "" {
			secrets = append(secrets, s)
		}
	}
	add(ws.Password)
	if isRedisURL(ws.Addr) {
		_, rest, _ := strings.Cut(ws.Addr, "://")
		if i := strings.LastIndex(rest, "@"); i >= 0 {
			userinfo := rest[:i]
			add(userinfo)
			// With no colon the user part is itself the password.
			secret, password, found := strings.Cut(userinfo, ":")
			if found {
				secret = password
			}
			add(secret)
			if decoded, err := url.PathUnescape(secret); err == nil && decoded != secret {
				add(decoded)
			}
		}
	}
	// Longest first, so a secret that contains another is replaced whole.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return secrets
}

func dial(ws *Workspace, db int) (redis.Conn, error) {
	var (
		conn redis.Conn
		err  error
	)

	options := []redis.DialOption{
		redis.DialConnectTimeout(dialConnectTimeout),
		redis.DialReadTimeout(redisReadTimeout),
		redis.DialWriteTimeout(redisWriteTimeout),
	}
	if isRedisURL(ws.Addr) {
		conn, err = redis.DialURL(ws.Addr, options...)
	} else {
		if ws.Password != "" {
			options = append(options, redis.DialPassword(ws.Password))
		}
		conn, err = redis.Dial("tcp", ws.Addr, options...)
	}
	if err != nil {
		return nil, err
	}

	// A redis:// URL may carry its own database in the path, which DialURL
	// selects. SELECT unconditionally so the requested database always wins,
	// including a switch back to 0.
	if _, err := conn.Do("SELECT", db); err != nil {
		conn.Close()
		return nil, &selectError{db: db, err: err}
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

// RedactAddress strips the credentials from a redis address so it is safe to
// display or log. The whole user part of a URL goes, not only what follows a
// colon: redigo reads a lone "redis://secret@host" as the password.
func RedactAddress(addr string) string {
	if !isRedisURL(addr) {
		// host:port carries no credentials, but do not trust that the value
		// is well formed.
		if i := strings.LastIndex(addr, "@"); i >= 0 {
			return "redacted@" + addr[i+1:]
		}
		return addr
	}

	scheme, rest, _ := strings.Cut(addr, "://")
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		// Unparseable, so nothing in it can be told apart from a secret
		// except what follows the last "@", and then only up to the path.
		if i := strings.LastIndex(rest, "@"); i >= 0 {
			host, _, _ := strings.Cut(rest[i+1:], "/")
			host, _, _ = strings.Cut(host, "?")
			return scheme + "://redacted@" + host
		}
		return scheme + "://(unparseable)"
	}

	out := scheme + "://"
	if u.User != nil {
		out += "redacted@"
	}
	out += u.Host
	if path := strings.Trim(u.Path, "/"); path != "" {
		if _, err := strconv.Atoi(path); err == nil {
			out += "/" + path
		}
	}
	return out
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
