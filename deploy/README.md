# Deploying to Google Cloud Run

## How it works

- **Pull requests** run CI ([ci.yml](../.github/workflows/ci.yml)): gofmt, vet, the full test suite against Postgres and Redis, golangci-lint, govulncheck and a Docker build.
- **Push to `dev`** deploys **staging**. **Push to `master`** deploys **production**, once someone approves it in GitHub.
- Each deploy ([deploy.yml](../.github/workflows/deploy.yml)) goes through these steps:
  1. Runs CI again.
  2. Builds the image and pushes it to Artifact Registry, tagged with the commit.
  3. Starts a new Cloud Run revision that gets **no traffic**. It runs any pending migrations as it starts.
  4. Smoke-tests that revision on its own `candidate` URL.
  5. Moves 100% of traffic to it.
  6. Checks it again, and moves traffic back to the previous revision if it is unhealthy.
- No keys are stored anywhere:
  - GitHub signs in to Google Cloud with short-lived OIDC tokens (Workload Identity Federation).
  - Only jobs in the matching GitHub environment can use that environment's deployer account.
  - App secrets live in Secret Manager.
  - Non-secret config is in `deploy/<env>.env.yaml`, reviewed like code.
- A failed deploy leaves traffic where it was. Each run's summary shows the one-line command to roll back. You can also use the Cloud Run console: Revisions › Manage traffic.

### Rules for every change

- **Migrations must work with the code that is already live.** A new revision migrates the database while the old one still serves traffic, and a rollback keeps the new schema.
  - Add columns as nullable or with a default.
  - Rename or drop a column only in a later release, once no live code uses it.
- **Never rotate `reet-auth-encryption-key`.** It encrypts staff TOTP secrets, and a new key locks every staff member out until they enrol again. Rotating `reet-auth-secret-key` only signs everyone out.
- **Bump the Go version in two places:** the `golang` image in [docker/Dockerfile](../docker/Dockerfile) and `GO_VERSION` in [ci.yml](../.github/workflows/ci.yml).

## One-time setup

Repeat this once per environment. Use a separate Google Cloud project for staging and for production, so staging can never touch production data. Run it in Cloud Shell or anywhere `gcloud` is signed in as a project owner.

```bash
PROJECT=reet-prod                # your project ID (reet-staging for staging)
ENV=production                   # or staging: must match the GitHub environment name
REGION=asia-south1               # Mumbai
REPO=devansh193/go-backend       # GitHub owner/repo
gcloud config set project $PROJECT
PROJECT_NUMBER=$(gcloud projects describe $PROJECT --format='value(projectNumber)')
RUNTIME_SA=reet-api@$PROJECT.iam.gserviceaccount.com
DEPLOY_SA=github-deployer@$PROJECT.iam.gserviceaccount.com

gcloud services enable run.googleapis.com artifactregistry.googleapis.com secretmanager.googleapis.com \
  iamcredentials.googleapis.com sqladmin.googleapis.com redis.googleapis.com compute.googleapis.com \
  servicenetworking.googleapis.com containerscanning.googleapis.com
```

### 1. Private network for the database and Redis

Cloud SQL and Memorystore get private IPs on the `default` VPC. Cloud Run reaches them through Direct VPC egress, so neither is exposed to the internet.

```bash
gcloud compute addresses create google-managed-services-default --global \
  --purpose=VPC_PEERING --prefix-length=16 --network=default
gcloud services vpc-peerings connect --service=servicenetworking.googleapis.com \
  --ranges=google-managed-services-default --network=default
```

### 2. Postgres (Cloud SQL)

Production settings are below. For staging, use `--availability-type=ZONAL` and drop `--enable-point-in-time-recovery`.

```bash
gcloud sql instances create reet-db --database-version=POSTGRES_17 --edition=ENTERPRISE \
  --tier=db-custom-1-3840 --region=$REGION --network=default --no-assign-ip \
  --ssl-mode=ENCRYPTED_ONLY --availability-type=REGIONAL \
  --backup-start-time=20:30 --enable-point-in-time-recovery --deletion-protection
gcloud sql databases create reet --instance=reet-db

DB_PASSWORD=$(openssl rand -base64 32 | tr -d '/+=')
gcloud sql users create reet --instance=reet-db --password="$DB_PASSWORD"
printf '%s' "$DB_PASSWORD" | gcloud secrets create reet-db-password \
  --replication-policy=user-managed --locations=$REGION --data-file=-
unset DB_PASSWORD

gcloud sql instances describe reet-db --format='value(ipAddresses[0].ipAddress)'  # → REET_DATABASE__HOST
```

- `--backup-start-time` is in UTC: 20:30 UTC is 2 am IST.
- The migrations create the `pg_trgm` and `citext` extensions. The `reet` user can do that because Cloud SQL makes it a `cloudsqlsuperuser`.

### 3. Redis (Memorystore)

The job queue (emails, SMS) and the OTP and rate-limit counters live here. For staging, use `--tier=basic`.

```bash
gcloud redis instances create reet-redis --region=$REGION --network=default \
  --connect-mode=PRIVATE_SERVICE_ACCESS --tier=standard --size=1 --redis-version=redis_7_2
gcloud redis instances describe reet-redis --region=$REGION --format='value(host)'  # → REET_REDIS__ADDRESS (add :6379)
```

The app connects without Redis AUTH or TLS, so leave both off. Only the private network can reach the instance.

### 4. Secrets

The secrets are stored in Mumbai only (`--locations`).

```bash
secret() { gcloud secrets create "$1" --replication-policy=user-managed --locations=$REGION --data-file=-; }
openssl rand -base64 48 | tr -d '\n' | secret reet-auth-secret-key
openssl rand -hex 32 | tr -d '\n' | secret reet-auth-encryption-key
# Paste your own keys at the silent prompt, so they stay out of shell history:
read -rs KEY && printf '%s' "$KEY" | secret reet-resend-api-key && unset KEY
read -rs KEY && printf '%s' "$KEY" | secret reet-msg91-auth-key && unset KEY
```

When you set up image uploads:

1. Create `reet-storage-access-key-id` and `reet-storage-secret-access-key` the same way.
2. Give the runtime account access to both (step 6).
3. Uncomment their two lines in [deploy.yml](../.github/workflows/deploy.yml).
4. Fill in the `REET_STORAGE__*` values in the env files.

### 5. Image registry

```bash
gcloud artifacts repositories create reet --repository-format=docker --location=$REGION
```

The Container Scanning API, enabled above, scans every pushed image for vulnerable OS packages.

### 6. Service accounts

There are two accounts. The **runtime** account is what the app runs as, and it can read its own secrets and nothing else. The **deployer** account is what GitHub uses: it can push images and deploy revisions that run as the runtime account.

```bash
gcloud iam service-accounts create reet-api --display-name="Reet API (runtime)"
gcloud iam service-accounts create github-deployer --display-name="GitHub Actions deployer"

for s in reet-db-password reet-auth-secret-key reet-auth-encryption-key reet-resend-api-key reet-msg91-auth-key; do
  gcloud secrets add-iam-policy-binding $s --member=serviceAccount:$RUNTIME_SA --role=roles/secretmanager.secretAccessor
done

gcloud projects add-iam-policy-binding $PROJECT --member=serviceAccount:$DEPLOY_SA --role=roles/run.developer
gcloud projects add-iam-policy-binding $PROJECT --member=serviceAccount:$DEPLOY_SA --role=roles/compute.networkViewer  # attach the VPC
gcloud iam service-accounts add-iam-policy-binding $RUNTIME_SA --member=serviceAccount:$DEPLOY_SA --role=roles/iam.serviceAccountUser
gcloud artifacts repositories add-iam-policy-binding reet --location=$REGION \
  --member=serviceAccount:$DEPLOY_SA --role=roles/artifactregistry.writer
```

### 7. Let GitHub sign in (Workload Identity Federation)

The pool accepts tokens from this repository only. On top of that, the deployer account accepts only jobs running in this environment, which for production means after the approval.

```bash
gcloud iam workload-identity-pools create github --location=global --display-name="GitHub Actions"
gcloud iam workload-identity-pools providers create-oidc github --location=global --workload-identity-pool=github \
  --issuer-uri=https://token.actions.githubusercontent.com \
  --attribute-mapping=google.subject=assertion.sub,attribute.repository=assertion.repository \
  --attribute-condition="assertion.repository == '$REPO'"
gcloud iam service-accounts add-iam-policy-binding $DEPLOY_SA --role=roles/iam.workloadIdentityUser \
  --member="principal://iam.googleapis.com/projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/subject/repo:$REPO:environment:$ENV"
```

### 8. Create the service once

The workflow only ever adds no-traffic revisions to an existing service, so create it once with Google's sample container. Make it public: it is the storefront's API.

```bash
gcloud run deploy reet-api --image=us-docker.pkg.dev/cloudrun/container/hello \
  --region=$REGION --service-account=$RUNTIME_SA --allow-unauthenticated
```

If an organization policy blocks `allUsers`, an org admin needs to allow it for this project.

### 9. GitHub

1. **Settings › Environments** › create `staging` and `production`.
   - **staging**: under Deployment branches, choose Selected branches and add `dev`.
   - **production**: add yourself as a Required reviewer. Under Deployment branches, choose Selected branches and add `master`.
2. In each environment, add these **variables**. Nothing goes under Secrets.

   | Variable | Value |
   |---|---|
   | `GCP_PROJECT_ID` | `$PROJECT` |
   | `GCP_REGION` | `asia-south1` |
   | `GCP_WIF_PROVIDER` | `projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/providers/github` |
   | `GCP_DEPLOY_SA` | `$DEPLOY_SA` |
   | `GCP_RUNTIME_SA` | `$RUNTIME_SA` |
   | `GCP_VPC_NETWORK` | `default` |
   | `GCP_VPC_SUBNET` | `default` |

3. **Settings › Branches**: protect `dev` and `master`. Require a pull request, and require the CI checks `test`, `lint`, `vulncheck` and `image` to pass.
4. Fill in every `REPLACE_ME` in `deploy/staging.env.yaml` and `deploy/production.env.yaml`. Then push to `dev`.

## After the first deploy

The database has no public IP. To reach it, use Cloud SQL Studio in the console, or the Cloud SQL Auth Proxy on a VM inside the VPC. Then:

1. Create the first super admin as in the main README.
2. Load the pincode master with `cmd/seed-pincodes`.

## Costs

- **Always on:** one Cloud Run instance with CPU always allocated, Cloud SQL, and Memorystore.
- **Production** runs Cloud SQL with HA and Memorystore on the standard tier.
- **Staging** can use the smaller options noted in steps 2 and 3.

## Custom domain

**The storefront needs the API on its own site.** The refresh cookie is `SameSite=Strict`, so browsers send it only when the API shares the storefront's registrable domain: `api.reet.in` works for `reet.in`. On the `*.run.app` URL, logins still work, but the session expires after 15 minutes. Use the `run.app` URL only for testing.

Cloud Run's built-in domain mapping works only in some regions, so check whether `asia-south1` is on the current list. If it isn't, or for production anyway, put a global external Application Load Balancer with a serverless NEG in front of the service for a domain such as `api.reet.in`. That also gives you Cloud Armor if you need it later.
