#!/usr/bin/env python3
"""Idempotently provision the dedicated database using the installed PGO.

Run on the cluster administrator node. Credentials stay in Kubernetes Secrets.
Does not modify any tables in the existing robust database.
"""
import base64
import json
import subprocess
import time
from urllib.parse import urlencode, quote


def kubectl(*args, data=None):
    return subprocess.check_output(["kubectl", *args], input=data, stderr=subprocess.PIPE)


def main():
    ns, cluster, name = "primus-robust", "robust-db", "homepage-stats"
    obj = json.loads(kubectl("-n", ns, "get", "postgrescluster", cluster, "-o", "json"))
    users = obj["spec"].get("users", [])
    match = next((u for u in users if u["name"] == name), None)
    if match:
        assert match.get("databases") == [name], "Existing role has unexpected databases"
        assert match.get("options") == "NOSUPERUSER NOCREATEDB NOCREATEROLE", "Unexpected existing role options"
    else:
        assert users, "Expected pre-existing managed database users"
        patch = [
            {"op": "test", "path": "/metadata/resourceVersion", "value": obj["metadata"]["resourceVersion"]},
            {"op": "add", "path": "/spec/users/-", "value": {
                "name": name, "databases": [name], "options": "NOSUPERUSER NOCREATEDB NOCREATEROLE"}},
        ]
        kubectl("-n", ns, "patch", "postgrescluster", cluster, "--type=json", "-p", json.dumps(patch))
    secret = None
    for _ in range(60):
        try:
            secret = json.loads(kubectl("-n", ns, "get", "secret", cluster + "-pguser-" + name, "-o", "json"))["data"]
            if all(k in secret for k in ("password", "user", "dbname")):
                break
        except subprocess.CalledProcessError:
            pass
        time.sleep(2)
    assert secret, "PGO user Secret not ready"
    pods = json.loads(kubectl("-n", ns, "get", "pods", "-l", "postgres-operator.crunchydata.com/cluster=robust-db", "-o", "json"))["items"]
    candidates = [p for p in pods if any(c["name"] == "database" for c in p["spec"]["containers"])]
    primary = None
    for p in candidates:
        output = kubectl("-n", ns, "exec", p["metadata"]["name"], "-c", "database", "--", "psql", "-U", "postgres", "-Atc", "select pg_is_in_recovery()")
        if output.strip() == b"f":
            primary = p["metadata"]["name"]
            break
    assert primary, "PostgreSQL primary not found"
    # PGO grants database privileges; PG 15+ still needs an owned schema.
    sql = b'ALTER SCHEMA public OWNER TO "homepage-stats"; REVOKE ALL ON DATABASE "homepage-stats" FROM PUBLIC; GRANT CONNECT ON DATABASE "homepage-stats" TO "homepage-stats";'
    for attempt in range(30):
        try:
            kubectl("-n", ns, "exec", "-i", primary, "-c", "database", "--", "psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", name, data=sql)
            break
        except subprocess.CalledProcessError:
            if attempt == 29:
                raise RuntimeError("Dedicated database not ready") from None
            time.sleep(2)
    user = base64.b64decode(secret["user"]).decode()
    password = base64.b64decode(secret["password"]).decode()
    uri = "postgresql://" + quote(user, safe="") + ":" + quote(password, safe="") + "@robust-db-ha.primus-robust.svc:5432/" + name + "?" + urlencode({"sslmode": "require", "connect_timeout": "5"})
    target = {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "homepage-stats-db", "namespace": "primus-safe"}, "type": "Opaque", "stringData": {"uri": uri}}
    kubectl("apply", "-f", "-", data=json.dumps(target).encode())
    print("Dedicated database, restricted login role and application Secret ready; credentials not displayed.")


if __name__ == "__main__":
    main()
