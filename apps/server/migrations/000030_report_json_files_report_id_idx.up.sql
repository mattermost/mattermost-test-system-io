-- Index report_json_files by report: finalization (WHERE report_id = $1
-- ORDER BY created_at) and the reports ON DELETE CASCADE otherwise scan the
-- whole table.
--
-- Production rollout note: golang-migrate's pgx5 driver wraps every migration
-- in a transaction, so CONCURRENTLY cannot live inside this file. On large
-- production databases (~12M rows), run the concurrent build manually BEFORE
-- deploying so the valid-index check below is a no-op:
--   CREATE INDEX CONCURRENTLY IF NOT EXISTS report_json_files_report_id_created_at_idx
--       ON report_json_files (report_id, created_at);
-- If an earlier concurrent build failed and left an invalid index behind, drop
-- and rebuild it before deploying:
--   DROP INDEX CONCURRENTLY IF EXISTS report_json_files_report_id_created_at_idx;
DO $$
DECLARE
    files_schema text;
    idx_valid    boolean;
BEGIN
    SELECT n.nspname
    INTO files_schema
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = 'report_json_files'::regclass;

    SELECT i.indisvalid
    INTO idx_valid
    FROM pg_class c
    JOIN pg_index i ON i.indexrelid = c.oid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.relname = 'report_json_files_report_id_created_at_idx'
      AND n.nspname = files_schema;

    IF idx_valid IS FALSE THEN
        EXECUTE format('DROP INDEX %I.%I', files_schema, 'report_json_files_report_id_created_at_idx');
    END IF;

    IF idx_valid IS DISTINCT FROM TRUE THEN
        EXECUTE format(
            'CREATE INDEX %I ON %I.report_json_files (report_id, created_at)',
            'report_json_files_report_id_created_at_idx', files_schema);
    END IF;
END $$;
