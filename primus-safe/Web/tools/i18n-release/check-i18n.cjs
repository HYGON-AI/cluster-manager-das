/* eslint-disable no-console */
const fs = require('node:fs')
const path = require('node:path')
const moduleRoot = path.resolve(__dirname, '../../node_modules/.pnpm/node_modules')
const { parse: parseSfc } = require(require.resolve('@vue/compiler-sfc', { paths: [moduleRoot] }))
const { baseParse, NodeTypes } = require(require.resolve('@vue/compiler-dom', { paths: [moduleRoot] }))

const webRoot = path.resolve(__dirname, '../..')
const srcRoot = path.join(webRoot, 'apps/safe/src')
const messagesRoot = path.join(srcRoot, 'i18n/messages')
const reportRoot = path.resolve(__dirname, 'reports')
fs.mkdirSync(reportRoot, { recursive: true })

const attrs = new Set(['label','title','placeholder','content','text','empty-text','aria-label','confirm-button-text','cancel-button-text','header','description'])
const excluded = new Set(['code','pre','script','style','textarea'])
const templateResidue = []

function vueFiles(dir, out = []) {
  for (const item of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, item.name)
    if (item.isDirectory() && item.name !== 'i18n') vueFiles(full, out)
    else if (item.isFile() && item.name.endsWith('.vue')) out.push(full)
  }
  return out
}

function inspect(node, parents, file) {
  if (node.type === NodeTypes.ELEMENT) {
    const next = [...parents, node.tag]
    if (!parents.some((tag) => excluded.has(tag))) {
      for (const prop of node.props || []) {
        if (prop.type === NodeTypes.ATTRIBUTE && attrs.has(prop.name) && prop.value && /[A-Za-z\u3400-\u9fff]/.test(prop.value.content)) {
          templateResidue.push({ file, line: prop.loc.start.line, kind: `attribute:${prop.name}`, text: prop.value.content })
        }
      }
    }
    for (const child of node.children || []) inspect(child, next, file)
    return
  }
  if (node.type === NodeTypes.TEXT && !parents.some((tag) => excluded.has(tag))) {
    const value = node.content.trim()
    if (/[A-Za-z\u3400-\u9fff]/.test(value) && !/^[A-Z0-9_.:/-]+$/.test(value)) {
      templateResidue.push({ file, line: node.loc.start.line, kind: 'text', text: value })
    }
  }
  for (const child of node.children || []) inspect(child, parents, file)
}

for (const file of vueFiles(srcRoot)) {
  const descriptor = parseSfc(fs.readFileSync(file, 'utf8'), { filename: file }).descriptor
  if (!descriptor.template) continue
  inspect(baseParse(descriptor.template.content), [], path.relative(webRoot, file).replace(/\\/g, '/'))
}

const allowed = new Set(`Kubernetes K8s Pod Pods Namespace Workload Workloads PyTorchJob RayJob TensorBoard Label Labels Annotation Annotations Taint Taints Toleration Tolerations Affinity ConfigMap Secret Secrets Service Deployment DaemonSet StatefulSet CRD Helm Chart Entrypoint Checkpoint API URL YAML JSON JSONL CSV TXT Parquet CPU HCU GPU RDMA NCCL SSH HTTP HTTPS WebSocket ID UID IP IPv4 IPv6 CIDR PVC PV NFS ROCm Docker Git GitHub HuggingFace OpenAI MCP LLM SSO OAuth Token Cron Ray PyTorch TorchFT Dynamo Infera Monarch Primus SaFE PrimusBench Grafana GoAccess Hygon HSL IB SHCA PFS S3 FSDP LoRA TP PP CP EP vLLM SGLang PCIe TCP UDP REST gRPC Webhook Prometheus Kubespray CNI RBAC PAT PEM SQL HTML PNG JPG SVG WebP MiB GiB GB USD Master Worker Lighthouse Frontend Backend Prefill Decode NodePort NodeFlavor HostPath ReadOnlyMany ReadWriteMany ReadWriteOnce ReadWriteOncePod StorageClass Endpoint Endpoints Shell WebShell Okta NTID CICD A2A QA GEAK Megatron DeepSeek BW MD5 SHA Nginx Linux Windows PowerShell`.split(/\s+/))
const excludedTemplateResidue = templateResidue.filter((item) => {
  const value = item.text.trim()
  return /^(\/|#|https?:)/.test(value) || /^[A-Z0-9_.-]+$/.test(value)
})
const actionableTemplateResidue = templateResidue.filter((item) => !excludedTemplateResidue.includes(item))
const enChinese = []
const zhResidual = []
const entries = []

for (const file of fs.readdirSync(messagesRoot).filter((name) => name.endsWith('.ts') && name !== 'index.ts')) {
  const source = fs.readFileSync(path.join(messagesRoot, file), 'utf8')
  const re = /"([^"]+)": \{ en: ("(?:\\.|[^"\\])*")\s*, zh: ("(?:\\.|[^"\\])*") \}/g
  let match
  while ((match = re.exec(source))) {
    const key = match[1]
    const en = JSON.parse(match[2])
    const zh = JSON.parse(match[3])
    entries.push({ key, en, zh })
    if (/[\u3400-\u9fff]/.test(en) && !['中文 / English', '中'].includes(en)) enChinese.push({ key, en })
    const words = [...new Set(zh.match(/[A-Za-z][A-Za-z0-9_-]*/g) || [])]
      .filter((word) => !allowed.has(word) && !allowed.has(word.replace(/s$/, '')))
    if (words.length) zhResidual.push({ key, zh, words: words.join(',') })
  }
}

const summary = {
  generatedAt: new Date().toISOString(),
  catalogueEntries: entries.length,
  templateResidue: actionableTemplateResidue.length,
  excludedTechnicalOrExampleTemplateText: excludedTemplateResidue.length,
  englishModeChineseLeakage: enChinese.length,
  chineseModeReviewItems: zhResidual.length,
}
fs.writeFileSync(path.join(reportRoot, 'summary.json'), `${JSON.stringify(summary, null, 2)}\n`)
fs.writeFileSync(path.join(reportRoot, 'template-residue.tsv'), ['file\tline\tkind\ttext', ...actionableTemplateResidue.map((x) => `${x.file}\t${x.line}\t${x.kind}\t${x.text.replace(/\s+/g, ' ')}`)].join('\n'))
fs.writeFileSync(path.join(reportRoot, 'template-excluded.tsv'), ['file\tline\tkind\ttext', ...excludedTemplateResidue.map((x) => `${x.file}\t${x.line}\t${x.kind}\t${x.text.replace(/\s+/g, ' ')}`)].join('\n'))
fs.writeFileSync(path.join(reportRoot, 'english-chinese-leakage.tsv'), ['key\ten', ...enChinese.map((x) => `${x.key}\t${x.en.replace(/\s+/g, ' ')}`)].join('\n'))
fs.writeFileSync(path.join(reportRoot, 'chinese-english-review.tsv'), ['key\twords\tzh', ...zhResidual.map((x) => `${x.key}\t${x.words}\t${x.zh.replace(/\s+/g, ' ')}`)].join('\n'))
console.log(JSON.stringify(summary))
if (actionableTemplateResidue.length || enChinese.length) process.exitCode = 1
