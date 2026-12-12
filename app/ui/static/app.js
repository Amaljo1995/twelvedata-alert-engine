(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);

  // Fallbacks; replaced by the live registry from GET /metrics when available.
  let OPERATORS = ["gt", "gte", "lt", "lte", "crosses_above", "crosses_below"];
  let OPERANDS = ["price", "indicator", "field", "value", "news"];

  const OP_TEXT = {
    gt: "is above (>)", gte: "is at least (≥)", lt: "is below (<)", lte: "is at most (≤)",
    crosses_above: "crosses above", crosses_below: "crosses below",
  };
  const OP_SHORT = { gt: ">", gte: "≥", lt: "<", lte: "≤", crosses_above: "crosses above", crosses_below: "crosses below" };
  const KIND_LABELS = {
    price: "Price", indicator: "Indicator", field: "Fundamental", value: "Value", news: "Fresh news", raw: "Custom JSON",
  };
  // The API accepts exactly these indicator names; a blank period uses the API default.
  const INDICATORS = [
    { name: "rsi", label: "RSI", period: "14" },
    { name: "sma", label: "SMA", period: "20" },
    { name: "ema", label: "EMA", period: "20" },
    { name: "macd", label: "MACD (12/26/9)", period: "" },
    { name: "bbands", label: "Bollinger Bands", period: "20" },
    { name: "roc", label: "ROC · % change", period: "9" },
  ];
  const CUSTOM_IND = "__custom";
  // `output` picks one line of a multi-line indicator; the first is the API default.
  const OUTPUTS = {
    macd: [["macd", "MACD line"], ["macd_signal", "Signal line"], ["macd_hist", "Histogram"]],
    bbands: [["upper_band", "Upper band"], ["middle_band", "Middle band"], ["lower_band", "Lower band"]],
  };
  const INTERVALS = { daily: ["1day"], stream: ["1min", "5min", "1h"] };
  const DEFAULT_INTERVAL = { daily: "1day", stream: "5min" };
  const MODE_HINTS = {
    daily: "Checked on closed daily candles with 1day indicators, fundamentals and news. Daily rules can be backtested over 30 trading days.",
    stream: "Checked on every WebSocket tick. Indicators run on 1min, 5min or 1h candles built from ticks. Test with EVAL:… symbols via POST /eval/ticks.",
  };
  const QUICK_SYMBOLS = {
    daily: ["AAPL", "MSFT", "NVDA", "SPY"],
    stream: ["BTC/USD", "ETH/USD", "EUR/USD", "EVAL:A"],
  };
  const FIELD_SUGGESTIONS = [
    "statistics.valuations_metrics.trailing_pe",
    "statistics.valuations_metrics.forward_pe",
    "statistics.valuations_metrics.peg_ratio",
    "statistics.valuations_metrics.price_to_book_mrq",
    "statistics.valuations_metrics.price_to_sales_ttm",
    "statistics.valuations_metrics.market_capitalization",
    "statistics.financials.profit_margin",
    "statistics.financials.return_on_equity_ttm",
    "statistics.stock_price_summary.fifty_two_week_high",
    "statistics.stock_price_summary.fifty_two_week_low",
    "statistics.stock_price_summary.beta",
    "statistics.dividends_and_splits.forward_annual_dividend_yield",
    "earnings.earnings.0.surprise_prc",
    "earnings.earnings.0.eps_actual",
    "earnings.earnings.0.eps_estimate",
    "income_statement.income_statement.0.sales",
    "income_statement.income_statement.0.net_income",
    "income_statement.income_statement.1.sales",
    "balance_sheet.balance_sheet.0.assets.total_assets",
  ];

  const PRESETS = {
    btc: {
      mode: "stream",
      body: {
        name: "BTC crosses above 100k", symbols: ["BTC/USD"],
        condition: { left: { price: {} }, op: "crosses_above", right: { value: 100000 } },
      },
    },
    eur: {
      mode: "stream",
      body: {
        name: "EUR/USD above 1.085 with low RSI", symbols: ["EUR/USD"],
        condition: { all: [
          { left: { price: {} }, op: "crosses_above", right: { value: 1.085 } },
          { left: { indicator: { name: "rsi", interval: "5min", time_period: 14 } }, op: "lt", right: { value: 40 } },
        ] },
      },
    },
    rsi: {
      mode: "daily",
      body: {
        name: "AAPL oversold", symbols: ["AAPL"],
        condition: { left: { indicator: { name: "rsi", interval: "1day", time_period: 14 } }, op: "lt", right: { value: 30 } },
      },
    },
    pe: {
      mode: "daily",
      body: {
        name: "Cheap or beat estimates", symbols: ["AAPL", "MSFT"],
        condition: { any: [
          { left: { field: "statistics.valuations_metrics.trailing_pe" }, op: "lt", right: { value: 25 } },
          { left: { field: "earnings.earnings.0.surprise_prc" }, op: "gt", right: { value: 5 } },
        ] },
      },
    },
    news: {
      mode: "daily",
      body: {
        name: "Fresh news on NVDA", symbols: ["NVDA"],
        condition: { left: { news: {} }, op: "gt", right: { value: 0 } },
      },
    },
  };

  const POLL_ALERTS_MS = 3000;
  const POLL_RULES_MS = 10000;

  // ---------- model ----------

  let seq = 0;
  const nid = () => "n" + (++seq);
  const isObj = (v) => v !== null && typeof v === "object" && !Array.isArray(v);

  const group = (kind, children, implicit) => ({ id: nid(), type: "group", kind, children, implicit: !!implicit });
  const cmpNode = (left, op, right) => ({ id: nid(), type: "cmp", left, op, right });
  const rawNode = (value) => ({ id: nid(), type: "raw", value });
  const newCmp = () => cmpNode({ kind: "price" }, "gt", { kind: "value", value: "" });

  const state = {
    user: "trader-1",
    name: "",
    symbols: [],
    mode: "stream",
    root: group("all", [newCmp()], true),
  };
  const errs = { nodes: new Map() };
  let jsonValid = true;

  function newOperand(kind) {
    switch (kind) {
      case "price": return { kind };
      case "news": return { kind };
      case "value": return { kind, value: "" };
      case "field": return { kind, field: "" };
      case "indicator": return { kind, name: "rsi", interval: DEFAULT_INTERVAL[state.mode], period: "14", extra: {} };
      default: return { kind: "raw", value: {} };
    }
  }

  const NUM_RE = /^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/;
  // Non-numeric text is sent as-is so the API reports exactly what is wrong.
  function numOrText(s) {
    const t = String(s == null ? "" : s).trim();
    if (t === "") return null;
    return NUM_RE.test(t) ? Number(t) : t;
  }

  function operandToJSON(o) {
    switch (o.kind) {
      case "price": return { price: {} };
      case "news": return { news: {} };
      case "value": return { value: numOrText(o.value) };
      case "field": return { field: o.field };
      case "indicator": {
        const ind = { name: o.name, interval: o.interval };
        if (String(o.period).trim() !== "") ind.time_period = numOrText(o.period);
        Object.assign(ind, o.extra);
        if (o.output) ind.output = o.output;
        return { indicator: ind };
      }
      default: return o.value;
    }
  }

  function operandFromJSON(o) {
    const raw = { kind: "raw", value: o };
    if (!isObj(o)) return raw;
    const keys = Object.keys(o);
    if (keys.length !== 1) return raw;
    const v = o[keys[0]];
    switch (keys[0]) {
      case "price":
        return isObj(v) && !Object.keys(v).length ? { kind: "price" } : raw;
      case "news":
        return isObj(v) && !Object.keys(v).length ? { kind: "news" } : raw;
      case "value":
        return typeof v === "number" ? { kind: "value", value: String(v) } : raw;
      case "field":
        return typeof v === "string" ? { kind: "field", field: v } : raw;
      case "indicator": {
        if (!isObj(v) || typeof v.name !== "string" || typeof v.interval !== "string") return raw;
        if ("time_period" in v && typeof v.time_period !== "number") return raw;
        const extra = {};
        for (const k of Object.keys(v)) if (!["name", "interval", "time_period", "output"].includes(k)) extra[k] = v[k];
        return {
          kind: "indicator", name: v.name, interval: v.interval,
          period: "time_period" in v ? String(v.time_period) : "", extra,
          output: typeof v.output === "string" ? v.output : "",
        };
      }
      default: return raw;
    }
  }

  function nodeFromJSON(c) {
    if (isObj(c)) {
      const keys = Object.keys(c);
      if (keys.length === 1 && (keys[0] === "all" || keys[0] === "any") && Array.isArray(c[keys[0]])) {
        return group(keys[0], c[keys[0]].map(nodeFromJSON));
      }
      if (keys.length === 3 && "left" in c && "right" in c && typeof c.op === "string") {
        return cmpNode(operandFromJSON(c.left), c.op, operandFromJSON(c.right));
      }
    }
    return rawNode(c);
  }

  function rootFromJSON(c) {
    if (c === undefined) return group("all", [], true);
    const n = nodeFromJSON(c);
    return n.type === "group" ? n : group("all", [n], true);
  }

  // Serializes the builder; `paths` maps API error paths ("all[0]/any[1]") to node ids.
  function conditionToJSON(root) {
    const paths = new Map();
    const walk = (n, path) => {
      paths.set(path, n.id);
      if (n.type === "group") {
        return { [n.kind]: n.children.map((c, i) => walk(c, (path ? path + "/" : "") + `${n.kind}[${i}]`)) };
      }
      if (n.type === "raw") return n.value;
      return { left: operandToJSON(n.left), op: n.op, right: operandToJSON(n.right) };
    };
    const json = root.implicit && root.children.length === 1 ? walk(root.children[0], "") : walk(root, "");
    if (!paths.has("")) paths.set("", root.id);
    return { json, paths };
  }

  function buildRequest() {
    const { json, paths } = conditionToJSON(state.root);
    return { body: { name: state.name, symbols: state.symbols.slice(), condition: json }, paths };
  }

  function walkOperands(n, fn) {
    if (n.type === "group") n.children.forEach((c) => walkOperands(c, fn));
    else if (n.type === "cmp") { fn(n.left); fn(n.right); }
  }

  function inferMode(root) {
    let mode = null;
    walkOperands(root, (o) => {
      if (o.kind === "indicator") {
        if (o.interval !== "1day") mode = "stream";
        else if (!mode) mode = "daily";
      }
    });
    return mode;
  }

  function inferModeFromJSON(cond) {
    return inferMode(rootFromJSON(cond));
  }

  function findParent(g, id) {
    if (g.type !== "group") return null;
    for (const c of g.children) {
      if (c.id === id) return g;
      const p = findParent(c, id);
      if (p) return p;
    }
    return null;
  }

  function loadBody(body, fallbackMode) {
    state.name = body.name == null ? "" : String(body.name);
    if (Array.isArray(body.symbols)) state.symbols = body.symbols.map((s) => String(s));
    else state.symbols = typeof body.symbols === "string" && body.symbols ? [body.symbols] : [];
    state.root = rootFromJSON(body.condition);
    state.mode = inferMode(state.root) || fallbackMode || state.mode;
    clearErrors();
  }

  // ---------- DOM helpers ----------

  function h(tag, props, ...kids) {
    const el = document.createElement(tag);
    let value;
    for (const [k, v] of Object.entries(props || {})) {
      if (v == null || v === false) continue;
      if (k === "class") el.className = v;
      else if (k === "value") value = v;
      else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
      else el.setAttribute(k, v === true ? "" : v);
    }
    for (const kid of kids.flat()) {
      if (kid == null || kid === false) continue;
      el.append(kid instanceof Node ? kid : String(kid));
    }
    if (value !== undefined) el.value = value;
    return el;
  }

  function select(props, options, value) {
    const opts = options.map((o) => h("option", { value: o.value, disabled: o.disabled }, o.label));
    return h("select", Object.assign({}, props, { value }), opts);
  }

  function escapeHtml(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function relativeTime(iso) {
    if (!iso) return "—";
    const t = Date.parse(iso);
    if (Number.isNaN(t)) return iso;
    const sec = Math.round((Date.now() - t) / 1000);
    if (sec < 45) return "just now";
    if (sec < 90) return "1 min ago";
    if (sec < 3600) return Math.floor(sec / 60) + " min ago";
    if (sec < 86400) return Math.floor(sec / 3600) + " h ago";
    return Math.floor(sec / 86400) + " d ago";
  }

  // ---------- builder rendering ----------

  const builderEl = $("builder");

  function renderBuilder() {
    const active = document.activeElement;
    const focusKey = active && builderEl.contains(active) ? active.getAttribute("data-key") : null;
    builderEl.replaceChildren(renderGroup(state.root, 0, true));
    if (focusKey) {
      const el = builderEl.querySelector(`[data-key="${CSS.escape(focusKey)}"]`);
      if (el) el.focus();
    }
  }

  function renderNode(n, depth) {
    if (n.type === "group") return renderGroup(n, depth, false);
    if (n.type === "raw") return renderRaw(n);
    return renderCmp(n);
  }

  function renderGroup(g, depth, isRoot) {
    const err = errs.nodes.get(g.id);
    const logic = h("div", { class: "segmented small", role: "radiogroup", "aria-label": "Match all or any" },
      ["all", "any"].map((k) => h("button", {
        type: "button", role: "radio", "aria-checked": String(g.kind === k), "data-key": `${g.id}:kind:${k}`,
        onclick: () => { if (g.kind !== k) { g.kind = k; changed(g, true); } },
      }, k.toUpperCase())));
    const head = h("div", { class: "group-head" },
      h("span", null, isRoot ? "Alert when" : "Group:"),
      logic,
      h("span", null, g.kind === "all" ? "of these are true" : "of these is true"),
      h("span", { class: "spacer" }),
      !isRoot && h("button", {
        type: "button", class: "icon-btn", title: "Remove group", "aria-label": "Remove group",
        onclick: () => removeNode(g.id),
      }, "×"));
    const body = h("div", { class: "group-body" });
    if (!g.children.length) body.append(h("div", { class: "group-empty" }, "No conditions yet. Add one below."));
    g.children.forEach((c, i) => {
      if (i) body.append(h("div", { class: "joiner" }, g.kind === "all" ? "AND" : "OR"));
      body.append(renderNode(c, depth + 1));
    });
    const foot = h("div", { class: "group-foot" },
      h("button", {
        type: "button", class: "secondary small", "data-key": `${g.id}:add-cmp`,
        onclick: () => { g.children.push(newCmp()); changed(g, true); },
      }, "+ Condition"),
      depth < 4 && h("button", {
        type: "button", class: "secondary small", "data-key": `${g.id}:add-group`,
        onclick: () => { g.children.push(group(g.kind === "all" ? "any" : "all", [newCmp()])); changed(g, true); },
      }, g.kind === "all" ? "+ ANY group" : "+ ALL group"));
    return h("div", { class: `group ${g.kind}`, "data-node": g.id },
      head, body, foot, h("div", { class: "node-error", role: "alert" }, err ? err.text : ""));
  }

  function renderRaw(n) {
    const err = errs.nodes.get(n.id);
    return h("div", { class: "cmp" + (err ? " has-error" : ""), "data-node": n.id },
      h("div", { class: "operand wide" },
        h("div", { class: "static" }, h("span", null, "Custom JSON (edit in JSON view): ", h("code", null, JSON.stringify(n.value))))),
      removeBtn(n),
      h("div", { class: "node-error", role: "alert" }, err ? err.text : ""));
  }

  function removeBtn(n) {
    return h("button", {
      type: "button", class: "icon-btn", title: "Remove condition", "aria-label": "Remove condition",
      onclick: () => removeNode(n.id),
    }, "×");
  }

  function renderCmp(n) {
    const err = errs.nodes.get(n.id);
    const ops = OPERATORS.includes(n.op) ? OPERATORS : OPERATORS.concat([n.op]);
    const opSel = select({
      class: "op" + (err && !err.side && err.field === "op" ? " invalid" : ""),
      "data-key": `${n.id}:op`, "aria-label": "Operator",
      onchange: (e) => { n.op = e.target.value; changed(n, false); },
    }, ops.map((o) => ({ value: o, label: OP_TEXT[o] || o })), n.op);
    return h("div", { class: "cmp" + (err ? " has-error" : ""), "data-node": n.id },
      h("span", { class: "side-label" }, "Left"),
      renderOperand(n, "left", err),
      opSel,
      h("span", { class: "side-label" }, "Right"),
      renderOperand(n, "right", err),
      removeBtn(n),
      h("div", { class: "node-error", role: "alert" }, err ? err.text : ""));
  }

  function renderOperand(n, side, err) {
    const o = n[side];
    const key = (f) => `${n.id}:${side}:${f}`;
    const cls = (base, f) => base + (err && err.side === side && err.field === f ? " invalid" : "");
    const textInput = (base, f, value, placeholder, apply, extra) => h("input", Object.assign({
      class: cls(base, f), "data-key": key(f), value, placeholder, spellcheck: "false", autocomplete: "off",
      "aria-label": `${side} ${f}`,
      oninput: (e) => { apply(e.target.value); editedInline(n, e.target); },
    }, extra || {}));

    const kinds = OPERANDS.includes(o.kind) ? OPERANDS.slice() : OPERANDS.concat([o.kind]);
    const kindSel = select({
      class: cls("kind", "kind"), "data-key": key("kind"), "aria-label": `${side} operand type`,
      onchange: (e) => { n[side] = newOperand(e.target.value); changed(n, true); },
    }, kinds.map((k) => ({ value: k, label: KIND_LABELS[k] || k, disabled: k === "raw" })), o.kind);

    const wrap = h("div", { class: "operand" }, kindSel);
    switch (o.kind) {
      case "price":
        wrap.append(h("div", { class: "static" }, state.mode === "daily" ? "close of the latest daily candle" : "latest tick price"));
        break;
      case "news":
        wrap.append(h("div", { class: "static" }, "1 when the symbol has fresh news, else 0"));
        break;
      case "value":
        wrap.append(textInput("num", "value", o.value, "e.g. 1.085", (v) => { o.value = v; }, { inputmode: "decimal" }));
        break;
      case "field":
        wrap.append(textInput("path", "field", o.field, "statistics.valuations_metrics.trailing_pe",
          (v) => { o.field = v; }, { list: "fieldSuggestions" }));
        break;
      case "indicator":
        appendIndicator(wrap, n, o, cls, key, textInput);
        break;
      default:
        wrap.append(h("div", { class: "static" }, h("code", null, JSON.stringify(o.value))));
    }
    return wrap;
  }

  function appendIndicator(wrap, n, o, cls, key, textInput) {
    const known = INDICATORS.find((i) => i.name === o.name);
    const nameOpts = INDICATORS.map((i) => ({ value: i.name, label: i.label }));
    if (!known) nameOpts.push({ value: CUSTOM_IND, label: "Unsupported name (from JSON)", disabled: true });
    wrap.append(select({
      class: cls("ind-name", "name"), "data-key": key("name"), "aria-label": "Indicator",
      onchange: (e) => {
        o.name = e.target.value;
        o.period = INDICATORS.find((i) => i.name === o.name).period;
        o.output = "";
        changed(n, true);
      },
    }, nameOpts, known ? o.name : CUSTOM_IND));
    if (!known) {
      wrap.append(textInput("custom-name", "name", o.name, "e.g. adx", (v) => { o.name = v.trim(); }));
    }
    const lines = OUTPUTS[o.name];
    if (lines) {
      const opts = lines.map(([value, label]) => ({ value, label }));
      if (o.output && !lines.some(([v]) => v === o.output)) {
        opts.push({ value: o.output, label: o.output + " (unknown)" });
      }
      wrap.append(select({
        class: cls("ind-output", "output"), "data-key": key("output"), "aria-label": "Line",
        onchange: (e) => { o.output = e.target.value === lines[0][0] ? "" : e.target.value; changed(n, false); },
      }, opts, o.output || lines[0][0]));
    }
    const intervals = INTERVALS[state.mode].includes(o.interval)
      ? INTERVALS[state.mode] : INTERVALS[state.mode].concat([o.interval]);
    wrap.append(select({
      class: cls("ind-interval", "interval"), "data-key": key("interval"), "aria-label": "Interval",
      onchange: (e) => { o.interval = e.target.value; changed(n, false); },
    }, intervals.map((i) => ({ value: i, label: i || "(none)" })), o.interval));
    if (o.name !== "macd" || String(o.period).trim() !== "") {
      wrap.append(textInput("ind-period", "period", o.period, "period", (v) => { o.period = v; },
        { inputmode: "numeric", title: "time_period" }));
    }
  }

  function removeNode(id) {
    const parent = findParent(state.root, id);
    if (!parent) return;
    parent.children = parent.children.filter((c) => c.id !== id);
    errs.nodes.delete(id);
    changed(parent, true);
  }

  function changed(node, rerender) {
    errs.nodes.delete(node.id);
    if (rerender) renderBuilder();
    afterEdit();
  }

  function editedInline(node, input) {
    if (errs.nodes.delete(node.id)) {
      input.classList.remove("invalid");
      const box = builderEl.querySelector(`[data-node="${node.id}"]`);
      if (box) {
        box.classList.remove("has-error");
        box.querySelectorAll(".invalid").forEach((el) => el.classList.remove("invalid"));
        const msg = box.querySelector(":scope > .node-error");
        if (msg) msg.textContent = "";
      }
    }
    afterEdit();
  }

  function afterEdit() {
    $("conditionError").textContent = "";
    setFormMsg("");
    syncJson();
  }

  // ---------- name, symbols, mode ----------

  function renderName() {
    $("ruleName").value = state.name;
  }

  function renderSymbols() {
    $("symbolTags").replaceChildren(...state.symbols.map((s, i) => h("span", { class: "tag" }, s,
      h("button", {
        type: "button", "aria-label": `Remove ${s}`, title: "Remove",
        onclick: (e) => {
          e.stopPropagation();
          state.symbols.splice(i, 1);
          clearFieldError("symbols");
          renderSymbols();
          afterEdit();
        },
      }, "×"))));
    $("quickSymbols").replaceChildren(...QUICK_SYMBOLS[state.mode]
      .filter((s) => !state.symbols.includes(s))
      .map((s) => h("button", { type: "button", onclick: () => addSymbols(s) }, "+ " + s)));
  }

  function addSymbols(text) {
    const parts = String(text).split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
    let added = false;
    for (const p of parts) {
      if (!state.symbols.includes(p)) { state.symbols.push(p); added = true; }
    }
    if (added) {
      clearFieldError("symbols");
      renderSymbols();
      afterEdit();
    }
  }

  function commitSymbolInput() {
    const input = $("symbolInput");
    if (input.value.trim()) addSymbols(input.value);
    input.value = "";
  }

  function renderMode() {
    document.querySelectorAll("#modeSwitch [data-mode]").forEach((b) => {
      b.setAttribute("aria-checked", String(b.dataset.mode === state.mode));
    });
    $("modeHint").textContent = MODE_HINTS[state.mode];
  }

  function setMode(mode) {
    if (mode === state.mode) return;
    state.mode = mode;
    walkOperands(state.root, (o) => {
      if (o.kind !== "indicator") return;
      if (mode === "daily" && o.interval !== "1day") o.interval = "1day";
      if (mode === "stream" && !INTERVALS.stream.includes(o.interval)) o.interval = DEFAULT_INTERVAL.stream;
    });
    renderMode();
    renderSymbols();
    renderBuilder();
    afterEdit();
  }

  function renderForm() {
    renderName();
    renderSymbols();
    renderMode();
    renderBuilder();
  }

  // ---------- JSON view ----------

  const editor = $("jsonEditor");
  let lastJsonText = "";

  function syncJson() {
    $("jsonUser").textContent = state.user || "{user_id}";
    if (document.activeElement === editor) return;
    editor.value = JSON.stringify(buildRequest().body, null, 2);
    lastJsonText = editor.value;
    setJsonStatus(true, "In sync");
  }

  function setJsonStatus(ok, text, rejected) {
    jsonValid = ok;
    const el = $("jsonStatus");
    el.textContent = text;
    el.classList.toggle("bad", !ok || !!rejected);
    editor.classList.toggle("invalid", !ok);
  }

  let jsonTimer = 0;
  function onJsonInput() {
    clearTimeout(jsonTimer);
    jsonTimer = setTimeout(applyJson, 180);
  }

  function applyJson() {
    if (editor.value === lastJsonText) return;
    lastJsonText = editor.value;
    let body;
    try {
      body = JSON.parse(editor.value);
    } catch (e) {
      setJsonStatus(false, "Invalid JSON: " + e.message);
      return;
    }
    if (!isObj(body)) {
      setJsonStatus(false, "The request body must be a JSON object");
      return;
    }
    loadBody(body, state.mode);
    renderForm();
    setJsonStatus(true, "In sync · builder updated");
  }

  function toggleJson() {
    const panel = $("jsonPanel");
    const show = panel.hidden;
    panel.hidden = !show;
    $("jsonToggle").textContent = show ? "Hide JSON" : "Show JSON";
    $("jsonToggle").setAttribute("aria-expanded", String(show));
    if (!show) {
      clearTimeout(jsonTimer);
      if (!jsonValid) setJsonStatus(true, "In sync");
    }
    syncJson();
  }

  // ---------- errors ----------

  function clearFieldError(which) {
    if (which === "name") {
      $("nameError").textContent = "";
      $("ruleName").classList.remove("invalid");
    } else if (which === "symbols") {
      $("symbolsError").textContent = "";
      $("symbolBox").classList.remove("invalid");
    }
  }

  function clearErrors() {
    errs.nodes.clear();
    clearFieldError("name");
    clearFieldError("symbols");
    $("conditionError").textContent = "";
  }

  // API errors look like "condition: all[1]: any[0]: right: value must be a number".
  function parseApiError(msg) {
    if (/^name\b/.test(msg)) return { target: "name", text: msg.replace(/^name:\s*/, "") };
    if (/^symbols\b/.test(msg)) return { target: "symbols", text: msg };
    if (!/^condition\b/.test(msg)) return { target: "general", text: msg };
    let rest = msg.replace(/^condition:\s*/, "");
    const segs = [];
    let m;
    while ((m = /^(all|any)\[(\d+)\]:\s*/.exec(rest))) {
      segs.push(`${m[1]}[${m[2]}]`);
      rest = rest.slice(m[0].length);
    }
    let side = null;
    if ((m = /^(left|right):\s*/.exec(rest))) {
      side = m[1];
      rest = rest.slice(m[0].length);
    }
    return { target: "condition", path: segs.join("/"), side, field: guessField(rest, side), text: rest };
  }

  function guessField(text, side) {
    if (!side) {
      if (/operator|^op\b/.test(text)) return "op";
      const miss = /^missing (left|right)/.exec(text) || /^(left|right) must/.exec(text);
      return miss ? miss[1] : "node";
    }
    if (/indicator\.name/.test(text)) return "name";
    if (/time_period/.test(text)) return "period";
    if (/\.output\b/.test(text)) return "output";
    if (/interval/.test(text)) return "interval";
    if (/^value\b/.test(text)) return "value";
    if (/^field\b/.test(text)) return "field";
    return "kind";
  }

  function applyApiError(msg, paths) {
    const e = parseApiError(msg);
    let focusEl = null;
    if (e.target === "name") {
      $("nameError").textContent = "Name: " + e.text;
      $("ruleName").classList.add("invalid");
      focusEl = $("ruleName");
    } else if (e.target === "symbols") {
      $("symbolsError").textContent = e.text;
      $("symbolBox").classList.add("invalid");
      focusEl = $("symbolBox");
    } else if (e.target === "condition") {
      let path = e.path;
      while (!paths.has(path) && path) path = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
      const nodeId = paths.get(path);
      const sideLabel = e.side ? (e.side === "left" ? "Left side: " : "Right side: ") : "";
      let text = sideLabel + e.text;
      if (/must be a non-empty array/.test(e.text)) text = "Add at least one condition to this group (" + e.text + ").";
      errs.nodes.set(nodeId, { side: e.side, field: e.field, text });
      renderBuilder();
      focusEl = builderEl.querySelector(`[data-node="${nodeId}"]`);
    }
    if (!$("jsonPanel").hidden) setJsonStatus(true, "API: " + msg, true);
    setFormMsg(e.target === "general" ? "Rejected: " + msg : "Fix the highlighted field. API said: " + msg, "err");
    if (focusEl) focusEl.scrollIntoView({ behavior: "smooth", block: "center" });
  }

  function setFormMsg(text, kind) {
    const el = $("formMsg");
    el.textContent = text || "";
    el.className = "form-msg" + (kind ? " " + kind : "");
  }

  // ---------- API ----------

  async function api(path, opts) {
    const res = await fetch(path, opts);
    const text = await res.text();
    let body = null;
    try { body = text ? JSON.parse(text) : null; } catch { body = text; }
    if (!res.ok) {
      const err = new Error((body && body.error) || res.statusText || "HTTP " + res.status);
      err.status = res.status;
      throw err;
    }
    return body;
  }

  const userPath = () => `/users/${encodeURIComponent(state.user)}`;

  async function createRule() {
    commitSymbolInput();
    if (!state.user) {
      setFormMsg("Enter a user ID in the top bar first.", "err");
      $("userId").focus();
      return;
    }
    if (!$("jsonPanel").hidden && !jsonValid) {
      setFormMsg("The JSON view has a syntax error. Fix it or hide the JSON view to use the builder.", "err");
      return;
    }
    const { body, paths } = buildRequest();
    clearErrors();
    const btn = $("createBtn");
    btn.disabled = true;
    setFormMsg("Creating…");
    try {
      const res = await api(`${userPath()}/rules`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      setFormMsg("Rule created · " + res.rule_id, "ok");
      highlightRule = res.rule_id;
      await refreshRules(true);
    } catch (e) {
      if (e.status === 400) applyApiError(e.message, paths);
      else setFormMsg("Could not create the rule: " + e.message, "err");
    } finally {
      btn.disabled = false;
    }
  }

  // ---------- rules list ----------

  let rulesSig = "";
  let rulesById = new Map();
  let highlightRule = "";

  function opSummary(o) {
    if (!isObj(o)) return escapeHtml(JSON.stringify(o));
    if ("value" in o) return escapeHtml(String(o.value));
    if ("price" in o) return "price";
    if ("news" in o) return "fresh news";
    if ("field" in o) return escapeHtml(String(o.field));
    if (isObj(o.indicator)) {
      const i = o.indicator;
      const args = [i.time_period, i.interval].filter((x) => x !== undefined && x !== "").join(", ");
      const line = i.output ? " " + i.output : "";
      return escapeHtml(String(i.name || "indicator").toUpperCase() + "(" + args + ")" + line);
    }
    return escapeHtml(JSON.stringify(o));
  }

  function summaryHtml(c, depth) {
    if (!isObj(c)) return "—";
    for (const k of ["all", "any"]) {
      if (Array.isArray(c[k])) {
        const joiner = ` <span class="kw">${k === "all" ? "AND" : "OR"}</span> `;
        const inner = c[k].map((x) => summaryHtml(x, depth + 1)).join(joiner);
        return depth ? "(" + inner + ")" : inner;
      }
    }
    const op = escapeHtml(OP_SHORT[c.op] || c.op || "?");
    return `${opSummary(c.left)} <span class="opx">${op}</span> ${opSummary(c.right)}`;
  }

  function ruleMode(cond) {
    return inferModeFromJSON(cond) || "daily + stream";
  }

  async function refreshRules(force) {
    const list = $("rules");
    let data;
    try {
      data = await api(`${userPath()}/rules`);
    } catch (e) {
      if (force || !rulesSig) {
        list.innerHTML = `<div class="empty error"><strong>Couldn't load rules</strong>${escapeHtml(e.message)}. Retrying automatically.</div>`;
      }
      rulesSig = "";
      return;
    }
    const rules = (data && data.rules) || [];
    rulesById = new Map(rules.map((r) => [r.rule_id, r]));
    const sig = JSON.stringify(rules);
    if (!force && sig === rulesSig) return;
    rulesSig = sig;
    $("ruleCount").textContent = "(" + rules.length + ")";
    if (!rules.length) {
      list.innerHTML = `<div class="empty"><strong>No rules yet</strong>Build a condition above or start from a preset, then create the rule.</div>`;
      return;
    }
    list.replaceChildren(...rules.slice().reverse().map(renderRuleCard));
    highlightRule = "";
  }

  function renderRuleCard(r) {
    const mode = ruleMode(r.condition);
    const card = h("div", { class: "card" + (r.rule_id === highlightRule ? " fresh" : ""), "data-rule": r.rule_id });
    const summary = h("div", { class: "cond-summary" });
    summary.innerHTML = summaryHtml(r.condition, 0);
    const backtestOut = h("div", { class: "backtest" });
    const delBtn = h("button", { type: "button", class: "secondary small danger" }, "Delete");
    let armed = 0;
    delBtn.addEventListener("click", async () => {
      if (!armed) {
        delBtn.textContent = "Confirm delete";
        armed = setTimeout(() => { armed = 0; delBtn.textContent = "Delete"; }, 3000);
        return;
      }
      clearTimeout(armed);
      delBtn.disabled = true;
      delBtn.textContent = "Deleting…";
      try {
        await api(`${userPath()}/rules/${encodeURIComponent(r.rule_id)}`, { method: "DELETE" });
        setFormMsg("Rule deleted · " + r.rule_id, "ok");
      } catch (e) {
        setFormMsg("Could not delete: " + e.message, "err");
      }
      await refreshRules(true);
    });
    const actions = h("div", { class: "card-actions" },
      h("button", {
        type: "button", class: "secondary small", title: "Load this rule into the builder",
        onclick: () => {
          loadBody({ name: r.name, symbols: r.symbols, condition: r.condition }, state.mode);
          renderForm();
          syncJson();
          setFormMsg("Loaded into the builder. Edit and create it as a new rule.", "ok");
          $("builderTitle").scrollIntoView({ behavior: "smooth", block: "start" });
        },
      }, "Edit as new"),
      mode !== "stream" && h("button", {
        type: "button", class: "secondary small", onclick: (e) => runBacktest(r, e.currentTarget, backtestOut),
      }, "Backtest 30d"),
      delBtn);
    card.append(
      h("div", { class: "card-top" },
        h("div", { class: "card-title", title: r.name }, r.name || r.rule_id),
        h("span", { class: "pill " + (mode === "stream" ? "stream" : mode === "daily" ? "" : "muted") }, mode)),
      summary,
      h("div", { class: "pills" }, (r.symbols || []).map((s) => h("span", { class: "pill muted" }, s))),
      h("div", { class: "meta", style: "margin-top:6px" }, r.rule_id),
      backtestOut,
      actions);
    return card;
  }

  async function runBacktest(r, btn, out) {
    btn.disabled = true;
    out.textContent = "Running backtest…";
    try {
      const res = await api(`${userPath()}/rules/${encodeURIComponent(r.rule_id)}/backtest?days=30`);
      const hits = (res && res.alerts) || [];
      out.textContent = hits.length
        ? `${hits.length} hit${hits.length === 1 ? "" : "s"} in 30 trading days: ` +
          hits.slice(-6).map((a) => `${a.symbol} ${a.triggered_at}`).join(" · ") + (hits.length > 6 ? " …" : "")
        : "No hits in the last 30 trading days.";
    } catch (e) {
      out.textContent = "Backtest failed: " + e.message;
    } finally {
      btn.disabled = false;
    }
  }

  // ---------- alerts (polling) ----------

  const seenAlerts = new Set();
  let alertsLoaded = false;
  let alertsSig = "";
  let lastAlertOk = 0;

  async function refreshAlerts() {
    const since = new Date(Date.now() - 24 * 3600 * 1000).toISOString();
    const list = $("alerts");
    let data;
    try {
      data = await api(`${userPath()}/alerts?since=${encodeURIComponent(since)}`);
    } catch (e) {
      setLive(false, "Engine unreachable, retrying");
      if (!alertsLoaded) {
        list.innerHTML = `<div class="empty error"><strong>Couldn't load alerts</strong>${escapeHtml(e.message)}</div>`;
      }
      return;
    }
    lastAlertOk = Date.now();
    setLive(true);
    const alerts = (data && data.alerts) || [];
    const sig = [alerts.length, alerts.length ? alerts[alerts.length - 1].alert_id : "",
      Math.floor(Date.now() / 60000), rulesById.size].join("|");
    if (alertsLoaded && sig === alertsSig) return;
    alertsSig = sig;
    $("alertCount").textContent = "(" + alerts.length + ")";
    if (!alerts.length) {
      list.innerHTML = `<div class="empty"><strong>No alerts in the last 24 hours</strong>When a rule fires, it shows up here within a few seconds.<br/>Stream rules on <code class="inline">EVAL:…</code> symbols fire on ticks sent to <code class="inline">POST /eval/ticks</code>.</div>`;
    } else {
      list.replaceChildren(...alerts.slice(-200).reverse().map((a) => {
        const fresh = alertsLoaded && !seenAlerts.has(a.alert_id);
        const rule = rulesById.get(a.rule_id);
        const values = a.values && Object.keys(a.values).length ? JSON.stringify(a.values) : "";
        return h("div", { class: "card" + (fresh ? " fresh" : "") },
          h("div", { class: "alert-row" },
            h("span", { class: "pill" }, a.symbol),
            h("span", { class: "card-title", title: a.rule_id }, rule ? rule.name : a.rule_id),
            h("span", { class: "when", title: "detected " + (a.detected_at || "") }, relativeTime(a.triggered_at)),
            h("div", { class: "alert-values" }, "triggered " + (a.triggered_at || "—") + (values ? " · " + values : ""))));
      }));
    }
    alerts.forEach((a) => seenAlerts.add(a.alert_id));
    alertsLoaded = true;
  }

  function setLive(ok, text) {
    const el = $("liveText");
    el.replaceChildren(
      h("span", { class: "dot " + (ok ? "ok pulse" : "bad") }),
      text || `Live · updates every ${POLL_ALERTS_MS / 1000}s`);
  }

  // ---------- status strip ----------

  async function pollHealth() {
    try {
      const hz = await api("/healthz");
      $("healthDot").className = "dot ok";
      $("healthText").textContent = hz && hz.status === "ok" ? "Engine healthy" : "Engine up";
    } catch {
      $("healthDot").className = "dot bad";
      $("healthText").textContent = "Health check failed";
    }
    try {
      const m = await api("/metrics");
      if (m && m.latency && m.latency.samples) {
        $("latencyText").textContent =
          `tick→alert p50 ${(+m.latency.p50_ms).toFixed(1)} ms · p99 ${(+m.latency.p99_ms).toFixed(1)} ms`;
      }
      const ordered = (list, order) => list.filter((x) => typeof x === "string")
        .sort((a, b) => (order.indexOf(a) + 1 || 99) - (order.indexOf(b) + 1 || 99));
      let rerender = false;
      if (m && Array.isArray(m.operators) && m.operators.length) {
        const next = ordered(m.operators, ["gt", "gte", "lt", "lte", "crosses_above", "crosses_below"]);
        if (next.join() !== OPERATORS.join()) { OPERATORS = next; rerender = true; }
      }
      if (m && Array.isArray(m.operands) && m.operands.length) {
        const next = ordered(m.operands, ["price", "indicator", "field", "value", "news"]);
        if (next.join() !== OPERANDS.join()) { OPERANDS = next; rerender = true; }
      }
      if (rerender) renderBuilder();
    } catch {
      // metrics are optional; the built-in operator list stays in place
    }
  }

  // ---------- wiring ----------

  function onUserChange() {
    const v = $("userId").value.trim();
    if (v === state.user) return;
    state.user = v;
    rulesSig = "";
    alertsSig = "";
    alertsLoaded = false;
    seenAlerts.clear();
    syncJson();
    if (!state.user) return;
    refreshRules(true);
    refreshAlerts();
  }

  function init() {
    document.body.append(h("datalist", { id: "fieldSuggestions" },
      FIELD_SUGGESTIONS.map((f) => h("option", { value: f }))));

    state.user = $("userId").value.trim();
    $("userId").addEventListener("change", onUserChange);
    $("userId").addEventListener("keydown", (e) => { if (e.key === "Enter") onUserChange(); });

    $("ruleName").addEventListener("input", (e) => {
      state.name = e.target.value;
      clearFieldError("name");
      afterEdit();
    });

    const symInput = $("symbolInput");
    symInput.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === "," || (e.key === "Tab" && symInput.value.trim())) {
        e.preventDefault();
        commitSymbolInput();
      } else if (e.key === "Backspace" && !symInput.value && state.symbols.length) {
        state.symbols.pop();
        renderSymbols();
        afterEdit();
      }
    });
    symInput.addEventListener("blur", commitSymbolInput);
    symInput.addEventListener("paste", (e) => {
      const text = (e.clipboardData || window.clipboardData).getData("text");
      if (/[,\s]/.test(text.trim())) {
        e.preventDefault();
        addSymbols(text);
      }
    });
    $("symbolBox").addEventListener("click", (e) => { if (e.target === e.currentTarget) symInput.focus(); });

    document.querySelectorAll("#modeSwitch [data-mode]").forEach((b) => {
      b.addEventListener("click", () => setMode(b.dataset.mode));
    });

    document.querySelectorAll("[data-preset]").forEach((b) => {
      b.addEventListener("click", () => {
        const p = PRESETS[b.dataset.preset];
        loadBody(JSON.parse(JSON.stringify(p.body)), p.mode);
        renderForm();
        syncJson();
        setFormMsg("Preset loaded. Review it, then create the rule.", "ok");
      });
    });

    $("jsonToggle").addEventListener("click", toggleJson);
    editor.addEventListener("input", onJsonInput);
    editor.addEventListener("blur", () => {
      clearTimeout(jsonTimer);
      applyJson();
      if (jsonValid) syncJson();
    });
    editor.addEventListener("keydown", (e) => {
      if (e.key === "Tab" && !e.shiftKey) {
        e.preventDefault();
        editor.setRangeText("  ", editor.selectionStart, editor.selectionEnd, "end");
        onJsonInput();
      }
    });

    $("createBtn").addEventListener("click", createRule);
    $("resetBtn").addEventListener("click", () => {
      loadBody({ name: "", symbols: [], condition: undefined }, state.mode);
      state.root = group("all", [newCmp()], true);
      renderForm();
      syncJson();
      setFormMsg("");
    });

    renderForm();
    syncJson();
    pollHealth();
    refreshRules(true).then(refreshAlerts);

    setInterval(() => { if (!document.hidden && state.user) refreshAlerts(); }, POLL_ALERTS_MS);
    setInterval(() => { if (!document.hidden && state.user) refreshRules(false); }, POLL_RULES_MS);
    setInterval(pollHealth, 15000);
    setInterval(() => {
      if (lastAlertOk && Date.now() - lastAlertOk > POLL_ALERTS_MS * 4 && !document.hidden) setLive(false, "Updates delayed, retrying");
    }, POLL_ALERTS_MS);
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden && state.user) { refreshAlerts(); refreshRules(false); }
    });
  }

  window.__alertUI = { buildRequest: () => buildRequest().body, parseApiError, state };
  init();
})();
