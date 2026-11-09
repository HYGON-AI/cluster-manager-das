<!-- Copyright (C) 2026 Hygon Information Technology Co., Ltd. -->

# Safe Web deployment

This directory contains the Safe Web-only deployment used by the Hygon
adaptation. The application image is built from this checkout.

## Build

Build from the `Web` directory:

```bash
docker build \
  --progress=plain \
  -f Dockerfile.safe \
  -t primus-safe/safe-web:main-hygon-hcu-dev1 \
  .
```

The build runs both `vue-tsc` and the Vite production build.

## Store and distribute without a registry

The current test environment uses shared storage:

```bash
mkdir -p /public/home/zhaoyu/zy/images
docker save \
  -o /public/home/zhaoyu/zy/images/primus-safe-safe-web-main-hygon-hcu-dev1.tar \
  primus-safe/safe-web:main-hygon-hcu-dev1
```

Load that tar file into the container runtime on the node selected by
`safe-web.yaml`, then apply the manifest:

```bash
docker load \
  -i /public/home/zhaoyu/zy/images/primus-safe-safe-web-main-hygon-hcu-dev1.tar
kubectl apply -f deploy/safe-web/safe-web.yaml
kubectl -n safe-web rollout status deployment/safe-web --timeout=180s
```

The image tar verified on 2026-07-31 has SHA-256:

```text
f3a3439ac080c63ea3deb068c5cf8d6be78a9fdb74248370b77fc36cbb9c63bf
```

## Runtime configuration

`SAFE_API_UPSTREAM` must point to the Primus-SaFE API Server service, not to
the Kubernetes API Server.

The test manifest uses:

```text
http://primus-safe-apiserver.primus-safe.svc.cluster.local:8088
```

`SAFE_GRAFANA_UPSTREAM` is optional. The frontend and Nginx can start while
Grafana is unavailable.

## Verification

```bash
curl -fsS http://127.0.0.1:18080/healthz
curl -fsS http://127.0.0.1:18080/api/v1/envs
kubectl -n safe-web get pods -l app=safe-web -o wide
```

Expected results are HTTP 200 for both requests and one Ready Safe Web Pod.

## Test-environment access boundary

The login node currently listens on `192.168.0.98:18080` and forwards to the
Safe Web NodePort. External multi-user access additionally requires the
gateway/NAT rule:

```text
42.228.13.157:18080 -> 192.168.0.98:18080
```

That gateway mapping cannot be created from the Kubernetes cluster or the
unprivileged login account. Until the infrastructure administrator adds it,
users can access the page through an SSH local tunnel:

```bash
ssh -N -L 18080:127.0.0.1:18080 -p 40501 zhaoyu@42.228.13.157
```

Then open `http://127.0.0.1:18080/`.

## Rollback

The previously verified image remains available on node96:

```bash
kubectl -n safe-web set image \
  deployment/safe-web \
  safe-web=primus-safe/safe-web:v1.0.0-hygon-plan2-r3
kubectl -n safe-web rollout status deployment/safe-web --timeout=180s
```
