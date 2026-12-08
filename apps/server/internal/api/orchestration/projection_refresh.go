package orchestration

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	orchdomain "github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// projectionRefreshTimeout bounds a detached projection refresh.
const projectionRefreshTimeout = 10 * time.Second

// DefaultProjectionRefreshInterval is how long a requested refresh waits so
// a burst of checkouts and completes on one run collapses into one refresh.
const DefaultProjectionRefreshInterval = 5 * time.Second

// detachedCtx survives client disconnect so a committed write still refreshes its projection.
func detachedCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), projectionRefreshTimeout)
}

// ProjectionRefresher refreshes report-group summaries off the request path.
// Requests for the same run within Interval collapse into one refresh, and
// refreshes run one at a time, so they hold at most one pool connection.
type ProjectionRefresher struct {
	Pool           *pgxpool.Pool
	Logger         *slog.Logger
	Interval       time.Duration
	StatusRule     teststatus.Rule
	KPIInvalidator kpi.CacheInvalidator

	mu      sync.Mutex
	pending map[string]orchdomain.CompositeIdentity
	armed   bool
	closed  bool
	timer   *time.Timer
	// flushMu serializes flushes so Close waits for one in flight.
	flushMu sync.Mutex
	// refresh overrides refreshIdentity in tests.
	refresh   func(identity orchdomain.CompositeIdentity)
	refreshOK func(identity orchdomain.CompositeIdentity) bool
}

// Request schedules a refresh of the run's report-group summary.
func (p *ProjectionRefresher) Request(identity orchdomain.CompositeIdentity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		p.pending = map[string]orchdomain.CompositeIdentity{}
	}
	p.pending[identityKey(identity)] = identity
	p.armLocked()
}

// RefreshNow refreshes the run's summary inline, for terminal transitions
// whose event clients reload on.
func (p *ProjectionRefresher) RefreshNow(ctx context.Context, identity orchdomain.CompositeIdentity) {
	if refreshIdentity(ctx, p.Pool, p.Logger, p.StatusRule, identity) && p.KPIInvalidator != nil {
		p.KPIInvalidator.InvalidateCache()
	}
}

// armLocked schedules a flush unless one is already scheduled. Caller holds mu.
func (p *ProjectionRefresher) armLocked() {
	if p.armed || p.closed {
		return
	}
	p.armed = true
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultProjectionRefreshInterval
	}
	p.timer = time.AfterFunc(interval, p.flush)
}

// Close stops scheduling and runs any pending refreshes now. Call before the
// pool closes; later requests are dropped.
func (p *ProjectionRefresher) Close() {
	p.mu.Lock()
	p.closed = true
	if p.timer != nil {
		p.timer.Stop()
	}
	p.armed = false
	p.mu.Unlock()
	p.flush()
}

// flush refreshes every pending run, then re-arms if more arrived meanwhile.
func (p *ProjectionRefresher) flush() {
	p.flushMu.Lock()
	defer p.flushMu.Unlock()

	p.mu.Lock()
	batch := p.pending
	p.pending = nil
	p.mu.Unlock()

	refreshedAny := false
	for _, identity := range batch {
		if p.refreshOK != nil {
			if p.refreshOK(identity) {
				refreshedAny = true
			}
			continue
		}
		if p.refresh != nil {
			p.refresh(identity)
			continue
		}
		if refreshIdentity(context.Background(), p.Pool, p.Logger, p.StatusRule, identity) {
			refreshedAny = true
		}
	}
	if refreshedAny && p.KPIInvalidator != nil {
		p.KPIInvalidator.InvalidateCache()
	}

	p.mu.Lock()
	p.armed = false
	if len(p.pending) > 0 {
		p.armLocked()
	}
	p.mu.Unlock()
}

// identityKey joins the fields that name a run.
func identityKey(i orchdomain.CompositeIdentity) string {
	return strings.Join([]string{i.Repository, i.CommitSHA, i.GHRunID, i.Name, i.GHRunAttempt}, "\x00")
}

// refreshIdentity resolves the run's report group and refreshes its summary.
func refreshIdentity(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, statusRule teststatus.Rule, identity orchdomain.CompositeIdentity) bool {
	if pool == nil {
		return false
	}
	ctx, cancel := detachedCtx(ctx)
	defer cancel()
	groupID, err := reports.GroupIDForOrchestrationIdentity(ctx, pool,
		identity.Repository, identity.CommitSHA, identity.GHRunID, identity.Name, identity.GHRunAttempt)
	if err != nil || groupID == uuid.Nil {
		if err != nil && logger != nil {
			logger.Warn("resolve report group for projection refresh failed",
				"error", err.Error())
		}
		return false
	}
	if err := reports.RefreshGroupSummaryWithRule(ctx, pool, groupID, statusRule); err != nil {
		if logger != nil {
			logger.Warn("refresh_group_summary failed",
				"group_id", groupID.String(),
				"error", err.Error())
		}
		return false
	}
	return true
}

// refreshReportGroupProjection refreshes now; used where freshness matters
// (run begin, run completion) and the call is rare.
func (h *Handlers) refreshReportGroupProjection(ctx context.Context, identity orchdomain.CompositeIdentity) {
	if refreshIdentity(ctx, h.Pool, h.Logger, h.StatusRule, identity) && h.KPIInvalidator != nil {
		h.KPIInvalidator.InvalidateCache()
	}
}

// requestReportGroupProjection refreshes in the background when a
// ProjectionRefresher is wired, otherwise now.
func (h *Handlers) requestReportGroupProjection(ctx context.Context, identity orchdomain.CompositeIdentity) {
	if h.Refresher != nil {
		h.Refresher.Request(identity)
		return
	}
	h.refreshReportGroupProjection(ctx, identity)
}

func (h *Handlers) refreshReportGroupProjectionByID(ctx context.Context, groupID uuid.UUID) {
	if h.Pool == nil || groupID == uuid.Nil {
		return
	}
	ctx, cancel := detachedCtx(ctx)
	defer cancel()
	if err := reports.RefreshGroupSummaryWithRule(ctx, h.Pool, groupID, h.StatusRule); err != nil {
		if h.Logger != nil {
			h.Logger.Warn("refresh_group_summary failed",
				"group_id", groupID.String(),
				"error", err.Error())
		}
		return
	}
	if h.KPIInvalidator != nil {
		h.KPIInvalidator.InvalidateCache()
	}
}
