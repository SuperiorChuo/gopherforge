package common

import (
	"net/http"

	"github.com/gin-gonic/gin"
	monitordocs "github.com/go-admin-kit/services/monitor/docs"
)

const apiDocsHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>GopherForge API Documentation</title>
  <style>
    :root { --bg:#0b1020; --panel:#12192f; --line:#233052; --text:#e8eefc; --muted:#93a4cc; --accent:#4f8cff; }
    * { box-sizing:border-box; }
    body { margin:0; font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif; background:var(--bg); color:var(--text); display:flex; min-height:100vh; }
    aside { width:260px; border-right:1px solid var(--line); background:var(--panel); padding:16px; position:sticky; top:0; height:100vh; overflow:auto; flex-shrink:0; }
    main { flex:1; padding:24px 32px; max-width:1100px; }
    h1 { font-size:18px; margin:0 0 6px; }
    .muted { color:var(--muted); font-size:12px; }
    input, textarea { width:100%; background:#0b1224; color:var(--text); border:1px solid var(--line); border-radius:6px; padding:8px 10px; font-size:13px; }
    .tag-btn { display:flex; justify-content:space-between; width:100%; background:transparent; border:0; color:var(--text); padding:7px 10px; border-radius:6px; cursor:pointer; text-align:left; font-size:13px; margin-top:4px; }
    .tag-btn:hover, .tag-btn.active { background:#1d294a; color:#fff; }
    .op { border:1px solid var(--line); background:var(--panel); border-radius:8px; margin-bottom:10px; overflow:hidden; }
    .op-head { display:flex; align-items:center; gap:10px; padding:10px 14px; cursor:pointer; }
    .badge { font-weight:700; font-size:11px; padding:3px 8px; border-radius:4px; text-transform:uppercase; min-width:58px; text-align:center; }
    .get { background:#123859; color:#69c0ff; } .post { background:#133d29; color:#73d13d; } .put,.patch { background:#453111; color:#ffc53d; } .delete { background:#4a171c; color:#ff7875; }
    .path { font-family:ui-monospace,SFMono-Regular,Menlo,monospace; font-size:13px; }
    .op-body { border-top:1px solid var(--line); padding:14px; display:none; }
    .op.open .op-body { display:block; }
    .btn { background:var(--accent); color:#fff; border:0; border-radius:6px; padding:6px 12px; cursor:pointer; font-size:12px; font-weight:600; }
    pre { background:#080d1a; border:1px solid var(--line); border-radius:6px; padding:10px; overflow:auto; font-size:12px; max-height:300px; }
    .row { display:flex; gap:8px; margin:8px 0; align-items:center; }
    a { color:#7cb3ff; }
  </style>
</head>
<body>
  <aside>
    <h1 id="title">GopherForge API</h1>
    <div class="muted" id="meta">Loading OpenAPI 3.1...</div>
    <div style="margin:12px 0 8px"><input id="search" placeholder="Filter path or method..." /></div>
    <div style="margin:0 0 12px"><input id="token" placeholder="Bearer JWT (optional)" /></div>
    <div class="muted" style="margin-bottom:6px"><a href="/api/v1/openapi.json" target="_blank">Download openapi.json</a></div>
    <div id="tags"></div>
  </aside>
  <main>
    <div id="list"></div>
  </main>
  <script>
    let spec = null, activeTag = 'all';
    const el = (id) => document.getElementById(id);
    const saved = localStorage.getItem('token') || localStorage.getItem('gf_docs_token') || '';
    el('token').value = saved;
    el('token').addEventListener('input', (e) => localStorage.setItem('gf_docs_token', e.target.value));
    el('search').addEventListener('input', render);

    fetch('/api/v1/openapi.json').then(r => r.json()).then(data => {
      spec = data;
      el('title').textContent = data.info?.title || 'GopherForge API';
      const ops = flattenOps(data);
      el('meta').textContent = 'OpenAPI ' + data.openapi + ' · ' + Object.keys(data.paths || {}).length + ' paths · ' + ops.length + ' operations';
      renderTags(ops);
      render();
    }).catch(err => { el('list').innerHTML = '<pre>Failed to load spec: ' + err + '</pre>'; });

    function flattenOps(data) {
      const out = [];
      for (const [p, methods] of Object.entries(data.paths || {})) {
        for (const [m, op] of Object.entries(methods || {})) {
          out.push({ path: p, method: m, op, tag: (op.tags && op.tags[0]) || 'default' });
        }
      }
      return out;
    }

    function renderTags(ops) {
      const counts = { all: ops.length };
      ops.forEach(o => counts[o.tag] = (counts[o.tag] || 0) + 1);
      const tags = ['all', ...Object.keys(counts).filter(t => t !== 'all').sort()];
      el('tags').innerHTML = tags.map(t =>
        '<button class="tag-btn' + (t === activeTag ? ' active' : '') + '" data-tag="' + t + '"><span>' + t + '</span><span class="muted">' + counts[t] + '</span></button>'
      ).join('');
      el('tags').querySelectorAll('button').forEach(btn => btn.onclick = () => {
        activeTag = btn.dataset.tag;
        renderTags(ops);
        render();
      });
    }

    function render() {
      if (!spec) return;
      const q = el('search').value.trim().toLowerCase();
      const ops = flattenOps(spec).filter(o =>
        (activeTag === 'all' || o.tag === activeTag) &&
        (!q || o.path.toLowerCase().includes(q) || o.method.includes(q) || o.tag.includes(q))
      );
      el('list').innerHTML = ops.map((o, i) => {
        const hasBody = ['post', 'put', 'patch'].includes(o.method);
        const pub = !o.op.security || o.op.security.length === 0;
        return '<div class="op" id="op-' + i + '">' +
          '<div class="op-head" onclick="document.getElementById(\'op-' + i + '\').classList.toggle(\'open\')">' +
            '<span class="badge ' + o.method + '">' + o.method + '</span>' +
            '<span class="path">' + o.path + '</span>' +
            '<span class="muted" style="margin-left:auto">' + o.tag + (pub ? ' · public' : '') + (o.op['x-websocket'] ? ' · WS' : '') + '</span>' +
          '</div>' +
          '<div class="op-body">' +
            '<div class="row"><input id="url-' + i + '" value="' + o.path + '" /><button class="btn" onclick="tryOp(' + i + ',\'' + o.method.toUpperCase() + '\')">Send</button></div>' +
            (hasBody ? '<textarea id="body-' + i + '" rows="4" placeholder="JSON request body">{}</textarea>' : '') +
            '<pre id="res-' + i + '" style="display:none"></pre>' +
          '</div></div>';
      }).join('');
    }

    async function tryOp(i, method) {
      const url = el('url-' + i).value;
      const headers = { 'Accept': 'application/json' };
      const tok = el('token').value.trim();
      if (tok) headers['Authorization'] = tok.startsWith('Bearer ') ? tok : 'Bearer ' + tok;
      const opts = { method, headers };
      const bodyEl = el('body-' + i);
      if (bodyEl && bodyEl.value.trim()) {
        headers['Content-Type'] = 'application/json';
        opts.body = bodyEl.value;
      }
      const out = el('res-' + i);
      out.style.display = 'block';
      out.textContent = 'Sending...';
      try {
        const res = await fetch(url, opts);
        const txt = await res.text();
        let pretty = txt;
        try { pretty = JSON.stringify(JSON.parse(txt), null, 2); } catch {}
        out.textContent = 'HTTP ' + res.status + '\n' + pretty;
      } catch (e) {
        out.textContent = 'Error: ' + e.message;
      }
    }
  </script>
</body>
</html>
`

func serveOpenAPISpec(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=300")
	c.Data(http.StatusOK, "application/json; charset=utf-8", monitordocs.OpenAPIJSON)
}

func serveAPIDocs(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=300")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(apiDocsHTML))
}
