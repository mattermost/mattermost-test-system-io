SET lock_timeout = '5s';

ALTER TABLE attempts DROP COLUMN IF EXISTS kind;
ALTER TABLE leases DROP COLUMN IF EXISTS kind;

RESET lock_timeout;
