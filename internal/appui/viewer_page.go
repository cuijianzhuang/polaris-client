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
    const resp = await fetch('/offer', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({sdp: pc.localDescription.sdp})});
    if (!resp.ok) throw new Error('bridge ' + resp.status);
    const ans = await resp.json();
    await pc.setRemoteDescription({type: 'answer', sdp: ans.sdp});
    video.focus();
  } catch (err) {
    st.textContent = '连接失败：' + err.message;
    parent.postMessage({rdstate: 'failed'}, '*');
  }
})();
</script></body></html>`
