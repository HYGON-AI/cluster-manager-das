{{- define "node-agent.mode" -}}
{{- $mode := required "node_agent.deployment_mode is required" .Values.node_agent.deployment_mode -}}
{{- if ne $mode "integrated" -}}
{{- fail "the integrated Helm chart only accepts node_agent.deployment_mode=integrated" -}}
{{- end -}}
{{- $mode -}}
{{- end -}}

{{- define "node-agent.image" -}}
{{- $reference := "" -}}
{{- if .Values.node_agent.image_reference -}}
{{- $reference = .Values.node_agent.image_reference -}}
{{- else -}}
{{- $registry := required "node_agent.image_registry or image_reference is required" .Values.node_agent.image_registry -}}
{{- $image := required "node_agent.image or image_reference is required" .Values.node_agent.image -}}
{{- $reference = printf "%s/primussafe/%s" (trimSuffix "/" $registry) $image -}}
{{- end -}}
{{- if not (or (regexMatch "^sha256:[0-9a-f]{64}$" $reference) (regexMatch "(@sha256:[0-9a-f]{64}|:sha256-[0-9a-f]{12,64})$" $reference)) -}}
{{- fail "node-agent image must be immutable: use proven local sha256:<config-id>, @sha256:<manifest>, or :sha256-<build-digest>" -}}
{{- end -}}
{{- $reference -}}
{{- end -}}
