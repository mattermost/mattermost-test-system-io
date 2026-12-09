-- Canonical per-test verdict rollup matching internal/teststatus.TestVerdict.
-- Attempt classification:
--   passed, flaky           -> pass
--   skipped, pending, ''/NULL -> skip (blank status is skipped, never failed)
--   anything else           -> fail (fail-closed)
-- Empty or NULL input returns NULL so missing attempts are not counted.
CREATE OR REPLACE FUNCTION tsio_test_verdict(statuses text[], framework_flaky boolean DEFAULT false) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE
        WHEN COALESCE(cardinality(statuses), 0) = 0 THEN NULL
        WHEN (
            BOOL_OR(s IN ('passed', 'flaky'))
            AND (
                BOOL_OR(COALESCE(s, '') NOT IN ('passed', 'flaky', 'skipped', 'pending', ''))
                OR COALESCE(framework_flaky, false)
            )
        ) OR BOOL_OR(s = 'flaky') THEN 'flaky'
        WHEN BOOL_OR(COALESCE(s, '') NOT IN ('passed', 'flaky', 'skipped', 'pending', '')) THEN 'failed'
        WHEN BOOL_OR(s IN ('passed', 'flaky')) THEN 'passed'
        ELSE 'skipped'
    END
    FROM unnest(statuses) AS s;
$$;

CREATE OR REPLACE VIEW kpi_test_results AS
SELECT
    g.id AS report_group_id,
    (g.created_at AT TIME ZONE 'UTC')::date AS metric_date,
    g.created_at AS group_created_at,
    g.repository,
    COALESCE(a.app, NULLIF(split_part(g.repository, '/', 2), ''), g.repository) AS app,
    g.framework,
    g.stage,
    g.name AS lane,
    g.run_group,
    g.branch,
    g.commit_sha,
    g.gh_run_id,
    g.gh_run_attempt,
    g.gh_pr_number,
    g.status AS group_status,
    tc.test_id,
    t.test_key,
    t.zephyr_key,
    t.file,
    t.full_title,
    COALESCE(tc.project, '') AS project,
    COALESCE(NULLIF(r.platform, ''), NULLIF(g.platform, ''), '') AS platform,
    tsio_test_verdict(
        ARRAY_AGG(tc.status ORDER BY r.created_at, r.id, s.ordinal, s.id, tc.ordinal, tc.retry_count, tc.id)
    ) AS verdict,
    (
        tsio_test_verdict(
            ARRAY_AGG(tc.status ORDER BY r.created_at, r.id, s.ordinal, s.id, tc.ordinal, tc.retry_count, tc.id)
        ) = 'passed'
        AND BOOL_OR(tc.retry_count = 0 AND tc.status = 'passed')
    ) AS first_attempt_passed,
    COUNT(*) FILTER (WHERE tc.status IN ('passed', 'flaky'))::integer AS passed_attempts,
    COUNT(*) FILTER (WHERE COALESCE(tc.status, '') NOT IN ('passed', 'flaky', 'skipped', 'pending', ''))::integer AS failed_attempts,
    COUNT(*) FILTER (WHERE COALESCE(tc.status, '') IN ('skipped', 'pending', ''))::integer AS skipped_attempts,
    COUNT(*)::integer AS total_attempts,
    MIN(tc.retry_count)::integer AS min_retry_count,
    MAX(tc.retry_count)::integer AS max_retry_count,
    (ARRAY_AGG(tc.signature_id ORDER BY r.created_at, r.id, s.ordinal, s.id, tc.ordinal, tc.retry_count, tc.id)
        FILTER (WHERE tc.signature_id IS NOT NULL))[1] AS primary_signature_id,
    COALESCE(
        ARRAY_AGG(DISTINCT tc.signature_id) FILTER (WHERE tc.signature_id IS NOT NULL),
        '{}'::uuid[]
    ) AS signature_ids,
    SUM(COALESCE(tc.duration_ms, 0))::bigint AS duration_ms
FROM test_cases tc
JOIN suites s ON s.id = tc.suite_id
JOIN reports r ON r.id = s.report_id
JOIN report_groups g ON g.id = r.report_group_id
JOIN tests t ON t.id = tc.test_id
LEFT JOIN LATERAL (
    SELECT ap.app
    FROM apps ap
    WHERE lower(ap.repository) = lower(g.repository)
    ORDER BY (ap.repository = g.repository) DESC, ap.repository ASC
    LIMIT 1
) a ON true
WHERE tc.test_id IS NOT NULL
GROUP BY
    g.id,
    g.created_at,
    g.repository,
    a.app,
    g.framework,
    g.stage,
    g.name,
    g.run_group,
    g.branch,
    g.commit_sha,
    g.gh_run_id,
    g.gh_run_attempt,
    g.gh_pr_number,
    g.status,
    tc.test_id,
    t.test_key,
    t.zephyr_key,
    t.file,
    t.full_title,
    COALESCE(tc.project, ''),
    COALESCE(NULLIF(r.platform, ''), NULLIF(g.platform, ''), '');
