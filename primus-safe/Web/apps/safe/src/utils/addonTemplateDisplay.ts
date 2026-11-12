// Keep Kubernetes resource IDs unchanged; format only their UI labels.
export function addonTemplateDisplayName(id: string): string {
  if (import.meta.env.VITE_PRIMUS_SAFE_PLATFORM === 'legacy') return id
  if (id === 'load-amdgpu-module') return 'load-accelerator-driver'
  return id.replace(/^amd-gpu-operator(?=\.|$)/, 'accelerator-operator')
}
