/* eslint-disable no-console */
const fs = require('node:fs')
const path = require('node:path')
const publicRoot = path.resolve(__dirname, '../../apps/safe/public/manuals')
const css = `body{margin:0;font:15px/1.6 Inter,Arial,sans-serif;color:#14232d;background:#f4f8fa}header{padding:24px 5vw;background:#073f42;color:#fff}main{max-width:1200px;margin:auto;padding:28px 5vw 70px}.note{padding:14px 18px;border-left:4px solid #079a90;background:#eaf7f5}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(300px,1fr));gap:16px;margin-top:22px}.card{padding:18px;border:1px solid #dce8e6;border-radius:12px;background:#fff}.card h2{font-size:18px;margin:5px 0}.meta{color:#08796f;font-weight:700}.path{font-family:Consolas,monospace}.card p{color:#60727d}pre{overflow:auto;padding:14px;border-radius:9px;background:#10252a;color:#d9fffa;white-space:pre-wrap;font:12px/1.5 Consolas,monospace}`
const routeNames = {
  '/':'Home','/userquickstart':'User Quick Start','/training':'PyTorch Training','/torchft':'TorchFT',
  '/rayjob':'RayJob','/monarch':'Monarch','/infer':'Inference Deployment','/infera':'Infera',
  '/authoring':'Authoring Environment','/sandbox-workload':'Sandbox Workload','/cicd':'CICD',
  '/preflight/ws':'Benchmark','/download':'Data Sync','/images':'Images','/secrets':'Secrets',
  '/manageapikeys':'API Keys','/model-square':'Model Square','/posttrain':'Post Train',
  '/playground-agent':'Playground','/dataset':'Datasets','/evaluation':'Evaluation',
  '/model-optimization':'Optimization','/qabase':'QA Base','/feedback-management':'Feedback',
  '/sandbox':'Sandbox','/litellm-gateway':'LLM Gateway','/a2a':'A2A Protocol','/quickstart':'System Quick Start',
  '/nodeflavor':'Node Flavors','/nodes':'Nodes','/clusters':'Clusters','/workspace':'Workspaces',
  '/usermanage':'Users','/user-group':'User Groups','/fault':'Faults','/preflight':'System Benchmark',
  '/registries':'Image Registries','/addons':'Addons','/deploy':'Deployment Management',
  '/auditlogs':'Audit Logs','/workload-manage':'Workload Management',
  '/addontemplate?type=helm':'Catalog · Helm','/addontemplate?type=default':'Catalog · Node',
  '/settings':'Personal Settings','/publickeys':'SSH Keys','/help/user':'SaFE Web User Guide',
  '/help/operations':'Operations and Diagnostics Guide',
}
function page(title, subtitle, content) {
  return `<!doctype html><html lang="en-US"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>${title}</title><style>${css}</style></head><body><header><b>HYGON-AI-DAS · Primus SaFE</b><h1>${title}</h1><p>${subtitle}</p></header><main>${content}</main></body></html>`
}
const userZh = fs.readFileSync(path.join(publicRoot, 'user/index.html'), 'utf8')
const routes = [...userZh.matchAll(/<code>([^<]*)<\/code><em>[^<]*<\/em><\/div><h3>[^<]*<\/h3>/g)].map((match) => match[1])
const userCards = routes.map((route, index) => {
  const title = routeNames[route] || route
  return `<article class="card"><div class="meta">${String(index + 1).padStart(2, '0')} · <span class="path">${route}</span></div><h2>${title}</h2><p>Use this page to view, create, or maintain ${title.toLowerCase()} resources and tasks. Available actions follow the current Workspace scopes and platform configuration.</p><p>Open the page, complete the visible required fields, submit the form, then check status and details from its list.</p></article>`
}).join('')
const userHtml = page('SaFE Web User Guide', 'English reference for all native SaFE pages. Technical names remain unchanged.', `<div class="note">Select a Workspace first. Prepare an image and any required Secret before creating a task. Use task details for status, logs, and resource monitoring.</div><div class="grid">${userCards}</div>`)
fs.writeFileSync(path.join(publicRoot, 'user/index.en.html'), userHtml)

const operationTitles = {
  '确认 kubectl 指向正确集群':'Verify that kubectl targets the correct cluster', '盘点 Helm Release':'Review Helm Releases',
  '查看控制面 Deployment':'Inspect control-plane Deployments', '查看 PostgreSQL StatefulSet':'Inspect the PostgreSQL StatefulSet',
  '检查 Safe Web Service 与 Endpoint':'Check the SaFE Web Service and Endpoint', '从节点验证 Web 页面':'Verify the Web page from a Node',
  '检查本地 SSH 隧道':'Check the local SSH tunnel', '检查 Web 到 API Server 代理':'Check the Web-to-API Server proxy',
  '检查 API Server 日志':'Inspect API Server logs', '检查 User、Role 与 Crypto Secret':'Check User, Role, and Crypto Secret resources',
  '检查 Webhook Pod、Service 与证书':'Check Webhook Pods, Service, and certificates', '服务端干跑 CR':'Run a server-side CR dry run',
  '检查 PGO 与 PostgresCluster':'Check PGO and PostgresCluster', '检查 PVC、PV 与 StorageClass':'Check PVC, PV, and StorageClass resources',
  '检查数据库连接与表':'Check database connectivity and tables', '检查 Resource Manager':'Check Resource Manager',
  '检查 Job Manager':'Check Job Manager', '检查 SaFE CRD 与初始化 CR':'Check SaFE CRDs and initialization CRs',
  '检查 Cluster、Node、Workspace 链':'Check the Cluster → Node → Workspace chain', '核对 HCU 与 RDMA 资源':'Verify HCU and RDMA resources',
  '检查 Training Operator 与 PyTorchJob CRD':'Check Training Operator and the PyTorchJob CRD',
  '检查 Workload 与底层 Pod':'Check the Workload and underlying Pods', '检查控制面镜像与拉取策略':'Check control-plane images and pull policies',
  '查看最近集群事件':'Review recent cluster events', '检查 Imported 集群纳管策略':'Check the Imported-cluster management policy',
}
const operationsZh = fs.readFileSync(path.join(publicRoot, 'operations/index.html'), 'utf8')
const operationCards = [...operationsZh.matchAll(/<article class="card"[\s\S]*?<span>\d+ · ([^<]+)<\/span>[\s\S]*?<h3>([^<]+)<\/h3>[\s\S]*?(?:<pre>([\s\S]*?)<\/pre>)?[\s\S]*?<\/article>/g)]
  .map((match, index) => `<article class="card"><div class="meta">${String(index + 1).padStart(2, '0')} · ${match[1]}</div><h2>${operationTitles[match[2]] || `Diagnostic check ${index + 1}`}</h2><p>Run these commands read-only first. Compare the observed resource status, Events, and logs before making changes.</p>${match[3] ? `<pre>${match[3]}</pre>` : ''}</article>`)
  .join('')
const operationsHtml = page('Primus-SaFE Operations and Diagnostics Guide', 'A read-first checklist covering the control plane, data plane, workload lifecycle, storage, networking, and access.', `<div class="note">Confirm the current Kubernetes context and exact resource target before any change. Do not print Secret values or plaintext passwords.</div><div class="grid">${operationCards}</div>`)
fs.writeFileSync(path.join(publicRoot, 'operations/index.en.html'), operationsHtml)
console.log(`Generated English manuals: ${routes.length} page entries and ${Object.keys(operationTitles).length} diagnostic topics.`)
