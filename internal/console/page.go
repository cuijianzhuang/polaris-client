package console

// pageHTML is the console's single page: three module cards
// (mesh / proxy / OpenVPN) plus the global suspend switch. It
// talks only to the loopback JSON API in this package.
const pageHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Polaris Client</title>
<style>
  :root { color-scheme: light dark; --acc: #0e7490; }
  body { font-family: -apple-system, "Segoe UI", system-ui, sans-serif; margin: 0; padding: 24px; max-width: 880px; margin-inline: auto; }
  h1 { font-size: 20px; margin: 0 0 4px; }
  .sub { opacity: .65; font-size: 13px; margin-bottom: 20px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(250px, 1fr)); gap: 14px; }
  .card { border: 1px solid color-mix(in srgb, currentColor 18%, transparent); border-radius: 14px; padding: 16px; }
  .card h2 { font-size: 15px; margin: 0 0 10px; }
  .row { font-size: 13px; margin: 6px 0; display: flex; justify-content: space-between; gap: 10px; }
  .row b { font-weight: 600; text-align: right; }
  .dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: #999; margin-right: 6px; }
  .up { background: #16a34a; } .down { background: #dc2626; }
  button { background: var(--acc); color: #fff; border: 0; border-radius: 8px; padding: 7px 12px; font-size: 13px; cursor: pointer; }
  button.ghost { background: transparent; color: var(--acc); border: 1px solid var(--acc); }
  .bar { display: flex; gap: 10px; align-items: center; margin-bottom: 18px; flex-wrap: wrap; }
  select { font-size: 13px; padding: 6px; border-radius: 8px; }
</style>
</head>
<body>
<h1>Polaris Client</h1>
<div class="sub" id="who">加载中…</div>
<div class="bar">
  <button id="suspendBtn">暂停全部</button>
  <span style="font-size:13px">代理模式
    <select id="proxyMode"><option value="system">系统代理</option><option value="tun">TUN</option></select>
  </span>
  <span style="font-size:13px">组网节点
    <select id="nodeSel"><option value="">自动</option></select>
  </span>
  <button class="ghost" id="refreshBtn">刷新</button>
</div>
<div class="grid">
  <div class="card"><h2>组网 (WireGuard)</h2><div id="meshCard">—</div></div>
  <div class="card"><h2>代理 (sing-box)</h2><div id="proxyCard">—</div></div>
  <div class="card"><h2>OpenVPN</h2><div id="ovpnCard">—</div></div>
</div>
<script>
async function api(path, body) {
  const opt = body ? { method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body) } : {};
  const r = await fetch(path, opt);
  return r.json();
}
function esc(s) { return String(s ?? '').replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c])); }
let state = null;
function render(s) {
  state = s;
  document.getElementById('who').textContent = s.enrolled
    ? (s.username + ' · ' + s.deviceName + ' · ' + s.panelUrl + (s.suspended ? ' · 已暂停' : ''))
    : '尚未登记（请先运行 polaris-client login）';
  document.getElementById('suspendBtn').textContent = s.suspended ? '恢复全部' : '暂停全部';
  document.getElementById('proxyMode').value = s.proxyMode;
  const sel = document.getElementById('nodeSel');
  const cur = s.preferredInbound || '';
  sel.innerHTML = '<option value="">自动</option>' + (s.mesh || []).map(m =>
    '<option value="' + esc(m.inboundId) + '"' + (m.inboundId === cur ? ' selected' : '') + '>' + esc(m.tag) + '</option>').join('');
  document.getElementById('meshCard').innerHTML = (s.mesh && s.mesh.length)
    ? s.mesh.map(m => '<div class="row"><span><span class="dot ' + (m.up ? 'up' : 'down') + '"></span>' + esc(m.tag) + '</span><b>' +
        (m.up ? ('直连 ' + m.directPeers + ' · 对端 ' + m.peers + ' · 握手 ' + (m.lastHandshakeAt ? Math.max(0, Math.round(Date.now()/1000 - m.lastHandshakeAt)) + 's 前' : '—')) : '未连接') + '</b></div>').join('')
    : '暂无状态（daemon 未运行或未加入入站）';
  document.getElementById('proxyCard').innerHTML =
    '<div class="row"><span>订阅</span><b>' + (s.proxyConfigured ? '已配置' : '未配置') + '</b></div>' +
    '<div class="row"><span>模式</span><b>' + (s.proxyMode === 'tun' ? 'TUN' : '系统代理') + '</b></div>';
  document.getElementById('ovpnCard').innerHTML =
    '<div class="row"><span>profile</span><b>' + (s.ovpnConfigured ? '已配置' : '未配置') + '</b></div>';
}
async function load() { render(await api('/api/status')); }
document.getElementById('suspendBtn').onclick = async () => render(await api('/api/suspend', { on: !state.suspended }));
document.getElementById('proxyMode').onchange = async (e) => render(await api('/api/proxy-mode', { mode: e.target.value }));
document.getElementById('nodeSel').onchange = async (e) => render(await api('/api/node', { preferred: e.target.value }));
document.getElementById('refreshBtn').onclick = load;
load(); setInterval(load, 5000);
</script>
</body>
</html>`
