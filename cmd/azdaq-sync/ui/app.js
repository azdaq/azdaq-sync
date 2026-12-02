// The window of 艾斯达克同步. It only talks to the program on this computer (same origin).
"use strict";

var $ = function (id) { return document.getElementById(id); };
var last = null;        // latest state from the program
var wtfDirty = false;   // the user is typing a folder: do not overwrite the box
var previewOpen = false;

function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
    return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
  });
}
function pad(n) { return String(n).padStart(2, "0"); }
function clock(t) { var d = new Date(t * 1000); return pad(d.getHours()) + ":" + pad(d.getMinutes()); }
function dayTime(t) { var d = new Date(t * 1000); return pad(d.getMonth() + 1) + "-" + pad(d.getDate()) + " " + clock(t); }
function ago(t) {
  var s = Math.max(0, Math.round(Date.now() / 1000 - t));
  if (s < 60) return "刚刚";
  if (s < 3600) return Math.floor(s / 60) + " 分钟前";
  if (s < 86400) return Math.floor(s / 3600) + " 小时前";
  return dayTime(t);
}

function call(method, path, body) {
  var opt = { method: method, credentials: "same-origin", headers: { "X-AZDAQ-UI": "1" } };
  if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
  return fetch(path, opt).then(function (r) {
    return r.text().then(function (t) {
      var data = null;
      try { data = t ? JSON.parse(t) : null; } catch (e) {}
      if (!r.ok) throw new Error((data && data.error) || ("操作失败（" + r.status + "）"));
      return data;
    });
  });
}

var toastTimer = 0;
function toast(msg) {
  var t = $("toast"); t.textContent = msg; t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(function () { t.hidden = true; }, 3200);
}

var STATUS = {
  "need-login": { dot: "warn", title: "还没有登录", msg: "登录后才会开始上传。" },
  "no-game": { dot: "bad", title: "没有找到游戏文件夹" },
  "paused": { dot: "", title: "已暂停", msg: "暂停期间不读取、不上传任何数据。" },
  "watching": { dot: "ok", title: "运行中，正在等游戏保存数据", msg: "在游戏里扫描拍卖行后 /reload 或下线，这里会自动上传。" },
  "uploading": { dot: "busy", title: "正在上传…" },
  "retrying": { dot: "warn", title: "上传失败，稍后自动重试" }
};

function render(st) {
  last = st;
  var s = STATUS[st.status] || { dot: "", title: st.status };
  $("dot").className = "dot" + (s.dot ? " " + s.dot : "");
  $("statusTitle").textContent = s.title;
  $("statusMsg").textContent = st.message || s.msg || "";
  $("lastUpload").textContent = st.lastUpload ? ago(st.lastUpload) + " · " + st.lastResult : "—";
  $("sumNew").textContent = st.totals.new;
  $("syncBtn").disabled = !st.loggedIn || st.paused || st.status === "uploading";
  $("pauseBtn").textContent = st.paused ? "继续同步" : "暂停";
  $("pauseBtn").disabled = !st.loggedIn;
  renderAccount(st);

  $("wtfNow").textContent = st.wtf ? "正在使用：" + st.wtf + (st.wtfSetting ? "" : "（自动找到）") : "还没有找到。请填上游戏安装位置，例如 D:\\World of Warcraft";
  if (!wtfDirty && document.activeElement !== $("wtfInput")) $("wtfInput").value = st.wtfSetting || "";
  $("wtfFiles").textContent = st.wtf ? (st.files && st.files.length ? "找到 " + st.files.length + " 个存档文件：" + st.files.join("、")
    : "这个文件夹里还没有存档文件：在游戏里扫描拍卖行后 /reload 一次就会出现。") : "";
  $("autostartRow").hidden = st.autostart === null;
  if (st.autostart !== null) $("autostart").checked = !!st.autostart;

  var log = st.log || [];
  $("log").innerHTML = log.length ? log.slice().reverse().map(function (l) {
    return '<li><time>' + clock(l.t) + '</time><span class="' + esc(l.kind) + '">' + esc(l.text) + "</span></li>";
  }).join("") : '<li class="empty">还没有动态。</li>';
  $("ver").textContent = "版本 " + st.version;
}

var accountKey = "";
function renderAccount(st) {
  var key = [st.loggedIn, st.username, st.login && st.login.code, st.login && st.login.error].join("|");
  if (key === accountKey) return;   // do not rebuild buttons while the user is clicking them
  accountKey = key;
  var h;
  if (st.login) {
    h = st.login.error
      ? '<p class="err">' + esc(st.login.error) + '</p><div class="acts"><button class="btn" data-act="login">重新登录</button><button class="btn ghost" data-act="cancel">取消</button></div>'
      : '<p>已经在浏览器里打开艾斯达克的确认页。请在那里登录，核对下面的验证码，然后点“授权”。</p>' +
        '<div class="code" aria-label="验证码">' + esc(st.login.code.slice(0, 4) + " " + st.login.code.slice(4)) + "</div>" +
        '<div class="acts"><button class="btn ghost" data-open="login">重新打开确认页</button><button class="btn ghost" data-act="cancel">取消</button></div>' +
        '<p class="note">本程序不会要你输入密码。验证码 10 分钟内有效。</p>';
  } else if (st.loggedIn) {
    h = '<div class="acct"><p class="who">已登录：<b>' + esc(st.username || "（未知账号）") + '</b></p><button class="btn ghost" data-act="logout">退出登录</button></div>' +
      '<p class="note">上传的数据记在这个账号名下。想让这台电脑彻底失去上传权限，请到网站“上传数据”页删除上传口令。</p>';
  } else {
    h = '<div class="acct"><p>用艾斯达克账号登录后开始上传。没有账号可以在打开的网页里免费注册，只需要用户名和密码。</p>' +
      '<button class="btn" data-act="login">登录</button></div>' +
      '<p class="note">点“登录”会打开浏览器，在艾斯达克网站上完成；本程序不会看到你的密码。</p>';
  }
  $("account").innerHTML = h;
}

function refresh() {
  return call("GET", "/api/state").then(render).catch(function () {
    $("dot").className = "dot bad";
    $("statusTitle").textContent = "程序已经退出";
    $("statusMsg").textContent = "请重新运行艾斯达克同步，然后关闭这个窗口。";
  });
}

function act(promise) { return promise.then(function (st) { if (st) render(st); else return refresh(); }).catch(function (e) { toast(e.message); }); }

/* ---------- preview ---------- */
var FIELD_NOTES = "v 格式版本 · id 这次扫描的编号 · mk 市场 · fx 阵营 · t 扫描时间 · src 来源插件 · ob 角色代号（加密后）· it 物品（p 最低一口价、r 参考价、q 挂单数量、d 各价位的数量；价格单位是铜）· meta 物品名称、品质、分类和鼠标提示";
function renderPreview(p) {
  var h = "";
  if (p.problems && p.problems.length) h += '<p class="err">' + p.problems.map(esc).join("<br>") + "</p>";
  if (!p.scans) {
    h += "<p>现在没有可以上传的扫描。在游戏里扫描拍卖行，然后 /reload 一次，再回来看。</p>";
  } else {
    h += "<h4>会上传 " + p.scans + " 次扫描（服务器已有的会自动跳过）</h4><table><thead><tr><th>市场</th><th>阵营</th><th class=\"n\">扫描</th><th class=\"n\">物品价格</th><th>时间范围</th></tr></thead><tbody>" +
      p.groups.map(function (g) {
        return "<tr><td>" + esc(g.market) + "</td><td>" + esc(g.faction) + '</td><td class="n">' + g.scans + '</td><td class="n">' + g.items.toLocaleString("zh-CN") +
          "</td><td>" + dayTime(g.from) + (g.to !== g.from ? " → " + dayTime(g.to) : "") + "</td></tr>";
      }).join("") + "</tbody></table>";
    if (p.sample) {
      h += "<h4>最新一次扫描的原始内容（共 " + p.sampleOf.toLocaleString("zh-CN") + " 种物品，这里只列前 3 种；鼠标提示文字略）</h4><pre>" +
        esc(JSON.stringify(p.sample, null, 2)) + '</pre><p class="note">' + FIELD_NOTES + "</p>";
    }
  }
  if (p.files && p.files.length) h += "<h4>读取的文件</h4><ul>" + p.files.map(function (f) { return "<li><code>" + esc(f) + "</code></li>"; }).join("") + "</ul>";
  $("preview").innerHTML = h;
}

/* ---------- wiring ---------- */
document.addEventListener("click", function (e) {
  var o = e.target.closest("[data-open]");
  if (o) { call("POST", "/api/open", { target: o.dataset.open }).catch(function (err) { toast(err.message); }); return; }
  var a = e.target.closest("[data-act]");
  if (!a) return;
  a.disabled = true;
  var p = a.dataset.act === "login" ? call("POST", "/api/login")
    : a.dataset.act === "cancel" ? call("POST", "/api/login/cancel")
    : call("POST", "/api/logout");
  accountKey = "";
  act(p).then(function () { a.disabled = false; });
});
$("syncBtn").addEventListener("click", function () { call("POST", "/api/sync").then(function () { toast("正在重新读取存档文件…"); setTimeout(refresh, 600); }).catch(function (e) { toast(e.message); }); });
$("pauseBtn").addEventListener("click", function () { act(call("POST", "/api/settings", { paused: !(last && last.paused) })); });
$("wtfInput").addEventListener("input", function () { wtfDirty = true; });
function saveWTF() {
  $("settingsErr").hidden = true;
  call("POST", "/api/settings", { wtf: $("wtfInput").value }).then(function (st) { wtfDirty = false; render(st); toast("已保存"); })
    .catch(function (e) { $("settingsErr").textContent = e.message; $("settingsErr").hidden = false; });
}
$("wtfSave").addEventListener("click", saveWTF);
$("wtfInput").addEventListener("keydown", function (e) { if (e.key === "Enter") saveWTF(); });
$("autostart").addEventListener("change", function () { act(call("POST", "/api/settings", { autostart: $("autostart").checked })); });
$("previewBtn").addEventListener("click", function () {
  previewOpen = !previewOpen;
  $("preview").hidden = !previewOpen;
  $("previewBtn").textContent = previewOpen ? "收起" : "查看将要上传的内容";
  if (!previewOpen) return;
  $("preview").innerHTML = "<p>正在读取存档文件…</p>";
  call("GET", "/api/preview").then(renderPreview).catch(function (e) { $("preview").innerHTML = '<p class="err">' + esc(e.message) + "</p>"; });
});
$("quitBtn").addEventListener("click", function () {
  if (!confirm("退出后不再自动上传，直到你再次运行艾斯达克同步。确定退出吗？")) return;
  call("POST", "/api/quit").then(function () { window.close(); refresh(); }).catch(function (e) { toast(e.message); });
});

// One window at a time: a newly opened window asks older ones to close.
try {
  var bc = new BroadcastChannel("azdaq-sync-window");
  bc.onmessage = function (e) {
    if (e.data !== "opened") return;
    window.close();
    document.title = "艾斯达克同步（已在新窗口打开）";
  };
  bc.postMessage("opened");
} catch (e) {}

refresh();
setInterval(refresh, 1500);
