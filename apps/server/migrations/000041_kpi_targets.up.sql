-- Migration 000041: Configurable KPI targets with effective_from history
-- and per-repository overrides, seeded with Section 2.3 proposed defaults.

CREATE TABLE IF NOT EXISTS kpi_targets (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    metric          text NOT NULL CHECK (metric IN (
        'main_pass_rate',
        'first_try_test_rate',
        'pr_false_red_rate',
        'flaky_test_rate',
        'pr_run_time_p50_ms'
    )),
    repository      text NOT NULL DEFAULT '' CHECK (repository = lower(repository)),
    direction       text NOT NULL CHECK (direction IN ('gte', 'lte')),
    threshold       double precision NOT NULL,
    unit            text NOT NULL CHECK (unit IN ('percent', 'ms')),
    min_sample_size integer NOT NULL DEFAULT 5 CHECK (min_sample_size >= 0),
    label           text NOT NULL DEFAULT 'Proposed target',
    effective_from  date NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS kpi_targets_metric_repo_eff_uq
    ON kpi_targets (metric, lower(repository), effective_from);

CREATE INDEX IF NOT EXISTS kpi_targets_lookup_idx
    ON kpi_targets (metric, lower(repository), effective_from DESC);

INSERT INTO kpi_targets (metric, repository, direction, threshold, unit, min_sample_size, label, effective_from)
VALUES
    ('main_pass_rate', '', 'gte', 95.0, 'percent', 5, 'Proposed target', '2026-01-01'),
    ('first_try_test_rate', '', 'gte', 99.0, 'percent', 5, 'Proposed target', '2026-01-01'),
    ('pr_false_red_rate', '', 'lte', 5.0, 'percent', 5, 'Proposed target', '2026-01-01'),
    ('flaky_test_rate', '', 'lte', 1.5, 'percent', 5, 'Proposed target', '2026-01-01'),
    ('pr_run_time_p50_ms', '', 'lte', 900000.0, 'ms', 5, 'Proposed target', '2026-01-01')
ON CONFLICT (metric, lower(repository), effective_from) DO NOTHING;
