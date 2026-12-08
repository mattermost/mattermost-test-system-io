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
	orchdomain "github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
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
	Pool     *pgxpool.Pool
	Logger   *slog.Logger
	Interval time.Duration

	mu      sync.Mutex
	pending map[string]orchdomain.CompositeIdentity
	armed   bool
	// refresh overrides refreshIdentity in tests.
	refresh func(identity orchdomain.CompositeIdentity)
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

// armLocked schedules a flush unless one is already scheduled. Caller holds mu.
func (p *ProjectionRefresher) armLocked() {
	if p.armed {
		return
	}
	p.armed = true
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultProjectionRefreshInterval
	}
	time.AfterFunc(interval, p.flush)
}

// flush refreshes every pending run, then re-arms if more arrived meanwhile.
func (p *ProjectionRefresher) flush() {
	p.mu.Lock()
	batch := p.pending
	p.pending = nil
	p.mu.Unlock()

	for _, identity := range batch {
		if p.refresh != nil {
			p.refresh(identity)
			continue
		}
		refreshIdentity(context.Background(), p.Pool, p.Logger, identity)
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
func refreshIdentity(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, identity orchdomain.CompositeIdentity) {
	if pool == nil {
		return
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
		return
	}
	reports.RefreshGroupSummaryBestEffort(ctx, pool, logger, groupID)
}

// refreshReportGroupProjection refreshes now; used where freshness matters
// (run begin, run completion) and the call is rare.
func (h *Handlers) refreshReportGroupProjection(ctx context.Context, identity orchdomain.CompositeIdentity) {
	refreshIdentity(ctx, h.Pool, h.Logger, identity)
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
	reports.RefreshGroupSummaryBestEffort(ctx, h.Pool, h.Logger, groupID)
}
