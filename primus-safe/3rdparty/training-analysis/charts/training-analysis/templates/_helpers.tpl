{{- define "training-analysis.name" -}}
training-analysis
{{- end -}}

{{- define "training-analysis.fullname" -}}
{{- printf "%s" (include "training-analysis.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "training-analysis.labels" -}}
app.kubernetes.io/name: {{ include "training-analysis.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
{{- end -}}

