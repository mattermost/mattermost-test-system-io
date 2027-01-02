package kpi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

// PRTriageVerdictRow represents one non-superseded AI triage verdict on a PR E2E run.
// verdicts.error_context is deliberately excluded and never queried.
type PRTriageVerdictRow struct {
	ID                 string
	ReportGroupID      string
	HasWorkflowSummary bool
	Repository         string
	PRNumber           int
	Lane               string
	CommitSHA          string
	RunURL             string
	TestTitle          string
	SignatureID        string
	ErrorClass         string
	ErrorMessage       string
	Label              string
	Outcome            string
	DecidedBy          string
	Rule               string
	Confidence         *float64
	Model              string
	Summary            string
	TriageURL          string
	Reused             bool
	CreatedAt          time.Time
}

// TriageGroupDetail holds one report group's metadata, optional stored Markdown workflow summary,
// and all active verdicts attached to that group. verdicts.error_context is never queried.
type TriageGroupDetail struct {
	ReportGroupID string
	Repository    string
	Branch        string
	CommitSHA     string
	Lane          string
	Framework     string
	Stage         string
	Status        string
	GHRunID       string
	GHRunAttempt  string
	PRNumber      *int
	RunURL        string
	TriageURL     string
	TriageSummary string
	CreatedAt     time.Time
	Verdicts      []PRTriageVerdictRow
}

const (
	triageOutcomeUnblocked = "unblocked"
	triageOutcomeBlocked   = "blocked"
)

var (
	triageBlockedLabels   = []string{"kept_red", triageOutcomeBlocked, "caused by PR", "app bug", "broken on branch", "machine failure"}
	triageBlockedRules    = []string{"adjudicator_blame", "adjudicator_veto", "reproducible_regression", "OWNED_BY_PR"}
	triageUnblockedLabels = []string{"cleared", triageOutcomeUnblocked, "flaky", "broken on main", "fixed on main", "test bug", "server compat"}
)

func classifyTriageOutcome(label, rule string) string {
	if slices.Contains(triageBlockedLabels, label) || slices.Contains(triageBlockedRules, rule) {
		return triageOutcomeBlocked
	}
	if slices.Contains(triageUnblockedLabels, label) {
		return triageOutcomeUnblocked
	}
	return label
}

// QueryTriageSummaryByGroup loads report group metadata, stored workflow Markdown summary, and active verdicts.
func (s *Store) QueryTriageSummaryByGroup(ctx context.Context, groupID uuid.UUID) (TriageGroupDetail, error) {
	if s == nil || s.Pool == nil {
		return TriageGroupDetail{}, errors.New("kpi store pool is nil")
	}
	raw, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
		return s.queryTriageSummaryByGroupUncached(ctx, groupID)
	})
	if err != nil {
		return TriageGroupDetail{}, err
	}
	return raw.(TriageGroupDetail), nil
}

func (s *Store) queryTriageSummaryByGroupUncached(ctx context.Context, groupID uuid.UUID) (TriageGroupDetail, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("begin group triage detail tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var d TriageGroupDetail
	var branch, runGroup string
	err = tx.QueryRow(ctx, `
		SELECT
			rg.id::text,
			COALESCE(rg.repository, ''),
			COALESCE(rg.branch, ''),
			COALESCE(rg.commit_sha, ''),
			COALESCE(rg.name, ''),
			COALESCE(rg.run_group, ''),
			COALESCE(rg.framework, ''),
			COALESCE(rg.stage, ''),
			COALESCE(rg.status, ''),
			COALESCE(rg.gh_run_id, ''),
			COALESCE(rg.gh_run_attempt, ''),
			rg.gh_pr_number,
			COALESCE(rg.triage_summary, ''),
			rg.created_at
		  FROM report_groups rg
		 WHERE rg.id = $1
	`, groupID).Scan(
		&d.ReportGroupID, &d.Repository, &branch, &d.CommitSHA, &d.Lane, &runGroup,
		&d.Framework, &d.Stage, &d.Status, &d.GHRunID, &d.GHRunAttempt,
		&d.PRNumber, &d.TriageSummary, &d.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TriageGroupDetail{}, ErrNotFound
	}
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("query triage report group: %w", err)
	}
	d.Branch = stripBranchRefPrefix(branch)
	d.RunURL = buildRunURL(d.Repository, branch, d.CommitSHA, d.Lane, runGroup, d.GHRunID, d.GHRunAttempt)

	rows, err := tx.Query(ctx, `
		SELECT
			v.id::text,
			v.report_group_id::text,
			(COALESCE(rg.triage_summary, '') <> '') AS has_summary,
			COALESCE(rg.repository, ''),
			COALESCE(rg.gh_pr_number, 0),
			COALESCE(rg.name, ''),
			COALESCE(rg.commit_sha, ''),
			COALESCE(rg.branch, ''),
			COALESCE(rg.run_group, ''),
			COALESCE(rg.gh_run_id, ''),
			COALESCE(rg.gh_run_attempt, ''),
			COALESCE(t.full_title, ''),
			COALESCE(COALESCE(fs.merged_into_id, fs.id)::text, ''),
			COALESCE(fs.error_class, ''),
			COALESCE(fs.normalized_message, ''),
			v.label,
			COALESCE(v.decided_by, ''),
			COALESCE(v.rule, ''),
			v.confidence::double precision,
			COALESCE(v.model, ''),
			COALESCE(v.summary, ''),
			COALESCE(v.triage_url, ''),
			(v.reused_from_id IS NOT NULL),
			v.created_at
		  FROM verdicts v
		  JOIN report_groups rg ON rg.id = v.report_group_id
		  LEFT JOIN tests t ON t.id = v.test_id
		  LEFT JOIN failure_signatures fs ON fs.id = v.signature_id
		 WHERE v.report_group_id = $1
		   AND v.superseded_at IS NULL
		 ORDER BY v.created_at DESC, v.id DESC
	`, groupID)
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("query group triage verdicts: %w", err)
	}
	defer rows.Close()

	d.Verdicts = []PRTriageVerdictRow{}
	for rows.Next() {
		r, err := scanPRTriageVerdictRow(rows)
		if err != nil {
			return TriageGroupDetail{}, err
		}
		if d.TriageURL == "" && r.TriageURL != "" {
			d.TriageURL = r.TriageURL
		}
		d.Verdicts = append(d.Verdicts, r)
	}
	if err := rows.Err(); err != nil {
		return TriageGroupDetail{}, fmt.Errorf("iterate group triage verdicts: %w", err)
	}
	return d, nil
}

func scanPRTriageVerdictRow(rows pgx.Rows) (PRTriageVerdictRow, error) {
	var r PRTriageVerdictRow
	var branch, runGroup, ghRunID, ghRunAttempt string
	if err := rows.Scan(
		&r.ID, &r.ReportGroupID, &r.HasWorkflowSummary,
		&r.Repository, &r.PRNumber, &r.Lane, &r.CommitSHA,
		&branch, &runGroup, &ghRunID, &ghRunAttempt,
		&r.TestTitle, &r.SignatureID, &r.ErrorClass, &r.ErrorMessage,
		&r.Label, &r.DecidedBy, &r.Rule, &r.Confidence, &r.Model,
		&r.Summary, &r.TriageURL, &r.Reused, &r.CreatedAt,
	); err != nil {
		return PRTriageVerdictRow{}, fmt.Errorf("scan pr triage verdict row: %w", err)
	}
	r.ErrorMessage = verdicts.RedactString(r.ErrorMessage)
	r.Summary = verdicts.RedactString(r.Summary)
	r.RunURL = buildRunURL(r.Repository, branch, r.CommitSHA, r.Lane, runGroup, ghRunID, ghRunAttempt)
	r.Outcome = classifyTriageOutcome(r.Label, r.Rule)
	r.DecidedBy, r.Rule, r.Model = verdicts.RedactString(r.DecidedBy), verdicts.RedactString(r.Rule), verdicts.RedactString(r.Model)
	return r, nil
}
