export const manualMessages = {
  'manual.user.title': { en: 'SaFE Web User Guide', zh: 'SaFE Web 使用手册' },
  'manual.operations.title': { en: 'Primus-SaFE Operations and Diagnostics Guide', zh: 'Primus-SaFE 运维诊断手册' },
  'manual.deploy.environment_placeholder': {
    en: '# Environment variables configuration\n# Leave empty to keep current configuration\n\nKEY1=value1\nKEY2=value2',
    zh: '# 环境变量配置\n# 留空则保留当前配置\n\nKEY1=value1\nKEY2=value2',
  },
  'manual.deploy.control_plane_placeholder': {
    en: '# Full Control Plane values.yaml',
    zh: '# 完整 Control Plane values.yaml',
  },
  'manual.deploy.data_plane_placeholder': {
    en: '# Full Data Plane values.yaml',
    zh: '# 完整 Data Plane values.yaml',
  },
} as const
