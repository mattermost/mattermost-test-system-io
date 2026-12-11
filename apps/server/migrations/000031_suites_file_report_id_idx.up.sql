-- Speed up POST /api/v1/reports/history for a spec with no (or little) history:
--   JOIN suites s ON s.report_id = r.id WHERE s.file = ANY($5::text[])
-- suites_report_id_file_idx is report_id-first, so a file with no matches is
-- probed once per report across the 90-day walk (~670k probes, 23s in
-- production). A file-first index answers "which reports have this file" directly.
--
-- Production rollout note: golang-migrate's pgx5 driver wraps every migration
-- in a transaction, so CONCURRENTLY cannot live inside this file. On large
-- production databases (~13M suites rows), run the concurrent build manually
-- BEFORE deploying so the valid-index check below is a no-op:
--   CREATE INDEX CONCURRENTLY IF NOT EXISTS suites_file_report_id_idx ON suites (file, report_id);
-- If an earlier concurrent build failed and left an invalid index behind, drop
-- and rebuild it before deploying:
--   DROP INDEX CONCURRENTLY IF EXISTS suites_file_report_id_idx;
--   CREATE INDEX CONCURRENTLY suites_file_report_id_idx ON suites (file, report_id);
DO $$
DECLARE
    suites_schema text;
    idx_valid     boolean;
BEGIN
    SELECT n.nspname
    INTO suites_schema
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = 'suites'::regclass;

    SELECT i.indisvalid
    INTO idx_valid
    FROM pg_class c
    JOIN pg_index i ON i.indexrelid = c.oid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.relname = 'suites_file_report_id_idx'
      AND n.nspname = suites_schema;

    IF idx_valid IS FALSE THEN
        EXECUTE format('DROP INDEX %I.%I', suites_schema, 'suites_file_report_id_idx');
    END IF;

    IF idx_valid IS DISTINCT FROM TRUE THEN
        EXECUTE format('CREATE INDEX %I ON %I.suites (file, report_id)', 'suites_file_report_id_idx', suites_schema);
    END IF;
END $$;
