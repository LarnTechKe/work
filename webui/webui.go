package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LarnTechKe/work"
	"github.com/LarnTechKe/work/webui/internal/assets"
	"github.com/gomodule/redigo/redis"
)

// Server implements an HTTP server which exposes a JSON API to view and manage gocraft/work items.
//
// A server is configured with one or more workspaces. Every API request
// resolves to a (workspace, database, namespace) triple — taken from the
// X-Work-Workspace / X-Work-DB / X-Work-Namespace headers, or on read requests
// the equivalent workspace / db / ns query parameters — so the UI can switch
// context without restarting the server.
type Server struct {
	registry *registry
	hostPort string
	server   *http.Server
	wg       sync.WaitGroup
	mux      *http.ServeMux
	handler  http.Handler
}

// Options adjusts a server beyond its list of workspaces.
type Options struct {
	// Restrict limits every workspace to the (database, namespace) pairs
	// that the workspaces sharing its Redis endpoint declare. Selecting any
	// other pair is refused, and discovery lists only the declared ones.
	// Without it a workspace reaches every database and namespace on its
	// endpoint.
	Restrict bool

	// AllowedHosts, when not empty, lists the host names the server answers
	// to. A request whose Host header (or X-Forwarded-Host, when a proxy
	// adds one) names anything else is refused. An entry is "host" for any
	// port or "host:port" for one. It protects a dashboard that browsers
	// can reach without authentication, such as one on localhost, from DNS
	// rebinding: a hostile page that points its own name at the
	// dashboard's address still sends its own name as Host.
	AllowedHosts []string
}

// Selector header and query parameter names. Headers are what the bundled UI
// sends; the query parameters exist so an API URL can be shared or curl'd, and
// are honoured on read requests only.
const (
	headerWorkspace = "X-Work-Workspace"
	headerDB        = "X-Work-DB"
	headerNamespace = "X-Work-Namespace"
	headerView      = "X-Work-View"

	paramWorkspace = "workspace"
	paramDB        = "db"
	paramNamespace = "ns"
)

// NewServer creates and returns a new single-workspace server. The 'namespace'
// param is the redis namespace to use. The hostPort param is the address to
// bind on to expose the API.
//
// The pool fixes the database, so the UI's database switcher is inert for a
// server built this way. Use NewServerWithWorkspaces to browse multiple
// endpoints, databases and namespaces.
func NewServer(namespace string, pool *redis.Pool, hostPort string) *Server {
	server, err := NewServerWithWorkspaces([]Workspace{{
		Name:      "default",
		Namespace: namespace,
		Pool:      pool,
	}}, hostPort)
	if err != nil {
		// Unreachable: the workspace above is valid by construction.
		panic(err)
	}
	return server
}

// NewServerWithWorkspaces creates a server that can browse every workspace
// given. The first workspace is the one the UI opens on.
func NewServerWithWorkspaces(workspaces []Workspace, hostPort string) (*Server, error) {
	return NewServerWithOptions(workspaces, hostPort, Options{})
}

// NewServerWithOptions is NewServerWithWorkspaces with further settings.
func NewServerWithOptions(workspaces []Workspace, hostPort string, options Options) (*Server, error) {
	registry, err := newRegistry(workspaces, options.Restrict)
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	handler := securityHeaders(allowHosts(options.AllowedHosts, guardWrites(mux)))
	server := &Server{
		registry: registry,
		hostPort: hostPort,
		server: &http.Server{
			Addr:              hostPort,
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
			ReadTimeout:       readTimeout,
			WriteTimeout:      writeTimeout,
			IdleTimeout:       idleTimeout,
			MaxHeaderBytes:    maxHeaderBytes,
		},
		mux:     mux,
		handler: handler,
	}

	// Context selection and discovery
	mux.HandleFunc("GET /api/contexts", server.contexts)
	mux.HandleFunc("GET /api/contexts/{workspace}/databases", server.workspaceDatabases)
	mux.HandleFunc("GET /api/contexts/{workspace}/namespaces", server.workspaceNamespaces)

	// API routes
	mux.HandleFunc("GET /api/dashboard", server.scoped((*view).dashboard))
	mux.HandleFunc("GET /api/queues", server.scoped((*view).queues))
	mux.HandleFunc("GET /api/worker_pools", server.scoped((*view).workerPools))
	mux.HandleFunc("GET /api/busy_workers", server.scoped((*view).busyWorkers))
	mux.HandleFunc("GET /api/retry_jobs", server.scoped((*view).retryJobs))
	mux.HandleFunc("GET /api/scheduled_jobs", server.scoped((*view).scheduledJobs))
	mux.HandleFunc("GET /api/dead_jobs", server.scoped((*view).deadJobs))
	// Job IDs end the path and may contain slashes: a periodic job's ID embeds
	// its cron spec, such as "*/5 * * * *".
	mux.HandleFunc("POST /api/delete_dead_job/{died_at}/{job_id...}", server.scoped((*view).deleteDeadJob))
	mux.HandleFunc("POST /api/retry_dead_job/{died_at}/{job_id...}", server.scoped((*view).retryDeadJob))
	mux.HandleFunc("POST /api/delete_all_dead_jobs", server.scoped((*view).deleteAllDeadJobs))
	mux.HandleFunc("POST /api/retry_all_dead_jobs", server.scoped((*view).retryAllDeadJobs))
	mux.HandleFunc("POST /api/delete_scheduled_job/{run_at}/{job_id...}", server.scoped((*view).deleteScheduledJob))
	mux.HandleFunc("POST /api/delete_retry_job/{retry_at}/{job_id...}", server.scoped((*view).deleteRetryJob))

	// Schedule management
	mux.HandleFunc("GET /api/periodic_schedules", server.scoped((*view).periodicSchedules))
	mux.HandleFunc("POST /api/periodic_schedules", server.scoped((*view).addPeriodicSchedule))
	mux.HandleFunc("DELETE /api/periodic_schedules/{name}", server.scoped((*view).deletePeriodicSchedule))
	mux.HandleFunc("POST /api/periodic_schedules/{name}/enable", server.scoped((*view).enablePeriodicSchedule))
	mux.HandleFunc("POST /api/periodic_schedules/{name}/disable", server.scoped((*view).disablePeriodicSchedule))
	mux.HandleFunc("POST /api/periodic_schedules/{name}/run", server.scoped((*view).runPeriodicSchedule))
	mux.HandleFunc("GET /api/cron_preview", server.scoped((*view).cronPreview))
	mux.HandleFunc("GET /api/job_names", server.scoped((*view).jobNames))

	// History
	mux.HandleFunc("GET /api/history_jobs", server.scoped((*view).historyJobs))
	mux.HandleFunc("GET /api/history_jobs/{job_id}", server.scoped((*view).historyJobByID))

	// Redis metrics
	mux.HandleFunc("GET /api/redis_info", server.scoped((*view).redisInfo))

	// Enqueue from UI
	mux.HandleFunc("POST /api/enqueue", server.scoped((*view).enqueueJob))

	// Anything else under /api/ is a mistake in the caller, and should not be
	// answered with the page the way an unknown UI route is.
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.HandleFunc(method+" /api/", apiNotFound)
	}

	// Serve SPA from embedded assets
	mux.HandleFunc("GET /", server.serveAssets)

	return server, nil
}

// scoped resolves the request's workspace, database and namespace, then runs
// the handler against that context.
func (s *Server) scoped(handler func(*view, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.resolve(r)
		if err != nil {
			renderSelectorError(w, err)
			return
		}
		defer s.registry.release(v)

		if err := v.entry.enter(r.Context()); err != nil {
			renderError(w, err)
			return
		}
		defer v.entry.leave()
		// Echo the context back so a client can tell which data it is looking
		// at, even when it fell back to a default.
		w.Header().Set(headerView, v.String())
		handler(v, w, r)
	}
}

// resolve reads the context selector off a request. Anything the caller leaves
// out falls back to the selected workspace's own defaults. The view must be
// handed back with registry.release.
func (s *Server) resolve(r *http.Request) (*view, error) {
	db := -1
	if raw := selector(r, headerDB, paramDB); raw != "" {
		parsed, err := parseDB(raw)
		if err != nil {
			return nil, err
		}
		db = parsed
	}

	return s.registry.resolve(
		selector(r, headerWorkspace, paramWorkspace),
		db,
		selector(r, headerNamespace, paramNamespace),
	)
}

// selector reads one part of the context from its header or, on a read
// request, from the query string. A request that changes something must use
// the headers: a link or a form on another site can set a query string but
// not a custom header.
func selector(r *http.Request, header, param string) string {
	if value := r.Header.Get(header); value != "" {
		return value
	}
	if !isReadMethod(r.Method) {
		return ""
	}
	return r.URL.Query().Get(param)
}

// parseDB reads a database index a caller supplied.
func parseDB(raw string) (int, error) {
	db, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid database %q", raw)
	}
	if db < 0 || db > maxDBIndex {
		return 0, fmt.Errorf("invalid database %d", db)
	}
	return db, nil
}

// Start starts the server listening for requests on the hostPort specified in NewServer.
func (s *Server) Start() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.server.ListenAndServe()
	}()
}

// Stop stops the server and blocks until it has finished.
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.server.Shutdown(ctx)
	s.wg.Wait()
}

// ServeHTTP implements the http.Handler interface for testing.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func apiNotFound(w http.ResponseWriter, r *http.Request) {
	renderStatus(w, http.StatusNotFound, fmt.Errorf("there is no API endpoint %s %s", r.Method, r.URL.Path))
}

func (s *Server) serveAssets(w http.ResponseWriter, r *http.Request) {
	// Try to serve from the dist/ directory first (Vite build output)
	distFS, err := fs.Sub(assets.BuildFS(), "build")
	if err == nil {
		path := r.URL.Path
		if path == "/" {
			path = "index.html"
		} else {
			path = path[1:] // strip leading /
		}
		if data, err := fs.ReadFile(distFS, path); err == nil {
			contentType := "application/octet-stream"
			switch {
			case len(path) > 5 && path[len(path)-5:] == ".html":
				contentType = "text/html; charset=utf-8"
			case len(path) > 3 && path[len(path)-3:] == ".js":
				contentType = "application/javascript; charset=utf-8"
			case len(path) > 4 && path[len(path)-4:] == ".css":
				contentType = "text/css; charset=utf-8"
			case len(path) > 5 && path[len(path)-5:] == ".json":
				contentType = "application/json; charset=utf-8"
			case len(path) > 4 && path[len(path)-4:] == ".svg":
				contentType = "image/svg+xml"
			case len(path) > 4 && path[len(path)-4:] == ".png":
				contentType = "image/png"
			case len(path) > 4 && path[len(path)-4:] == ".txt":
				contentType = "text/plain; charset=utf-8"
			case len(path) > 6 && path[len(path)-6:] == ".woff2":
				contentType = "font/woff2"
			}
			w.Header().Set("Content-Type", contentType)
			w.Write(data)
			return
		}
	}

	// Fallback: serve index.html for SPA routing
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(assets.MustAsset("index.html"))
}

// --- Contexts ---

type workspaceInfo struct {
	Name string `json:"name"`
	// Address is shown in the UI so two similarly named workspaces can be told
	// apart; any password it carries is redacted.
	Address   string `json:"address"`
	DB        int    `json:"db"`
	Namespace string `json:"namespace"`
	// DBSwitchable is false for a workspace built from a caller-supplied pool,
	// which is pinned to the database that pool dialed.
	DBSwitchable bool `json:"db_switchable"`
}

type contextsResponse struct {
	Workspaces []workspaceInfo `json:"workspaces"`
}

// contexts lists the workspaces the UI may switch between.
func (s *Server) contexts(w http.ResponseWriter, r *http.Request) {
	resp := contextsResponse{Workspaces: make([]workspaceInfo, 0, len(s.registry.order))}

	for _, name := range s.registry.order {
		ws := s.registry.byName[name]
		resp.Workspaces = append(resp.Workspaces, workspaceInfo{
			Name:         ws.Name,
			Address:      RedactAddress(ws.Addr),
			DB:           ws.DB,
			Namespace:    ws.Namespace,
			DBSwitchable: ws.Addr != "",
		})
	}

	render(w, resp, nil)
}

// workspaceDatabases lists every database on a workspace's endpoint with its
// key count, so the UI can show which ones hold data.
func (s *Server) workspaceDatabases(w http.ResponseWriter, r *http.Request) {
	ws, err := s.registry.workspace(r.PathValue("workspace"))
	if err != nil {
		renderBadRequest(w, err)
		return
	}

	// INFO reports every database regardless of which one the connection
	// selected, so the workspace's default pool is enough.
	entry, err := s.registry.acquirePool(ws, ws.DB)
	if err != nil {
		renderError(w, err)
		return
	}
	defer s.registry.releasePool(entry)

	if err := entry.enter(r.Context()); err != nil {
		renderError(w, err)
		return
	}
	defer entry.leave()

	databases, err := listDatabases(entry.pool)
	if err != nil {
		renderError(w, err)
		return
	}

	if s.registry.allowed != nil {
		databases = onlyDatabases(databases, s.registry.allowedDatabases(ws))
	}
	render(w, databases, nil)
}

// onlyDatabases keeps the allowed databases, adding any the server did not
// report so each stays selectable.
func onlyDatabases(databases []databaseInfo, allowed map[int]bool) []databaseInfo {
	kept := make([]databaseInfo, 0, len(allowed))
	seen := make(map[int]bool, len(allowed))
	for _, db := range databases {
		if allowed[db.DB] {
			kept = append(kept, db)
			seen[db.DB] = true
		}
	}
	for db := range allowed {
		if !seen[db] {
			kept = append(kept, databaseInfo{DB: db})
		}
	}
	slices.SortFunc(kept, func(a, b databaseInfo) int { return a.DB - b.DB })
	return kept
}

// workspaceNamespaces discovers the work namespaces inside one database of a
// workspace. The database defaults to the workspace's own.
func (s *Server) workspaceNamespaces(w http.ResponseWriter, r *http.Request) {
	ws, err := s.registry.workspace(r.PathValue("workspace"))
	if err != nil {
		renderBadRequest(w, err)
		return
	}

	db := ws.DB
	if raw := r.URL.Query().Get(paramDB); raw != "" {
		db, err = parseDB(raw)
		if err != nil {
			renderBadRequest(w, err)
			return
		}
	}

	entry, err := s.registry.acquirePool(ws, db)
	if err != nil {
		renderSelectorError(w, err)
		return
	}
	defer s.registry.releasePool(entry)

	// A restricted server offers what the configuration declares and nothing
	// it might find beyond that.
	if s.registry.allowed != nil {
		namespaces := s.registry.allowedNamespaces(ws, db)
		slices.Sort(namespaces)
		render(w, slices.Compact(namespaces), nil)
		return
	}

	if err := entry.enter(r.Context()); err != nil {
		renderError(w, err)
		return
	}
	defer entry.leave()

	namespaces, err := listNamespaces(entry.pool)
	if err != nil {
		renderError(w, err)
		return
	}
	// Leave out namespaces that could not be selected anyway.
	namespaces = slices.DeleteFunc(namespaces, func(ns string) bool { return !validNamespace(ns) })
	// Keep the configured namespace selectable even before anything has been
	// written under it.
	if db == ws.DB && ws.Namespace != "" && !slices.Contains(namespaces, ws.Namespace) {
		namespaces = append(namespaces, ws.Namespace)
		slices.Sort(namespaces)
	}

	render(w, namespaces, nil)
}

// --- Dashboard ---

type dashboardResponse struct {
	Queues    dashboardQueues  `json:"queues"`
	Retry     dashboardCount   `json:"retry"`
	Scheduled dashboardCount   `json:"scheduled"`
	Dead      dashboardCount   `json:"dead"`
	History   dashboardCount   `json:"history"`
	Workers   dashboardWorkers `json:"workers"`
	Schedules dashboardCount   `json:"schedules"`
}

type dashboardQueues struct {
	Total int   `json:"total"`
	Jobs  int64 `json:"jobs"`
}

type dashboardCount struct {
	Count int64 `json:"count"`
}

type dashboardWorkers struct {
	Active int `json:"active"`
	Total  int `json:"total"`
	Pools  int `json:"pools"`
}

func (v *view) dashboard(w http.ResponseWriter, r *http.Request) {
	resp := dashboardResponse{}

	// Queues
	if queues, err := v.client.Queues(); err == nil {
		resp.Queues.Total = len(queues)
		for _, q := range queues {
			resp.Queues.Jobs += q.Count
		}
	}

	// Retry count
	if _, count, err := v.client.RetryJobs(1); err == nil {
		resp.Retry.Count = count
	}

	// Scheduled count
	if _, count, err := v.client.ScheduledJobs(1); err == nil {
		resp.Scheduled.Count = count
	}

	// Dead count
	if _, count, err := v.client.DeadJobs(1); err == nil {
		resp.Dead.Count = count
	}

	// Workers
	if pools, err := v.client.WorkerPoolHeartbeats(); err == nil {
		resp.Workers.Pools = len(pools)
		for _, p := range pools {
			resp.Workers.Total += len(p.WorkerIDs)
		}
	}
	if observations, err := v.client.WorkerObservations(); err == nil {
		for _, ob := range observations {
			if ob.IsBusy {
				resp.Workers.Active++
			}
		}
	}

	// History
	if count, err := v.client.HistoryCount(); err == nil {
		resp.History.Count = count
	}

	// Schedules
	if schedules, err := v.client.PeriodicSchedules(); err == nil {
		resp.Schedules.Count = int64(len(schedules))
	}

	render(w, resp, nil)
}

// --- Queues ---

func (v *view) queues(w http.ResponseWriter, r *http.Request) {
	response, err := v.client.Queues()
	render(w, response, err)
}

// --- Worker Pools ---

func (v *view) workerPools(w http.ResponseWriter, r *http.Request) {
	response, err := v.client.WorkerPoolHeartbeats()
	render(w, response, err)
}

// --- Busy Workers ---

func (v *view) busyWorkers(w http.ResponseWriter, r *http.Request) {
	observations, err := v.client.WorkerObservations()
	if err != nil {
		renderError(w, err)
		return
	}

	var busyObservations []*work.WorkerObservation
	for _, ob := range observations {
		if ob.IsBusy {
			busyObservations = append(busyObservations, ob)
		}
	}

	render(w, busyObservations, nil)
}

// --- Retry Jobs ---

func (v *view) retryJobs(w http.ResponseWriter, r *http.Request) {
	page, err := parsePage(r)
	if err != nil {
		renderError(w, err)
		return
	}

	jobs, count, err := v.client.RetryJobs(page)
	if err != nil {
		renderError(w, err)
		return
	}

	response := struct {
		Count int64            `json:"count"`
		Jobs  []*work.RetryJob `json:"jobs"`
	}{Count: count, Jobs: jobs}

	render(w, response, nil)
}

// --- Scheduled Jobs ---

func (v *view) scheduledJobs(w http.ResponseWriter, r *http.Request) {
	page, err := parsePage(r)
	if err != nil {
		renderError(w, err)
		return
	}

	jobs, count, err := v.client.ScheduledJobs(page)
	if err != nil {
		renderError(w, err)
		return
	}

	response := struct {
		Count int64                `json:"count"`
		Jobs  []*work.ScheduledJob `json:"jobs"`
	}{Count: count, Jobs: jobs}

	render(w, response, nil)
}

// --- Dead Jobs ---

func (v *view) deadJobs(w http.ResponseWriter, r *http.Request) {
	page, err := parsePage(r)
	if err != nil {
		renderError(w, err)
		return
	}

	jobs, count, err := v.client.DeadJobs(page)
	if err != nil {
		renderError(w, err)
		return
	}

	response := struct {
		Count int64           `json:"count"`
		Jobs  []*work.DeadJob `json:"jobs"`
	}{Count: count, Jobs: jobs}

	render(w, response, nil)
}

func (v *view) deleteDeadJob(w http.ResponseWriter, r *http.Request) {
	diedAt, err := strconv.ParseInt(r.PathValue("died_at"), 10, 64)
	if err != nil {
		renderError(w, err)
		return
	}

	err = v.client.DeleteDeadJob(diedAt, r.PathValue("job_id"))
	render(w, map[string]string{"status": "ok"}, err)
}

func (v *view) retryDeadJob(w http.ResponseWriter, r *http.Request) {
	diedAt, err := strconv.ParseInt(r.PathValue("died_at"), 10, 64)
	if err != nil {
		renderError(w, err)
		return
	}

	err = v.client.RetryDeadJob(diedAt, r.PathValue("job_id"))
	render(w, map[string]string{"status": "ok"}, err)
}

func (v *view) deleteAllDeadJobs(w http.ResponseWriter, r *http.Request) {
	err := v.client.DeleteAllDeadJobs()
	render(w, map[string]string{"status": "ok"}, err)
}

func (v *view) retryAllDeadJobs(w http.ResponseWriter, r *http.Request) {
	err := v.client.RetryAllDeadJobs()
	render(w, map[string]string{"status": "ok"}, err)
}

// --- Scheduled/Retry Job Deletion ---

func (v *view) deleteScheduledJob(w http.ResponseWriter, r *http.Request) {
	runAt, err := strconv.ParseInt(r.PathValue("run_at"), 10, 64)
	if err != nil {
		renderError(w, err)
		return
	}

	err = v.client.DeleteScheduledJob(runAt, r.PathValue("job_id"))
	render(w, map[string]string{"status": "ok"}, err)
}

func (v *view) deleteRetryJob(w http.ResponseWriter, r *http.Request) {
	retryAt, err := strconv.ParseInt(r.PathValue("retry_at"), 10, 64)
	if err != nil {
		renderError(w, err)
		return
	}

	err = v.client.DeleteRetryJob(retryAt, r.PathValue("job_id"))
	render(w, map[string]string{"status": "ok"}, err)
}

// --- History Jobs ---

func (v *view) historyJobs(w http.ResponseWriter, r *http.Request) {
	page, err := parsePage(r)
	if err != nil {
		renderError(w, err)
		return
	}

	jobName := r.URL.Query().Get("job_name")

	jobs, count, err := v.client.HistoryJobs(page, jobName)
	if err != nil {
		renderError(w, err)
		return
	}

	response := struct {
		Count int64              `json:"count"`
		Jobs  []*work.HistoryJob `json:"jobs"`
	}{Count: count, Jobs: jobs}

	render(w, response, nil)
}

func (v *view) historyJobByID(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("job_id")

	job, err := v.client.HistoryJobByID(jobID)
	if err != nil {
		renderError(w, err)
		return
	}
	if job == nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(404)
		fmt.Fprint(w, `{"error": "job not found"}`)
		return
	}

	render(w, job, nil)
}

// --- Enqueue Job ---

type enqueueRequest struct {
	JobName string                 `json:"job_name"`
	Args    map[string]interface{} `json:"args"`
	Delay   int64                  `json:"delay"` // seconds
	Retry   *enqueueRetryRequest   `json:"retry,omitempty"`
	// AllowUnknown enqueues a job no live worker handles.
	AllowUnknown bool `json:"allow_unknown"`
}

type enqueueRetryRequest struct {
	MaxRetries int64  `json:"max_retries"`
	Strategy   string `json:"strategy"` // "exponential", "linear", "fixed"
	BaseDelay  int64  `json:"base_delay"`
}

func (v *view) redisInfo(w http.ResponseWriter, r *http.Request) {
	stats, err := v.client.RedisInfo()
	render(w, stats, err)
}

func (v *view) enqueueJob(w http.ResponseWriter, r *http.Request) {
	var req enqueueRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	req.JobName = strings.TrimSpace(req.JobName)
	if req.JobName == "" {
		renderBadRequest(w, fmt.Errorf("choose the job to enqueue"))
		return
	}
	if err := v.requireHandled(req.JobName, req.AllowUnknown); err != nil {
		renderBadRequest(w, err)
		return
	}
	if len(req.Args) == 0 {
		req.Args = nil
	}

	opts := work.EnqueueOptions{}

	if req.Delay > 0 {
		opts.Delay = time.Duration(req.Delay) * time.Second
	}

	if req.Retry != nil {
		retryOpts := &work.RetryOptions{
			MaxRetries: req.Retry.MaxRetries,
			BaseDelay:  req.Retry.BaseDelay,
		}
		switch req.Retry.Strategy {
		case "linear":
			retryOpts.Strategy = work.BackoffLinear
		case "fixed":
			retryOpts.Strategy = work.BackoffFixed
		default:
			retryOpts.Strategy = work.BackoffExponential
		}
		opts.Retry = retryOpts
	}

	job, err := v.enqueuer.EnqueueWithOptions(req.JobName, req.Args, opts)
	if err != nil {
		renderError(w, err)
		return
	}

	render(w, job, nil)
}

// --- Helpers ---

func render(w http.ResponseWriter, jsonable interface{}, err error) {
	if err != nil {
		renderError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	jsonData, err := json.MarshalIndent(jsonable, "", "\t")
	if err != nil {
		renderError(w, err)
		return
	}
	w.Write(jsonData)
}

// renderBadRequest reports a bad context selector, which is the caller's
// mistake rather than a server fault.
func renderBadRequest(w http.ResponseWriter, err error) {
	renderStatus(w, 400, err)
}

// renderSelectorError reports a context that could not be selected: refused
// by the configuration, or simply wrong.
func renderSelectorError(w http.ResponseWriter, err error) {
	var forbidden *forbiddenError
	if errors.As(err, &forbidden) {
		renderStatus(w, http.StatusForbidden, err)
		return
	}
	renderBadRequest(w, err)
}

func renderError(w http.ResponseWriter, err error) {
	var unavailable *errRedisUnavailable
	if errors.As(err, &unavailable) {
		renderStatus(w, http.StatusBadGateway, err)
		return
	}
	// The pool had no connection to give. redigo's own wording means
	// nothing to someone looking at the dashboard.
	if errors.Is(err, errPoolBusy) || errors.Is(err, redis.ErrPoolExhausted) || err.Error() == redis.ErrPoolExhausted.Error() {
		w.Header().Set("Retry-After", "2")
		renderStatus(w, http.StatusServiceUnavailable, errPoolBusy)
		return
	}
	renderStatus(w, 500, err)
}

func renderStatus(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]string{"error": err.Error()})
	w.Write(body)
}

func parsePage(r *http.Request) (uint, error) {
	pageStr := r.URL.Query().Get("page")
	if pageStr == "" {
		pageStr = "1"
	}

	page, err := strconv.ParseUint(pageStr, 10, 0)
	return uint(page), err
}
