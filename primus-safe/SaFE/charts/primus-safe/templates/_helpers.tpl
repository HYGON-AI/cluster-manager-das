

{{- define "primus-safe.installationNodeSelector" -}}
{{- with .Values.global.installation_selector -}}
{{- $parts := splitList "=" . -}}
{{- if or (ne (len $parts) 2) (empty (first $parts)) (empty (last $parts)) -}}
{{- fail "global.installation_selector must be a nonempty KEY=VALUE pair" -}}
{{- end -}}
nodeSelector:
  {{ first $parts | quote }}: {{ last $parts | quote }}
{{- end -}}
{{- end -}}

{{- define "primus-safe.installationNodeAffinity" -}}
{{- with .Values.global.installation_selector -}}
{{- $parts := splitList "=" . -}}
{{- if or (ne (len $parts) 2) (empty (first $parts)) (empty (last $parts)) -}}
{{- fail "global.installation_selector must be a nonempty KEY=VALUE pair" -}}
{{- end -}}
nodeAffinity:
  requiredDuringSchedulingIgnoredDuringExecution:
    nodeSelectorTerms:
      - matchExpressions:
          - key: {{ first $parts | quote }}
            operator: In
            values: [{{ last $parts | quote }}]
{{- end -}}
{{- end -}}
