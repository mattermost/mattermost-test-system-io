SET lock_timeout = '5s';

ALTER TABLE test_cases
    DROP COLUMN IF EXISTS tags,
    DROP COLUMN IF EXISTS project;

RESET lock_timeout;
