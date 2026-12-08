-- Index dispatch_units by current_lease_id. Lease expiry
-- (UPDATE dispatch_units ... WHERE current_lease_id = $1) and the FK's
-- ON DELETE SET NULL on leases otherwise scan every unit of every run.
--
-- Production rollout note: golang-migrate's pgx5 driver wraps every migration
-- in a transaction, so CONCURRENTLY cannot live inside this file. Run the
-- concurrent build manually BEFORE deploying so the check below is a no-op:
--   CREATE INDEX CONCURRENTLY IF NOT EXISTS dispatch_units_current_lease_idx
--       ON dispatch_units (current_lease_id) WHERE current_lease_id IS NOT NULL;
-- If an earlier concurrent build failed and left an invalid index behind, drop
-- and rebuild it before deploying:
--   DROP INDEX CONCURRENTLY IF EXISTS dispatch_units_current_lease_idx;
DO $$
DECLARE
    units_schema text;
    idx_valid    boolean;
BEGIN
    SELECT n.nspname
    INTO units_schema
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = 'dispatch_units'::regclass;

    SELECT i.indisvalid
    INTO idx_valid
    FROM pg_class c
    JOIN pg_index i ON i.indexrelid = c.oid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.relname = 'dispatch_units_current_lease_idx'
      AND n.nspname = units_schema;

    IF idx_valid IS FALSE THEN
        EXECUTE format('DROP INDEX %I.%I', units_schema, 'dispatch_units_current_lease_idx');
    END IF;

    IF idx_valid IS DISTINCT FROM TRUE THEN
        EXECUTE format(
            'CREATE INDEX %I ON %I.dispatch_units (current_lease_id) WHERE current_lease_id IS NOT NULL',
            'dispatch_units_current_lease_idx', units_schema);
    END IF;
END $$;
