

{{/*
Use the neutral name for new installations. Keep the Helm-owned identifier
on upgrades so NodeTemplates and existing Addons can still resolve it.
*/}}
{{- define "primus-safe-cr.acceleratorDriverAddonName" -}}
{{- $oldName := "load-amdgpu-module" -}}
{{- $old := lookup "hygon.com/v1" "AddonTemplate" "" $oldName -}}
{{- $metadata := (get $old "metadata" | default dict) -}}
{{- $owner := (get $metadata "annotations" | default dict) -}}
{{- if and $old (eq (get $owner "meta.helm.sh/release-name") .Release.Name) (eq (get $owner "meta.helm.sh/release-namespace") .Release.Namespace) -}}
{{- $oldName -}}
{{- else -}}
load-accelerator-driver
{{- end -}}
{{- end -}}
