Homepage statistics service
Copyright (C) 2026 Hygon Information Technology Co., Ltd.
SPDX-License-Identifier: Apache-2.0

Purpose
An independently implemented, small statistics backend for the SaFE homepage.
It does not reconstruct the private Robust analyzer schema. It uses its own
PGO-managed PostgreSQL database and serves just the namespace hourly endpoint.
Other Lens, training and log APIs keep their existing routing.

Data definitions
- avg_utilization: sum of real hcu_utilizationrate samples divided by sample
  count and by 100, restricted to cluster and hcu_pod_namespace. Includes only
  assigned devices. API unit is a ratio from 0 to 1; zero is a real zero.
- allocation_rate: minute-sample mean of requested HCU / workspace allocatable
  HCU. Bound Pending/Running Pods count as reserved; unbound/terminated Pods do
  not. Kubernetes init-container and restartable-sidecar requests are included.
  Capacity comes from nodes labeled primus-safe.workspace.id.
- active_workload_count: distinct primus-safe.workload.id among bound active
  Pods requesting HCU, at the most recent sample in that hour. Unlabeled Pods
  fall back to Pod UID. This is not a period-wide distinct workload total.
- Unknown metrics and missing hours are JSON null, never fabricated zeros.
- Hours use UTC boundaries and RFC3339 timestamps. Charts render local time.
- Partial current hours are updated every minute. Hourly utilization is weighted
  by actual device samples; allocation uses available minute snapshots.
- Initial collection backfills up to 30 days of available, namespace-attributed
  utilization. Historical allocation and workload counts are NOT inferred from
  current state. They start when this service begins collecting.
- Full closed-hour utilization for the previous two hours is refreshed to allow
  ingestion delay. Minute samples retain seven days; hourly summaries one year.

Storage and permissions
provision.py adds the homepage-stats user/database to the existing robust-db PGO
resource without replacing existing users. The new user is NOSUPERUSER,
NOCREATEDB and NOCREATEROLE. The application's URI is copied to the
primus-safe/homepage-stats-db Secret; it is never written to source or logs.
schema.sql creates three owned tables only in the dedicated database.
DDL runs transactionally under a PostgreSQL advisory lock at startup.
The Kubernetes ServiceAccount can list nodes, Pods and workspaces; it cannot
list Secrets or mutate workloads. The container is non-root with a read-only
filesystem, no Linux capabilities, and a ClusterIP-only Service.

Every statistics request forwards only the caller's existing Authorization,
Cookie and UserType to GET /api/v1/workspaces/{namespace}. The workspace ID and
cluster in that authorized response must match the request and configured
cluster. No claimed UserId header is trusted. Upstream redirects are rejected.
Queries use SQL parameters; ranges are limited to 31 days and pages to 100 rows.
The endpoint returns 503 when the collector has not completed successfully in
three minutes, instead of presenting old data as live. /healthz checks the
process and /readyz checks collection freshness and the database.

Build and install
1. Back up the PGO resource, current Web deployment and Nginx template.
2. Run python3 provision.py on the cluster administration node.
3. Build with Go 1.25 and github.com/lib/pq v1.11.2:
     GOWORK=off go mod tidy
     GOWORK=off go test ./...
     GOWORK=off CGO_ENABLED=0 go build -trimpath -o homepage-stats .
   Set TEST_DATABASE_URL to the new dedicated database to run the actual
   PostgreSQL integration test. The test cleans up only its own test namespace.
4. docker build -t primus-safe-homepage-stats:20261118-v1 .
5. Import the image on eligible nodes, then kubectl apply -f deployment.yaml.
6. Wait for deployment/homepage-stats in primus-safe to become Ready.
7. Add the exact Nginx route /lens/v1/gpu-aggregation/namespaces/hourly-stats
   to http://homepage-stats.primus-safe.svc.cluster.local:8090, preserving URI and headers.
   The homepage-stats-web.patch in the deployment evidence includes this change.
8. Verify ordinary-user access, invalid/absent credentials, denied workspace,
   pagination and known live values before switching the production Web image.

Configuration
DATABASE_URL: required PostgreSQL URI; use a Secret, with sslmode=require.
CLUSTER_NAME: local data cluster, default k8s. One instance is scoped to one
  cluster. Requests for other clusters are rejected rather than mixed together.
VM_URL: VictoriaMetrics Prometheus API base, defaults to installed vmselect.
SAFE_API_URL: SaFE apiserver used for workspace authorization.
KUBE_URL, KUBE_CA_FILE, KUBE_TOKEN_FILE: verified Kubernetes API connection;
  defaults to the mounted ServiceAccount. Token is reread for rotation.
LISTEN_ADDR: defaults to :8090.

Operation and rollback
Use one replica (Recreate strategy). PostgreSQL primary keys make retries of a
minute/hour idempotent. Investigate collection logs when readiness is false.
If credentials are rotated, rerun provision.py to synchronize the application
Secret and restart this deployment. PGO cluster backups include the new database.
To roll back, restore the previous Web image first. Then scale homepage-stats
to zero. Keep its database and Secret for recovery; no database deletion is
required. Avoid removing the existing robust database, users or schemas.

References
Prometheus HTTP API:
https://prometheus.io/docs/prometheus/latest/querying/api/
Kubernetes object-state metrics:
https://kubernetes.io/docs/concepts/cluster-administration/kube-state-metrics/
PGO database and user management:
https://access.crunchydata.com/documentation/postgres-operator/latest/tutorials/basic-setup/user-management
