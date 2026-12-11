package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LarnTechKe/work"
)

// A pool that has not sent a heartbeat for this long is treated as gone.
const poolAliveSeconds = 120

// How many past ticks of a schedule the dashboard reports on.
const recentRunCount = 12

// History is kept for 15 days, so older ticks cannot be told from missed ones.
const historyWindow = 15 * 24 * time.Hour

// A tick this recent may simply not have finished yet.
const pendingGrace = 90 * time.Second

type jobNameInfo struct {
	Name  string `json:"name"`
	Pools int    `json:"pools"`
	// BodyWrapped says jobs of this name carry their payload as a JSON string
	// under the "body" argument, which is how enviar enqueues.
	BodyWrapped bool `json:"body_wrapped"`
}

type jobNamesResponse struct {
	Jobs []jobNameInfo `json:"jobs"`
	// Unhandled are job names with a queue but no live worker pool.
	Unhandled   []string `json:"unhandled"`
	BodyWrapped bool     `json:"body_wrapped"`
	Timezone    string   `json:"timezone"`
	// UTCOffset is the offset, in seconds, of the zone cron expressions use.
	UTCOffset int `json:"utc_offset"`
}

// serverZone names the time zone this process evaluates cron expressions in.
// Worker pools use their own local zone; run both in the same one.
func serverZone() (string, int) {
	return time.Now().Zone()
}

// handledJobs maps each job name to the number of live pools that handle it.
func (v *view) handledJobs() (map[string]int, error) {
	heartbeats, err := v.client.WorkerPoolHeartbeats()
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Unix() - poolAliveSeconds
	handled := map[string]int{}
	for _, hb := range heartbeats {
		if hb.HeartbeatAt < cutoff {
			continue
		}
		for _, name := range hb.JobNames {
			handled[name]++
		}
	}
	return handled, nil
}

func isBodyWrapped(args map[string]interface{}) bool {
	if len(args) != 1 {
		return false
	}
	_, ok := args["body"].(string)
	return ok
}

// bodyWrapped reports whether the most recent run of jobName (any job when
// jobName is empty) carried a body-wrapped payload. known is false when there
// is no history to judge by.
func (v *view) bodyWrapped(jobName string) (wrapped bool, known bool) {
	jobs, _, err := v.client.HistoryJobs(1, jobName)
	if err != nil || len(jobs) == 0 {
		return false, false
	}
	for _, j := range jobs {
		if j.Job != nil && len(j.Args) > 0 {
			return isBodyWrapped(j.Args), true
		}
	}
	return false, false
}

func (v *view) jobNames(w http.ResponseWriter, r *http.Request) {
	handled, err := v.handledJobs()
	if err != nil {
		renderError(w, err)
		return
	}

	// With no history to judge by, assume a body: enviar workers skip a job
	// that has none, while other workers ignore an argument they do not read.
	namespaceWrapped, known := v.bodyWrapped("")
	if !known {
		namespaceWrapped = true
	}
	zone, offset := serverZone()
	resp := jobNamesResponse{Jobs: []jobNameInfo{}, Unhandled: []string{}, BodyWrapped: namespaceWrapped, Timezone: zone, UTCOffset: offset}
	for name, pools := range handled {
		wrapped, known := v.bodyWrapped(name)
		if !known {
			wrapped = namespaceWrapped
		}
		resp.Jobs = append(resp.Jobs, jobNameInfo{Name: name, Pools: pools, BodyWrapped: wrapped})
	}
	sort.Slice(resp.Jobs, func(i, j int) bool { return resp.Jobs[i].Name < resp.Jobs[j].Name })

	if queues, err := v.client.Queues(); err == nil {
		for _, q := range queues {
			if _, ok := handled[q.JobName]; !ok {
				resp.Unhandled = append(resp.Unhandled, q.JobName)
			}
		}
		sort.Strings(resp.Unhandled)
	}

	render(w, resp, nil)
}

// --- Cron preview ---

func nextRuns(spec string, from time.Time, n int) ([]int64, error) {
	schedule, err := work.ParsePeriodicSpec(spec)
	if err != nil {
		return nil, err
	}
	runs := make([]int64, 0, n)
	t := from
	for i := 0; i < n; i++ {
		t = schedule.Next(t)
		if t.IsZero() {
			break
		}
		runs = append(runs, t.Unix())
	}
	return runs, nil
}

func cronError(err error) error {
	return fmt.Errorf("that is not a valid cron expression: %s", strings.TrimPrefix(err.Error(), "failed to parse "))
}

func (v *view) cronPreview(w http.ResponseWriter, r *http.Request) {
	n := 5
	if raw := r.URL.Query().Get("n"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 20 {
			n = parsed
		}
	}
	runs, err := nextRuns(r.URL.Query().Get("spec"), time.Now(), n)
	if err != nil {
		renderBadRequest(w, cronError(err))
		return
	}
	zone, offset := serverZone()
	render(w, map[string]interface{}{"next_runs": runs, "timezone": zone, "utc_offset": offset}, nil)
}

// --- Periodic schedules ---

type scheduleRun struct {
	At int64 `json:"at"`
	// Status is success, retry, dead, missed or pending.
	Status string `json:"status"`
}

type scheduleView struct {
	*work.PeriodicSchedule
	Handled   bool          `json:"handled"`
	SpecError string        `json:"spec_error,omitempty"`
	NextRuns  []int64       `json:"next_runs"`
	Recent    []scheduleRun `json:"recent"`
}

// recentRuns reports what became of the last ticks of an enabled schedule.
// Only ticks after the schedule was last changed count, since earlier ones
// belonged to a different schedule or to a paused one.
func (v *view) recentRuns(s *work.PeriodicSchedule, now time.Time) []scheduleRun {
	runs := []scheduleRun{}
	schedule, err := work.ParsePeriodicSpec(s.Spec)
	if err != nil || !s.Enabled {
		return runs
	}

	first := schedule.Next(now)
	interval := schedule.Next(first).Sub(first)
	window := interval * (recentRunCount + 1)
	if window <= 0 || window > historyWindow {
		window = historyWindow
	}
	from := now.Add(-window)
	if changed := time.Unix(s.UpdatedAt, 0); changed.After(from) {
		from = changed
	}

	ticks := []int64{}
	for t, i := schedule.Next(from), 0; !t.After(now) && !t.IsZero() && i < 5000; t, i = schedule.Next(t), i+1 {
		ticks = append(ticks, t.Unix())
	}
	if len(ticks) > recentRunCount {
		ticks = ticks[len(ticks)-recentRunCount:]
	}

	for _, tick := range ticks {
		run := scheduleRun{At: tick}
		job, err := v.client.HistoryJobByID(work.PeriodicJobID(s.JobName, s.Spec, tick))
		switch {
		case err == nil && job != nil:
			run.Status = job.Status
		case now.Sub(time.Unix(tick, 0)) < pendingGrace:
			run.Status = "pending"
		default:
			run.Status = "missed"
		}
		runs = append(runs, run)
	}
	return runs
}

func (v *view) periodicSchedules(w http.ResponseWriter, r *http.Request) {
	schedules, err := v.client.PeriodicSchedules()
	if err != nil {
		renderError(w, err)
		return
	}
	handled, err := v.handledJobs()
	if err != nil {
		renderError(w, err)
		return
	}

	now := time.Now()
	views := make([]scheduleView, 0, len(schedules))
	for _, s := range schedules {
		sv := scheduleView{PeriodicSchedule: s, Handled: handled[s.JobName] > 0, NextRuns: []int64{}}
		if runs, err := nextRuns(s.Spec, now, 3); err != nil {
			sv.SpecError = cronError(err).Error()
		} else if s.Enabled {
			sv.NextRuns = runs
		}
		sv.Recent = v.recentRuns(s, now)
		views = append(views, sv)
	}
	sort.Slice(views, func(i, j int) bool { return strings.ToLower(views[i].Name) < strings.ToLower(views[j].Name) })
	render(w, views, nil)
}

type scheduleRequest struct {
	work.PeriodicSchedule
	// AllowUnknown saves a schedule for a job no live worker handles.
	AllowUnknown bool `json:"allow_unknown"`
}

func (v *view) requireHandled(jobName string, allowUnknown bool) error {
	if allowUnknown {
		return nil
	}
	handled, err := v.handledJobs()
	if err != nil {
		return err
	}
	if handled[jobName] == 0 {
		return fmt.Errorf("no running worker in %s handles %q, so it would never run. Pick a job from the list, or confirm that you want to use this name anyway", v.Namespace, jobName)
	}
	return nil
}

func (v *view) addPeriodicSchedule(w http.ResponseWriter, r *http.Request) {
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		renderBadRequest(w, fmt.Errorf("the request is not valid JSON: %v", err))
		return
	}
	schedule := req.PeriodicSchedule
	schedule.Name = strings.TrimSpace(schedule.Name)
	schedule.JobName = strings.TrimSpace(schedule.JobName)
	schedule.Spec = strings.TrimSpace(schedule.Spec)
	if len(schedule.Args) == 0 {
		schedule.Args = nil
	}

	if schedule.Name == "" {
		renderBadRequest(w, fmt.Errorf("give the schedule a name"))
		return
	}
	if schedule.JobName == "" {
		renderBadRequest(w, fmt.Errorf("choose the job to run"))
		return
	}
	if _, err := work.ParsePeriodicSpec(schedule.Spec); err != nil {
		renderBadRequest(w, cronError(err))
		return
	}
	if err := v.requireHandled(schedule.JobName, req.AllowUnknown); err != nil {
		renderBadRequest(w, err)
		return
	}

	existing, err := v.client.PeriodicSchedule(schedule.Name)
	if err != nil {
		renderError(w, err)
		return
	}
	schedule.CreatedAt, schedule.UpdatedAt = 0, 0
	if existing != nil {
		schedule.CreatedAt = existing.CreatedAt
		// Jobs the old version already created must not run with stale settings.
		if _, err := v.client.RemovePendingPeriodicJobs(existing.JobName, existing.Spec); err != nil {
			renderError(w, err)
			return
		}
	}

	if err := v.client.AddPeriodicSchedule(&schedule); err != nil {
		renderError(w, err)
		return
	}
	seeded, err := v.client.SeedPeriodicSchedule(&schedule)
	if err != nil {
		renderError(w, err)
		return
	}
	render(w, map[string]interface{}{"status": "ok", "seeded": seeded, "updated": existing != nil}, nil)
}

func (v *view) existingSchedule(w http.ResponseWriter, r *http.Request) *work.PeriodicSchedule {
	name := r.PathValue("name")
	schedule, err := v.client.PeriodicSchedule(name)
	if err != nil {
		renderError(w, err)
		return nil
	}
	if schedule == nil {
		renderStatus(w, 404, fmt.Errorf("there is no schedule named %q", name))
		return nil
	}
	return schedule
}

func (v *view) deletePeriodicSchedule(w http.ResponseWriter, r *http.Request) {
	schedule := v.existingSchedule(w, r)
	if schedule == nil {
		return
	}
	if err := v.client.DeletePeriodicSchedule(schedule.Name); err != nil {
		renderError(w, err)
		return
	}
	removed, err := v.client.RemovePendingPeriodicJobs(schedule.JobName, schedule.Spec)
	render(w, map[string]interface{}{"status": "ok", "removed": removed}, err)
}

func (v *view) enablePeriodicSchedule(w http.ResponseWriter, r *http.Request) {
	schedule := v.existingSchedule(w, r)
	if schedule == nil {
		return
	}
	if err := v.client.EnablePeriodicSchedule(schedule.Name); err != nil {
		renderError(w, err)
		return
	}
	schedule.Enabled = true
	seeded, err := v.client.SeedPeriodicSchedule(schedule)
	render(w, map[string]interface{}{"status": "ok", "seeded": seeded}, err)
}

func (v *view) disablePeriodicSchedule(w http.ResponseWriter, r *http.Request) {
	schedule := v.existingSchedule(w, r)
	if schedule == nil {
		return
	}
	if err := v.client.DisablePeriodicSchedule(schedule.Name); err != nil {
		renderError(w, err)
		return
	}
	removed, err := v.client.RemovePendingPeriodicJobs(schedule.JobName, schedule.Spec)
	render(w, map[string]interface{}{"status": "ok", "removed": removed}, err)
}

// runPeriodicSchedule enqueues a schedule's job once, now, with its arguments.
func (v *view) runPeriodicSchedule(w http.ResponseWriter, r *http.Request) {
	schedule := v.existingSchedule(w, r)
	if schedule == nil {
		return
	}
	if err := v.requireHandled(schedule.JobName, r.URL.Query().Get("allow_unknown") == "true"); err != nil {
		renderBadRequest(w, err)
		return
	}
	job, err := v.enqueuer.Enqueue(schedule.JobName, schedule.Args)
	render(w, job, err)
}
