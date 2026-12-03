/* widget.js — 扁鹊外部接入挂件（批次四百四十九）
 *
 * 形态：右下角小气泡 → 点开右侧对话面板。零依赖、零构建（单文件 + 一份 CSS），
 * 任何程序一个 <script> 就能挂上：
 *
 *   <script src="http://bianque:8990/widget.js" data-token="<接入 token>"></script>
 *
 * 能力：列工作流 → 跑一次工作流 → 同一条工作流里继续追问（二次提问）。
 * 鉴权：Bearer token（脚本标签的 data-token，或 window.BIANQUE_WIDGET_CONFIG.token）。
 *
 * ⭐ 为什么挂 **Shadow DOM**（实测踩出来的）：挂件是**嵌进别人的页面**的，宿主
 * 页面什么全局样式都可能有一——实测 `button { padding: 0 18px }` 直接漏进挂件，
 * 把发送按钮的内容盒压成 0 ⇒ 图标被挤没（看起来像「图标没画出来」）。
 * 只靠类名前缀挡不住（宿主可以写 `button {}`、`* {}`）⇒ 唯一彻底的隔离是
 * Shadow DOM：宿主的样式进不来，挂件的样式也出不去。
 *
 * 纪律：
 *   - 不引第三方库、不打点上报、不读写宿主页面（只挂自己的 DOM）；
 *   - 文本按「先转义再渲染」处理（平台正文含 Markdown，渲染面必须防注入）；
 *   - IME 期间回车不发送（中文输入法确认候选词 ≠ 发送）。
 */
(function () {
  "use strict";

  var script = document.currentScript;
  var cfg = readConfig(script);

  var state = {
    workflows: [],
    workflow: cfg.workflow || "",
    runId: "",
    lastEventId: 0,
    busy: false,
    streamAbort: null,
    unread: 0,
    timer: null,
    phase: "",
    startedAt: 0,
    stepNote: "",
  };

  // RUN_KEY 存「最近一次运行 id」：刷新页面后挂件能接回仍在跑的运行（否则面板
  // 回到空态、后端还在跑，用户再发一条就变成第二条运行——2026-11-25 实弹）。
  var RUN_KEY = "bq_widget_run";

  var dom = {};

  /* ── 配置 ───────────────────────────────────────────────────────── */

  function readConfig(el) {
    var out = { api: "", token: "", workflow: "", title: "扁鹊助手", position: "right", theme: "auto", autoOpen: false, greeting: "" };
    var g = window.BIANQUE_WIDGET_CONFIG || {};
    Object.keys(g).forEach(function (k) {
      out[k] = g[k];
    });
    if (el) {
      Object.keys(el.dataset || {}).forEach(function (k) {
        var key = k.replace(/-([a-z])/g, function (_, c) { return c.toUpperCase(); });
        out[key] = el.dataset[k];
      });
      if (!out.api && el.src) {
        out.api = el.src.replace(/\/[^/]*$/, "");
      }
    }
    out.api = (out.api || "").replace(/\/+$/, "");
    out.token = out.token || "";
    out.workflow = out.workflow || "";
    out.title = out.title || "扁鹊助手";
    out.position = out.position === "left" ? "left" : "right";
    out.theme = ["auto", "light", "dark"].indexOf(out.theme) >= 0 ? out.theme : "auto";
    out.autoOpen = out.autoOpen === true || out.autoOpen === "true" || out.autoOpen === "1";
    return out;
  }

  function apiUrl(path) {
    return cfg.api ? cfg.api + path : path;
  }

  function authHeaders() {
    var h = { Accept: "application/json" };
    if (cfg.token) {
      h.Authorization = "Bearer " + cfg.token;
    }
    return h;
  }

  /* ── DOM 小工具 ─────────────────────────────────────────────────── */

  function h(tag, className, text) {
    var e = document.createElement(tag);
    if (className) {
      e.className = className;
    }
    if (text !== undefined && text !== null) {
      e.textContent = text;
    }
    return e;
  }

  function icon(paths) {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.75");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    paths.forEach(function (d) {
      var p = document.createElementNS("http://www.w3.org/2000/svg", "path");
      p.setAttribute("d", d);
      svg.appendChild(p);
    });
    return svg;
  }

  var ICON = {
    bubble: ["M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"],
    close: ["M18 6 6 18", "m6 6 12 12"],
    send: ["m22 2-7 20-4-9-9-4Z", "M22 2 11 13"],
    spark: ["M12 3v3", "M12 18v3", "M5.6 5.6l2.1 2.1", "M16.3 16.3l2.1 2.1", "M3 12h3", "M18 12h3", "M5.6 18.4l2.1-2.1", "M16.3 7.7l2.1-2.1", "M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z"],
    bolt: ["M13 2 4.1 12.8a1 1 0 0 0 .8 1.6H11l-1 7.6 8.9-10.8a1 1 0 0 0-.8-1.6H12l1-7.6z"],
  };

  /* ── 渲染（文本先转义再拼装） ───────────────────────────────────── */

  function escapeHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function inlineMd(s) {
    return s
      .replace(/`([^`\n]+)`/g, "<code>$1</code>")
      .replace(/\*\*([^*\n]+)\*\*/g, "<strong>$1</strong>")
      .replace(/\n/g, "<br>");
  }

  function renderText(text) {
    var esc = escapeHtml(text);
    var parts = esc.split(/```/);
    var out = "";
    for (var i = 0; i < parts.length; i++) {
      if (i % 2 === 1) {
        var block = parts[i];
        var nl = block.indexOf("\n");
        var code = nl >= 0 ? block.slice(nl + 1) : block;
        out += "<pre><code>" + code.replace(/\n+$/, "") + "</code></pre>";
      } else {
        out += inlineMd(parts[i]);
      }
    }
    return out;
  }

  /* ── 骨架 ───────────────────────────────────────────────────────── */

  function mount() {
    // 宿主元素：挂在 light DOM 里但**不进样式作用域**（Shadow DOM 的样式不作用于
    // 宿主自身）⇒ 位置/层级样式放在 shadow 内的 .bq-widget 上；宿主只做零样式容器。
    var host = h("div");
    host.setAttribute("data-bianque-widget", "1");
    host.style.cssText = "all:initial;display:block;position:static;margin:0;padding:0;border:0;background:none;";
    var shadow = host.attachShadow({ mode: "open" });

    var root = h("div", "bq-widget");
    root.setAttribute("data-theme", cfg.theme);
    if (cfg.position === "left") {
      root.classList.add("bq-pos-left");
    }

    var bubble = h("button", "bq-bubble");
    bubble.type = "button";
    bubble.setAttribute("aria-label", "打开扁鹊助手");
    bubble.setAttribute("aria-expanded", "false");
    bubble.appendChild(icon(ICON.bubble));
    var badge = h("span", "bq-badge");
    badge.hidden = true;
    bubble.appendChild(badge);

    var panel = h("aside", "bq-panel");
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-label", cfg.title);
    panel.setAttribute("aria-modal", "false");

    // 头部
    var head = h("header", "bq-head");
    var headMain = h("div", "bq-head-main");
    var avatar = h("span", "bq-avatar");
    avatar.appendChild(icon(ICON.bolt));
    var titles = h("div");
    titles.appendChild(h("div", "bq-title", cfg.title));
    var sub = h("div", "bq-sub", "加载工作流…");
    titles.appendChild(sub);
    headMain.appendChild(avatar);
    headMain.appendChild(titles);
    var close = h("button", "bq-icon-btn");
    close.type = "button";
    close.setAttribute("aria-label", "收起助手");
    close.appendChild(icon(ICON.close));
    head.appendChild(headMain);
    head.appendChild(close);

    // 工作流选择
    var wf = h("div", "bq-workflow");
    var wfLabel = h("label", "", "工作流");
    wfLabel.setAttribute("for", "bq-wf-select");
    var select = document.createElement("select");
    select.id = "bq-wf-select";
    wf.appendChild(wfLabel);
    wf.appendChild(select);

    // 消息区
    var body = h("div", "bq-body");
    body.setAttribute("role", "log");
    body.setAttribute("aria-live", "polite");

    // 输入区
    var foot = h("div", "bq-foot");
    var composer = h("div", "bq-composer");
    var ta = document.createElement("textarea");
    ta.rows = 1;
    ta.placeholder = "描述你的问题…";
    ta.setAttribute("aria-label", "输入问题");
    var sendBtn = h("button", "bq-send");
    sendBtn.type = "button";
    sendBtn.setAttribute("aria-label", "发送");
    sendBtn.appendChild(icon(ICON.send));
    composer.appendChild(ta);
    composer.appendChild(sendBtn);
    foot.appendChild(composer);
    foot.appendChild(h("div", "bq-hint", "Enter 发送 · Shift+Enter 换行 · 同一工作流内可继续追问"));

    panel.appendChild(head);
    panel.appendChild(wf);
    panel.appendChild(body);
    panel.appendChild(foot);
    root.appendChild(bubble);
    root.appendChild(panel);
    shadow.appendChild(root);

    // 样式挂进 shadow（跨源时走绝对地址；<link> 不受 CORS 限制）。
    var link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = apiUrl("/widget.css");
    shadow.appendChild(link);

    document.body.appendChild(host);

    dom = {
      host: host,
      root: root,
      bubble: bubble,
      badge: badge,
      panel: panel,
      sub: sub,
      select: select,
      body: body,
      ta: ta,
      send: sendBtn,
      close: close,
    };

    bubble.addEventListener("click", function () {
      toggle();
    });
    close.addEventListener("click", function () {
      setOpen(false);
    });
    sendBtn.addEventListener("click", function () {
      send();
    });
    ta.addEventListener("keydown", onKeydown);
    ta.addEventListener("input", autoGrow);
    select.addEventListener("change", onWorkflowChange);
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && dom.panel.classList.contains("bq-open")) {
        setOpen(false);
      }
    });

    renderEmpty();
    loadWorkflows();
    restoreRun();
    if (cfg.autoOpen) {
      setOpen(true);
    }
  }

  function onKeydown(e) {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      send();
    }
  }

  function autoGrow() {
    dom.ta.style.height = "auto";
    dom.ta.style.height = Math.min(dom.ta.scrollHeight, 120) + "px";
  }

  function onWorkflowChange() {
    state.workflow = dom.select.value;
    if (state.runId) {
      // 换工作流 = 换上下文：旧 run 的追问会落到旧工作流 ⇒ 明确断开并提示。
      state.runId = "";
      state.lastEventId = 0;
      note("已切换到「" + workflowName(state.workflow) + "」，下一条消息将开始新的运行");
    }
  }

  /* ── 面板开合 ───────────────────────────────────────────────────── */

  function toggle() {
    setOpen(!dom.panel.classList.contains("bq-open"));
  }

  function setOpen(open) {
    dom.panel.classList.toggle("bq-open", open);
    dom.bubble.setAttribute("aria-expanded", open ? "true" : "false");
    if (open) {
      state.unread = 0;
      dom.badge.hidden = true;
      setTimeout(function () {
        dom.ta.focus();
      }, 60);
    }
  }

  /* ── 工作流 ─────────────────────────────────────────────────────── */

  function workflowName(slug) {
    for (var i = 0; i < state.workflows.length; i++) {
      if (state.workflows[i].slug === slug) {
        return state.workflows[i].name || slug;
      }
    }
    return slug;
  }

  function loadWorkflows() {
    if (!cfg.token) {
      dom.sub.textContent = "未配置接入 token";
      renderEmpty("未配置接入 token", "请在脚本标签上设置 data-token，或用 window.BIANQUE_WIDGET_CONFIG 配置。");
      return;
    }
    fetch(apiUrl("/v1/workflows"), { headers: authHeaders() })
      .then(function (r) {
        if (!r.ok) {
          throw new Error("工作流清单读取失败（HTTP " + r.status + "）");
        }
        return r.json();
      })
      .then(function (data) {
        state.workflows = (data && data.workflows) || [];
        if (!state.workflow && state.workflows.length) {
          var firstEnabled = state.workflows.filter(function (w) { return w.enabled; })[0];
          state.workflow = (firstEnabled || state.workflows[0]).slug;
        }
        fillSelect();
        dom.sub.textContent = state.workflows.length
          ? "已就绪 · " + workflowName(state.workflow)
          : "暂无可用工作流";
        if (state.workflows.length) {
          renderEmpty();
        } else {
          renderEmpty("暂无可用工作流", "在扁鹊控制台里建一条诊断链，或装一个带链的包。");
        }
      })
      .catch(function (err) {
        dom.sub.textContent = "工作流读取失败";
        renderEmpty("工作流读取失败", String(err.message || err));
      });
  }

  function fillSelect() {
    dom.select.innerHTML = "";
    state.workflows.forEach(function (w) {
      var opt = document.createElement("option");
      opt.value = w.slug;
      opt.textContent = (w.name || w.slug) + (w.enabled ? "" : "（已停用）");
      if (!w.enabled) {
        opt.disabled = true;
      }
      if (w.slug === state.workflow) {
        opt.selected = true;
      }
      dom.select.appendChild(opt);
    });
    dom.select.disabled = state.workflows.length === 0;
  }

  /* ── 消息渲染 ───────────────────────────────────────────────────── */

  function renderEmpty(title, sub) {
    dom.body.innerHTML = "";
    var empty = h("div", "bq-empty");
    var ic = h("div", "bq-empty-icon");
    ic.appendChild(icon(ICON.spark));
    empty.appendChild(ic);
    empty.appendChild(h("div", "bq-empty-title", title || "选一个工作流，然后提问"));
    empty.appendChild(h("div", "bq-empty-sub", sub || "首条消息会跑一次工作流；之后的每条消息都在这次工作流的上下文里继续追问。"));
    dom.body.appendChild(empty);
  }

  function addUser(text) {
    dropEmpty();
    var msg = h("div", "bq-msg bq-msg-user");
    msg.appendChild(h("div", "bq-bubble-user", text));
    dom.body.appendChild(msg);
    scroll();
  }

  // dropEmpty 首条消息到达时清掉空态——空态是「垂直居中」布局（margin:auto），
  // 不清掉会把消息顶到折叠线以下（实测：面板里只看得见空态，看不见对话）。
  function dropEmpty() {
    var empty = dom.body.querySelector(".bq-empty");
    if (empty) {
      empty.remove();
    }
  }

  function addBot() {
    var msg = h("div", "bq-msg bq-msg-bot");
    var bubble = h("div", "bq-bubble-bot");
    var typing = h("span", "bq-typing");
    typing.appendChild(h("span"));
    typing.appendChild(h("span"));
    typing.appendChild(h("span"));
    bubble.appendChild(typing);
    msg.appendChild(bubble);
    dom.body.appendChild(msg);
    scroll();
    return {
      msg: msg,
      bubble: bubble,
      typing: typing,
      text: "",
      meta: null,
    };
  }

  function addNote(text) {
    var msg = h("div", "bq-msg bq-msg-bot");
    msg.appendChild(h("div", "bq-meta", text));
    dom.body.appendChild(msg);
    scroll();
  }

  function addError(text, onRetry) {
    var msg = h("div", "bq-msg bq-msg-bot");
    msg.appendChild(h("div", "bq-error", text));
    if (onRetry) {
      var btn = h("button", "bq-retry", "重试");
      btn.type = "button";
      btn.addEventListener("click", function () {
        msg.remove();
        onRetry();
      });
      msg.appendChild(btn);
    }
    dom.body.appendChild(msg);
    scroll();
    if (!dom.panel.classList.contains("bq-open")) {
      state.unread += 1;
      dom.badge.textContent = String(state.unread);
      dom.badge.hidden = false;
    }
  }

  function note(text) {
    addNote(text);
  }

  function scroll() {
    setTimeout(function () {
      dom.body.scrollTop = dom.body.scrollHeight;
    }, 0);
  }

  /* ── 运行接续 / 进度 ────────────────────────────────────────────── */

  function saveRun(id) {
    try {
      if (id) {
        sessionStorage.setItem(RUN_KEY, id);
      } else {
        sessionStorage.removeItem(RUN_KEY);
      }
    } catch (e) {
      /* 隐私模式禁用 storage：只影响刷新接续，不影响本次会话 */
    }
  }

  function savedRun() {
    try {
      return sessionStorage.getItem(RUN_KEY) || "";
    } catch (e) {
      return "";
    }
  }

  function fetchRunView(id, cb) {
    fetch(apiUrl("/v1/runs/" + encodeURIComponent(id)), { headers: authHeaders() })
      .then(function (r) {
        return r.ok ? r.json() : null;
      })
      .then(function (view) {
        cb(view || null);
      })
      .catch(function () {
        cb(null);
      });
  }

  function startTimer(phase) {
    stopTimer();
    state.phase = phase;
    state.startedAt = Date.now();
    state.stepNote = "";
    state.timer = setInterval(function () {
      if (!state.busy) {
        return;
      }
      var s = Math.floor((Date.now() - state.startedAt) / 1000);
      var mm = Math.floor(s / 60);
      var ss = s % 60;
      var clock = (mm < 10 ? "0" : "") + mm + ":" + (ss < 10 ? "0" : "") + ss;
      dom.sub.textContent =
        state.phase + " · " + clock + (state.stepNote ? " · " + state.stepNote : "") + (state.runId ? " · " + state.runId : "");
    }, 1000);
  }

  function stopTimer() {
    if (state.timer) {
      clearInterval(state.timer);
      state.timer = null;
    }
  }

  // restoreRun 刷新后接回仍在跑的运行：只认 running（终态运行不重放，避免每次
  // 打开页面都弹出上一轮对话）；接回后轮询 REST 到终态（事件流只覆盖连接之后的增量）。
  function restoreRun() {
    var id = savedRun();
    if (!id) {
      return;
    }
    fetchRunView(id, function (view) {
      if (!view || view.status !== "running") {
        saveRun("");
        return;
      }
      state.runId = id;
      if (view.workflow) {
        state.workflow = view.workflow;
      }
      if (dom.select) {
        for (var i = 0; i < dom.select.options.length; i++) {
          if (dom.select.options[i].value === state.workflow) {
            dom.select.selectedIndex = i;
          }
        }
      }
      dropEmpty();
      addUser(view.title || "（接回进行中的运行）");
      var bot = addBot();
      state.busy = true;
      dom.send.disabled = true;
      startTimer("运行中");
      dom.sub.textContent = "已接回运行中 · " + id;
      pollRun(bot, id);
    });
  }

  function pollRun(bot, id) {
    var tries = 0;
    var timer = setInterval(function () {
      tries += 1;
      fetchRunView(id, function (view) {
        if (!view) {
          return;
        }
        if (view.status === "running" && tries < 400) {
          return;
        }
        clearInterval(timer);
        applyReport(bot, view);
      });
    }, 3000);
  }

  // applyReport 用服务端报告（REST 对账）替换累积正文——事件流只放行增量且可能断流，
  // 气泡最终呈现必须以 report 为准。
  function applyReport(bot, view) {
    if (view && view.report) {
      bot.text = view.report;
      if (bot.typing && bot.typing.parentNode) {
        bot.typing.remove();
        bot.typing = null;
      }
      bot.bubble.innerHTML = renderText(view.report);
    }
    finish(bot, (view && view.status) || "");
  }

  /* ── 发送 ───────────────────────────────────────────────────────── */

  function send() {
    if (state.busy) {
      return;
    }
    var text = dom.ta.value.trim();
    if (!text) {
      return;
    }
    if (!state.workflow) {
      addError("请先选择一个工作流", null);
      return;
    }
    dom.ta.value = "";
    autoGrow();
    addUser(text);

    if (state.runId) {
      ask(text);
    } else {
      startRun(text);
    }
  }

  function startRun(text) {
    state.busy = true;
    dom.send.disabled = true;
    var bot = addBot();
    fetch(apiUrl("/v1/runs"), {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ workflow: state.workflow, input: text }),
    })
      .then(function (r) {
        return r.json().then(function (body) {
          if (!r.ok) {
            throw new Error(body && body.error ? body.error : "启动失败（HTTP " + r.status + "）");
          }
          return body;
        });
      })
      .then(function (body) {
        state.runId = body.run_id;
        saveRun(state.runId);
        startTimer("运行中");
        dom.sub.textContent = "运行中 · " + (body.run_id || "");
        return stream(bot);
      })
      .catch(function (err) {
        // 运行已创建但事件流打不开/网络抖：**不要重试新建运行**（会开出第二条），
        // 改走 REST 轮询接回；4xx（token/参数错）仍按错误处理，避免无意义轮询。
        var msg = String(err.message || err);
        if (state.runId && !/HTTP 4\d\d/.test(msg)) {
          state.busy = true;
          dom.send.disabled = true;
          startTimer("运行中");
          dom.sub.textContent = "已接回运行中 · " + state.runId;
          pollRun(bot, state.runId);
          return;
        }
        state.busy = false;
        dom.send.disabled = false;
        bot.msg.remove();
        addError(msg, function () {
          startRun(text);
        });
      });
  }

  function ask(text) {
    state.busy = true;
    dom.send.disabled = true;
    saveRun(state.runId);
    startTimer("追问中");
    dom.sub.textContent = "追问中 · " + (state.runId || "");
    var bot = addBot();
    // ⭐ wait=true：服务端会**同步**回本轮答复（含「卡在审批闸」的说明与已产出正文）。
    //
    // 为什么不能只用 wait=false + 事件流（2026-10-30 实弹）：会话卡在
    // `waiting_approval` 时编排**永远收不了尾**（外部接入面没有审批面，
    // 需在扁鹊控制台里批）⇒ 不落 turn_ended ⇒ 事件流永不结束 ⇒
    // 挂件只会一直显示「运行中」，用户看不到任何内容。
    //
    // 同步等待有上限（timeout_seconds），到点仍未终态则返回 timed_out + 已收到的正文，
    // 不会把调用方挂死。事件流仍照常开着，用来接收本轮新产出的增量。
    fetch(apiUrl("/v1/runs/" + encodeURIComponent(state.runId) + "/questions"), {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ question: text, wait: true, timeout_seconds: 120 }),
    })
      .then(function (r) {
        return r.json().then(function (body) {
          if (!r.ok) {
            throw new Error(body && body.error ? body.error : "提问失败（HTTP " + r.status + "）");
          }
          return body;
        });
      })
      .then(function (body) {
        // 服务端已回本轮答复（正文/附注）⇒ 直接渲染，不再等事件流收尾。
        if (body && (body.answer || body.note)) {
          renderAnswer(bot, body);
          return;
        }
        return stream(bot);
      })
      .catch(function (err) {
        state.busy = false;
        dom.send.disabled = false;
        bot.msg.remove();
        addError(String(err.message || err), function () {
          ask(text);
        });
      });
  }

  // renderAnswer 渲染服务端同步回传的答复（正文 + 附注）。
  function renderAnswer(bot, body) {
    var text = (body.answer || "").trim();
    var note = (body.note || "").trim();
    if (text) {
      bot.text = text;
      bot.bubble.innerHTML = renderText(text);
    } else {
      bot.bubble.innerHTML = renderText("（本轮没有产出文字）");
    }
    if (note) {
      bot.msg.appendChild(h("div", "bq-meta", note));
      bot.meta = bot.msg.lastChild;
    }
    finish(bot, body.status || "");
  }

  /* ── 事件流（SSE over fetch：EventSource 带不了 Authorization 头） ── */

  function stream(bot) {
    var url = apiUrl("/v1/runs/" + encodeURIComponent(state.runId) + "/events?body=report&after=" + state.lastEventId);
    var ctrl = window.AbortController ? new AbortController() : null;
    state.streamAbort = ctrl;
    var opts = { headers: authHeaders(), cache: "no-store" };
    if (ctrl) {
      opts.signal = ctrl.signal;
    }
    return fetch(url, opts)
      .then(function (r) {
        if (!r.ok || !r.body) {
          throw new Error("事件流打开失败（HTTP " + r.status + "）");
        }
        return r.body.getReader();
      })
      .then(function (reader) {
        var decoder = new TextDecoder("utf-8");
        var buf = "";
        function pump() {
          return reader.read().then(function (res) {
            if (res.done) {
              finish(bot, "");
              return;
            }
            buf += decoder.decode(res.value, { stream: true });
            var idx;
            while ((idx = buf.indexOf("\n\n")) >= 0) {
              var frame = buf.slice(0, idx);
              buf = buf.slice(idx + 2);
              handleFrame(frame, bot);
            }
            scroll();
            return pump();
          });
        }
        return pump();
      })
      .catch(function (err) {
        if (ctrl && ctrl.signal.aborted) {
          finish(bot, "");
          return;
        }
        state.busy = false;
        dom.send.disabled = false;
        bot.msg.remove();
        addError(String(err.message || err), null);
      });
  }

  function handleFrame(frame, bot) {
    var type = "";
    var data = null;
    frame.split("\n").forEach(function (line) {
      if (line.indexOf("id:") === 0) {
        var id = parseInt(line.slice(3).trim(), 10);
        if (id > state.lastEventId) {
          state.lastEventId = id;
        }
      } else if (line.indexOf("event:") === 0) {
        type = line.slice(6).trim();
      } else if (line.indexOf("data:") === 0) {
        try {
          data = JSON.parse(line.slice(5).trim());
        } catch (e) {
          data = null;
        }
      }
    });
    if (!data) {
      return;
    }
    var t = data.type || type;
    if (t === "text_delta" || t === "report_delta") {
      bot.text += data.text || "";
      if (bot.typing && bot.typing.parentNode) {
        bot.typing.remove();
        bot.typing = null;
      }
      bot.bubble.innerHTML = renderText(bot.text);
      return;
    }
    if (t === "step_finished") {
      // 环节完成只做进度提示（agent/状态不进气泡正文）：长链 4-5 分钟里让用户
      // 看到「还在走」，而不是对着空打字泡猜是不是卡了。
      if (data.agent) {
        state.stepNote = data.agent + " 已完成";
        if (state.busy) {
          dom.sub.textContent = state.phase + " · " + state.stepNote;
        }
      }
      return;
    }
    if (t === "turn_ended") {
      finish(bot, data.status || "");
    }
  }

  function finish(bot, status) {
    if (bot.done) {
      return;
    }
    bot.done = true;
    stopTimer();
    state.busy = false;
    dom.send.disabled = false;
    state.streamAbort = null;
    saveRun("");
    if (bot.typing && bot.typing.parentNode) {
      bot.typing.remove();
      bot.typing = null;
    }
    // 终态以 REST 对账：事件流可能断流、也可能只回放了部分分页；report 是权威正文。
    var rid = state.runId;
    if (!rid) {
      applyTerminal(bot, status);
      return;
    }
    fetchRunView(rid, function (view) {
      var st = (view && view.status) || status;
      if (view && st === "running") {
        // 流断了但运行没完（长链常见）：继续轮询到终态，别把「还在跑」写成「已结束」。
        bot.done = false;
        state.busy = true;
        dom.send.disabled = true;
        startTimer("运行中");
        pollRun(bot, rid);
        return;
      }
      if (view && view.report) {
        bot.text = view.report;
        bot.bubble.innerHTML = renderText(view.report);
      }
      applyTerminal(bot, st);
    });
  }

  // applyTerminal 落终态显性面（正文兜底/状态 meta/副标题/未读角标）。
  function applyTerminal(bot, status) {
    if (!bot.text) {
      bot.bubble.innerHTML = renderText(status === "succeeded" ? "（本轮没有产出文字）" : "本轮结束：" + (status || "未知状态"));
    }
    if (!bot.meta) {
      var meta = h("div", "bq-meta", status ? "本轮状态：" + status : "本轮结束");
      bot.msg.appendChild(meta);
      bot.meta = meta;
    }
    // 副标题回写：跑完就不是「运行中」了（实测：停在「运行中」会让人以为还在跑）。
    // ⭐ `waiting_approval` 单独一档：那是「**卡在人工审批闸**」，不是「跑完了」——
    // 写成「已结束」会让人以为没戏了，写成「已完成」是撒谎（外部接入面没有审批面，
    // 需在扁鹊控制台里批）。2026-10-30 实弹修正。
    var prefix = "已结束 · ";
    if (status === "succeeded") {
      prefix = "已完成 · ";
    } else if (status === "waiting_approval") {
      prefix = "待审批 · ";
    }
    dom.sub.textContent = prefix + workflowName(state.workflow);
    if (!dom.panel.classList.contains("bq-open")) {
      state.unread += 1;
      dom.badge.textContent = String(state.unread);
      dom.badge.hidden = false;
    }
    scroll();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", mount);
  } else {
    mount();
  }
})();
