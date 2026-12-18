---
slug: /
sidebar_position: 1
title: Overview
---

# Primus-SaFE

This fork of **Primus-SaFE** (Stability and Fault Endurance) adapts the
[upstream Advanced Micro Devices project](https://github.com/HYGON-AI/cluster-manager-das/blob/feat/vendor-primus-safe/primus-safe/third_party/provenance.json) for large-scale model
training and inference on Hygon HCU clusters. It runs on top of Kubernetes and the ROCm
software stack, turning a fleet of HCU servers into a resilient, self-monitoring environment
so teams can focus on their models rather than the underlying infrastructure.

Training large models at scale is difficult less because of any single job than because of
everything around it: nodes fail, networks fluctuate, and one unhealthy HCU device can stall an
entire distributed run. Primus-SaFE is designed to protect your **goodput** — the share of
HCU time that goes into useful training — by validating hardware before a job runs, detecting
faults as they occur, and recovering automatically.

## Why Primus-SaFE

- **Goodput first.** Preflight health checks keep unhealthy nodes out of production, and
  automatic failover with checkpoint resume recovers a job after a node or HCU device fails —
  instead of losing hours of progress.
- **Intelligent scheduling.** Multi-priority queues with preemption, gang scheduling for
  distributed jobs, and topology-aware placement that respects network locality.
- **Full-stack observability.** Cluster- and job-level metrics, logs, and dashboards that
  make it straightforward to see what is happening and diagnose issues.
- **Multi-tenant by design.** Workspaces isolate quota, storage, and access, allowing many
  teams to share a cluster safely.
- **Operate it your way.** A web console, a REST API, and a natural-language agent interface
  all drive the same platform.

## What you get

| Capability | What it means for you |
|------------|------------------------|
| Training & inference workloads | Run PyTorchJob / Job distributed training, interactive dev boxes, and model serving |
| Automatic fault tolerance | Node-level health monitoring, fault detection, and failover/retry |
| Preflight validation | Benchmark and health-check nodes before they run production jobs |
| Multi-tenancy | Workspaces with quota, isolation, and role-based access |
| Agentic operations | Operate the cluster in natural language, or connect your own agent over MCP |

## Where to start

| You want to… | Go to |
|--------------|-------|
| Understand how the pieces fit | [Architecture](/architecture) |
| Install it and run a job | [Getting Started](/getting-started/prerequisites) |
| Learn the core resources | [Concepts](/concepts/workspace) |
| Run & manage workloads | [Tasks](/tasks/run-single-node-training) |
| Operate the cluster | [Administration](/administration/manage-access-and-quota) |

## Upstream Primus projects

Primus-SaFE originated as the stability and platform layer of Advanced Micro Devices's upstream Primus stack.
The links below retain their upstream Advanced Micro Devices ownership. Their presence does not mean the
corresponding project has been adapted or validated for Hygon HCU:

- **Primus-LM** — an end-to-end training framework
  (Megatron, TorchTitan, and more). Integrating it with this fork requires separate Hygon
  compatibility analysis and validation.
- **Primus-Turbo** — high-performance operators
  and modules (FlashAttention, GEMM, collectives) developed for the upstream Advanced Micro Devices software
  stack. Hygon HCU support must be adapted and validated separately before deployment.
- **Primus-SaFE** — this fork adapts the cluster sanity checks, topology-aware scheduling,
  fault tolerance, and stability platform for Hygon HCU environments.

:::note
This fork retains the upstream Apache 2.0 license and is under active development.
:::
