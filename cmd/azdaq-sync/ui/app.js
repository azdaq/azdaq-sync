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

// 数据共享说明. Version 1 (config.go termsVersion): raise the number there when this
// changes in substance, so everyone is asked again.
var TERMS =
  '<ul class="checks">' +
  '<li><b>只读 3 个插件存档</b>，不碰游戏</li>' +
  '<li><b>只传物价</b>和一个匿名代号，不传密码、角色名、卖家名</li>' +
  '<li><b>数据公开免费</b>，随时可以暂停或退出</li>' +
  '</ul>';
var TERMS_FULL =
  '<p class="lead"><b>艾斯达克</b>（azdaq.cn）是玩家自发的免费物价观察站，致力于让艾泽拉斯的拍卖行物价公开透明：帮大家看清行情、合理定价，少花冤枉金币。</p>' +
  '<p><b>一、读取什么</b>：只读取你电脑上魔兽世界存档文件夹（WTF）里这 3 个插件的存档：<b>AZDAQ、Auctionator、DungeonsForever</b>。不读其他文件，不读游戏内存，不修改游戏。</p>' +
  '<p><b>二、上传什么</b>：拍卖行扫描结果，即物品的<b>价格、数量、名称和说明文字</b>，以及市场（服务器）、阵营、扫描时间；另有一个在本机加密的角色代号，用来区分不同扫描者，无法还原成角色名。</p>' +
  '<p><b>三、不上传什么</b>：密码、角色名、卖家名字、聊天、背包、金币余额等其他任何游戏数据。登录在网页上完成，本程序不接触密码。</p>' +
  '<p><b>四、用来做什么</b>：和其他玩家分享的数据汇总，生成艾斯达克网站上公开的物价 K 线、指数和涨跌榜，免费给所有玩家查看。数据不出售，不做商业用途；明显异常的数据会被剔除。</p>' +
  '<p><b>五、你可以随时退出</b>：在本程序里暂停或退出登录；在网站「贡献数据」页删除上传凭证；需要删除已上传的数据，可通过网站上的联系方式找我们。</p>' +
  '<p><b>六、提醒</b>：本程序是免费开源的非官方工具，与暴雪娱乐、网易无关联。第三方插件和工具的使用以游戏官方规则为准，请自行留意相关公告。</p>';

var STATUS = {
  "need-terms": { dot: "warn", title: "请先同意数据共享说明", msg: "同意后开始上传。" },
  "need-login": { dot: "warn", title: "还没有登录", msg: "登录后开始上传。" },
  "no-game": { dot: "bad", title: "没找到游戏文件夹", msg: "请到“设置”里选一下游戏的位置。" },
  "paused": { dot: "", title: "已暂停", msg: "不读取，不上传。" },
  "watching": { dot: "ok", title: "运行中", msg: "游戏里扫描后 /reload，这里自动上传。" },
  "uploading": { dot: "busy", title: "正在上传…" },
  "retrying": { dot: "warn", title: "上传失败，稍后自动重试" }
};

function render(st) {
  last = st;
  var s = STATUS[st.status] || { dot: "", title: st.status };
  $("dot").className = "dot" + (s.dot ? " " + s.dot : "");
  $("statusTitle").textContent = s.title;
  $("statusMsg").textContent = (st.status === "no-game" ? "" : st.message) || s.msg || "";
  $("facts").innerHTML = st.lastUpload ? "上次上传 " + esc(ago(st.lastUpload)) + " · 本次运行共 <b>" + st.totals.new + "</b> 次新扫描" : "";
  $("syncBtn").disabled = !st.loggedIn || st.paused || st.status === "uploading";
  $("pauseBtn").textContent = st.paused ? "继续同步" : "暂停";
  $("pauseBtn").disabled = !st.loggedIn;
  $("statusCard").hidden = !st.termsOk;
  renderTerms(st);
  renderAccount(st);
  renderAddon(st);
  renderUpdate(st);

  var nFiles = st.files ? st.files.length : 0, app = st.gameApp || "Wow.exe", tray = st.tray || "系统托盘";
  $("wtfNow").textContent = st.wtf ? st.wtf + (st.wtfSetting ? "" : "（自动找到）") + " · " + (nFiles ? nFiles + " 个存档文件" : "还没有存档，扫描后 /reload 一次")
    : (st.canPick ? "没找到。点“选择 " + app + "…”，指到游戏安装文件夹里的 " + app + "。" : "没找到。请填游戏安装位置。");
  $("wtfPick").hidden = !st.canPick;
  $("wtfPick").textContent = "选择 " + app + "…";
  $("autostartText").textContent = "开机自动启动（只在" + tray + "运行）";
  $("trayNote").textContent = "关闭窗口后在" + tray + "继续运行";
  if (!wtfDirty && document.activeElement !== $("wtfInput")) $("wtfInput").value = st.wtfSetting || "";
  var pr = st.prices || {};
  $("prices").checked = !!pr.on;
  $("pricesNow").textContent = !pr.on ? "已关闭：插件只显示你自己扫描到的价格。"
    : !pr.ready ? "需要 0.5.0 以上的插件。装好或更新插件后自动开始。"
    : pr.at ? "已写入 " + pr.items + " 件物品的价格，约每 30 分钟更新。游戏里 /reload 后生效。"
    : "还没写入：进一次游戏再退出（或 /reload），让程序知道你在哪个服务器。";
  $("autostartRow").hidden = st.autostart === null;
  if (st.autostart !== null) $("autostart").checked = !!st.autostart;

  var log = st.log || [];
  $("log").innerHTML = log.length ? log.slice().reverse().map(function (l) {
    return '<li><time>' + clock(l.t) + '</time><span class="' + esc(l.kind) + '">' + esc(l.text) + "</span></li>";
  }).join("") : '<li class="empty">还没有动态。</li>';
  $("ver").textContent = "版本 " + st.version + (st.update && st.update.latest && !st.update.available ? " · 已是最新" : "");
}

/* ---------- updating the program itself ---------- */
var updateKey = "", updateErr = "", updating = false;
function renderUpdate(st) {
  var u = st.update || {}, card = $("updateCard");
  card.hidden = !u.available && !updating;
  if (card.hidden || updating) return;
  var key = [u.latest, updateErr].join("|");
  if (key === updateKey) return;
  updateKey = key;
  card.innerHTML = '<div class="acct"><p>同步程序有新版 <b>' + esc(u.latest) + "</b>（现在是 " + esc(u.current) + '）</p><button class="btn" data-update="1">更新程序</button></div>' +
    (updateErr ? '<p class="err">' + esc(updateErr) + "</p>" : "");
}

/* ---------- the game addon: install / update ---------- */
// newer reports whether version a ("0.4.2") is after b. Anything unreadable counts as older.
function newer(a, b) {
  var x = String(a).split("."), y = String(b).split(".");
  for (var i = 0; i < Math.max(x.length, y.length); i++) {
    var m = parseInt(x[i], 10) || 0, n = parseInt(y[i], 10) || 0;
    if (m !== n) return m > n;
  }
  return false;
}
var addonKey = "", addonErr = "";
function renderAddon(st) {
  var a = st.addon || {}, card = $("addonCard");
  card.hidden = !a.folder;
  if (!a.folder) return;
  var key = [a.installed, a.latest, addonErr].join("|");
  if (key === addonKey) return;
  addonKey = key;
  var h;
  if (!a.installed) {
    h = '<div class="acct"><p>游戏里还没有艾斯达克插件。</p><button class="btn" data-addon="1">安装插件</button></div>';
  } else if (a.latest && newer(a.latest, a.installed)) {
    h = '<div class="acct"><p>插件 ' + esc(a.installed) + " → 有新版 <b>" + esc(a.latest) + '</b></p><button class="btn" data-addon="1">更新插件</button></div>';
  } else {
    h = '<div class="acct"><p class="who">插件 <b>' + esc(a.installed) + "</b>" + (a.latest ? " · 已是最新" : "") +
      '</p><button class="link" data-addon="1">重新安装</button></div>';
  }
  if (addonErr) h += '<p class="err">' + esc(addonErr) + "</p>";
  card.innerHTML = h;
}

/* ---------- 数据共享说明: agree before signing in ---------- */
function renderTerms(st) {
  var card = $("termsCard");
  card.hidden = !!st.termsOk;
  if (card.hidden) return;
  if (!$("termsBox").innerHTML) $("termsBox").innerHTML = TERMS;
  $("termsBtn").textContent = st.loggedIn ? "同意并继续同步" : "同意并登录";
  $("termsBtn").disabled = !$("termsAgree").checked;
}

var accountKey = "";
function renderAccount(st) {
  $("account").hidden = !st.termsOk && !st.loggedIn;   // the terms card has the sign-in button
  if ($("account").hidden) return;
  var key = [st.loggedIn, st.username, st.name, st.login && st.login.code, st.login && st.login.error].join("|");
  if (key === accountKey) return;   // do not rebuild buttons while the user is clicking them
  accountKey = key;
  var h;
  if (st.login) {
    h = st.login.error
      ? '<p class="err">' + esc(st.login.error) + '</p><div class="acts"><button class="btn" data-act="login">重新登录</button><button class="btn ghost" data-act="cancel">取消</button></div>'
      : '<p>在打开的网页里核对验证码，点“授权”：</p>' +
        '<div class="code" aria-label="验证码">' + esc(st.login.code.slice(0, 4) + " " + st.login.code.slice(4)) + "</div>" +
        '<div class="acts"><button class="btn ghost" data-open="login">重新打开网页</button><button class="btn ghost" data-act="cancel">取消</button></div>';
  } else if (st.loggedIn) {
    h = '<div class="acct"><p class="who"' + (st.name ? ' title="账号 ' + esc(st.username) + '"' : "") + '>' + (st.name ? "" : "账号 ") + '<b>' + esc(st.name || st.username || "（未知）") + '</b></p><button class="btn ghost" data-act="logout">退出登录</button></div>';
  } else {
    h = '<div class="acct"><p>在浏览器里登录</p><button class="btn" data-act="login">登录</button></div>';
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
var FIELD_NOTES = "mk 市场 · fx 阵营 · t 时间 · ob 角色代号（已加密）· it 物品：p 价格（铜）、q 数量 · meta 物品名称";
function renderPreview(p) {
  var h = "";
  if (p.problems && p.problems.length) h += '<p class="err">' + p.problems.map(esc).join("<br>") + "</p>";
  if (!p.scans) {
    h += "<p>现在没有可上传的扫描。游戏里扫描后 /reload 一次再看。</p>";
  } else {
    h += "<h4>会上传 " + p.scans + " 次扫描（服务器已有的会自动跳过）</h4><table><thead><tr><th>市场</th><th>阵营</th><th class=\"n\">扫描</th><th class=\"n\">物品价格</th><th>时间范围</th></tr></thead><tbody>" +
      p.groups.map(function (g) {
        return "<tr><td>" + esc(g.market) + "</td><td>" + esc(g.faction) + '</td><td class="n">' + g.scans + '</td><td class="n">' + g.items.toLocaleString("zh-CN") +
          "</td><td>" + dayTime(g.from) + (g.to !== g.from ? " → " + dayTime(g.to) : "") + "</td></tr>";
      }).join("") + "</tbody></table>";
    if (p.sample) {
      h += "<h4>最新一次扫描的原始内容（共 " + p.sampleOf.toLocaleString("zh-CN") + " 种物品，只列 3 种）</h4><pre>" +
        esc(JSON.stringify(p.sample, null, 2)) + '</pre><p class="note">' + FIELD_NOTES + "</p>";
    }
  }
  if (p.files && p.files.length) h += "<h4>读取的文件</h4><ul>" + p.files.map(function (f) { return "<li><code>" + esc(f) + "</code></li>"; }).join("") + "</ul>";
  $("preview").innerHTML = h;
}

/* ---------- tabs ---------- */
document.querySelector(".tabs").addEventListener("click", function (e) {
  var b = e.target.closest("[data-tab]"); if (!b) return;
  document.querySelectorAll(".tabs [data-tab]").forEach(function (t) {
    var on = t === b; t.setAttribute("aria-selected", on ? "true" : "false");
    $("page-" + t.dataset.tab).hidden = !on;
  });
});

/* ---------- wiring ---------- */
document.addEventListener("click", function (e) {
  var o = e.target.closest("[data-open]");
  if (o) { call("POST", "/api/open", { target: o.dataset.open }).catch(function (err) { toast(err.message); }); return; }
  var up = e.target.closest("[data-update]");
  if (up) {
    updating = true; updateErr = "";
    $("updateCard").innerHTML = "<p>正在下载并核对新版本，完成后程序会自动重启…</p>";
    call("POST", "/api/update").then(function (r) {
      $("updateCard").innerHTML = "<p>已更新到 " + esc(r.version) + "，新窗口马上打开，这个窗口可以关掉。</p>";
      setTimeout(function () { window.close(); }, 2500);
    }).catch(function (err) { updating = false; updateErr = err.message; updateKey = ""; refresh(); });
    return;
  }
  var ad = e.target.closest("[data-addon]");
  if (ad) {
    ad.disabled = true; ad.textContent = "正在安装…"; addonErr = "";
    call("POST", "/api/addon/install").then(function (st) {
      addonKey = ""; render(st);
      toast("插件 " + st.addon.installed + " 已装好，重启游戏后生效。");
    }).catch(function (err) { addonErr = err.message; addonKey = ""; refresh(); });
    return;
  }
  var a = e.target.closest("[data-act]");
  if (!a) return;
  a.disabled = true;
  var p = a.dataset.act === "login" ? call("POST", "/api/login")
    : a.dataset.act === "cancel" ? call("POST", "/api/login/cancel")
    : call("POST", "/api/logout");
  accountKey = "";
  act(p).then(function () { a.disabled = false; });
});
$("termsAgree").addEventListener("change", function () { $("termsBtn").disabled = !this.checked; });
$("termsBtn").addEventListener("click", function () {
  var b = $("termsBtn"), signIn = !(last && last.loggedIn);
  b.disabled = true;
  call("POST", "/api/terms").then(function (st) {
    accountKey = ""; render(st);
    return signIn ? act(call("POST", "/api/login")) : toast("已同意，开始同步。");
  }).catch(function (e) { toast(e.message); b.disabled = false; });
});
$("termsRead").innerHTML = TERMS;
// "数据共享说明" opens the full text under the summary it sits next to.
document.addEventListener("click", function (e) {
  var b = e.target.closest("[data-terms]");
  if (!b) return;
  var box = $(b.getAttribute("data-terms"));
  if (!box.innerHTML) box.innerHTML = TERMS_FULL;
  box.hidden = !box.hidden;
  b.textContent = box.hidden ? "完整条款" : "收起";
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
$("wtfPick").addEventListener("click", function () {
  var b = $("wtfPick"); b.disabled = true; $("settingsErr").hidden = true;
  call("POST", "/api/pick").then(function (st) { wtfDirty = false; render(st); })
    .catch(function (e) { $("settingsErr").textContent = e.message; $("settingsErr").hidden = false; })
    .then(function () { b.disabled = false; });
});
$("wtfInput").addEventListener("keydown", function (e) { if (e.key === "Enter") saveWTF(); });
$("prices").addEventListener("change", function () { act(call("POST", "/api/settings", { prices: $("prices").checked })); });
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

// Fixed window size (shell_windows.go windowW/H): the program also takes away the resize
// border; if the window gets resized anyway (keyboard, snap layouts), put it back.
// (In a normal browser tab resizeTo does nothing, so this is harmless there.)
var WIN_W = 440, WIN_H = 600, sizeTimer = 0;
function keepSize() {
  if (window.outerWidth === WIN_W && window.outerHeight === WIN_H) return;
  try { window.resizeTo(WIN_W, WIN_H); } catch (e) {}
}
keepSize();
window.addEventListener("resize", function () { clearTimeout(sizeTimer); sizeTimer = setTimeout(keepSize, 150); });

refresh();
setInterval(refresh, 1500);
