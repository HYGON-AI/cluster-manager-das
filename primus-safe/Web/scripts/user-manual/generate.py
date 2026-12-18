#!/usr/bin/env python3
"""Render both manuals from reviewed data. Python 3, standard library only.

Run: python3 Web/scripts/user-manual/generate.py
Generated files are checked in; frontend builds consume them without Python.
"""
import argparse
import html
import json
import hashlib
from pathlib import Path

CSS = r'''
:root{color-scheme:light;--ink:#172f35;--muted:#50646a;--line:#dce7e7;--accent:#087d79;--soft:#edf7f5;--paper:#fff;--bg:#f6f9f9}*{box-sizing:border-box}html{scroll-behavior:smooth;scroll-padding-top:24px}body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.75 system-ui,-apple-system,"Segoe UI",sans-serif}a{color:var(--accent);text-underline-offset:3px}a:hover{text-decoration:underline}a:focus-visible,button:focus-visible,input:focus-visible,select:focus-visible,summary:focus-visible{outline:3px solid #d78a22;outline-offset:3px}button,input,select{font:inherit}button,select,summary{cursor:pointer}button{border:1px solid var(--line);background:white;color:var(--ink);border-radius:8px;padding:7px 13px}button:hover{border-color:var(--accent)}[hidden]{display:none!important}.top{max-width:1360px;margin:auto;padding:24px 34px 20px;border-bottom:1px solid var(--line)}.brand{font-size:12px;letter-spacing:.12em;font-weight:750;color:var(--accent)}.topline{display:flex;justify-content:space-between;gap:20px;align-items:center}.topline nav{display:flex;gap:18px;flex-shrink:0;font-size:13px}h1{font-size:clamp(26px,3vw,37px);line-height:1.2;margin:10px 0 12px;letter-spacing:-.025em}.lead{margin:0;color:var(--muted);max-width:830px}.meta{font-size:12px;color:var(--muted);margin-top:12px}.layout{display:grid;grid-template-columns:210px minmax(0,1fr);gap:42px;max-width:1360px;padding:28px 34px 64px;margin:auto}.sidebar{position:sticky;top:20px;align-self:start;font-size:13px}.sidebar p{margin:0 0 10px;font-weight:700;color:var(--muted)}.sidebar a{display:block;padding:6px 10px;border-left:2px solid var(--line);color:var(--muted);text-decoration:none}.sidebar a:hover,.sidebar a[aria-current]{color:var(--accent);border-color:var(--accent);background:var(--soft)}main{min-width:0}section{margin:0 0 40px;scroll-margin-top:24px}h2{font-size:25px;line-height:1.35;margin:0 0 18px;letter-spacing:-.02em}h3{font-size:17px;margin:22px 0 9px}p{margin:10px 0 14px}li{margin:6px 0}ul,ol{padding-left:24px}.tiles{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px;margin:22px 0}.tiles a{display:block;background:var(--paper);border:1px solid var(--line);border-radius:12px;padding:16px;text-decoration:none}.tiles strong{display:block;font-size:15px}.tiles span{display:block;font-size:13px;color:var(--muted);margin-top:6px}.note,.budget{background:var(--soft);border-left:3px solid var(--accent);padding:13px 17px;border-radius:0 8px 8px 0}.budget{display:flex;gap:20px;align-items:center}.budget strong{white-space:nowrap;font-size:21px}table{width:100%;border-collapse:collapse;margin:17px 0;background:white;font-size:14px;table-layout:fixed}th,td{text-align:left;vertical-align:top;border:1px solid var(--line);padding:11px 13px;overflow-wrap:anywhere}th{background:var(--soft);font-weight:650}th:first-child{width:25%}pre{background:#163b40;color:#e4f8f4;padding:18px 90px 18px 18px;border-radius:10px;overflow:auto;position:relative;font:13px/1.65 ui-monospace,Consolas,monospace}code{overflow-wrap:anywhere;font-family:ui-monospace,Consolas,monospace;font-size:.9em}pre code{font-size:inherit;white-space:pre-wrap;word-break:break-word}.copy{position:absolute;right:10px;top:10px;font-size:12px;padding:4px 9px}.copy-status{font-size:13px;color:var(--accent);min-height:23px}.filters{background:white;border:1px solid var(--line);border-radius:12px;padding:18px;margin:18px 0}.filter-row{display:flex;gap:14px;align-items:end;flex-wrap:wrap}.filter-row label{display:flex;flex-direction:column;gap:5px;font-size:12px;font-weight:650}.filter-row label:first-child{flex:1;min-width:200px}input,select{border:1px solid #b9cecd;border-radius:7px;padding:9px 11px;min-width:0;background:white;color:var(--ink)}.categories{display:flex;gap:7px;flex-wrap:wrap;margin-top:15px}.categories button{font-size:12px;padding:4px 10px}.categories button[aria-pressed=true]{background:var(--accent);border-color:var(--accent);color:white}.results{margin:12px 0 0;font-size:13px;color:var(--muted)}.card{border:1px solid var(--line);background:white;border-radius:10px;margin:10px 0;overflow:hidden}.card summary{list-style:none;padding:15px 18px;display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px;align-items:center}.card summary::-webkit-details-marker{display:none}.card summary:after{content:'+';font-size:21px;color:var(--accent)}.card[open] summary:after{content:'−'}.card summary strong{font-size:16px}.card summary small{color:var(--muted);font-size:12px;display:block;margin-top:2px}.card-body{padding:0 18px 18px;border-top:1px solid var(--line)}.card-body h3{font-size:14px}.route{display:flex;gap:12px;align-items:center;flex-wrap:wrap;margin-top:13px}.route code{background:var(--soft);padding:2px 7px;border-radius:4px;font-size:12px}.badge{font-size:11px;color:var(--muted)}.empty{padding:30px;background:var(--soft);text-align:center;border-radius:10px}.skip{position:fixed;top:-100px;left:10px;z-index:10;background:white;padding:10px}.skip:focus{top:10px}.footer{border-top:1px solid var(--line);padding-top:18px;font-size:12px;color:var(--muted)}@media(max-width:950px){.layout{grid-template-columns:160px minmax(0,1fr);gap:22px}.tiles{grid-template-columns:1fr}.topline{align-items:start}.topline nav{flex-direction:column;gap:5px}}@media(max-width:680px){body{font-size:14px}.top{padding:20px}.layout{display:block;padding:20px}.sidebar{position:static;display:flex;flex-wrap:wrap;gap:4px;margin:0 0 28px}.sidebar p{width:100%;margin-bottom:4px}.sidebar a{padding:4px 8px}h2{font-size:22px}.budget{align-items:start;flex-direction:column;gap:3px}th,td{padding:8px;font-size:12px}th:first-child{width:27%}.filter-row label:first-child{min-width:100%;flex-basis:100%}.filter-row label{flex:1}.filter-row select{width:100%}.topline nav{font-size:12px}.topline{gap:8px}.brand{font-size:10px}.lead{font-size:13px}}@media(prefers-reduced-motion:reduce){html{scroll-behavior:auto}}@media print{.sidebar,.filters,.copy,.topline nav{display:none}.layout{display:block;padding:0}.card{break-inside:avoid}body{background:white}section{margin-bottom:25px}}
'''

JS = r'''
(() => {
  'use strict';
  const L = JSON.parse(document.getElementById('ui-text').textContent);
  const input = document.querySelector('input[data-search]');
  const role = document.querySelector('select[data-role]');
  const buttons = [...document.querySelectorAll('.categories button[data-category]')];
  const cards = [...document.querySelectorAll('details[data-card]')];
  let category = 'all';
  const results = document.querySelector('[data-results]');
  const empty = document.querySelector('[data-empty]');
  const norm = s => s.normalize('NFKC').toLocaleLowerCase().trim();
  function apply() {
    const terms = norm(input.value).split(/\s+/).filter(Boolean);
    let count = 0;
    for (const card of cards) {
      const matches = (category === 'all' || card.dataset.category === category) &&
        (role.value === 'all' || card.dataset.role === role.value) &&
        terms.every(term => norm(card.textContent + ' ' + card.dataset.keywords).includes(term));
      card.hidden = !matches;
      if (matches) count++;
    }
    results.textContent = L.count.replace('{n}', count).replace('{total}', cards.length);
    empty.hidden = count !== 0;
    buttons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset.category === category)));
  }
  input.addEventListener('input', apply);
  role.addEventListener('change', apply);
  buttons.forEach(b => b.addEventListener('click', () => { category = b.dataset.category; apply(); }));
  document.querySelector('[data-reset]').addEventListener('click', () => {
    input.value = ''; role.value = 'all'; category = 'all'; apply(); input.focus();
  });
  document.querySelector('[data-expand]').addEventListener('click', e => {
    const open = e.currentTarget.getAttribute('aria-expanded') !== 'true';
    cards.filter(c => !c.hidden).forEach(c => { c.open = open; });
    e.currentTarget.setAttribute('aria-expanded', String(open));
    e.currentTarget.textContent = open ? L.collapse : L.expand;
  });
  document.querySelector('[data-language]').addEventListener('click', e => {
    e.currentTarget.href = e.currentTarget.dataset.base + location.hash;
  });
  function selectCode(code) {
    const selection = window.getSelection(); const range = document.createRange();
    range.selectNodeContents(code); selection.removeAllRanges(); selection.addRange(range);
  }
  async function copy(code, status) {
    const text = code.textContent;
    try {
      if (!navigator.clipboard || !window.isSecureContext) throw new Error('fallback');
      await navigator.clipboard.writeText(text);
      status.textContent = L.copied; return;
    } catch (_) { /* HTTP and clipboard permission errors use the fallback below. */ }
    const textarea = document.createElement('textarea');
    textarea.value = text; textarea.setAttribute('readonly', '');
    textarea.style.cssText = 'position:fixed;left:-10000px;top:0';
    document.body.appendChild(textarea);
    let ok = false;
    try { textarea.select(); ok = document.execCommand('copy'); } catch (_) { ok = false; }
    textarea.remove();
    if (!ok) selectCode(code);
    status.textContent = ok ? L.copied : L.manualCopy;
  }
  document.querySelectorAll('pre').forEach((pre, index) => {
    const code = pre.querySelector('code'); const button = document.createElement('button');
    button.type = 'button'; button.className = 'copy'; button.textContent = L.copy;
    button.setAttribute('aria-label', L.copy + ' ' + (index + 1));
    const status = document.createElement('div'); status.className = 'copy-status';
    status.setAttribute('role', 'status'); status.setAttribute('aria-live', 'polite');
    pre.after(status); pre.appendChild(button);
    button.addEventListener('click', () => { void copy(code, status); });
  });
  function openAnchor() {
    const id = decodeURIComponent(location.hash.slice(1));
    const card = document.getElementById(id);
    if (card && card.matches('details[data-card]')) {
      input.value = ''; role.value = 'all'; category = 'all'; apply(); card.open = true;
      card.scrollIntoView({block:'start'});
    }
    document.querySelectorAll('.sidebar a').forEach(a => {
      if (a.hash === location.hash) a.setAttribute('aria-current','location');
      else a.removeAttribute('aria-current');
    });
  }
  window.addEventListener('hashchange', openAnchor);
  apply(); openAnchor();
})();
'''

LABELS = {
 'zh': dict(title='用户手册', intro='按任务学习，按页面查阅。覆盖训练创建、恢复判断、资源与组件，以及全部 47 个页面入口。', toc='本页目录', catalogue='全部页面参考', help='运维手册', lang='English', language='en', file='index.html', other='index.en.html', updated='更新', scope='功能以当前版本、权限和已部署组件为准', skip='跳到正文', search='搜索页面、路径或关键词', placeholder='例如：checkpoint、RayJob、镜像', role='主要使用角色', all='全部', roles={'user':'用户 / 获授权用户','workspace':'Workspace 管理员','admin':'系统管理员'}, reset='重置筛选', expand='展开结果', collapse='折叠结果', count='显示 {n} / {total} 个页面', empty='没有匹配页面。请调整关键词、分类或角色，或重置筛选。', open='打开平台页面', purpose='用途', when='适用场景', steps='操作步骤', fields='主要字段与内容', note='前提与注意', reference='下面是全部功能入口的速查。角色用于导航提示，实际授权还取决于 Workspace Scope；功能可能需要独立后端或组件。可组合搜索、分类和主要角色筛选。', copy='复制', copied='已复制。', manualCopy='自动复制不可用，已选中命令。请按 Ctrl+C（macOS：⌘C）复制。', footer='输入示例需要替换为自己的应用配置。请勿在名称、截图和共享日志中暴露密码、私钥或 API Key。'),
 'en': dict(title='User Guide', intro='Learn by task, look up by page. Covers training, recovery, resources and components, with all 47 page entries.', toc='On this page', catalogue='All page references', help='Operations Guide', lang='中文', language='zh', file='index.en.html', other='index.html', updated='Updated', scope='Availability depends on version, access and installed components', skip='Skip to content', search='Search pages, paths or keywords', placeholder='For example: checkpoint, RayJob, images', role='Primary audience', all='All', roles={'user':'User / authorized user','workspace':'Workspace administrator','admin':'System administrator'}, reset='Reset filters', expand='Expand results', collapse='Collapse results', count='Showing {n} of {total} pages', empty='No matching pages. Adjust keywords, category or audience, or reset the filters.', open='Open platform page', purpose='Purpose', when='When to use', steps='Steps', fields='Main fields and content', note='Prerequisites and notes', reference='Look up every feature entry below. Audience labels guide navigation; actual access also depends on Workspace scopes. Features may need separate backends or components. Combine keyword, category and audience filters.', copy='Copy', copied='Copied.', manualCopy='Automatic copying is unavailable. The command is selected; press Ctrl+C (macOS: ⌘C).', footer='Replace input examples with your application settings. Keep passwords, private keys and API keys out of names, screenshots and shared logs.')
}

def escape(s): return html.escape(str(s), quote=True)

def render(data, lang):
    l = LABELS[lang]; content = data['locales'][lang]
    sections, cards = content['sections'], content['cards']
    groups = list(dict.fromkeys(c['group'] for c in cards))
    revision = data['revision']
    other_url = l['other'] + '?v=' + revision
    group_ids = {group:'g'+str(i) for i,group in enumerate(groups)}
    nav = ''.join(f'<a href="#{s["id"]}">{escape(s["title"])}</a>' for s in sections)
    parts = [f'<section id="{s["id"]}"><h2>{escape(s["title"])}</h2>{s["html"]}</section>' for s in sections]
    options = ''.join(f'<option value="{key}">{escape(value)}</option>' for key,value in l['roles'].items())
    categories = f'<button type="button" data-category="all" aria-pressed="true">{l["all"]}</button>'
    categories += ''.join(f'<button type="button" data-category="{group_ids[g]}" aria-pressed="false">{escape(g)}</button>' for g in groups)
    catalogue = f'''<section id="reference"><h2>{l['catalogue']}</h2><p>{l['reference']}</p>
<div class="filters"><div class="filter-row"><label for="search">{l['search']}<input id="search" data-search type="search" placeholder="{escape(l['placeholder'])}" autocomplete="off"></label><label for="audience">{l['role']}<select id="audience" data-role><option value="all">{l['all']}</option>{options}</select></label><button type="button" data-reset>{l['reset']}</button><button type="button" data-expand aria-expanded="false">{l['expand']}</button></div>
<div class="categories" role="group" aria-label="{escape(l['catalogue'])}">{categories}</div><p class="results" data-results role="status" aria-live="polite"></p></div>
<p class="empty" data-empty hidden>{l['empty']}</p>'''
    for i,c in enumerate(cards):
        steps = ''.join(f'<li>{escape(step)}</li>' for step in c['steps'])
        # Cross-language names and routes remain searchable in either locale.
        counterpart = data['locales']['en' if lang=='zh' else 'zh']['cards'][i]
        keywords = counterpart['title']+' '+counterpart['group']
        catalogue += f'''<details class="card" id="page-{i+1:02}" data-card data-category="{group_ids[c['group']]}" data-role="{c['roleKey']}" data-keywords="{escape(keywords)}"><summary><span><strong>{escape(c['title'])}</strong><small>{escape(c['group'])} · {escape(l['roles'][c['roleKey']])}</small></span></summary><div class="card-body"><div class="route"><code>{escape(c['path'])}</code><a href="{escape(c['path'])}" target="_top">{l['open']}</a><a href="#page-{i+1:02}" aria-label="{escape(c['title'])} permalink">#</a></div><h3>{l['purpose']}</h3><p>{escape(c['facts'][0])}</p><h3>{l['when']}</h3><p>{escape(c['facts'][1])}</p><h3>{l['steps']}</h3><ol>{steps}</ol><h3>{l['fields']}</h3><p>{escape(c['fields'])}</p><p class="note"><strong>{l['note']}：</strong>{escape(c['note'])}</p></div></details>'''
    parts.append(catalogue+'</section>')
    ui = json.dumps({k:l[k] for k in ['count','expand','collapse','copy','copied','manualCopy']}, ensure_ascii=False).replace('<','\\u003c')
    return f'''<!doctype html>
<html lang="{'zh-CN' if lang=='zh' else 'en'}"><head><meta charset="utf-8"><meta name="primus-user-manual-version" content="{escape(revision)}"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="description" content="{escape(l['intro'])}"><title>Primus SaFE · {l['title']}</title><style>{CSS}</style></head>
<body><a class="skip" href="#main">{l['skip']}</a><header class="top"><div class="topline"><div><div class="brand">PRIMUS SaFE / DOCUMENTATION</div><h1>{l['title']}</h1></div><nav aria-label="{'手册导航' if lang=='zh' else 'Manual navigation'}"><a data-language data-base="{escape(other_url)}" href="{escape(other_url)}" lang="{l['language']}">{l['lang']}</a><a href="/help/operations" target="_top">{l['help']}</a></nav></div><p class="lead">{l['intro']}</p><div class="meta">{l['updated']} {data['version']} · {escape(revision)} · {l['scope']}</div></header>
<div class="layout"><aside class="sidebar"><p>{l['toc']}</p>{nav}<a href="#reference">{l['catalogue']}</a></aside><main id="main">{''.join(parts)}<footer class="footer">{l['footer']}</footer></main></div>
<script type="application/json" id="ui-text">{ui}</script><script>{JS}</script></body></html>
'''

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--manifest', type=Path)
    args = parser.parse_args()
    source = Path(__file__).resolve().parent
    output = args.output or source.parents[1] / 'apps/safe/public/manuals/user'
    data_bytes = (source/'guide-data.json').read_bytes()
    generator_bytes = Path(__file__).read_bytes()
    data = json.loads(data_bytes)
    digest = hashlib.sha256(b'primus-manual-v1\0' + data_bytes + b'\0' + generator_bytes).hexdigest()
    data['revision'] = data['release'] + '-' + digest[:12]
    assert len(data['locales']['zh']['cards']) == len(data['locales']['en']['cards']) == 47
    assert [c['path'] for c in data['locales']['zh']['cards']] == [c['path'] for c in data['locales']['en']['cards']]
    assert [s['id'] for s in data['locales']['zh']['sections']] == [s['id'] for s in data['locales']['en']['sections']]
    output.mkdir(parents=True, exist_ok=True)
    outputs = {}
    for lang, labels in LABELS.items():
        path = output / labels['file']
        path.write_text(render(data,lang),encoding='utf-8',newline='\n')
        path.chmod(0o644)
        outputs[labels['file']] = hashlib.sha256(path.read_bytes()).hexdigest()
        print(path)
    manifest = args.manifest or (output/'user-manual-version.json' if args.output else source.parents[1]/'apps/safe/src/pages/Manuals/user-manual-version.json')
    manifest.parent.mkdir(parents=True,exist_ok=True)
    manifest.write_text(json.dumps({'schemaVersion':1,'release':data['release'],'revision':data['revision'],
        'inputs':{'scripts/user-manual/guide-data.json':hashlib.sha256(data_bytes).hexdigest(),
                  'scripts/user-manual/generate.py':hashlib.sha256(generator_bytes).hexdigest()},
        'html':outputs},indent=2)+'\n',encoding='utf-8',newline='\n')
    manifest.chmod(0o644)
    print(manifest)

if __name__ == '__main__': main()
