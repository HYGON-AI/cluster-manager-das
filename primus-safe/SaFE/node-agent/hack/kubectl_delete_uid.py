#!/usr/bin/env python3
"""Delete one allow-listed Kubernetes object with API preconditions.

`kubectl delete` intentionally does not expose DeleteOptions preconditions on
the supported target client.  This helper keeps kubectl's authentication and
exec-plugin behavior by using a short-lived loopback `kubectl proxy`, then
sends the standard DeleteOptions body directly to the API server.  Cleanup
callers also bind the sealed GVK, UID, and opaque resourceVersion; no arbitrary
API path can be supplied on the command line.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass


DNS_LABEL = re.compile(r"^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$")
UID = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$")


@dataclass(frozen=True)
class Resource:
    api_versions: tuple[str, ...]
    plural: str
    namespaced: bool
    kinds: tuple[str, ...]


RESOURCES: dict[str, Resource] = {}


def _register(
    aliases: tuple[str, ...],
    api_versions: tuple[str, ...],
    plural: str,
    namespaced: bool,
    kinds: tuple[str, ...],
) -> None:
    resource = Resource(api_versions, plural, namespaced, kinds)
    for alias in aliases:
        if alias in RESOURCES:
            raise RuntimeError(f"duplicate Kubernetes resource alias: {alias}")
        RESOURCES[alias] = resource


# This is intentionally the same narrow delete surface as the sealed
# Primus-SaFE cleanup classifier, plus the standalone migration Fault.  Add a
# resource here only together with an ownership-aware caller and focused test.
_register(("pod", "pods"), ("v1",), "pods", True, ("Pod",))
_register(("service", "services"), ("v1",), "services", True, ("Service",))
_register(("endpoint", "endpoints"), ("v1",), "endpoints", True, ("Endpoints",))
_register(("configmap", "configmaps"), ("v1",), "configmaps", True, ("ConfigMap",))
_register(("secret", "secrets"), ("v1",), "secrets", True, ("Secret",))
_register(
    ("serviceaccount", "serviceaccounts"),
    ("v1",),
    "serviceaccounts",
    True,
    ("ServiceAccount",),
)
_register(
    ("resourcequota", "resourcequotas"),
    ("v1",),
    "resourcequotas",
    True,
    ("ResourceQuota",),
)
_register(("limitrange", "limitranges"), ("v1",), "limitranges", True, ("LimitRange",))

_register(
    ("deployment", "deployments", "deployment.apps", "deployments.apps"),
    ("apps/v1",),
    "deployments",
    True,
    ("Deployment",),
)
_register(
    ("statefulset", "statefulsets", "statefulset.apps", "statefulsets.apps"),
    ("apps/v1",),
    "statefulsets",
    True,
    ("StatefulSet",),
)
_register(
    ("daemonset", "daemonsets", "daemonset.apps", "daemonsets.apps"),
    ("apps/v1",),
    "daemonsets",
    True,
    ("DaemonSet",),
)
_register(
    ("replicaset", "replicasets", "replicaset.apps", "replicasets.apps"),
    ("apps/v1",),
    "replicasets",
    True,
    ("ReplicaSet",),
)
_register(
    ("controllerrevision.apps", "controllerrevisions.apps"),
    ("apps/v1",),
    "controllerrevisions",
    True,
    ("ControllerRevision",),
)
_register(("job.batch", "jobs.batch"), ("batch/v1",), "jobs", True, ("Job",))
_register(("cronjob.batch", "cronjobs.batch"), ("batch/v1",), "cronjobs", True, ("CronJob",))
_register(
    ("endpointslice.discovery.k8s.io", "endpointslices.discovery.k8s.io"),
    ("discovery.k8s.io/v1",),
    "endpointslices",
    True,
    ("EndpointSlice",),
)
_register(
    ("poddisruptionbudget.policy", "poddisruptionbudgets.policy"),
    ("policy/v1",),
    "poddisruptionbudgets",
    True,
    ("PodDisruptionBudget",),
)
_register(
    ("horizontalpodautoscaler.autoscaling", "horizontalpodautoscalers.autoscaling"),
    ("autoscaling/v1", "autoscaling/v2"),
    "horizontalpodautoscalers",
    True,
    ("HorizontalPodAutoscaler",),
)
_register(
    ("networkpolicy.networking.k8s.io", "networkpolicies.networking.k8s.io"),
    ("networking.k8s.io/v1",),
    "networkpolicies",
    True,
    ("NetworkPolicy",),
)
_register(
    ("ingress.networking.k8s.io", "ingresses.networking.k8s.io"),
    ("networking.k8s.io/v1",),
    "ingresses",
    True,
    ("Ingress",),
)

_register(
    ("role.rbac.authorization.k8s.io", "roles.rbac.authorization.k8s.io"),
    ("rbac.authorization.k8s.io/v1",),
    "roles",
    True,
    ("Role",),
)
_register(
    ("rolebinding.rbac.authorization.k8s.io", "rolebindings.rbac.authorization.k8s.io"),
    ("rbac.authorization.k8s.io/v1",),
    "rolebindings",
    True,
    ("RoleBinding",),
)
_register(
    ("clusterrole", "clusterrole.rbac.authorization.k8s.io", "clusterroles.rbac.authorization.k8s.io"),
    ("rbac.authorization.k8s.io/v1",),
    "clusterroles",
    False,
    ("ClusterRole",),
)
_register(
    (
        "clusterrolebinding",
        "clusterrolebinding.rbac.authorization.k8s.io",
        "clusterrolebindings.rbac.authorization.k8s.io",
    ),
    ("rbac.authorization.k8s.io/v1",),
    "clusterrolebindings",
    False,
    ("ClusterRoleBinding",),
)

_register(
    (
        "mutatingwebhookconfiguration.admissionregistration.k8s.io",
        "mutatingwebhookconfigurations.admissionregistration.k8s.io",
    ),
    ("admissionregistration.k8s.io/v1",),
    "mutatingwebhookconfigurations",
    False,
    ("MutatingWebhookConfiguration",),
)
_register(
    (
        "validatingwebhookconfiguration.admissionregistration.k8s.io",
        "validatingwebhookconfigurations.admissionregistration.k8s.io",
    ),
    ("admissionregistration.k8s.io/v1",),
    "validatingwebhookconfigurations",
    False,
    ("ValidatingWebhookConfiguration",),
)
_register(
    (
        "validatingadmissionpolicy.admissionregistration.k8s.io",
        "validatingadmissionpolicies.admissionregistration.k8s.io",
    ),
    ("admissionregistration.k8s.io/v1",),
    "validatingadmissionpolicies",
    False,
    ("ValidatingAdmissionPolicy",),
)
_register(
    (
        "validatingadmissionpolicybinding.admissionregistration.k8s.io",
        "validatingadmissionpolicybindings.admissionregistration.k8s.io",
    ),
    ("admissionregistration.k8s.io/v1",),
    "validatingadmissionpolicybindings",
    False,
    ("ValidatingAdmissionPolicyBinding",),
)

for aliases, plural, kind in (
    (("gateway.gateway.networking.k8s.io", "gateways.gateway.networking.k8s.io"), "gateways", "Gateway"),
    (("httproute.gateway.networking.k8s.io", "httproutes.gateway.networking.k8s.io"), "httproutes", "HTTPRoute"),
    (("tcproute.gateway.networking.k8s.io", "tcproutes.gateway.networking.k8s.io"), "tcproutes", "TCPRoute"),
    (("grpcroute.gateway.networking.k8s.io", "grpcroutes.gateway.networking.k8s.io"), "grpcroutes", "GRPCRoute"),
):
    _register(
        aliases,
        ("gateway.networking.k8s.io/v1", "gateway.networking.k8s.io/v1beta1", "gateway.networking.k8s.io/v1alpha2"),
        plural,
        True,
        (kind,),
    )

_register(
    ("issuer.cert-manager.io", "issuers.cert-manager.io"),
    ("cert-manager.io/v1",),
    "issuers",
    True,
    ("Issuer",),
)
_register(
    ("clusterissuer.cert-manager.io", "clusterissuers.cert-manager.io"),
    ("cert-manager.io/v1",),
    "clusterissuers",
    False,
    ("ClusterIssuer",),
)
_register(
    ("certificate.cert-manager.io", "certificates.cert-manager.io"),
    ("cert-manager.io/v1",),
    "certificates",
    True,
    ("Certificate",),
)
_register(
    ("certificaterequest.cert-manager.io", "certificaterequests.cert-manager.io"),
    ("cert-manager.io/v1",),
    "certificaterequests",
    True,
    ("CertificateRequest",),
)
_register(
    ("order.acme.cert-manager.io", "orders.acme.cert-manager.io"),
    ("acme.cert-manager.io/v1",),
    "orders",
    True,
    ("Order",),
)
_register(
    ("challenge.acme.cert-manager.io", "challenges.acme.cert-manager.io"),
    ("acme.cert-manager.io/v1",),
    "challenges",
    True,
    ("Challenge",),
)

for aliases, plural, kind in (
    (("servicemonitor.monitoring.coreos.com", "servicemonitors.monitoring.coreos.com"), "servicemonitors", "ServiceMonitor"),
    (("podmonitor.monitoring.coreos.com", "podmonitors.monitoring.coreos.com"), "podmonitors", "PodMonitor"),
    (("prometheusrule.monitoring.coreos.com", "prometheusrules.monitoring.coreos.com"), "prometheusrules", "PrometheusRule"),
):
    _register(aliases, ("monitoring.coreos.com/v1",), plural, True, (kind,))

for aliases, plural, kind in (
    (("grafana.grafana.integreatly.org", "grafanas.grafana.integreatly.org"), "grafanas", "Grafana"),
    (("grafanadashboard.grafana.integreatly.org", "grafanadashboards.grafana.integreatly.org"), "grafanadashboards", "GrafanaDashboard"),
    (("grafanadatasource.grafana.integreatly.org", "grafanadatasources.grafana.integreatly.org"), "grafanadatasources", "GrafanaDatasource"),
    (("grafanafolder.grafana.integreatly.org", "grafanafolders.grafana.integreatly.org"), "grafanafolders", "GrafanaFolder"),
    (("grafanaalertrulegroup.grafana.integreatly.org", "grafanaalertrulegroups.grafana.integreatly.org"), "grafanaalertrulegroups", "GrafanaAlertRuleGroup"),
    (("grafanacontactpoint.grafana.integreatly.org", "grafanacontactpoints.grafana.integreatly.org"), "grafanacontactpoints", "GrafanaContactPoint"),
    (("grafanalibrarypanel.grafana.integreatly.org", "grafanalibrarypanels.grafana.integreatly.org"), "grafanalibrarypanels", "GrafanaLibraryPanel"),
    (("grafanamutetiming.grafana.integreatly.org", "grafanamutetimings.grafana.integreatly.org"), "grafanamutetimings", "GrafanaMuteTiming"),
    (("grafananotificationpolicy.grafana.integreatly.org", "grafananotificationpolicies.grafana.integreatly.org"), "grafananotificationpolicies", "GrafanaNotificationPolicy"),
    (("grafananotificationpolicyroute.grafana.integreatly.org", "grafananotificationpolicyroutes.grafana.integreatly.org"), "grafananotificationpolicyroutes", "GrafanaNotificationPolicyRoute"),
    (("grafananotificationtemplate.grafana.integreatly.org", "grafananotificationtemplates.grafana.integreatly.org"), "grafananotificationtemplates", "GrafanaNotificationTemplate"),
    (("grafanaserviceaccount.grafana.integreatly.org", "grafanaserviceaccounts.grafana.integreatly.org"), "grafanaserviceaccounts", "GrafanaServiceAccount"),
):
    _register(
        aliases,
        ("grafana.integreatly.org/v1beta1", "grafana.integreatly.org/v1alpha1"),
        plural,
        True,
        (kind,),
    )

# Both Fault APIs use the same ownership and UID preconditions.
sys.dont_write_bytecode = True
from fault_api import FAULT_RESOURCES

for version, resource in FAULT_RESOURCES.items():
    _register((resource,), (version,), "faults", False, ("Fault",))


def valid_opaque_precondition(value: str) -> bool:
    """Kubernetes resourceVersion is opaque; reject only unsafe framing."""
    return bool(value) and len(value) <= 512 and not any(ord(char) < 0x20 or ord(char) == 0x7F for char in value)


def resource_path(
    resource_name: str,
    namespace: str,
    name: str,
    api_version: str = "",
    kind: str = "",
) -> str:
    try:
        resource = RESOURCES[resource_name]
    except KeyError as exc:
        raise ValueError(f"resource is not allow-listed: {resource_name}") from exc
    selected_api_version = api_version or resource.api_versions[0]
    if selected_api_version not in resource.api_versions:
        raise ValueError(
            f"apiVersion {selected_api_version!r} is not allow-listed for {resource_name}"
        )
    if kind and kind not in resource.kinds:
        raise ValueError(f"kind {kind!r} is not allow-listed for {resource_name}")
    prefix = "/api/v1" if selected_api_version == "v1" else f"/apis/{selected_api_version}"
    quoted_name = urllib.parse.quote(name, safe="")
    if resource.namespaced:
        if not namespace:
            raise ValueError(f"namespace is required for {resource_name}")
        return (
            f"{prefix}/namespaces/{urllib.parse.quote(namespace, safe='')}"
            f"/{resource.plural}/{quoted_name}"
        )
    if namespace:
        raise ValueError(f"namespace is not valid for {resource_name}")
    return f"{prefix}/{resource.plural}/{quoted_name}"


def delete_options(
    uid: str,
    propagation_policy: str,
    resource_version: str = "",
    dry_run: bool = False,
) -> bytes:
    preconditions = {"uid": uid}
    if resource_version:
        preconditions["resourceVersion"] = resource_version
    options = {
        "apiVersion": "v1",
        "kind": "DeleteOptions",
        "preconditions": preconditions,
        "propagationPolicy": propagation_policy,
    }
    if dry_run:
        options["dryRun"] = ["All"]
    return json.dumps(
        options,
        separators=(",", ":"),
    ).encode("utf-8")


def _free_loopback_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def _start_proxy(timeout: float) -> tuple[subprocess.Popen[bytes], str]:
    deadline = time.monotonic() + timeout
    last_error = "kubectl proxy did not become ready"
    while time.monotonic() < deadline:
        port = _free_loopback_port()
        process = subprocess.Popen(
            [
                "kubectl",
                "proxy",
                "--address=127.0.0.1",
                f"--port={port}",
                r"--accept-hosts=^127\.0\.0\.1(:[0-9]+)?$",
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            env=os.environ.copy(),
        )
        base_url = f"http://127.0.0.1:{port}"
        for _ in range(50):
            if process.poll() is not None:
                stderr = process.stderr.read().decode("utf-8", "replace") if process.stderr else ""
                last_error = stderr.strip() or f"kubectl proxy exited {process.returncode}"
                break
            try:
                with urllib.request.urlopen(f"{base_url}/version", timeout=0.2):
                    return process, base_url
            except (OSError, urllib.error.URLError):
                time.sleep(0.1)
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=2)
    raise RuntimeError(last_error)


def _stop_proxy(process: subprocess.Popen[bytes]) -> None:
    if process.poll() is not None:
        return
    process.terminate()
    try:
        process.wait(timeout=3)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait(timeout=3)


def delete_with_uid(
    resource_name: str,
    namespace: str,
    name: str,
    uid: str,
    resource_version: str,
    propagation_policy: str,
    timeout: float,
    dry_run: bool = False,
    api_version: str = "",
    kind: str = "",
) -> str:
    path = resource_path(resource_name, namespace, name, api_version, kind)
    process, base_url = _start_proxy(timeout)
    try:
        request = urllib.request.Request(
            base_url + path,
            data=delete_options(uid, propagation_policy, resource_version, dry_run),
            headers={"Content-Type": "application/json", "Accept": "application/json"},
            method="DELETE",
        )
        try:
            with urllib.request.urlopen(request, timeout=timeout):
                return "validated" if dry_run else "deleted"
        except urllib.error.HTTPError as exc:
            if exc.code == 404:
                return "not-found"
            body = exc.read(4096).decode("utf-8", "replace").strip()
            raise RuntimeError(f"Kubernetes DELETE failed with HTTP {exc.code}: {body}") from exc
    finally:
        _stop_proxy(process)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--resource", choices=sorted(RESOURCES), required=True)
    parser.add_argument("--namespace", default="")
    parser.add_argument("--name", required=True)
    parser.add_argument("--uid", required=True)
    parser.add_argument("--resource-version", default="")
    parser.add_argument(
        "--api-version",
        default="",
        help="optional sealed apiVersion; must match the explicit resource allowlist",
    )
    parser.add_argument(
        "--kind",
        default="",
        help="optional sealed Kind; must match the explicit resource allowlist",
    )
    parser.add_argument(
        "--propagation-policy", choices=("Background", "Foreground", "Orphan"), default="Background"
    )
    parser.add_argument("--timeout-seconds", type=float, default=30.0)
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="send dryRun=All while still validating UID/resourceVersion preconditions",
    )
    args = parser.parse_args()

    resource = RESOURCES[args.resource]
    if not DNS_LABEL.fullmatch(args.name):
        parser.error("name is not a safe Kubernetes resource name")
    if resource.namespaced and not DNS_LABEL.fullmatch(args.namespace):
        parser.error("namespace is not a safe Kubernetes namespace")
    if not resource.namespaced and args.namespace:
        parser.error("cluster-scoped resources must not have a namespace")
    if not UID.fullmatch(args.uid):
        parser.error("uid is not a safe Kubernetes UID")
    if args.resource_version and not valid_opaque_precondition(args.resource_version):
        parser.error("resource-version must be a bounded non-control opaque string")
    if bool(args.api_version) != bool(args.kind):
        parser.error("api-version and kind must be supplied together")
    try:
        resource_path(args.resource, args.namespace, args.name, args.api_version, args.kind)
    except ValueError as exc:
        parser.error(str(exc))
    if args.timeout_seconds <= 0 or args.timeout_seconds > 300:
        parser.error("timeout must be in (0, 300] seconds")

    try:
        result = delete_with_uid(
            args.resource,
            args.namespace,
            args.name,
            args.uid,
            args.resource_version,
            args.propagation_policy,
            args.timeout_seconds,
            args.dry_run,
            args.api_version,
            args.kind,
        )
    except (OSError, RuntimeError, ValueError) as exc:
        print(f"uid-preconditioned delete failed: {exc}", file=sys.stderr)
        return 1
    print(result)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
