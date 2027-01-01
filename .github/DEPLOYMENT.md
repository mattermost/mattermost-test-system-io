# Deployment Guide

## Overview

```
Developer opens PR → CI runs on PR (auto)
        │
        │ All checks pass + approved review
        ▼
  PR merged to main → CI runs on push (auto)
        │
        │ Quality checks: fmt, lint, typecheck, test, Docker build
        ▼
  ┌───────────┐
  │  Staging  │  Manual trigger → build + push beta image → deploy
  │  (manual) │  Migration path: deploy latest release → then beta
  └─────┬─────┘
        │ Validated in staging
        ▼
  ┌───────────┐
  │ Production│  Manual trigger → retag beta as release (no rebuild) → deploy
  │  (manual) │  Requires approval from designated reviewer
  └───────────┘
```

**No direct pushes to `main`.** All changes go through pull requests with required reviews and passing CI checks (branch protection enforced).

## Environments

| Environment | URL | Trigger |
|-------------|-----|---------|
| Staging | `https://staging-test-io.test.mattermost.com` | Manual (`workflow_dispatch`; optional `pr_number`) |
| Production | `https://test-io.test.mattermost.com` | Manual (`workflow_dispatch`, input: beta tag) |

## Deploy to Staging

### When to deploy

- **From `main`:** after a PR is merged and you want a promotable beta on staging.
- **From a PR:** to try an unmerged branch on staging without a GitHub prerelease (not promotable to production).

### How to deploy

1. Go to **Actions** → **Deploy Staging**
2. Click **Run workflow**
3. Inputs:
   - Leave **pr_number** empty → deploy current `main` as `{version}-{sha}.beta` and publish a GitHub **prerelease**
   - Set **pr_number** (e.g. `83`) and set **confirm_pr_deploy** to the same number → deploy that open same-repo PR's head as `{version}-{sha}.pr-83` and **do not** create a GitHub release/prerelease
   - Fork PRs are rejected (staging secrets must not build untrusted heads)

### What happens

```text
1. check-concurrent    → Rejects if another staging deploy is running
2. resolve             → main → .beta + prerelease; PR → .pr-<n>, no release
3. ci                  → Runs checks on the resolved commit
4. build-and-tag       → Builds/pushes Docker image with the resolved tag
                        → Creates GitHub prerelease only for .beta (main)
5. deploy              → Restarts PostgreSQL container (fresh database)
                        → If a previous release exists:
                            → Deploys latest release version first
                            → Waits for stable
                            → Then deploys the new image (exercises migrations)
                        → If no previous release:
                            → Deploys the new image directly
                        → Waits for ECS service to stabilize
                        → Health check: curl $APP_URL/ready
```

### Version tag format

**Main (promotable):**

```text
{version}-{short_sha}.beta
Example: 0.1.0-abcdefg.beta
```

**PR (staging-only, not promotable):**

```text
{version}-{short_sha}.pr-{number}
Example: 0.1.0-abcdefg.pr-83
```

- Version is read from `apps/server/VERSION`
- Short SHA is the first 7 characters of the commit hash
- No `v` prefix
- Production deploy still requires a `.beta` GitHub prerelease, so `.pr-*` images cannot be promoted by mistake

### What is created

**Main:**

- Docker Hub image: `mattermostdevelopment/mattermost-test-system-io:0.1.0-abcdefg.beta`
- GitHub prerelease + git tag: `0.1.0-abcdefg.beta`

**PR:**

- Docker Hub image: `mattermostdevelopment/mattermost-test-system-io:0.1.0-abcdefg.pr-83`
- No GitHub release/prerelease

## Promote to Production

### When to deploy

After validating the staging deployment (checking the staging URL, running tests against it, etc.).

### How to deploy

1. Go to **Actions** → **Deploy Production**
2. Click **Run workflow**
3. Enter the **beta tag** to promote (e.g., `0.1.0-abcdefg.beta`)
4. A designated reviewer must **approve** the deployment (GitHub Environment protection)

### What happens

```
1. check-concurrent    → Rejects if another production deploy is running
2. validate-and-retag  → Validates beta tag exists as GitHub prerelease
                        → Validates beta Docker image exists in Docker Hub
                        → Extracts release version (strips -{sha}.beta suffix,
                          appends this workflow run's ID)
                        → Retags image as release version + latest (NO rebuild)
                        → Creates GitHub release (not prerelease) with release tag
3. deploy              → Updates ECS service with release version image
                        → Waits for ECS service to stabilize
                        → If health check fails: ECS circuit breaker auto-rolls back
                        → Health check: curl $APP_URL/ready
```

### Version tag format

```text
{version}.{run_id}
Example: 0.13.0.30331189149
```

- `{version}` is the semver `major.minor.patch` from `apps/server/VERSION` at the time the beta was built (the `-{sha}.beta` suffix is stripped off the beta tag)
- `{run_id}` is the `deploy_production.yml` workflow run's own `github.run_id`
- The run ID makes each fresh production workflow run's Docker tag / GitHub release unique, even when re-promoting without bumping `VERSION` first (e.g. promoting a follow-up beta of the same version). This removes the requirement to bump `VERSION` before every production deploy — you still bump it for real semver-significant changes (see below), but a same-version re-promotion from a new run no longer collides with or overwrites the previous release's tag.
- `VERSION` still follows [semver](https://semver.org/): bump `patch` for fixes, `minor` for backwards-compatible features, `major` for breaking changes. The run ID is a uniqueness suffix on top of that, not a replacement for semver discipline.
- **Caveat:** `run_id` stays the same across "Re-run failed jobs." If a promotion fails partway, trigger a fresh **Deploy Production** run instead — reruns can collide on the same tag.

### Key: No rebuild

The production deployment does **not** rebuild the Docker image. It retags the exact same image that was tested in staging:

```
docker buildx imagetools create \
  --tag mattermostdevelopment/mattermost-test-system-io:0.13.0.30331189149 \
  --tag mattermostdevelopment/mattermost-test-system-io:latest \
  mattermostdevelopment/mattermost-test-system-io:0.13.0-abcdefg.beta
```

This guarantees 100% artifact parity between staging and production.

### What is created

- Docker Hub image: `mattermostdevelopment/mattermost-test-system-io:0.13.0.30331189149` + `:latest`
- GitHub release: `0.13.0.30331189149`
- Git tag: `release-0.13.0.30331189149`

## Deployment Flow Example

```bash
# 1. PR approved + merged to main → CI runs automatically

# 2. Deploy to staging
#    Actions → Deploy Staging → Run workflow
#    Creates: 0.1.0-abc1234.beta

# 3. Validate staging
curl https://staging-test-io.test.mattermost.com/ready
# Run integration tests against staging URL...

# 4. Promote to production
#    Actions → Deploy Production → Run workflow
#    Input: 0.1.0-abc1234.beta
#    Approve in GitHub Environment review
#    Creates: 0.1.0.<run_id> (release)
```

## Manual index builds

golang-migrate's pgx5 driver wraps every migration in a transaction, and `CREATE
INDEX CONCURRENTLY` cannot run inside one, so a migration can only build an index
the blocking way. On a large table that holds a SHARE lock for the whole build
and stalls uploads until it finishes, so indexes on the big report tables
(`suites`, `test_cases`) are created by hand instead.

Run them against production outside a deployment. They are safe while traffic is
live, and `IF NOT EXISTS` makes a re-run a no-op:

```sql
CREATE INDEX CONCURRENTLY IF NOT EXISTS <name> ON <table> (<column>);
```

A `CONCURRENTLY` build that fails leaves an invalid index behind. It is not used,
and must be dropped before retrying:

```sql
SELECT indexrelid::regclass AS index, indisvalid FROM pg_index
WHERE indexrelid = '<name>'::regclass;
-- indisvalid false -> DROP INDEX CONCURRENTLY <name>; then retry
```

**Migration 000039 (`kpi_rollups`) was edited in place on the unmerged KPI v2 branch** (new `kpi_group_signature_rollups.affected_test_projects` and `test_last_seen` columns): a database that already applied it needs `ALTER TABLE kpi_group_signature_rollups ADD COLUMN IF NOT EXISTS affected_test_projects text[] NOT NULL DEFAULT '{}'::text[], ADD COLUMN IF NOT EXISTS test_last_seen jsonb NOT NULL DEFAULT '{}'::jsonb;` and then `tsioctl kpi rebuild --window all` to refill them. The red rule also changed (failed tests with no retry now make a group red), so run `tsioctl kpi rebuild --window all` on every database with existing rollups, even if the columns already exist. Local/dev databases that applied the old 000037-000041 numbering (before `000037_users_entra`) must be reset with `make db-reset`.

**The KPI test detail page needs `test_cases_test_id_idx` before it is deployed.** The KPI migrations do not create it: build it by hand and check that it is valid, following [section 4 of the SEC-11506 runbook](../docs/kpi/sec-11506-backfill-rds-runbook.md#4-concurrent-indexes-manual-after-the-backfill). Without it the page scans every case of each affected report group in the window (up to 180 days), or the whole table.

## Recovering from a failed migration

Migrations that alter `test_cases` set `lock_timeout = '5s'`, so a long
transaction on that table makes the migration fail instead of queueing uploads
behind it. PostgreSQL rolls the failed migration back, but golang-migrate leaves
`schema_migrations` at the failed version with `dirty = true`. Until that is
cleared, `tsioctl db migrate` and every task that starts with
`TSIO_DB_AUTO_MIGRATE=true` fail with `Dirty database version N. Fix and force
version.` That includes tasks of the previous release, so an ECS rollback or
scale-out does not start either. Tasks that are already running keep serving.

1. Confirm the state: `tsioctl db status` prints e.g. `version=35 dirty=true`.
2. Find the session holding the lock. Wait for it to finish, or end it with
   `SELECT pg_terminate_backend(<pid>);` if it is safe to kill:

   ```sql
   SELECT l.pid, l.mode, a.state, now() - a.xact_start AS xact_age, a.query
   FROM pg_locks l JOIN pg_stat_activity a USING (pid)
   WHERE l.relation = 'test_cases'::regclass AND l.granted;
   ```

3. Check the schema, then set the version to the last migration that is fully
   applied. If the check does not match, stop and fix the schema by hand first.

   | Dirty version | Check | Expect | Set version to |
   |---|---|---|---|
   | 35 | `SELECT to_regclass('public.tests');` | NULL (rolled back) | 34 |
   | 36 | `SELECT conname, convalidated FROM pg_constraint WHERE conname IN ('test_cases_test_id_fkey', 'test_cases_signature_id_fkey');` | 2 rows, `convalidated = f` | 35 |

   ```sql
   UPDATE schema_migrations SET version = <version>, dirty = false;
   ```

   When 36 failed, never set 34: 35 is already applied, and replaying it fails
   with `relation "tests" already exists` and leaves 35 dirty.

4. Re-run `tsioctl db migrate` (or redeploy) and confirm `tsioctl db status`
   prints `version=36 dirty=false`.

## Rollback

### Production (automatic)

ECS deployment circuit breaker is enabled. If the new task fails health checks, ECS automatically rolls back to the previous task definition. No manual action needed.

### Production (manual)

Re-promote the previous beta tag:

1. Go to **Actions** → **Deploy Production**
2. Enter the **previous** beta tag (find it in GitHub Releases under prereleases)

This re-promotion gets its own `run_id` suffix, so it produces a new Docker tag / GitHub release distinct from the one being rolled back from — no manual version bump needed.

### Staging

Staging is automatically reset on every deployment (fresh PostgreSQL container). Simply trigger a new staging deployment.

## Concurrent Deployments

Concurrent deployments to the same environment are **rejected** (not queued). If another deployment is running:

```
::error::Another staging deployment is already in progress.
Please wait for it to complete.
```

Wait for the active deployment to finish, then retry.

## Troubleshooting

### Health check fails after deployment

1. Check ECS service events:
   ```bash
   aws ecs describe-services --cluster $CLUSTER --services $SERVICE \
     --query 'services[0].events[:5]'
   ```
2. Check application logs:
   ```bash
   aws logs tail /ecs/mattermost-test-system-io-shared --follow
   ```
3. Verify environment variables (`TSIO_DATABASE_URL`, `TSIO_S3_BUCKET`, `TSIO_S3_ACCESS_KEY`, `TSIO_S3_SECRET_KEY`, `TSIO_SESSION_SECRET`)
4. ECS circuit breaker will auto-rollback if the task can't start

### Beta tag not found during production promotion

Verify the beta exists:
```bash
gh release view 0.1.0-abcdefg.beta
docker buildx imagetools inspect mattermostdevelopment/mattermost-test-system-io:0.1.0-abcdefg.beta
```

### No previous release for staging migration

On the first-ever staging deployment, there's no prior release to migrate from. The workflow logs a warning and deploys the beta directly. This is expected. After the first production release, subsequent staging deployments will run the migration path.

## Initial Setup (one-time)

These steps must be completed before the first deployment.

### 1. Deploy CDK infrastructure

Follow the [infra README](../infra/README.md) to configure `infra/.env`, bootstrap CDK, and deploy all stacks. This creates the OIDC provider and deploy role in AWS.

### 2. Get the deploy role ARN

After deploying the `SharedStack`, retrieve the role ARN:

```bash
cd infra
aws cloudformation describe-stacks \
  --stack-name SharedStack \
  --query 'Stacks[0].Outputs[?ExportName==`mattermost-test-system-io-deploy-role-arn`].OutputValue' \
  --output text
```

### 3. Configure GitHub repository

Go to your repo → **Settings**:

**Secrets** (Settings → Secrets and variables → Actions → Secrets tab):

| Secret | Value |
|--------|-------|
| `DOCKERHUB_DEV_USERNAME` | Docker Hub username |
| `DOCKERHUB_DEV_TOKEN` | Docker Hub scoped access token (push-only to `mattermostdevelopment/mattermost-test-system-io`) |

**Variables** (Settings → Secrets and variables → Actions → Variables tab):

| Variable | Value |
|----------|-------|
| `AWS_DEPLOY_ROLE_ARN` | The role ARN from step 2 (e.g., `arn:aws:iam::<account>:role/...`) |

**Environments** (Settings → Environments):

| Environment | Configuration |
|-------------|---------------|
| `staging` | Deployment branches: select `main` only |
| `production` | Deployment branches: select `main` only + add required reviewers |

**Branch protection** (Settings → Branches → Add rule for `main`):

- Require pull request reviews before merging
- Require status checks to pass before merging
- Do not allow bypassing the above settings
- Restrict force pushes and deletions

**Actions permissions** (Settings → Actions → General):

- Allow select actions and reusable workflows
- Allow: `actions/*`, `aws-actions/*`, `docker/*`, `dtolnay/*`

### 4. Verify OIDC connection

Trigger the staging deploy workflow. The `Configure AWS credentials via OIDC` step should succeed. If it fails:

- **"Not authorized to perform sts:AssumeRoleWithWebIdentity"** — check that the trust policy matches your exact repo name and the GitHub Environment names (`staging`, `production`). Deploy jobs use `environment:` which changes the OIDC `sub` claim from `ref:refs/heads/main` to `environment:{name}`
- **"No OpenIDConnect provider found"** — the `SharedStack` wasn't deployed or was deployed in a different region
- **"Audience not allowed"** — verify the OIDC provider has `sts.amazonaws.com` as an allowed audience

### 5. Microsoft Entra sign-in (optional)

Entra sign-in stays off until all of the values below are provided. GitHub Actions OIDC for CI uploads is unaffected. IT owns two app registrations: one for production, one for non-production (staging plus localhost). Access is assigned by IT the same way as for Mattermost's other Entra apps. TSIO uses a client certificate only, never a client secret.

#### 5.1 Request to IT

Ask IT to create the following (replace `<prod-host>` and `<staging-host>` with the real hostnames):

- **Production app registration**, single tenant, Web platform. Redirect URI: `https://<prod-host>/api/v1/auth/entra/callback`.
- **Non-production app registration**, single tenant, Web platform. Redirect URIs: `https://<staging-host>/api/v1/auth/entra/callback` and `http://localhost:8080/api/v1/auth/entra/callback`.
- **App roles** on both registrations, allowed member type "Users/Groups", values exactly (case-sensitive): `TSIO.Viewer` and `TSIO.Admin`.
- **Assignment required = Yes** on the matching enterprise application (Properties). Unassigned users must not be able to sign in.
- **Assign access**: assign users directly to a role. If the tenant licence includes group-based assignment (Entra ID P1/P2, unknown), assign groups to the roles instead. Without that licence only direct user assignment works.
- **Credential**: certificate only. Do not create a client secret. IT uploads only the public certificate (`tsio-entra.crt`, which we supply) under Certificates & secrets.
- Return the **Directory (tenant) ID** and **Application (client) ID** for each registration.

The tenant ID must be passed in lowercase GUID form.

#### 5.2 Generate the certificate

Generate one key pair per environment (1 to 2 years validity). The private key never leaves your machine except into Secrets Manager.

```bash
umask 077
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 365 \
  -keyout tsio-entra.key -out tsio-entra.crt -subj "/CN=tsio-<env>"
cat tsio-entra.crt tsio-entra.key > tsio-entra.pem
openssl x509 -in tsio-entra.crt -noout -enddate
```

Send only `tsio-entra.crt` to IT. The PEM bundle (certificate plus RSA key) is the value of `TSIO_ENTRA_CLIENT_CERT_PEM`. Store it in the secret that CDK references (it does not create or overwrite it):

```bash
aws secretsmanager create-secret \
  --name mattermost-test-system-io-<production|staging>-entra-client-cert \
  --secret-string file://tsio-entra.pem
shred -u tsio-entra.key tsio-entra.pem 2>/dev/null || rm -P tsio-entra.key tsio-entra.pem
```

Record the expiry date in the team calendar.

#### 5.3 Enable in CDK

Entra is enabled per environment in `infra/lib/config.ts`, the single source of truth. Nothing is read from CDK context, `cdk.context.json`, `-c` flags or GitHub Actions variables, so every normal deploy keeps the settings.

1. Open a PR that sets `entra: { tenantId, clientId }` on the `staging` and/or `production` block. Both are public identifiers (they appear in the browser's authorize URL), not secrets. `tenantId` must be a lowercase GUID. Both must be set together or the synth fails.
2. Merge and deploy through the normal workflow.

The redirect URL is derived as `https://<subdomain>.<domainName>/api/v1/auth/entra/callback` from the same config values and must match the app registration exactly. The deploy sets `TSIO_ENTRA_TENANT_ID`, `TSIO_ENTRA_CLIENT_ID`, `TSIO_ENTRA_REDIRECT_URL` and `TSIO_CORS_ALLOWED_ORIGINS` (the public origin) as task environment, and mounts `TSIO_ENTRA_CLIENT_CERT_PEM` from the Secrets Manager secret. Session lifetime defaults to `12h` and can be changed with `TSIO_SESSION_TTL`. With no `entra` values the stack synthesizes as before.

#### 5.4 Pre-flight checks

Before deploying with Entra enabled:

- The certificate secret exists in the target account and region: `aws secretsmanager describe-secret --secret-id <name>`.
- The certificate is not expired and the uploaded public cert matches: `openssl x509 -in tsio-entra.crt -noout -enddate -fingerprint -sha1`. Compare the thumbprint with the one shown in the app registration.
- The redirect URI in the registration matches `TSIO_ENTRA_REDIRECT_URL` exactly.
- App roles `TSIO.Viewer` and `TSIO.Admin` exist and assignment required is Yes.
- At least one test user is assigned. After deploy, sign in as an assigned user and as an unassigned user (must be refused).
- `cd infra && npm run typecheck && npm run lint && npm test` passes.

#### 5.5 Certificate rotation

The server logs a warning at startup when the certificate expires within 30 days. Once it is expired, Entra sign-in is disabled with an error log naming `TSIO_ENTRA_CLIENT_CERT_PEM` while reads and CI keep working, so rotate before expiry (at least 30 days ahead).

1. Generate a new pair with the first command block in 5.2 only (not `create-secret` or the cleanup after it) and send the new public certificate to IT. Entra accepts several certificates on one registration, so keep the old one.
2. Confirm IT has uploaded it and note the new thumbprint.
3. Write the new bundle: `aws secretsmanager put-secret-value --secret-id <name> --secret-string file://tsio-entra.pem`. Once that succeeds, delete the local key files with the `shred`/`rm -P` command in 5.2.
4. Restart tasks to pick it up: `aws ecs update-service --cluster <cluster> --service <service> --force-new-deployment`.
5. Wait for the rollout to finish: `aws ecs wait services-stable --cluster <cluster> --services <service>`. Tasks started before the update keep using the old certificate, so confirm the service shows a single deployment.
6. Verify a sign-in, then ask IT to remove the old certificate.

#### 5.6 Rollback

Open a PR that removes the `tenantId` and `clientId` values from `infra/lib/config.ts`, merge it and deploy through the normal workflow. The Entra variables and secret mapping disappear from the task definition and the server starts with Entra sign-in off. Existing rows and sessions are kept. The certificate secret is not deleted. To roll back only the image, use the normal [Rollback](#rollback) procedure.

#### 5.7 Break-glass: fast offboarding

Removing a user's assignment in Entra stops new sign-ins, but existing sessions live until expiry (12h by default). To cut access quickly (best effort, see step 2), do these in order:

1. Ask IT to remove the user's assignment (or block sign-in for the account) and wait for confirmation. This stops new sessions; revoking first would let the user sign in again before the assignment is gone.
2. Wait about 5 minutes so any sign-in already in progress finishes (the login flow cookie lives 10 minutes at most; waiting the full 10 is safest). This wait is best effort, not a guarantee: the cookie only limits when a callback can start, and a callback stalled on database work can still commit a session after the final revocation. The server has no commit-time guard for a user being offboarded, so a zero count in step 4 only shows the state at the time of the check.
3. Ask IT for the user's Entra object ID and find the user by it in the production database:

```sql
SELECT id, email, role FROM users WHERE entra_oid = '<object-id>';
```

Do not rely on `email`: it is empty when the ID token carries no email claim, and out of date if the address changed after the last sign-in. Then revoke the sessions:

```sql
BEGIN;
UPDATE sessions SET revoked_at = now() WHERE user_id = '<user-id>' AND revoked_at IS NULL;
DELETE FROM refresh_tokens WHERE session_id IN (SELECT id FROM sessions WHERE user_id = '<user-id>');
COMMIT;
```

4. Run the revoke transaction once more after 10 minutes and check that `SELECT count(*) FROM sessions WHERE user_id = '<user-id>' AND revoked_at IS NULL AND expires_at > now()` returns 0.

## Prerequisites

### GitHub Secrets

| Secret | Purpose |
|--------|---------|
| `DOCKERHUB_DEV_USERNAME` | Docker Hub login (scoped access token) |
| `DOCKERHUB_DEV_TOKEN` | Docker Hub push token (scoped to specific repo) |

### GitHub Variables

| Variable | Purpose |
|----------|---------|
| `AWS_DEPLOY_ROLE_ARN` | IAM role ARN for GitHub OIDC authentication |

### GitHub Environments

| Environment | Protection Rules |
|-------------|-----------------|
| `staging` | Branch restriction: `main` only |
| `production` | Branch restriction: `main` only + required reviewer approval |

### Required Repository Settings

- **Branch protection** on `main`: required PR reviews, required status checks, no force push
- **Actions permissions**: allow only verified creators + explicitly allowlisted actions
- **CODEOWNERS**: maintainer review required for `.github/workflows/`, `infra/`, `apps/server/Dockerfile`

## Security

- All workflow `uses:` are SHA-pinned with version comments
- CI uses `pull_request` event (not `pull_request_target`) — fork PRs cannot access secrets
- Deploy workflows use `workflow_dispatch` — only users with write access can trigger
- Explicit `permissions` on every workflow — minimum required scopes
- Sensitive computed values masked with `::add-mask::`
- AWS credentials via OIDC — no long-lived keys stored
- Docker Hub token is scoped (push-only to specific repository)
