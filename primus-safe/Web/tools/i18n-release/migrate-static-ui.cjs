/* eslint-disable no-console */
// One-shot source migration helper. It rewrites only compile-time Vue template
// text/attributes. Dynamic bindings and user/backend values are never passed to t().
const fs = require('node:fs')
const path = require('node:path')
const crypto = require('node:crypto')

const webRoot = path.resolve(__dirname, '../..')
const safeRoot = path.join(webRoot, 'apps/safe')
const srcRoot = path.join(safeRoot, 'src')
// pnpm keeps transitive compiler packages in its virtual store instead of
// linking them at the workspace root.
const compilerRoot = path.resolve(webRoot, 'node_modules/.pnpm/node_modules')
const { parse: parseSfc } = require(require.resolve('@vue/compiler-sfc', { paths: [compilerRoot] }))
const { baseParse, NodeTypes } = require(require.resolve('@vue/compiler-dom', { paths: [compilerRoot] }))

const uiAttrs = new Set([
  'label', 'title', 'placeholder', 'content', 'text', 'empty-text', 'aria-label',
  'confirm-button-text', 'cancel-button-text', 'header', 'description',
])
const excludedTags = new Set(['code', 'pre', 'script', 'style', 'textarea'])
const professional = new Set([
  'Kubernetes', 'K8s', 'Pod', 'Namespace', 'Workload', 'PyTorchJob', 'RayJob',
  'TensorBoard', 'Label', 'Labels', 'Annotation', 'Annotations', 'Taint', 'Taints',
  'Toleration', 'Tolerations', 'Affinity', 'ConfigMap', 'Secret', 'Service',
  'Deployment', 'DaemonSet', 'StatefulSet', 'CRD', 'Helm', 'Chart', 'Entrypoint',
  'Checkpoint', 'API', 'URL', 'YAML', 'JSON', 'CPU', 'HCU', 'GPU', 'RDMA', 'NCCL',
  'SSH', 'HTTP', 'HTTPS', 'WebSocket', 'ID', 'UID', 'IP', 'PVC', 'PV', 'NFS',
  'ROCm', 'Docker', 'Git', 'GitHub', 'HuggingFace', 'OpenAI', 'MCP', 'LLM', 'SSO',
  'OAuth', 'Token', 'Cron', 'Ray', 'PyTorch', 'TorchFT', 'Dynamo', 'Infera', 'Monarch',
  'Primus', 'SaFE', 'PrimusBench', 'Grafana', 'GoAccess', 'Hygon', 'HSL',
])

const exact = {
  Workspace: '工作空间', Homepage: '首页', 'Quick Start': '快速开始',
  'User Guide': '使用手册', 'Operations Guide': '运维手册', Workloads: '任务',
  Artifacts: '资源', Bench: '基准测试', Datasync: '数据同步', Images: '镜像',
  Image: '镜像', Secrets: '密钥', 'API Keys': 'API 密钥', 'Model Lab': '模型实验室',
  'Model Square': '模型广场', 'Video Generation': '视频生成', 'Post Train': '后训练',
  Playground: '试验场', Dataset: '数据集', Evaluation: '评测', Optimization: '优化',
  'AI Agent': 'AI 智能体', Chatbot: '智能助手', 'QA Base': '问答库', Feedback: '反馈',
  'Agent Infra': '智能体基础设施', System: '系统', Catalog: '组件目录', Node: '节点',
  Nodes: '节点', NodeFlavors: '节点规格', Cluster: '集群', Clusters: '集群',
  Training: '训练', Authoring: '开发环境', Infer: '推理', Sandbox: '沙箱',
  Actions: '操作', Action: '操作', Create: '创建', Add: '添加', Edit: '编辑',
  Update: '更新', Delete: '删除', Remove: '移除', Detail: '详情', Details: '详情',
  Name: '名称', Status: '状态', Description: '描述', Memory: '内存', Available: '可用',
  Total: '总量', Running: '运行中', Ready: '就绪', Abnormal: '异常', Failed: '失败',
  Pending: '等待中', Succeeded: '已成功', Loading: '加载中', Refresh: '刷新',
  Search: '搜索', 'Search menu': '搜索菜单', 'No matches': '没有匹配项', Reset: '重置',
  Save: '保存', Submit: '提交', Confirm: '确认', Cancel: '取消', Close: '关闭',
  Back: '返回', Next: '下一步', Previous: '上一步', Login: '登录', 'Sign in': '登录',
  'Sign In': '登录', Logout: '退出登录', Settings: '设置', Email: '邮箱', Role: '角色',
  Creation: '创建时间', 'User ID': '用户 ID', Users: '用户', Roles: '角色',
  'User Management': '用户管理', Flavors: '节点规格', 'User Group': '用户组',
  Registries: '镜像仓库', Registry: '镜像仓库', Addons: '扩展组件', Deploy: '部署',
  'Audit Logs': '审计日志', Monitoring: '资源监控', Logs: '日志', Faults: '故障',
  Grafana: '资源监控', 'No Data': '暂无数据', 'No data': '暂无数据',
  'No records': '暂无记录', Warning: '警告', OK: '确定', Dismiss: '关闭', Error: '错误',
  Password: '密码', Required: '必填', Optional: '可选', Enabled: '启用', Disabled: '禁用',
  Select: '选择', Custom: '自定义', Upload: '上传', Download: '下载', View: '查看',
  Start: '启动', Stop: '停止', Retry: '重试', Copy: '复制', Clear: '清空', Yes: '是', No: '否',
  Default: '默认', Type: '类型', Time: '时间', Duration: '持续时间', Priority: '优先级',
  Resource: '资源', Resources: '资源', Replicas: '副本', Replica: '副本', Container: '容器',
  Containers: '容器', 'Advanced Options': '高级选项', 'Excluded Nodes': '排除节点',
  'Create PyTorch Job': '创建 PyTorch 任务', 'Create Training Job': '创建训练任务',
  'Choose replicas / nodes and allocate CPU, HCU and memory': '选择副本/节点并分配 CPU、HCU 和内存',
  'Select Workspace': '选择工作空间', 'Switch Account': '切换账号',
  'Access your account to continue': '登录账号后继续', 'Redirecting...': '正在跳转……',
  'Having trouble?': '遇到问题？', 'Use admin login': '使用管理员登录',
  'Your password': '请输入密码', 'Remember me': '记住我', 'more login options': '更多登录方式',
  'Continue with Hygon SSO': '使用 Hygon 单点登录', 'Create one': '创建账号',
}

const phrases = [
  ['Please select', '请选择'], ['Please enter', '请输入'], ['Please input', '请输入'],
  ['Are you sure you want to', '确定要'], ['Failed to', '未能'], ['Successfully', '成功'],
  ['Create new', '新建'], ['Create a new', '新建'], ['No available', '没有可用的'],
  ['No matching', '没有匹配的'], ['No results', '没有结果'], ['Learn more', '了解更多'],
  ['Click to', '点击'], ['Select all', '全选'], ['Deselect all', '取消全选'],
  ['Search by', '按条件搜索'], ['Filter by', '按条件筛选'], ['Last updated', '最后更新时间'],
  ['Created at', '创建时间'], ['Updated at', '更新时间'], ['Start time', '开始时间'],
  ['End time', '结束时间'], ['Resource allocation', '资源分配'], ['Basic information', '基本信息'],
  ['Basic Info', '基本信息'], ['Advanced settings', '高级设置'], ['Advanced Options', '高级选项'],
  ['View details', '查看详情'], ['Back to', '返回'], ['Go back', '返回'],
]

const words = {
  all: '全部', new: '新建', create: '创建', add: '添加', edit: '编辑', update: '更新',
  delete: '删除', remove: '移除', save: '保存', submit: '提交', confirm: '确认', cancel: '取消',
  close: '关闭', open: '打开', view: '查看', details: '详情', detail: '详情', search: '搜索',
  filter: '筛选', reset: '重置', refresh: '刷新', retry: '重试', start: '启动', stop: '停止',
  enable: '启用', enabled: '已启用', disable: '禁用', disabled: '已禁用', select: '选择',
  selected: '已选择', custom: '自定义', upload: '上传', download: '下载', copy: '复制',
  name: '名称', description: '描述', status: '状态', type: '类型', mode: '模式', version: '版本',
  time: '时间', date: '日期', duration: '持续时间', priority: '优先级', resource: '资源', resources: '资源',
  node: '节点', nodes: '节点', cluster: '集群', clusters: '集群', workspace: '工作空间',
  image: '镜像', images: '镜像', registry: '镜像仓库', registries: '镜像仓库',
  user: '用户', users: '用户', role: '角色', roles: '角色', group: '组', groups: '组',
  task: '任务', tasks: '任务', job: '任务', jobs: '任务', training: '训练', inference: '推理',
  service: 'Service', services: 'Service', model: '模型', models: '模型', dataset: '数据集',
  datasets: '数据集', evaluation: '评测', result: '结果', results: '结果', log: '日志', logs: '日志',
  setting: '设置', settings: '设置', configuration: '配置', config: '配置', information: '信息', info: '信息',
  basic: '基本', advanced: '高级', general: '常规', available: '可用', unavailable: '不可用',
  required: '必填', optional: '可选', default: '默认', current: '当前', total: '总计', used: '已使用',
  usage: '使用量', count: '数量', size: '大小', path: '路径', directory: '目录', file: '文件', files: '文件',
  key: '键', value: '值', command: '命令', port: '端口', address: '地址', host: '主机', network: '网络',
  label: 'Label', labels: 'Labels', annotation: 'Annotation', annotations: 'Annotations',
  action: '操作', actions: '操作', operation: '操作', operations: '操作', message: '消息',
  reason: '原因', owner: '所有者', phase: '阶段', summary: '摘要', overview: '概览',
  previous: '上一步', next: '下一步', back: '返回', finish: '完成', clear: '清空',
  success: '成功', successful: '成功', failed: '失败', failure: '失败', error: '错误', warning: '警告',
  ready: '就绪', pending: '等待中', running: '运行中', stopped: '已停止', active: '活跃', inactive: '未激活',
  loading: '加载中', unknown: '未知', none: '无', yes: '是', no: '否', true: '是', false: '否',
  public: '公开', private: '私有', system: '系统', management: '管理', manage: '管理',
  template: '模板', templates: '模板', addon: '扩展组件', addons: '扩展组件', secret: 'Secret', secrets: 'Secrets',
  homepage: '首页', dashboard: '概览', monitor: '监控', monitoring: '资源监控', fault: '故障', faults: '故障',
  allocation: '分配', allocated: '已分配', memory: '内存', replica: '副本', replicas: '副本',
  container: '容器', containers: '容器', excluded: '排除', include: '包含', exclude: '排除',
  choose: '选择', enter: '输入', input: '输入', output: '输出', display: '显示', show: '显示', hide: '隐藏',
  maximum: '最大', minimum: '最小', limit: '限制', request: '请求', requests: '请求',
  optional: '可选', required: '必填', supported: '支持', unsupported: '不支持',
}

function hash(text) { return crypto.createHash('sha1').update(text).digest('hex').slice(0, 8) }
function slug(text) {
  const parts = (text.match(/[A-Za-z0-9]+/g) || []).slice(0, 8).map((x) => x.toLowerCase())
  return (parts.join('_') || 'text').slice(0, 64)
}
function domainFor(rel) {
  const m = rel.replace(/\\/g, '/').match(/^pages\/([^/]+)/)
  if (m) return m[1].replace(/[^A-Za-z0-9]+/g, '_').toLowerCase()
  return 'common'
}
function filePart(rel) {
  return rel.replace(/\\/g, '/').replace(/\.(vue|ts)$/, '').replace(/[^A-Za-z0-9]+/g, '_').toLowerCase()
}
function translate(source) {
  if (exact[source]) return exact[source]
  if (professional.has(source)) return source
  let out = source
  for (const [en, zh] of phrases) out = out.replace(new RegExp(en.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi'), zh)
  out = out.replace(/\b[A-Za-z]+\b/g, (word) => professional.has(word) ? word : (words[word.toLowerCase()] || word))
  return out
    .replace(/\s+([,.;:!?])/g, '$1')
    .replace(/,\s*/g, '，').replace(/;\s*/g, '；')
    .replace(/\s*\/\s*/g, '/')
    .replace(/([\u3400-\u9fff])\s+([\u3400-\u9fff])/g, '$1$2')
    .replace(/([\u3400-\u9fff])\s+([，。；：！？])/g, '$1$2')
    .trim()
}

const entries = new Map()
function keyFor(rel, source) {
  const domain = domainFor(rel)
  const key = `${domain}.${filePart(rel)}.${slug(source)}_${hash(source)}`
  entries.set(key, { en: source, zh: translate(source), domain })
  return key
}
function walk(node, parents, replacements, rel) {
  if (node.type === NodeTypes.ELEMENT) {
    const nextParents = [...parents, node.tag]
    if (!parents.some((tag) => excludedTags.has(tag))) {
      for (const prop of node.props || []) {
        if (prop.type !== NodeTypes.ATTRIBUTE || !uiAttrs.has(prop.name) || !prop.value) continue
        const value = prop.value.content.trim()
        if (!/[A-Za-z]/.test(value) || /^(https?:|\/|#|var\(|[A-Z0-9_.-]+$)/.test(value)) continue
        const key = keyFor(rel, value)
        replacements.push({ start: prop.loc.start.offset, end: prop.loc.end.offset, text: `:${prop.name}=\"$t('${key}')\"` })
      }
    }
    for (const child of node.children || []) walk(child, nextParents, replacements, rel)
    return
  }
  if (node.type === NodeTypes.TEXT && !parents.some((tag) => excludedTags.has(tag))) {
    const raw = node.content
    const source = raw.trim()
    if (!/[A-Za-z]/.test(source) || /^(https?:|\/|#|[A-Z0-9_.:/-]+)$/.test(source)) return
    const leading = raw.match(/^\s*/)[0]
    const trailing = raw.match(/\s*$/)[0]
    const key = keyFor(rel, source)
    replacements.push({ start: node.loc.start.offset, end: node.loc.end.offset, text: `${leading}{{ $t('${key}') }}${trailing}` })
  }
  for (const child of node.children || []) walk(child, parents, replacements, rel)
}

function vueFiles(dir, out = []) {
  for (const item of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, item.name)
    if (item.isDirectory()) vueFiles(full, out)
    else if (item.isFile() && item.name.endsWith('.vue')) out.push(full)
  }
  return out
}

for (const file of vueFiles(srcRoot)) {
  const source = fs.readFileSync(file, 'utf8')
  const parsed = parseSfc(source, { filename: file })
  const block = parsed.descriptor.template
  if (!block) continue
  const rel = path.relative(srcRoot, file)
  const ast = baseParse(block.content, { comments: true })
  const replacements = []
  walk(ast, [], replacements, rel)
  if (!replacements.length) continue
  let template = block.content
  for (const change of replacements.sort((a, b) => b.start - a.start)) {
    template = template.slice(0, change.start) + change.text + template.slice(change.end)
  }
  const next = source.slice(0, block.loc.start.offset) + template + source.slice(block.loc.end.offset)
  fs.writeFileSync(file, next)
}

const byDomain = new Map()
for (const [key, value] of [...entries].sort(([a], [b]) => a.localeCompare(b))) {
  if (!byDomain.has(value.domain)) byDomain.set(value.domain, [])
  byDomain.get(value.domain).push([key, value])
}
const messagesDir = path.join(srcRoot, 'i18n/messages')
fs.mkdirSync(messagesDir, { recursive: true })
const imports = []
const spreads = []
for (const [domain, values] of [...byDomain].sort(([a], [b]) => a.localeCompare(b))) {
  const varName = `${domain.replace(/_([a-z])/g, (_, c) => c.toUpperCase())}Messages`
  imports.push(`import { ${varName} } from './${domain}'`)
  spreads.push(`  ...${varName},`)
  const body = values.map(([key, value]) => `  ${JSON.stringify(key)}: { en: ${JSON.stringify(value.en)}, zh: ${JSON.stringify(value.zh)} },`).join('\n')
  fs.writeFileSync(path.join(messagesDir, `${domain}.ts`), `// Generated by Web/tools/i18n-release/migrate-static-ui.cjs\nexport const ${varName} = {\n${body}\n} as const\n`)
}
fs.writeFileSync(path.join(messagesDir, 'index.ts'), `${imports.join('\n')}\n\nexport const messages = {\n${spreads.join('\n')}\n} as const\n\nexport type MessageKey = keyof typeof messages\n`)
console.log(`Migrated ${entries.size} explicit static UI messages across ${byDomain.size} domains.`)
