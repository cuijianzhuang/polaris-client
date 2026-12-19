package appui

// viewerPage is the self-contained page the loopback bridge serves
// into the app's session overlay: it negotiates a WebRTC session
// with the bridge (recvonly video + an input data channel), renders
// the host's H.264 with the WebView's native decoder and forwards
// mouse/keyboard as rd.InputEvent JSON — absolute host pixels for
// the mouse, protocol key names for the keyboard (see
// internal/rd/keymap.go). The app shell talks to it over
// postMessage ({rdinput: ev} in, {rdstate: s} out).
const viewerPage = `<!doctype html>
<html><head><meta charset="utf-8"><title>Polaris 远程桌面</title>
<style>
  html,body{margin:0;height:100%;background:#000;overflow:hidden;font-family:-apple-system,"SF Pro Text","Segoe UI",sans-serif}
  #v{width:100%;height:100%;object-fit:contain;display:block;outline:none}
  #st{position:fixed;left:10px;bottom:8px;color:#ddd;background:rgba(20,20,22,.55);padding:3px 10px;border-radius:999px;font-size:12px;pointer-events:none}
</style></head><body>
<video id="v" autoplay playsinline muted tabindex="0"></video>
<div id="st">连接中…</div>
<script>
const video = document.getElementById('v'), st = document.getElementById('st');
let mouseOn = true;
const startedAt = Date.now();
let sawFrame = false;
// Tell the shell the page is alive at once: the shell otherwise
// sits on "已同意，正在建立画面…" forever when anything below
// stalls, with no way to tell page-load from media failure.
parent.postMessage({rdstate: 'connecting'}, '*');
// JS errors must reach the shell (and its rd: log), not die in
// this page: a swallowed error here reads as "viewer no response".
window.addEventListener('error', (e) => {
  const msg = '查看器页面错误：' + (e.message || e.type);
  st.textContent = msg;
  parent.postMessage({rdstate: 'failed', detail: msg}, '*');
});
window.addEventListener('unhandledrejection', (e) => {
  const msg = '查看器页面错误：' + ((e.reason && e.reason.message) || e.reason);
  st.textContent = msg;
  parent.postMessage({rdstate: 'failed', detail: msg}, '*');
});
if (typeof RTCPeerConnection === 'undefined') {
  const msg = '当前 WebView 不支持 WebRTC，无法显示远控画面';
  st.textContent = msg;
  parent.postMessage({rdstate: 'failed', detail: msg}, '*');
}
const pc = new RTCPeerConnection();
const dc = pc.createDataChannel('input');
pc.addTransceiver('video', {direction: 'recvonly'});
pc.ontrack = (e) => { video.srcObject = e.streams[0] || new MediaStream([e.track]); };
pc.onconnectionstatechange = () => {
  st.textContent = {connected: '已连接', connecting: '连接中…', disconnected: '连接中断', failed: '连接失败', closed: '已断开'}[pc.connectionState] || pc.connectionState;
  parent.postMessage({rdstate: pc.connectionState}, '*');
};
function send(ev) { if (dc.readyState === 'open') dc.send(JSON.stringify(ev)); }
window.addEventListener('message', (m) => {
  if (m.data && m.data.rdinput) send(m.data.rdinput);
  if (m.data && m.data.rdctl === 'mouse') mouseOn = !!m.data.on;
});
function mapPos(e) {
  const r = video.getBoundingClientRect(), vw = video.videoWidth, vh = video.videoHeight;
  if (!vw || !vh) return null;
  const scale = Math.min(r.width / vw, r.height / vh);
  const dw = vw * scale, dh = vh * scale;
  const ox = (r.width - dw) / 2, oy = (r.height - dh) / 2;
  let x = Math.round((e.clientX - r.left - ox) / scale), y = Math.round((e.clientY - r.top - oy) / scale);
  if (x < 0 || y < 0 || x >= vw || y >= vh) return null;
  return {x, y};
}
const btnName = (b) => b === 2 ? 'right' : b === 1 ? 'middle' : 'left';
video.addEventListener('mousedown', (e) => { video.focus(); if (!mouseOn) return; const p = mapPos(e); if (p) { send({type: 'mouse', x: p.x, y: p.y, button: btnName(e.button), down: true}); e.preventDefault(); } });
video.addEventListener('mouseup', (e) => { if (!mouseOn) return; const p = mapPos(e); if (p) { send({type: 'mouse', x: p.x, y: p.y, button: btnName(e.button), down: false}); e.preventDefault(); } });
video.addEventListener('contextmenu', (e) => e.preventDefault());
let lastMove = 0;
video.addEventListener('mousemove', (e) => {
  if (!mouseOn) return;
  const now = Date.now(); if (now - lastMove < 40) return; lastMove = now;
  const p = mapPos(e); if (p) send({type: 'mouse', x: p.x, y: p.y});
});
const named = {Enter: 'enter', Escape: 'esc', Tab: 'tab', ' ': 'space', Backspace: 'backspace', Delete: 'delete', Insert: 'insert', Home: 'home', End: 'end', PageUp: 'pageup', PageDown: 'pagedown', ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right', CapsLock: 'capslock', PrintScreen: 'printscreen'};
function keyName(e) {
  let main = named[e.key] || (e.key.length === 1 ? e.key : (/^F\d{1,2}$/.test(e.key) ? e.key.toLowerCase() : null));
  if (main == null) return null;
  const mods = [];
  if (e.ctrlKey) mods.push('ctrl');
  if (e.altKey) mods.push('alt');
  if (e.metaKey) mods.push('win');
  // Shift only joins combos; for plain characters it is already in e.key.
  if (e.shiftKey && (mods.length || named[e.key])) mods.push('shift');
  return mods.length ? mods.join('+') + '+' + main : main;
}
video.addEventListener('keydown', (e) => {
  const k = keyName(e);
  if (k != null) { send({type: 'key', key: k, down: true}); e.preventDefault(); }
});
(async () => {
  try {
    await pc.setLocalDescription(await pc.createOffer());
    // Wait for ICE gathering before sending the offer (the Go
    // side does the same): an offer sent immediately can carry
    // zero candidates, and there is no trickle either way.
    await Promise.race([
      new Promise((res) => {
        if (pc.iceGatheringState === 'complete') return res();
        pc.onicegatheringstatechange = () => { if (pc.iceGatheringState === 'complete') res(); };
      }),
      new Promise((res) => setTimeout(res, 3000)),
    ]);
    const resp = await fetch('offer', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({sdp: pc.localDescription.sdp})});
    if (!resp.ok) throw new Error('bridge ' + resp.status);
    const ans = await resp.json();
    await pc.setRemoteDescription({type: 'answer', sdp: ans.sdp});
    video.focus();
  } catch (err) {
    st.textContent = '连接失败：' + err.message;
    parent.postMessage({rdstate: 'failed'}, '*');
  }
})();
// Watchdogs: a black viewer must explain itself. Poll the
// bridge for the host's capture error / packet count until the
// first frame renders; after 15 s without a frame, say so.
const watchdog = setInterval(async () => {
  if (video.videoWidth > 0) {
    if (!sawFrame) { sawFrame = true; st.textContent = '已连接'; parent.postMessage({rdstate: 'connected'}, '*'); }
    clearInterval(watchdog);
    return;
  }
  let hostError = '', packets = -1;
  try {
    const r = await fetch('status');
    if (r.ok) { const j = await r.json(); hostError = j.hostError || ''; packets = j.packets; }
  } catch (e) { /* bridge gone; connection state will say so */ }
  if (hostError) {
    st.textContent = hostError;
    parent.postMessage({rdstate: 'no-frame', detail: hostError}, '*');
    clearInterval(watchdog);
    return;
  }
  if (Date.now() - startedAt > 15000) {
    const why = pc.connectionState !== 'connected'
      ? '画面建立超时：与本机查看器桥的连接未完成（' + pc.connectionState + '）'
      : (packets === 0
        ? '已连接但被控端没有画面数据：对方抓屏可能失败（查对方 daemon 日志 grep rd:）'
        : '已收到画面数据但未能解码显示');
    st.textContent = why;
    parent.postMessage({rdstate: 'no-frame', detail: why}, '*');
    clearInterval(watchdog);
  }
}, 2000);
</script></body></html>`
