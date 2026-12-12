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
