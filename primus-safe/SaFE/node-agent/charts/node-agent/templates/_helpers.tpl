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
{{- $reference -}}
{{- end -}}
