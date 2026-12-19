// Polaris Client UI. Talks to Go via Wails bindings
// (window.go.main.App); without bindings it renders mock data so
// the design can be reviewed in a plain browser.
const A = location.protocol !== "file:"; // in-app: JSON API; file://: mock
const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

const MOCK = {
  enrolled: true, username: "cui", deviceName: "home-pc",
  panelURL: "https://polaris.cuijianzhuang.com", suspended: false,
  proxyMode: "tun", proxySet: true, proxyRunning: true, ovpn: false, preferred: "ib1",
  hasMe: true, planName: "专业版", planStatus: "active", planExpiresAt: Math.floor(Date.now() / 1000) + 30 * 86400,
  planUpload: 5368709120, planDownload: 28991029248, planTotal: 214748364800, accountExpiresAt: 0, rdEntitled: true,
  rdHostSessions: [{ sessionId: "mock-host-1", controllerDeviceId: "1cef4e90", since: Math.floor(Date.now() / 1000) - 754 }],
  mesh: [
    { inboundId: "ib1", tag: "Tokyo", up: true, peers: 3, directPeers: 1, hubRTTMillis: 47, lastHandshakeAt: Math.floor(Date.now() / 1000) - 42 },
    { inboundId: "ib2", tag: "HongKong", up: false, peers: 0, directPeers: 0, hubRTTMillis: 0, lastHandshakeAt: 0 },
  ],
};
const MOCK_HOSTS = [
  { userId: "u1", username: "cui", deviceId: "d1", deviceName: "家中电脑", online: true, lan: true, lanAddr: "192.168.1.20", lastConnectedAt: (Date.now()/1000|0) - 3600 },
  { userId: "u1", username: "cui", deviceId: "d2", deviceName: "MacBook", online: false },
];
let snap = null, settings = null, lastSync = null;

function ago(unix) {
  if (!unix) return "—";
  const d = Math.max(0, Math.floor(Date.now() / 1000) - unix);
  if (d < 60) return d + " 秒前";
  if (d < 3600) return Math.floor(d / 60) + " 分钟前";
  return Math.floor(d / 3600) + " 小时前";
}
function fmtBytes(n) {
  if (!n) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0, v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (v >= 100 ? Math.round(v) : v.toFixed(1)) + " " + u[i];
}
function fmtDate(unix) {
  if (!unix) return "—";
  const d = new Date(unix * 1000);
  return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
}
function toast(msg) {
  const t = $("toast"); t.textContent = msg; t.classList.add("show");
  setTimeout(() => t.classList.remove("show"), 2600);
}

/* ---------- rendering ---------- */
function render() {
  if (!snap) return;
  // sidebar user card
  $("ucAvatar").textContent = snap.enrolled ? (snap.username || "?")[0].toUpperCase() : "?";
  $("ucName").textContent = snap.enrolled ? snap.username : "未登录";
  $("ucSub").textContent = snap.enrolled ? snap.deviceName + " · 已登记" : "点此登录";
  $("umAvatar").textContent = $("ucAvatar").textContent;
  $("umName").textContent = $("ucName").textContent;
  $("umPlan").textContent = snap.enrolled ? snap.deviceName + " · " + snap.panelURL.replace(/^https?:\/\//, "") : "—";
  $("ovPanel").textContent = snap.panelURL || "未配置面板";
  $("btnSuspend").textContent = snap.suspended ? "恢复全部" : "暂停全部";
  // hero
  const up = (snap.mesh || []).filter((m) => m.up);
  const first = up[0];
  if (first) {
    $("heroTitle").innerHTML = "组网已连接 <span class='tag'>" + esc(first.tag) + " 节点</span>";
    $("heroSub").textContent = "对端 " + first.peers + " · 直连 " + first.directPeers + " · 握手 " + ago(first.lastHandshakeAt);
    $("stRTT").innerHTML = first.hubRTTMillis ? first.hubRTTMillis + " <i>ms</i>" : "—";
    $("stPeers").textContent = (snap.mesh || []).reduce((n, m) => n + (m.up ? 1 : 0), 0) + " 入站";
    $("stDirect").textContent = first.directPeers + " 条";
  } else {
    $("heroTitle").textContent = "组网未连接";
    $("heroSub").textContent = snap.enrolled ? "等待 daemon 同步" : "先在账户页登录";
    $("stRTT").textContent = "—"; $("stPeers").textContent = "—"; $("stDirect").textContent = "—";
  }
  $("dotMesh").className = "dot" + (first ? " on" : "");
  $("modMeshSt").textContent = first ? "运行中" : "未连接";
  $("modMeshTx").textContent = "WireGuard 中心组网，入站 " + (snap.mesh || []).length + " 个。";
  $("modMeshL").textContent = first ? "节点 " + first.tag : "—";
  $("modMeshR").textContent = first ? "握手 " + ago(first.lastHandshakeAt) : "—";
  const pm = snap.proxyMode === "tun" ? "TUN" : "系统代理";
  $("dotProxy").className = "dot" + (snap.proxySet ? " on" : "");
  $("modProxySt").textContent = snap.proxyError ? "异常" : snap.proxyRunning ? "运行中" : snap.proxySet ? "未运行" : "未配置";
  $("modProxyTx").textContent = "sing-box · " + pm + " 模式" + (snap.proxySet ? "，订阅已配置。" : "，登录后自动获取订阅。");
  $("modProxyL").textContent = "模式 " + pm;
  $("modProxyR").textContent = snap.proxySet ? "订阅已同步" : "—";
  $("dotOVPN").className = "dot" + (snap.ovpn ? " on" : "");
  $("modOVPNSt").textContent = snap.ovpn ? "已配置" : "未启用";
  $("modOVPNTx").textContent = snap.ovpn ? "profile 已配置，随组网状态自动连接。" : "未配置 profile（CLI: polaris-client ovpn set-profile）。";
  $("modOVPNR").textContent = snap.ovpn ? "就绪" : "—";
  // device rows
  $("devRows").innerHTML = (snap.mesh || []).length
    ? snap.mesh.map((m) => `<div class="drow"><span class="ic">▦</span><div><b>${esc(m.tag)}</b><small>${m.up ? "已连接" : "未连接"} · 对端 ${m.peers}</small></div><span class="tag ${m.up ? "green" : "gray"}">${m.up ? "在线" : "离线"}</span><div class="mid"><b>${m.hubRTTMillis ? m.hubRTTMillis + " ms" : "—"}</b><br>握手 ${ago(m.lastHandshakeAt)}</div></div>`).join("")
    : `<div class="drow"><div><b>暂无组网状态</b><small>daemon 未运行或未登录</small></div></div>`;
  // mesh page (panel node list cached; live status overlaid here)
  renderMesh(snap);
  // proxy page
  document.querySelectorAll("#proxySeg button").forEach((b) => b.classList.toggle("on", b.dataset.m === snap.proxyMode));
  $("proxyModeNow").textContent = pm;
  $("proxySub").textContent = snap.proxyError ? "启动失败：" + snap.proxyError : snap.proxySet ? "已配置（登录后自动获取）" : "未配置";
  $("swProxyOn").className = "sw" + (!snap.suspended ? " on" : "");
  $("swProxyLAN").className = "sw" + (snap.proxyAllowLAN ? " on" : "");
  // account
  $("acctCard").innerHTML = snap.enrolled
    ? `<div class="kv"><span class="k">用户</span><span class="v">${esc(snap.username)}</span></div>
       <div class="kv"><span class="k">设备</span><span class="v">${esc(snap.deviceName)}</span></div>
       <div class="kv"><span class="k">面板</span><span class="v">${esc(snap.panelURL)}</span></div>`
      + (snap.hasMe ? `
       <div class="kv"><span class="k">套餐</span><span class="v">${esc(snap.planName || "无套餐")}</span></div>
       <div class="kv"><span class="k">流量</span><span class="v">${fmtBytes((snap.planUpload || 0) + (snap.planDownload || 0))} / ${snap.planTotal ? fmtBytes(snap.planTotal) : "不限"}</span></div>
       <div class="kv"><span class="k">到期</span><span class="v">${fmtDate(snap.planExpiresAt || snap.accountExpiresAt)}</span></div>
       <div class="kv"><span class="k">远程桌面</span><span class="v">${snap.rdEntitled ? "已开通" : "未开通"}</span></div>` : "")
    : `<div class="kv"><span class="k">状态</span><span class="v">未登录</span></div>`;
  $("loginBox").style.display = snap.enrolled ? "none" : "block";
  if (snap.enrollStatus) $("enrollStat").textContent = snap.enrollStatus;
  $("setPanel").textContent = (snap.panelURL || "—").replace(/^https?:\/\//, "");
  lastSync = new Date();
  $("umSyncAt").textContent = "刚刚";
}

async function call(name, ...args) {
  if (location.protocol === "file:") return undefined; // mock mode (design review)
  try {
    const r = await fetch("/api/call", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ method: name, args }) });
    const out = await r.json();
    if (out.error) throw new Error(out.error);
    return out.result;
  } catch (e) { toast(String(e).replace(/^Error:\s*/, "")); }
}

async function refresh() {
  const s = A ? await call("Snapshot") : MOCK;
  if (s) { snap = s; render();
    const sd = $("setDaemon");
    if (sd) sd.textContent = snap.daemonOnline
      ? "运行中" + (snap.daemonVersion ? " · " + snap.daemonVersion : "") + " · 实时"
      : "未连接（状态来自文件，可能滞后）";
  }
  const pend = A ? await call("Pending") : (window.__mockPending || []);
  renderPending(pend || []);
  paintHostBanner();
  paintRDSync();
  paintOVPN();
  paintNodes();
  paintRules();
}


/* being-controlled banner: daemon-published hosted sessions */
function fmtDur(sec) {
  sec = Math.max(0, sec | 0);
  const h = (sec / 3600) | 0, m = ((sec % 3600) / 60) | 0, ss = sec % 60;
  const mm = String(m).padStart(2, "0"), s2 = String(ss).padStart(2, "0");
  return h ? h + ":" + mm + ":" + s2 : mm + ":" + s2;
}
function paintHostBanner() {
  const box = $("rdHostBanner");
  if (!box) return;
  const list = (snap && snap.rdHostSessions) || [];
  if (!list.length) { box.innerHTML = ""; return; }
  const now = (Date.now() / 1000) | 0;
  box.innerHTML = list.map((h) => `
    <div class="card" style="border-color:#e67e22;background:rgba(230,126,34,.08);display:flex;align-items:center;gap:10px">
      <b>正在被控制</b><span>设备 <span class="mono">${esc(h.controllerDeviceId || "未知")}</span></span>
      <span class="tag gray mono">${fmtDur(now - (h.since || now))}</span>
      <span style="flex:1"></span>
      <button class="btn danger small" data-hdisc="${esc(h.sessionId)}">断开</button>
    </div><div class="gap"></div>`).join("");
  document.querySelectorAll("[data-hdisc]").forEach((b) => b.onclick = async () => {
    if (A) { const r = await call("RDHostDisconnect", b.dataset.hdisc); if (r === undefined) return; }
    toast("已断开对方的控制");
    setTimeout(refresh, 800);
  });
}

let mockGroups = [{ name: "节点选择", type: "Selector", now: "Tokyo-Hy2", members: [
  { name: "Tokyo-Hy2", type: "Hysteria2" }, { name: "HK-VLESS", type: "VLESS" }, { name: "SG-TUIC", type: "TUIC" }] }];
let mockRules = [{ type: "domain-suffix", value: "corp.internal", action: "direct" }];
const delayCache = {};
async function paintNodes() {
  const box = $("nodeGroups");
  if (!box) return;
  let groups = null, err = "";
  if (A) {
    const r = await call("ProxyGroups");
    if (r) { groups = r.groups || []; err = r.error || ""; }
  } else if (snap && snap.proxyRunning) groups = mockGroups;
  if (!groups) { box.innerHTML = '<div class="empty">代理未运行</div>'; return; }
  if (!groups.length) { box.innerHTML = '<div class="empty">' + (err ? "读不到节点组（" + esc(err) + "）" : "当前配置没有可选节点组") + "</div>"; return; }
  box.innerHTML = groups.map((g) => `
    <div class="kv"><span class="k"><b>${esc(g.name)}</b><small>当前出口：${esc(g.now || "—")}</small></span></div>
    ${g.members.map((m) => `
    <div class="kv"><span class="k" style="padding-left:16px">${m.name === g.now ? "●" : "○"} ${esc(m.name)}<small>${esc(m.type || "")}</small></span>
      <span class="v" style="display:flex;gap:8px;align-items:center">
        <span class="mono">${delayCache[m.name] != null ? delayCache[m.name] + " ms" : ""}</span>
        <button class="btn small" data-delay="${esc(m.name)}">测速</button>
        ${m.name === g.now ? '<span class="tag">使用中</span>' : `<button class="btn small" data-gsel="${esc(g.name)}" data-nsel="${esc(m.name)}">切换</button>`}
      </span></div>`).join("")}`).join("");
  document.querySelectorAll("[data-gsel]").forEach((b) => b.onclick = async () => {
    if (A) { const r = await call("ProxySelect", b.dataset.gsel, b.dataset.nsel); if (r === undefined) return; }
    else mockGroups.forEach((g) => { if (g.name === b.dataset.gsel) g.now = b.dataset.nsel; });
    toast("已切换到 " + b.dataset.nsel); paintNodes();
  });
  document.querySelectorAll("[data-delay]").forEach((b) => b.onclick = async () => {
    const name = b.dataset.delay;
    delayCache[name] = "…"; paintNodes();
    if (A) { const d = await call("ProxyDelay", name); delayCache[name] = (d == null || d < 0) ? "超时" : d; }
    else delayCache[name] = 42 + Math.floor(Math.random() * 60);
    paintNodes();
  });
}

const RULE_TYPE_LABEL = { "domain": "域名精确", "domain-suffix": "域名后缀", "domain-keyword": "域名关键字", "ip-cidr": "IP 网段" };
const RULE_ACT_LABEL = { proxy: "走代理", direct: "直连", block: "拦截" };
async function paintRules() {
  const box = $("ruleList");
  if (!box) return;
  const rules = A ? await call("ProxyRules") : mockRules;
  box.innerHTML = (rules && rules.length) ? rules.map((r) => `
    <div class="kv"><span class="k">${esc(RULE_TYPE_LABEL[r.type] || r.type)} · <span class="mono">${esc(r.value)}</span></span>
      <span class="v" style="display:flex;gap:8px;align-items:center"><span class="tag">${esc(RULE_ACT_LABEL[r.action] || r.action)}</span>
      <button class="btn small" data-rdel="${esc(r.type)}|${esc(r.value)}|${esc(r.action)}">删除</button></span></div>`).join("")
    : '<div class="empty">暂无本地规则</div>';
  document.querySelectorAll("[data-rdel]").forEach((b) => b.onclick = async () => {
    const [t, v, a] = b.dataset.rdel.split("|");
    if (A) { const r = await call("ProxyRuleDelete", t, v, a); if (r === undefined) return; }
    else mockRules = mockRules.filter((x) => !(x.type === t && x.value === v && x.action === a));
    toast("规则已删除，代理将自动重启生效"); paintRules();
  });
}

let mockOVPN = { profiles: ["default"], selected: "default" };
async function paintOVPN() {
  const box = $("ovpnList");
  if (!box) return;
  const r = A ? await call("OVPNProfiles") : mockOVPN;
  const names = (r && r.profiles) || [];
  const sel = r && r.selected;
  box.innerHTML = names.length ? names.map((n) => `
    <div class="kv"><span class="k">${esc(n)}${n === sel ? ' <span class="tag">使用中</span>' : ""}</span>
    <span class="v" style="display:flex;gap:8px">
      ${n === sel ? "" : `<button class="btn small" data-ovpn-use="${esc(n)}">切换</button>`}
      <button class="btn small" data-ovpn-del="${esc(n)}">删除</button>
    </span></div>`).join("") : '<div class="empty">还没有保存任何 OpenVPN 配置，从下方导入一份 .ovpn</div>';
  document.querySelectorAll("[data-ovpn-use]").forEach((b) => b.onclick = async () => {
    if (A) await call("OVPNSelect", b.dataset.ovpnUse); else mockOVPN.selected = b.dataset.ovpnUse;
    toast("已切换到 " + b.dataset.ovpnUse + "，daemon 将自动重连"); refresh();
  });
  document.querySelectorAll("[data-ovpn-del]").forEach((b) => b.onclick = async () => {
    if (!(await appConfirm("删除 OpenVPN 配置「" + b.dataset.ovpnDel + "」？", true))) return;
    if (A) await call("OVPNDelete", b.dataset.ovpnDel);
    else mockOVPN.profiles = mockOVPN.profiles.filter((x) => x !== b.dataset.ovpnDel);
    refresh();
  });
}

function renderPending(pend) {
  const bdg = $("rdBadge");
  bdg.textContent = pend.length; bdg.classList.toggle("show", pend.length > 0);
  $("reqList").innerHTML = pend.map((id) => `
    <div class="req show"><span class="ic">▣</span>
      <div><b>控制请求 ${esc(id)}</b><p>来自你的设备 · 30 秒内确认，超时自动拒绝</p></div>
      <div class="acts"><button class="btn" data-rej="${esc(id)}">拒绝</button><button class="btn primary" data-acc="${esc(id)}">接受</button></div>
    </div>`).join("");
  document.querySelectorAll("[data-acc]").forEach((b) => b.onclick = async () => { await call("RespondPending", b.dataset.acc, true); refresh(); });
  document.querySelectorAll("[data-rej]").forEach((b) => b.onclick = async () => { await call("RespondPending", b.dataset.rej, false); refresh(); });
}

let allHosts = [], selHost = null;
async function refreshHosts() {
  const hosts = A ? await call("RDHosts") : (snap && snap.enrolled ? MOCK_HOSTS : []);
  if (!hosts) return;
  allHosts = hosts;
  const noEnt = !!(snap && snap.hasMe && !snap.rdEntitled);
  $("rdNoEnt").style.display = noEnt ? "block" : "none";
  if (snap) {
    $("selfName").textContent = snap.deviceName || "—";
    $("selfCode").textContent = snap.deviceId || "—";
  }
  paintHosts();
}
function fmtAgo(unix) {
  const d = ((Date.now() / 1000) | 0) - unix;
  if (d < 60) return "刚刚";
  if (d < 3600) return ((d / 60) | 0) + " 分钟前";
  if (d < 86400) return ((d / 3600) | 0) + " 小时前";
  return ((d / 86400) | 0) + " 天前";
}
function paintHosts() {
  const q = ($("rdSearch").value || "").trim().toLowerCase();
  const list = allHosts.filter((h) => !q || (h.deviceName || "").toLowerCase().includes(q) || (h.username || "").toLowerCase().includes(q));
  const on = allHosts.filter((h) => h.online).length;
  $("rdCount").textContent = "我的设备（" + on + "/" + allHosts.length + " 在线）";
  $("hostList").innerHTML = list.length ? list.map((h) => `
    <div class="hostrow${selHost && selHost.deviceId === h.deviceId ? " sel" : ""}" data-host="${esc(h.deviceId)}">
      <span class="dot${h.online ? " on" : ""}"></span><span class="hic">▣</span>
      <span class="hmeta"><b>${esc(h.deviceName)}</b><small>${esc(h.username)} 的设备${h.lastConnectedAt ? " · 最近连接 " + fmtAgo(h.lastConnectedAt) : ""}</small></span>
      <span class="st">${h.online ? "在线" : "离线"}${h.lan ? ' · <span class="tag">局域网</span>' : ""}</span>
    </div>`).join("") : '<div class="empty">没有匹配的设备</div>';
  document.querySelectorAll("[data-host]").forEach((r) => r.onclick = () => {
    selHost = allHosts.find((h) => h.deviceId === r.dataset.host) || null;
    paintHosts(); paintHostDetail();
  });
  paintHostDetail();
}
function paintHostDetail() {
  const box = $("hostDetail");
  const noEnt = !!(snap && snap.hasMe && !snap.rdEntitled);
  if (!selHost) { box.innerHTML = '<div class="empty">从左侧选择一台设备</div>'; return; }
  const h = selHost;
  box.innerHTML = `
    <div class="dname"><b>${esc(h.deviceName)}</b><span class="tag${h.online ? "" : " gray"}">${h.online ? "在线" : "离线"}</span></div>
    <div class="kv"><span class="k">所属用户</span><span class="v">${esc(h.username)}</span></div>
    <div class="kv"><span class="k">设备 ID</span><span class="v code">${esc(h.deviceId)}</span></div>
    ${h.lan ? `<div class="kv"><span class="k">局域网地址</span><span class="v code">${esc(h.lanAddr || "")}</span></div>` : ""}
    <div class="kv"><span class="k">连接</span><span class="v">${noEnt ? "套餐未包含远程桌面" : (h.online ? "可发起会话" : "离线不可连接")}</span></div>
    <div class="kv"><span class="k">访问凭据<small>对方设为无人值守密码/临时验证码时填</small></span><span class="v"><input id="rdCredDetail" class="txt" type="password" placeholder="可选" autocomplete="off" spellcheck="false" style="width:170px"></span></div>
    <div style="margin-top:14px"><button class="btn primary wide" id="btnConn" ${h.online && !noEnt ? "" : "disabled"}>远程控制</button></div>`;
  const b = $("btnConn");
  if (b) b.onclick = () => connect([h.userId, h.deviceId, h.deviceName], ($("rdCredDetail").value || "").trim());
}
$("rdSearch").addEventListener("input", paintHosts);
async function connectByID() {
  const code = $("rdCodeInput").value.trim();
  if (!code) { toast("先输入设备 ID"); return; }
  let hosts = allHosts;
  if (!hosts.length && A) { const r = await call("RDHosts"); hosts = (r && r.hosts) || []; }
  const h = hosts.find((x) => (x.deviceId || "").toLowerCase() === code.toLowerCase());
  if (!h) {
    // Not in the local list: it may be another user's device —
    // the panel resolves the owner from the ID alone.
    if (!A) { toast("未找到该设备（不在你的设备列表里）"); return; }
    const id = await call("RDConnectByID", code, ($("rdCredInput").value || "").trim());
    if (id) startSession(id, code, "设备 " + code);
    return;
  }
  if (h.online === false) { toast("该设备当前离线"); return; }
  connect([h.userId, h.deviceId, h.name || h.username || h.deviceId], ($("rdCredInput").value || "").trim());
}
$("btnConnByID").onclick = connectByID;
$("rdCodeInput").addEventListener("keydown", (e) => { if (e.key === "Enter") connectByID(); });
$("btnCopySelf").onclick = async () => {
  const t = $("selfCode").textContent;
  if (t && t !== "—") { try { await navigator.clipboard.writeText(t); toast("设备 ID 已复制"); } catch (e) { toast("复制失败"); } }
};

/* ---------- session ---------- */
let curSession = null, sessTimer = null, viewerOpen = false, mouseOn = true, viewerAliveAt = 0, viewerOpenedAt = 0;
const RD_TERMINAL = {rejected: "对方已拒绝", ended: "会话已结束", expired: "会话已过期", timeout: "对方同意超时，会话已被面板关闭", terminated: "会话已被终止", unauthorized: "设备令牌已被面板拒绝：请在账户页退出后重新登录本设备，再重试"};
function viewerPost(msg) { const f = $("viewerFrame"); if (f && f.contentWindow) f.contentWindow.postMessage(msg, "*"); }
async function connect([uid, did, name], cred) {
  const id = A ? await call("RDConnect", uid, did, cred || "") : "mock-session";
  if (!id) return;
  startSession(id, did, name);
}
function startSession(id, did, name) {
  curSession = id; viewerOpen = false; viewerAliveAt = 0; viewerOpenedAt = 0;
  $("sessTitle").textContent = "远程桌面 — " + name;
  $("sessStat").textContent = "等待对方同意…";
  $("session").classList.add("open");
  clearInterval(sessTimer);
  sessTimer = setInterval(async () => {
    const st = A ? await call("RDSessionStatus", id) : "active";
    // Terminal states (incl. consent timeout) must break the
    // black screen explicitly, even after the viewer opened:
    // the panel may have closed the session while we still show
    // "正在建立画面".
    if (RD_TERMINAL[st]) {
      clearInterval(sessTimer);
      $("sessStat").textContent = RD_TERMINAL[st];
      if (viewerOpen && A) await call("CloseRDViewer");
      viewerOpen = false;
      $("viewerFrame").src = "about:blank";
      return;
    }
    if (st && !viewerOpen) $("sessStat").textContent = "状态：" + st;
    if (viewerOpen && A) {
      const stt = await call("RDSessionStats");
      const el = $("sessStats");
      if (!window.__dispAt || Date.now() - window.__dispAt > 5000) {
        window.__dispAt = Date.now();
        call("RDDisplays").then((list) => {
          const wrap = $("dispWrap"), seg = $("dispSeg");
          if (!list || list.length < 2) { wrap.style.display = "none"; return; }
          if (seg.dataset.n !== String(list.length)) {
            seg.dataset.n = String(list.length);
            seg.innerHTML = list.map((d, i) =>
              `<button data-d="${d.id}" class="${i === 0 ? "on" : ""}">${d.name}</button>`).join("");
            seg.querySelectorAll("button").forEach((b) => b.onclick = () => {
              seg.querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
              viewerPost({rdinput: {type: "display", displayId: b.dataset.d}});
              toast("切换到" + b.textContent);
            });
          }
          wrap.style.display = "";
        });
      }
      // Freeze recovery: connected but zero inbound bitrate for
      // a while -> ask the host for a fresh keyframe (encoder
      // restart), at most once per 10 s.
      if (stt && stt.kbps === 0 && viewerAliveAt && Date.now() - sessOpenedAt > 10000
          && Date.now() - (window.__kfAt || 0) > 10000) {
        window.__kfAt = Date.now();
        viewerPost({rdinput: {type: "keyframe"}});
      }
      if (stt && (stt.rttMs >= 0 || stt.kbps > 0)) {
        el.style.display = "";
        el.textContent = (stt.rttMs >= 0 ? stt.rttMs + " ms" : "— ms") + " · " +
          (stt.kbps >= 1000 ? (stt.kbps / 1000).toFixed(1) + " Mbps" : stt.kbps + " kbps");
      }
    }
    if ((st === "accepted" || st === "active") && !viewerOpen && A) {
      viewerOpen = true;
      // call() never throws (it toasts and returns undefined):
      // an unchecked undefined url here set iframe src to the
      // literal "undefined" and the viewer silently never loaded.
      const url = await call("OpenRDViewer", id, did);
      if (!url) {
        viewerOpen = false;
        $("sessStat").textContent = "画面建立失败（见上方提示）";
      } else {
        viewerOpenedAt = Date.now();
        $("viewerFrame").src = url;
        $("sessStat").textContent = "已同意，正在建立画面…";
      }
    }
    // Viewer page never reported back: it did not load or its
    // bridge negotiation stalled. Say so instead of black.
    // 20 s from the viewer actually opening (not from the
    // connect click — consent+dial alone can eat that budget
    // and false-fire before the page even loads).
    if (viewerOpen && viewerOpenedAt && !viewerAliveAt && Date.now() - viewerOpenedAt > 20000) {
      $("sessStat").textContent = "画面建立超时：查看器无响应（可断开重试；本机日志查 rd: viewer，对方日志查 grep 'rd:'）";
      if (A) call("RDViewerLog", "no state from viewer page 20s after open");
      viewerAliveAt = Date.now(); // warn once
    }
  }, 2000);
}
$("btnSessEnd").onclick = async () => {
  clearInterval(sessTimer);
  if (A) await call("CloseRDViewer");
  if (curSession && A) await call("RDEnd", curSession);
  curSession = null; viewerOpen = false;
  $("sessStats").style.display = "none";
  $("viewerFrame").src = "about:blank";
  $("session").classList.remove("open");
};
window.addEventListener("message", (e) => {
  if (e.data && e.data.rdstate) {
    viewerAliveAt = Date.now();
    if (A && (e.data.rdstate === "failed" || e.data.rdstate === "no-frame")) {
      call("RDViewerLog", e.data.rdstate + ": " + (e.data.detail || ""));
    }
    $("sessStat").textContent = e.data.detail
      || {connected: "已连接", connecting: "连接中…", disconnected: "连接中断", failed: "连接失败", closed: "已断开"}[e.data.rdstate]
      || e.data.rdstate;
  }
});
$("tbClip").onclick = async () => {
  try {
    const text = await navigator.clipboard.readText();
    if (!text) { toast("本机剪贴板是空的"); return; }
    viewerPost({rdinput: {type: "clipboard", text}});
    viewerPost({rdinput: {type: "key", key: "ctrl+v", down: true}});
    toast("已发送剪贴板并粘贴");
  } catch (e) { toast("读不到本机剪贴板：" + (e.message || e)); }
};
$("tbKey").onclick = async () => {
  const k = await appPrompt("发送按键或组合键（如 enter、ctrl+c、ctrl+shift+esc、alt+f4）");
  if (k) { viewerPost({rdinput: {type: "key", key: k, down: true}}); }
};
document.querySelectorAll("#qualitySeg button").forEach((b) => b.onclick = () => {
  document.querySelectorAll("#qualitySeg button").forEach((x) => x.classList.toggle("on", x === b));
  viewerPost({rdinput: {type: "quality", tier: b.dataset.q}});
  toast("画质：" + b.textContent + (b.dataset.q === "auto" ? "（按延迟自动调整）" : ""));
});
$("tbFile").onclick = async () => {
  const r = await call("RDFilePickSend");
  if (!r || r.cancelled) return;
  toast("开始发送文件…");
  const el = $("fileProg"); el.style.display = "";
  const timer = setInterval(async () => {
    const st = await call("RDFileStatus");
    if (!st) { clearInterval(timer); return; }
    if (st.state === "sending") {
      const pct = st.total ? Math.floor(st.sent * 100 / st.total) : 0;
      el.textContent = st.name + " " + pct + "%";
    } else {
      clearInterval(timer);
      el.textContent = st.state === "done" ? st.name + " 已送达" : "发送失败：" + (st.error || "");
      toast(el.textContent);
      setTimeout(() => { el.style.display = "none"; }, 6000);
    }
  }, 500);
};
$("tbMouse").onclick = () => {
  mouseOn = !mouseOn;
  $("tbMouse").classList.toggle("off", !mouseOn);
  viewerPost({rdctl: "mouse", on: mouseOn});
  toast(mouseOn ? "鼠标发送已开启" : "鼠标发送已暂停（仅观看）");
};

/* appPrompt: text-input sibling of appConfirm (same modal shell).
   The modal markup sits AFTER the <script> tag in index.html, so —
   exactly like appConfirm — the buttons are wired lazily inside
   the call, never at script top level: a top-level $("promptYes")
   is null while the script runs and would kill the whole script. */
let promptResolve = null, promptWired = false;
function appPrompt(msg) {
  if (!promptWired) {
    promptWired = true;
    $("promptYes").onclick = () => promptDone($("promptInput").value.trim() || null);
    $("promptNo").onclick = () => promptDone(null);
    $("promptInput").addEventListener("keydown", (e) => { if (e.key === "Enter") promptDone($("promptInput").value.trim() || null); if (e.key === "Escape") promptDone(null); });
  }
  $("promptMsg").textContent = msg;
  $("promptInput").value = "";
  $("promptWrap").style.display = "flex";
  setTimeout(() => $("promptInput").focus(), 30);
  return new Promise((res) => { promptResolve = res; });
}
function promptDone(v) {
  $("promptWrap").style.display = "none";
  if (promptResolve) { const r = promptResolve; promptResolve = null; r(v); }
}

/* ---------- wiring ---------- */
document.querySelectorAll("#nav a").forEach((a) => a.onclick = () => {
  document.querySelectorAll("#nav a").forEach((x) => x.classList.toggle("on", x === a));
  document.querySelectorAll(".view").forEach((v) => v.classList.toggle("on", v.id === "view-" + a.dataset.view));
  if (a.dataset.view === "rd") refreshHosts();
  if (a.dataset.view === "mesh") fetchMeshNodes();
});
$("userCard").onclick = (e) => { e.stopPropagation(); $("userMenu").classList.toggle("open");   if (a.dataset.view === "settings") paintUpdateInfo();
};
document.addEventListener("click", (e) => { if (!$("userMenu").contains(e.target)) $("userMenu").classList.remove("open"); });
$("umPanel").onclick = async () => { if (A) await call("OpenPanel"); else toast("浏览器打开面板（演示）"); };
$("umSync").onclick = async () => { await refresh(); await refreshHosts(); toast("已同步"); };
$("umUpdate").onclick = async () => {
  const v = A ? await call("CheckUpdate") : "已是最新版本";
  toast(v);
  paintUpdateInfo();
  setInterval(() => { if (!settings || settings.autoCheckUpdate) paintUpdateInfo(); }, 5 * 60 * 1000);
};
// In-app confirm: the native confirm() never shows inside the
// WebView, which silently dead-ended every guarded action (logout
// above all). This modal is promise-based like the portal's.
function appConfirm(msg) {
  return new Promise((res) => {
    $("confirmMsg").textContent = msg;
    $("confirmWrap").style.display = "flex";
    $("confirmYes").onclick = () => { $("confirmWrap").style.display = "none"; res(true); };
    $("confirmNo").onclick = () => { $("confirmWrap").style.display = "none"; res(false); };
  });
}
$("umLogout").onclick = async () => {
  if (!(await appConfirm("退出登录并吊销本机设备令牌？"))) return;
  await call("Logout"); refresh();
};
$("btnSuspend").onclick = async () => { await call("SetSuspended", !(snap && snap.suspended)); if (!A && snap) snap.suspended = !snap.suspended; refresh(); };
document.querySelectorAll("#proxySeg button").forEach((b) => b.onclick = async () => { await call("SetProxyMode", b.dataset.m); if (!A) MOCK.proxyMode = b.dataset.m; refresh(); });
$("btnNodesRefresh").onclick = () => paintNodes();
$("btnRuleAdd").onclick = async () => {
  const t = $("ruleType").value, v = ($("ruleValue").value || "").trim(), a = $("ruleAction").value;
  if (!v) { toast("先填规则值（域名或 IP 网段）"); return; }
  if (A) { const r = await call("ProxyRuleAdd", t, v, a); if (r === undefined) return; }
  else { if (mockRules.some((x) => x.type === t && x.value === v && x.action === a)) { toast("这条规则已存在"); return; } mockRules.push({ type: t, value: v, action: a }); }
  $("ruleValue").value = "";
  toast("规则已添加，代理将自动重启生效"); paintRules();
};
$("btnOvpnSave").onclick = async () => {
  const name = ($("ovpnName").value || "").trim();
  const content = $("ovpnContent").value || "";
  if (!name) { toast("先给配置起个名字"); return; }
  if (!content.includes("remote ") && !content.includes("client")) { toast("内容不像 .ovpn 配置"); return; }
  if (A) { const r = await call("OVPNSave", name, content); if (r === undefined) return; }
  else { if (!mockOVPN.profiles.includes(name)) mockOVPN.profiles.push(name); mockOVPN.selected = name; }
  $("ovpnName").value = ""; $("ovpnContent").value = "";
  toast("配置已保存并启用"); refresh();
};
$("swProxyOn").onclick = async () => { const on = !$("swProxyOn").classList.contains("on"); await call("SetSuspended", !on); if (!A) MOCK.suspended = !on; refresh(); };
$("swProxyLAN").onclick = async () => { const on = !$("swProxyLAN").classList.contains("on"); await call("SetProxyAllowLAN", on); if (!A) MOCK.proxyAllowLAN = on; refresh(); toast(on ? "已允许局域网连接，代理重启后生效" : "已关闭局域网连接"); };

/* switches + segmented helpers */
function wireSwitch(id, get, set) {
  const el = $(id);
  const paint = () => el.classList.toggle("on", !!get());
  el.onclick = async () => { await set(!get()); paint(); };
  paint();
  return paint;
}
function wireSeg(id, get, set) {
  const paint = () => document.querySelectorAll("#" + id + " button").forEach((b) => b.classList.toggle("on", b.dataset.m === get()));
  document.querySelectorAll("#" + id + " button").forEach((b) => b.onclick = async () => { await set(b.dataset.m); paint(); });
  paint();
  return paint;
}

/* mesh node picker: WG + OpenVPN inbound nodes, freely selectable */
let meshNodes = null;
async function fetchMeshNodes() {
  if (!A) {
    meshNodes = {
      wg: [
        { inboundId: "ib1", tag: "Tokyo", host: "jp.example.com", port: 51820, pinned: true, up: true, peers: 3, directPeers: 1, hubRTTMillis: 47, lastHandshakeAt: Math.floor(Date.now() / 1000) - 42 },
        { inboundId: "ib2", tag: "HongKong", host: "hk.example.com", port: 51820, pinned: false, up: false, peers: 0, directPeers: 0, hubRTTMillis: 0, lastHandshakeAt: 0 },
      ],
      ovpn: [
        { inboundId: "io1", tag: "ovpn-jp", nodeName: "Tokyo", host: "jp.example.com", port: 1194, transport: "udp", certpass: false, totpRequired: false, selected: false },
        { inboundId: "io2", tag: "ovpn-us", nodeName: "LosAngeles", host: "us.example.com", port: 1194, transport: "tcp", certpass: true, totpRequired: false, selected: true },
      ],
    };
    if (snap) renderMesh(snap);
    return;
  }
  const r = await call("MeshNodes");
  if (r && !r.error) meshNodes = r;
  if (snap) renderMesh(snap);
}
function renderMesh(snap) {
  const box = $("nodeCards");
  if (!box) return;
  const live = {};
  (snap.mesh || []).forEach((m) => { live[m.inboundId] = m; });
  let wgCards, ovpnCards = "", prefText;
  if (meshNodes) {
    wgCards = (meshNodes.wg || []).map((n) => {
      const m = live[n.inboundId] || n;
      const using = snap.preferred ? snap.preferred === n.inboundId : n.pinned;
      return `<div class="card mod"><div class="top"><b style="font-size:14.5px">${esc(n.tag)}</b><span class="tag gray">WireGuard</span>${using ? '<span class="tag">使用中</span>' : ""}<span class="st"><span class="dot${m.up ? " on" : ""}"></span>${m.up ? "已连接" : "未连接"}</span></div>
        <p>${esc(n.host)}:${n.port} · 对端 ${m.peers || 0} · 直连 ${m.directPeers || 0} · 握手 ${ago(m.lastHandshakeAt)}</p>
        <div class="row2"><span>${m.hubRTTMillis ? m.hubRTTMillis + " ms" : ""}</span>${using ? "<span>已钉住</span>" : `<button class="btn" data-pin="${esc(n.inboundId)}">切换到此节点</button>`}</div></div>`;
    }).join("");
    ovpnCards = (meshNodes.ovpn || []).map((n) => {
      const notes = [n.transport.toUpperCase(), n.certpass ? "证书+密码" : "证书", n.totpRequired ? "需 TOTP" : ""].filter(Boolean).join(" · ");
      return `<div class="card mod"><div class="top"><b style="font-size:14.5px">${esc(n.tag)}</b><span class="tag gray">OpenVPN</span>${n.selected ? '<span class="tag">使用中</span>' : ""}</div>
        <p>${esc(n.nodeName)} · ${esc(n.host)}:${n.port} · ${notes}</p>
        <div class="row2"><span></span>${n.selected
          ? `<button class="btn" data-ovpn-off="1">停用</button>`
          : `<button class="btn" data-ovpn="${esc(n.inboundId)}">切换到此节点</button>`}</div></div>`;
    }).join("");
    const wgUsing = (meshNodes.wg || []).find((n) => snap.preferred ? snap.preferred === n.inboundId : n.pinned);
    const ovUsing = (meshNodes.ovpn || []).find((n) => n.selected);
    prefText = "WireGuard " + (wgUsing ? wgUsing.tag : "自动") + " · OpenVPN " + (ovUsing ? ovUsing.tag : "未启用");
  } else {
    wgCards = (snap.mesh || []).map((m) => {
      const using = snap.preferred === m.inboundId;
      return `<div class="card mod"><div class="top"><b style="font-size:14.5px">${esc(m.tag)}</b><span class="tag gray">WireGuard</span>${using ? '<span class="tag">使用中</span>' : ""}<span class="st"><span class="dot${m.up ? " on" : ""}"></span>${m.up ? "已连接" : "未连接"}</span></div>
        <p>对端 ${m.peers} · 直连 ${m.directPeers} · 握手 ${ago(m.lastHandshakeAt)}</p>
        <div class="row2"><span>${m.hubRTTMillis ? m.hubRTTMillis + " ms" : ""}</span>${using ? "<span>已钉住</span>" : `<button class="btn" data-pin="${esc(m.inboundId)}">切换到此节点</button>`}</div></div>`;
    }).join("");
    prefText = snap.preferred ? "已钉住节点（在上方卡片切换）" : "自动（第一个可用节点）";
  }
  box.innerHTML = wgCards + ovpnCards;
  $("meshPrefInfo").textContent = prefText;
  document.querySelectorAll("[data-pin]").forEach((b) => b.onclick = async () => { await call("SetPreferredInbound", b.dataset.pin); fetchMeshNodes(); refresh(); });
  document.querySelectorAll("[data-ovpn]").forEach((b) => b.onclick = async () => {
    b.disabled = true; b.textContent = "获取配置中…";
    const r = A ? await call("SelectOVPNNode", b.dataset.ovpn) : null;
    if (A && r === undefined) { fetchMeshNodes(); return; }
    if (!A && meshNodes) meshNodes.ovpn.forEach((n) => { n.selected = n.inboundId === b.dataset.ovpn; });
    toast("已切换 OpenVPN 节点，daemon 正在重连");
    fetchMeshNodes(); refresh();
  });
  document.querySelectorAll("[data-ovpn-off]").forEach((b) => b.onclick = async () => {
    if (A) await call("SelectOVPNNode", "");
    if (!A && meshNodes) meshNodes.ovpn.forEach((n) => { n.selected = false; });
    toast("OpenVPN 已停用");
    fetchMeshNodes(); refresh();
  });
}

/* RD settings */
let rdCfg = { allowHost: false, consentMode: "confirm" };
// Daemon-reported sync failure (snapshot.rdSyncError): the panel
// rejected the settings on the card, so what it shows is NOT
// what the panel believes. Show the panel's reason verbatim.
function paintRDSync() {
  const row = $("rdSyncRow");
  if (!row) return;
  const syncErr = (snap && snap.rdSyncError) || "";
  row.style.display = syncErr ? "" : "none";
  if (syncErr) $("rdSyncErr").textContent = syncErr;
  paintRDPerm();
}
// macOS TCC guidance: capture/injection run in the user-session
// host agent, so the grant target is that binary path from the
// snapshot, NOT this app. Shown only while hosting is on and a grant is
// missing; the daemon re-probes every 15 s, so it clears itself
// after the user grants.
function paintRDPerm() {
  const row = $("rdPermRow");
  if (!row || !snap) return;
  const missing = [];
  if (snap.rdPermSupported && rdCfg.allowHost) {
    if (!snap.rdScreenRecording) missing.push("屏幕录制");
    if (!snap.rdAccessibility) missing.push("辅助功能");
  }
  row.style.display = missing.length ? "" : "none";
  if (!missing.length) return;
  $("rdPermHint").textContent = "缺" + missing.join("、") + "权限，被控画面/键鼠会被系统拦下。在系统设置里给被控宿主进程 " + (snap.rdPermSubject || "/usr/local/bin/polaris-client") + " 授权（用户会话 LaunchAgent，不是给本应用），授权后约 15 秒自动刷新。";
  $("btnPermScreen").style.display = snap.rdScreenRecording ? "none" : "";
  $("btnPermAccess").style.display = snap.rdAccessibility ? "none" : "";
}
$("btnPermScreen").onclick = async () => { if (A) await call("OpenRDSettingsPane", "screen"); };
$("btnPermAccess").onclick = async () => { if (A) await call("OpenRDSettingsPane", "accessibility"); };
let rdPanel = null; // panel's view: {hasAccessPassword, tempCodeExpiresAt}
let rdTempCode = "";
async function loadRD() {
  const c = A ? await call("RDConfig") : rdCfg;
  if (c) rdCfg = c;
  $("rdStat").textContent = rdCfg.allowHost ? "本机可被控 · " + rdCfg.consentMode : "本机不可被控";
  $("swAllow").classList.toggle("on", !!rdCfg.allowHost);
  $("swPermInput").classList.toggle("on", rdCfg.allowInput !== false);
  $("swPermClip").classList.toggle("on", rdCfg.allowClipboard !== false);
  $("swPermFile").classList.toggle("on", rdCfg.allowFile !== false);
  paintRDSync();
  if (A) { const r = await call("RDPanelSettings"); rdPanel = r && r.settings ? r.settings : null; }
  paintRDCred();
  paintReceived();
}
async function paintReceived() {
  const list = A ? await call("RDReceivedFiles") : [];
  const card = $("recvCard");
  if (!card) return;
  if (!list || !list.length) { card.style.display = "none"; return; }
  card.style.display = "";
  $("recvList").innerHTML = list.slice(0, 8).map((f) => {
    const name = f.path.split(/[\\/]/).pop();
    const kb = f.size >= 1048576 ? (f.size / 1048576).toFixed(1) + " MB" : Math.max(1, Math.round(f.size / 1024)) + " KB";
    return `<div class="kv"><span class="k">${esc(name)}</span><span class="v muted">${kb} · ${new Date(f.at * 1000).toLocaleString()}</span></div>`;
  }).join("");
}
function paintRDCred() {
  const box = $("rdCredRow");
  if (!box) return;
  if (rdCfg.consentMode === "password") {
    const st = rdPanel ? (rdPanel.hasAccessPassword ? "已设置" : "尚未设置——不设密码对方无法通过校验") : "";
    box.innerHTML = `<div class="kv"><span class="k">无人值守密码<small>${esc(st)}</small></span>
      <span class="v" style="display:flex;gap:8px;align-items:center">
      <input id="rdPwInput" class="txt" type="password" placeholder="设置/修改密码" autocomplete="off" style="width:170px">
      <button class="btn small" id="btnRDPw">保存密码</button></span></div>`;
    $("btnRDPw").onclick = async () => {
      const pw = $("rdPwInput").value;
      if (!pw) { toast("先输入密码"); return; }
      if (A) { const r = await call("SetRDAccessPassword", pw); if (r === undefined) return; }
      else if (rdPanel) rdPanel.hasAccessPassword = true;
      toast("无人值守密码已保存到面板"); loadRD();
    };
  } else if (rdCfg.consentMode === "tempcode") {
    const expAt = rdPanel && rdPanel.tempCodeExpiresAt ? new Date(rdPanel.tempCodeExpiresAt).getTime() : 0;
    const remain = expAt ? Math.max(0, ((expAt - Date.now()) / 1000) | 0) : 0;
    const exp = expAt && remain > 0 ? "剩余 " + fmtDur(remain) + "（至 " + new Date(expAt).toLocaleTimeString() + "）" : (expAt ? "已过期，重新生成" : "尚未生成");
    box.innerHTML = `<div class="kv"><span class="k">临时验证码<small>${esc(exp)}</small></span>
      <span class="v" style="display:flex;gap:8px;align-items:center">
      ${rdTempCode ? `<b class="mono" style="font-size:18px;letter-spacing:3px">${esc(rdTempCode)}</b>` : ""}
      <button class="btn small" id="btnRDTemp">${expAt && remain > 0 ? "刷新验证码" : "生成新验证码"}</button></span></div>`;
    $("btnRDTemp").onclick = async () => {
      if (A) { const code = await call("SetRDTempCode"); if (!code) return; rdTempCode = code; }
      else rdTempCode = String(Math.floor(100000 + Math.random() * 900000));
      toast("临时验证码已生成（10 分钟内有效）"); loadRD();
    };
  } else {
    box.innerHTML = "";
  }
}
wireSwitch("swPermInput", () => rdCfg.allowInput !== false, async (v) => { rdCfg.allowInput = v; await call("SetRDPermissions", v, rdCfg.allowClipboard !== false, rdCfg.allowFile !== false); toast(v ? "已允许键鼠控制" : "已禁用键鼠控制（对方仅可观看）"); });
wireSwitch("swPermClip", () => rdCfg.allowClipboard !== false, async (v) => { rdCfg.allowClipboard = v; await call("SetRDPermissions", rdCfg.allowInput !== false, v, rdCfg.allowFile !== false); toast(v ? "已允许剪贴板同步" : "已禁用剪贴板同步"); });
wireSwitch("swPermFile", () => rdCfg.allowFile !== false, async (v) => { rdCfg.allowFile = v; await call("SetRDPermissions", rdCfg.allowInput !== false, rdCfg.allowClipboard !== false, v); toast(v ? "已允许文件传输" : "已禁用文件传输"); });
wireSwitch("swAllow", () => rdCfg.allowHost, async (v) => { rdCfg.allowHost = v; await call("SetRDConfig", v, rdCfg.consentMode); toast(v ? "已开启，几秒内同步到面板" : "已关闭，几秒内同步到面板"); loadRD(); });
wireSeg("consentSeg", () => rdCfg.consentMode, async (m) => {
  rdCfg.consentMode = m;
  await call("SetRDConfig", rdCfg.allowHost, m);
  // The panel rejects unattended mode until a password exists
  // (400, retried by the daemon) — say so now and point at the
  // password row that just appeared, instead of failing silently.
  if (m === "password" && rdPanel && !rdPanel.hasAccessPassword) {
    toast("无人值守需要先设置访问密码：在下方保存密码后自动同步");
  }
  loadRD();
});

/* account */
$("btnLogin").onclick = async () => {
  const p = $("inPanel").value.trim(), n = $("inName").value.trim();
  if (!p || !n) { toast("先填面板地址和设备名"); return; }
  await call("SavePanelURL", p);
  await call("EnrollBrowser", p, n);
  $("enrollStat").textContent = "已打开浏览器，等待授权…";
};
document.querySelectorAll("#segLoginMethod button").forEach((b) => {
  b.onclick = () => {
    document.querySelectorAll("#segLoginMethod button").forEach((x) => x.classList.toggle("on", x === b));
    $("paneEmail").style.display = b.dataset.m === "email" ? "" : "none";
    $("panePassword").style.display = b.dataset.m === "password" ? "" : "none";
  };
});
function loginBase() {
  const p = $("inPanel").value.trim(), n = $("inName").value.trim();
  if (!p || !n) { toast("先填面板地址和设备名"); return null; }
  return { p, n };
}
$("btnPwLogin").onclick = async () => {
  const b = loginBase(); if (!b) return;
  const u = $("inUser").value.trim(), pw = $("inPass").value;
  if (!u || !pw) { toast("用户名和密码都要填"); return; }
  await call("SavePanelURL", b.p);
  await call("EnrollDirectPassword", b.p, b.n, u, pw);
  $("enrollStat").textContent = "登录中…";
};
$("btnMailSend").onclick = async () => {
  const b = loginBase(); if (!b) return;
  const e = $("inEmail").value.trim();
  if (!e) { toast("先填邮箱"); return; }
  await call("SavePanelURL", b.p);
  await call("EnrollDirectEmailSend", b.p, e);
  $("enrollStat").textContent = "发送验证码中…";
};
$("btnMailLogin").onclick = async () => {
  const b = loginBase(); if (!b) return;
  const e = $("inEmail").value.trim(), c = $("inMailCode").value.trim();
  if (!e || !c) { toast("邮箱和验证码都要填"); return; }
  await call("EnrollDirectEmailLogin", b.p, b.n, e, c);
  $("enrollStat").textContent = "登录中…";
};
$("btnCode").onclick = async () => {
  const p = $("inPanel").value.trim(), n = $("inName").value.trim(), c = $("inCode").value.trim();
  if (!p || !n || !c) { toast("面板地址、设备名、登记码都要填"); return; }
  await call("EnrollCode", p, n, c);
  $("enrollStat").textContent = "登记中…";
};

/* kernels */
async function loadKernels() {
  const card = $("kernelCard");
  if (!card) return;
  const list = A ? await call("Kernels") : [
    { name: "sing-box", version: "1.13.5", status: "installed", detail: "sing-box version 1.13.5" },
    { name: "WireGuard", version: "0.0.20250522", status: "builtin", detail: "wireguard-go 已编译进 daemon" },
    { name: "OpenVPN", version: "", status: "missing", detail: "未检测到" },
    { name: "FFmpeg", version: "8.1.4", status: "missing", detail: "远控抓屏需要；未安装时首次被控会自动下载钉版构建" },
  ];
  const label = { installed: "已安装", builtin: "内置", missing: "未安装" };
  const btnFor = (k) => {
    if (k.name === "sing-box" && k.status === "installed") return ' <button class="btn" id="btnResetSingBox">重新下载</button>';
    if (k.name === "sing-box" && k.status === "missing") return ' <button class="btn" id="btnInstallSingBox">安装</button>';
    if (k.name === "OpenVPN" && k.status === "missing") return ' <button class="btn" id="btnInstallOpenVPN">安装</button>';
    if (k.name === "FFmpeg" && k.status === "missing") return ' <button class="btn" id="btnInstallFFmpeg">安装</button>';
    if (k.name === "WireGuard") return ' <button class="btn" id="btnInstallWG">安装官方应用</button>';
    return "";
  };
  card.innerHTML = list.map((k) => `<div class="kv"><span class="k">${k.name}${k.version ? " " + k.version : ""}<small>${k.detail}</small></span><span class="v">${label[k.status] || k.status}${btnFor(k)}</span></div>`).join("");
  const wireInstall = (id, method, doneMsg) => {
    const b = $(id);
    if (!b) return;
    b.onclick = async () => {
      b.disabled = true; b.textContent = "安装中…";
      try { const r = await call(method); toast(typeof r === "string" && r ? r : doneMsg); } catch (e) { toast(e.message || "安装失败"); }
      loadKernels();
    };
  };
  wireInstall("btnInstallSingBox", "InstallSingBox", "sing-box 已安装");
  wireInstall("btnInstallOpenVPN", "InstallOpenVPN", "OpenVPN 已安装");
  wireInstall("btnInstallFFmpeg", "InstallFFmpeg", "FFmpeg 已安装");
  wireInstall("btnInstallWG", "InstallWireGuard", "");
  const b = $("btnResetSingBox");
  if (b) b.onclick = async () => {
    if (!(await appConfirm("删除已下载的 sing-box？daemon 下次启动代理时重新下载官方版本。"))) return;
    await call("ResetSingBox");
    toast("已删除，重启代理后自动重新下载");
    loadKernels();
  };
}

/* settings */
function applyTheme() {
  const t = settings ? settings.theme : "system";
  const dark = t === "dark" || (t === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
}
async function loadSettings() {
  settings = A ? await call("Settings") : { autoStart: true, closeToTray: true, theme: "system", trayStatus: true, autoCheckUpdate: true };
  loadKernels();
  applyTheme();
  paintSettings();
}
async function saveSettings() { await call("SaveSettings", settings); applyTheme(); }
let paintSettings = () => {};
paintSettings = () => {
  if (!settings) return;
  $("swAutoStart").classList.toggle("on", !!settings.autoStart);
  $("swTray").classList.toggle("on", !!settings.trayStatus);
  $("swUpd").classList.toggle("on", !!settings.autoCheckUpdate);
  document.querySelectorAll("#segClose button").forEach((b) => b.classList.toggle("on", (b.dataset.m === "tray") === !!settings.closeToTray));
  document.querySelectorAll("#segTheme button").forEach((b) => b.classList.toggle("on", b.dataset.m === settings.theme));
};
$("swAutoStart").onclick = async () => { settings.autoStart = !settings.autoStart; await saveSettings(); paintSettings(); };
$("swTray").onclick = async () => { settings.trayStatus = !settings.trayStatus; await saveSettings(); paintSettings(); };
$("swUpd").onclick = async () => { settings.autoCheckUpdate = !settings.autoCheckUpdate; await saveSettings(); paintSettings(); };
document.querySelectorAll("#segClose button").forEach((b) => b.onclick = async () => { settings.closeToTray = b.dataset.m === "tray"; await saveSettings(); paintSettings(); });
document.querySelectorAll("#segTheme button").forEach((b) => b.onclick = async () => { settings.theme = b.dataset.m; await saveSettings(); paintSettings(); });
$("btnCheckUpd").onclick = () => $("umUpdate").onclick();
let updTimer = null;
async function paintUpdateInfo() {
  if (!A) return;
  const info = await call("UpdateInfo");
  if (!info) return;
  $("updLatest").textContent = info.available ? ("有新版本 " + info.latest) : "已是最新";
  $("btnDoUpdate").style.display = info.available ? "" : "none";
}
$("btnDoUpdate").onclick = async () => {
  await call("RequestUpdate");
  $("btnDoUpdate").style.display = "none";
  $("updProg").textContent = "已提交更新请求，等待后台处理…";
  clearInterval(updTimer);
  updTimer = setInterval(async () => {
    const st = await call("UpdateStatus");
    if (!st) return;
    const txt = { requested: "已提交更新请求…", downloading: "正在下载更新…", installing: "正在安装…" }[st.state];
    if (txt) { $("updProg").textContent = txt; return; }
    if (st.state === "done") { $("updProg").textContent = st.detail ? (st.detail + "（" + (st.version || "") + "）") : "更新完成"; clearInterval(updTimer); paintUpdateInfo(); return; }
    if (st.state === "failed") { $("updProg").textContent = "更新失败：" + (st.detail || "未知错误"); clearInterval(updTimer); paintUpdateInfo(); return; }
  }, 2000);
};

/* boot */
(async () => {
  const url = A ? await call("PanelURL") : MOCK.panelURL;
  if (url) $("inPanel").value = url;
  $("inName").value = "home-pc";
  const ver = A ? await call("Version") : "v0.1.4";
  $("setVer").textContent = ver; $("umVer").textContent = ver;
  paintUpdateInfo();
  const dir = A ? await call("DataDir") : "~/Library/Application Support/PolarisClient";
  $("setDir").textContent = dir;
  await loadSettings();
  await loadRD();
  await refresh();
  await refreshHosts();
  setInterval(refresh, 3000);
  setInterval(refreshHosts, 15000);
  fetchMeshNodes();
  setInterval(fetchMeshNodes, 30000);
})();
