-- Owned by homepage-stats, in its dedicated database. Never migrate Robust tables.
CREATE TABLE IF NOT EXISTS schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS allocation_samples (
  cluster_name text NOT NULL, namespace text NOT NULL, sample_time bigint NOT NULL,
  allocated double precision NOT NULL CHECK (allocated >= 0),
  capacity double precision NOT NULL CHECK (capacity >= 0),
  workloads integer NOT NULL CHECK (workloads >= 0),
  PRIMARY KEY (cluster_name, namespace, sample_time)
);
CREATE TABLE IF NOT EXISTS hourly_stats (
  cluster_name text NOT NULL, namespace text NOT NULL, hour bigint NOT NULL,
  avg_utilization double precision CHECK (avg_utilization BETWEEN 0 AND 1),
  utilization_samples bigint NOT NULL DEFAULT 0,
  allocation_rate double precision,
  allocated_gpu_count double precision, total_gpu_capacity double precision,
  active_workload_count integer, allocation_samples integer NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (cluster_name, namespace, hour)
);
INSERT INTO schema_migrations(version) VALUES (1) ON CONFLICT DO NOTHING;
