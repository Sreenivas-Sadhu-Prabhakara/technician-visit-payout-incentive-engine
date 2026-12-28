/* Technician Visit Payout & Incentive Engine — the local interface.
 *
 * Every rule lives in the Go package behind /api. This page reads the answers
 * and draws them; it works no pay out for itself, so there is no second copy
 * of the slab or callback rules to drift. Numbers typed here are sent as text
 * and parsed once, strictly, by the server.
 *
 * Built with createElement and textContent, never innerHTML, so a job note or
 * a name always goes into the page as text. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var n = document.createElement(tag);
    if (className) n.className = className;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function byId(id) { return document.getElementById(id); }
  function opt(value, label) { var o = el("option", null, label); o.value = value; return o; }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) box.scrollIntoView({ block: "nearest" });
  }

  function api(method, path, body) {
    var o = { method: method, headers: {} };
    if (body !== undefined) { o.headers["Content-Type"] = "application/json"; o.body = JSON.stringify(body); }
    return fetch(path, o).then(function (res) {
      return res.json().then(function (p) {
        if (!res.ok) { var e = new Error((p && p.error) || ("the tool returned " + res.status)); e.payload = p; e.status = res.status; throw e; }
        return p;
      });
    });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  /* Money arrives as whole paise or centavos. It is formatted from the digits
     as a string, never divided as a float. */
  function money(paise, noSymbol) {
    var neg = paise < 0, s = String(Math.abs(paise));
    while (s.length < 3) s = "0" + s;
    var whole = s.slice(0, -2), frac = s.slice(-2);
    if (whole.length > 3) {
      var head = whole.slice(0, -3), tail = whole.slice(-3), parts = [];
      while (head.length > 2) { parts.unshift(head.slice(-2)); head = head.slice(0, -2); }
      if (head) parts.unshift(head);
      whole = parts.join(",") + "," + tail;
    }
    return (neg ? "−" : "") + (noSymbol ? "" : symbol()) + whole + "." + frac;
  }
  function plain(paise) { var s = String(paise); while (s.length < 3) s = "0" + s; return s.slice(0, -2) + "." + s.slice(-2); }
  function km(t) { return Math.floor(t / 10) + "." + (t % 10); }
  function pct(bp) { var s = String(bp); while (s.length < 3) s = "0" + s; return s.slice(0, -2) + "." + s.slice(-2); }
  function symbol() { return state && state.settings.currency === "PHP" ? "₱" : "₹"; }
  function techName(id) {
    var t = (state.technicians || []).filter(function (x) { return x.id === id; })[0];
    return t ? t.name : id;
  }
  function day(stamp) { return String(stamp || "").split("T")[0]; }

  var state = null, correcting = 0, rulesConfirm = false;

  function month() { return byId("month").value; }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(name) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    if (name === "month") loadMonth();
    if (name === "slip") loadSlip();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { flash(""); show(b.getAttribute("data-tab")); }); });
  function currentTab() { var b = tabs.filter(function (x) { return x.getAttribute("aria-pressed") === "true"; })[0]; return b ? b.getAttribute("data-tab") : "month"; }

  /* ---------- state ---------- */

  function load() {
    return api("GET", "/api/state").then(function (s) {
      var first = !state;
      state = s;
      if (first) byId("month").value = s.today.slice(0, 7);
      byId("today").textContent = s.today;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-2").textContent = s.dataFile;
      Array.prototype.forEach.call(document.querySelectorAll(".cur"), function (n) { n.textContent = symbol(); });
      drawSteps(); drawTechSelects(); drawTypes(); drawLog(); drawRules(); drawSetup(); drawJobList();
      if (currentTab() === "month") loadMonth();
      if (currentTab() === "slip") loadSlip();
    }).catch(fail);
  }

  function drawSteps() {
    var box = byId("setup-steps"); clear(box);
    var steps = [];
    if (!state.technicians.length) steps.push("Add your technicians under Technicians & settings.");
    if (!state.rules.length) steps.push("Record your pay rules under Pay rules.");
    if (!steps.length) return;
    var n = el("div", "note");
    n.appendChild(el("strong", null, "Before any slip can be worked out: "));
    steps.forEach(function (s, i) { n.appendChild(document.createTextNode((i ? " Then " : "") + s)); });
    box.appendChild(n);
  }

  function drawTechSelects() {
    ["slip-tech", "job-tech"].forEach(function (id) {
      var sel = byId(id), keep = sel.value; clear(sel);
      sel.appendChild(opt("", state.technicians.length ? "— choose a technician —" : "— no technicians yet —"));
      state.technicians.forEach(function (t) { sel.appendChild(opt(t.id, t.name + " (" + t.id + ")")); });
      sel.value = keep;
    });
  }

  function drawTypes() {
    var sel = byId("job-type"), keep = sel.value, seen = {}; clear(sel);
    sel.appendChild(opt("", state.rules.length ? "— choose a job type —" : "— record pay rules first —"));
    var cur = state.currentRules;
    (cur ? cur.rates : []).forEach(function (r) { seen[r.type] = 1; sel.appendChild(opt(r.type, r.type)); });
    state.rules.slice().reverse().forEach(function (rs) {
      rs.rates.forEach(function (r) {
        if (seen[r.type]) return; seen[r.type] = 1;
        sel.appendChild(opt(r.type, r.type + " (in older rules v" + rs.version + ")"));
      });
    });
    sel.value = keep;
  }

  function drawJobList() {
    var dl = byId("cb-jobs"); clear(dl);
    state.entries.forEach(function (e) { if (e.kind === "job" && e.status.state === "live") dl.appendChild(opt(e.job.id, e.job.closed + " · " + techName(e.job.tech))); });
  }

  /* ---------- stacked tables: each cell carries its column label for phones ---------- */

  function row(tbody, cells, className) {
    var tr = el("tr", className);
    var heads = tbody.parentNode.querySelectorAll("thead th");
    cells.forEach(function (c, i) {
      var td = el("td", c.cls || null);
      var label = heads[i] ? heads[i].textContent : "";
      if (label) td.setAttribute("data-label", label);
      if (c.node) td.appendChild(c.node); else td.textContent = c.text === undefined ? "" : c.text;
      tr.appendChild(td);
    });
    tbody.appendChild(tr);
    return tr;
  }
  function chip(text, level) { return el("span", "chip " + level, text); }
  function small(text) { return el("button", "small-btn", text); }

  /* ---------- month overview ---------- */

  function loadMonth() {
    if (!state || !month()) return;
    api("GET", "/api/month?month=" + encodeURIComponent(month())).then(drawMonth).catch(fail);
  }
  function drawMonth(o) {
    byId("month-name").textContent = o.monthName;
    var c = byId("month-counts"); clear(c);
    [["Total net pay", money(o.totalNet), ""], ["Technicians", o.rows.length, ""], ["Incomplete slips", o.incomplete, o.incomplete ? "red" : "green"]].forEach(function (x) {
      var d = el("div", "c " + x[2]); d.appendChild(el("div", "n", x[1])); d.appendChild(el("div", "l", x[0])); c.appendChild(d);
    });
    var p = byId("month-problems"); clear(p);
    o.problems.forEach(function (m) { p.appendChild(el("p", "problem", m)); });
    var tb = byId("month-table").querySelector("tbody"); clear(tb);
    byId("month-empty").hidden = o.rows.length > 0;
    o.rows.forEach(function (r) {
      var st = el("span", "states");
      if (r.incomplete) st.appendChild(chip("incomplete", "red"));
      if (r.negative) st.appendChild(chip("net below zero", "red"));
      if (r.overWarn) st.appendChild(chip("penalties over " + pct(state.settings.warnPenaltyBP) + "%", "amber"));
      if (r.issued) st.appendChild(chip(r.changed ? "changed since slip #" + r.issued.no : "issued #" + r.issued.no, r.changed ? "amber" : "green"));
      else if (!r.incomplete) st.appendChild(chip("not issued", "grey"));
      var open = small("Open slip");
      open.type = "button";
      open.addEventListener("click", function () { byId("slip-tech").value = r.tech; show("slip"); });
      row(tb, [{ text: r.name }, { text: r.jobs, cls: "num" }, { text: money(r.earnings), cls: "num" }, { text: money(r.penalties), cls: "num" }, { text: money(r.net), cls: "num strong" }, { node: st }, { node: open }]);
    });
  }

  /* ---------- slip ---------- */

  function loadSlip() {
    var box = byId("slip"); clear(box);
    byId("issue").disabled = true;
    if (!state) return;
    var tech = byId("slip-tech").value;
    if (!tech) { box.appendChild(el("p", "empty", "Choose a technician to see their slip for the month.")); return; }
    if (!month()) { box.appendChild(el("p", "empty", "Choose a pay month above.")); return; }
    api("GET", "/api/slip?tech=" + encodeURIComponent(tech) + "&month=" + encodeURIComponent(month())).then(drawSlip).catch(fail);
  }

  function drawSlip(c) {
    var s = c.slip, box = byId("slip"); clear(box);
    var head = el("div", "slip-head");
    head.appendChild(el("div", "firm", state.settings.firm || "Your firm (set the name under Technicians & settings)"));
    head.appendChild(el("h3", "slip-title", "Payout slip · " + s.techName + " (" + s.tech + ") · " + s.monthName));
    var status = c.issued
      ? (c.changed ? "Slip #" + c.issued.no + " was issued on " + day(c.issued.issuedAt) + " for " + money(c.issued.slip.net) + ". The pay has CHANGED since then by " + money(c.delta) + ": issue a revised slip." : "Issued as slip #" + c.issued.no + " on " + day(c.issued.issuedAt) + (c.issued.replaces ? ", replacing slip #" + c.issued.replaces : "") + ". Unchanged since.")
      : "Not issued yet: this is the pay as it stands today, " + state.today + ".";
    head.appendChild(el("p", "slip-status " + (c.issued && c.changed ? "warn" : ""), status));
    box.appendChild(head);

    s.problems.forEach(function (m) { box.appendChild(el("p", "problem", "Not worked out: " + m)); });

    var wrap = el("div", "tablewrap"); wrap.tabIndex = 0;
    var t = el("table", "breakdown stack slip-lines");
    var th = el("thead"), hr = el("tr");
    ["Date", "Job", "For", "How it was worked out", "Amount"].forEach(function (h, i) { hr.appendChild(el("th", i === 4 ? "num" : null, h)); });
    th.appendChild(hr); t.appendChild(th);
    var tb = el("tbody"); t.appendChild(tb);
    s.lines.forEach(function (l) {
      row(tb, [{ text: l.date }, { text: l.jobId || "—" }, { text: l.what }, { text: l.how }, { text: money(l.amount), cls: "num" + (l.amount < 0 ? " neg" : "") }]);
    });
    if (!s.lines.length) row(tb, [{ text: "" }, { text: "" }, { text: "No pay lines" }, { text: "Nothing earned or charged in this month." }, { text: money(0), cls: "num" }]);
    row(tb, [{ text: "" }, { text: "" }, { text: "Earnings" }, { text: s.jobs + " job(s), " + s.noShows + " no-show(s), " + s.callbacks + " callback(s) this month" }, { text: money(s.earnings), cls: "num" }], "sub");
    row(tb, [{ text: "" }, { text: "" }, { text: "Penalties" }, { text: "" }, { text: money(-s.penalties), cls: "num" + (s.penalties ? " neg" : "") }], "sub");
    row(tb, [{ text: "" }, { text: "" }, { text: s.problems.length ? "Net pay (INCOMPLETE)" : "Net pay" }, { text: "" }, { text: money(s.net), cls: "num" }], "total");
    wrap.appendChild(t); box.appendChild(wrap);

    if (s.negative) box.appendChild(el("p", "problem", "Penalties are larger than earnings: the net is below zero. Nothing is carried forward to next month by this tool; decide what happens to the shortfall yourself."));
    if (s.overWarn) box.appendChild(el("p", "warnline", "Penalties are " + (s.earnings ? "more than " + pct(s.warnBP) + "% of earnings" : "charged against no earnings") + ". If this technician is an employee, wage law may limit or forbid these deductions: see the note under Technicians & settings and check current rules."));
    s.notes.forEach(function (m) { box.appendChild(el("p", "slipnote", m)); });
    box.appendChild(el("p", "slipnote", "Amounts in " + (s.currency === "PHP" ? "Philippine pesos" : "Indian rupees") + ". Percentages are rounded half up to the paisa/centavo on each line; the totals are the exact sum of the lines. This slip is worked out from the firm's own pay rules and is not a statutory wage slip."));

    var btn = byId("issue");
    btn.disabled = s.problems.length > 0 || (c.issued && !c.changed);
    btn.textContent = c.issued ? "Issue a revised slip" : "Issue this slip";
  }

  byId("slip-tech").addEventListener("change", loadSlip);
  byId("month").addEventListener("change", function () { if (currentTab() === "slip") loadSlip(); else loadMonth(); });
  byId("print").addEventListener("click", function () { window.print(); });
  byId("issue").addEventListener("click", function () {
    api("POST", "/api/issue", { tech: byId("slip-tech").value, month: month() }).then(function (is) {
      flash("Issued as slip #" + is.no + (is.replaces ? ", replacing slip #" + is.replaces : "") + ". Print it or show it to the technician.", "ok");
      return load();
    }).catch(fail);
  });

  /* ---------- record a job ---------- */

  function resetJob() {
    correcting = 0;
    byId("job-form").reset();
    byId("job-reason-field").hidden = true;
    byId("job-cancel").hidden = true;
    byId("job-title").textContent = "Record a closed job";
    clear(byId("job-correcting"));
    noShowChanged();
  }
  function noShowChanged() {
    var off = byId("job-noshow").checked;
    ["job-km", "job-parts", "job-amc"].forEach(function (id) { var i = byId(id); i.disabled = off; if (off) i.value = ""; });
  }
  byId("job-noshow").addEventListener("change", noShowChanged);
  byId("job-cancel").addEventListener("click", resetJob);
  byId("job-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var body = {
      id: byId("job-id").value, tech: byId("job-tech").value, type: byId("job-type").value, closed: byId("job-closed").value,
      noShow: byId("job-noshow").checked, km: byId("job-km").value, parts: byId("job-parts").value, amc: byId("job-amc").value,
      note: byId("job-note").value, supersedes: correcting, reason: byId("job-reason").value
    };
    api("POST", "/api/job", body).then(function (r) {
      var msg = (correcting ? "Correction saved as entry #" : "Job saved as entry #") + r.entry.seq + ".";
      if (r.changed.length) msg += " This changes " + r.changed.join("; ") + ": open the slip to see the difference and issue a revised one.";
      flash(msg, r.changed.length ? "bad" : "ok");
      resetJob();
      return load();
    }).catch(fail);
  });

  function startCorrection(e) {
    resetJob();
    correcting = e.seq;
    var j = e.job;
    byId("job-id").value = j.id; byId("job-tech").value = j.tech; byId("job-type").value = j.type; byId("job-closed").value = j.closed;
    byId("job-noshow").checked = j.noShow; noShowChanged();
    if (!j.noShow) { byId("job-km").value = km(j.km); byId("job-parts").value = plain(j.parts); byId("job-amc").value = plain(j.amc); }
    byId("job-note").value = j.note || "";
    byId("job-reason-field").hidden = false; byId("job-cancel").hidden = false;
    byId("job-title").textContent = "Correct job " + j.id;
    byId("job-correcting").appendChild(el("p", "note", "Correcting entry #" + e.seq + ". The original stays in the log, marked as replaced by this correction."));
    show("job");
  }

  /* ---------- callbacks ---------- */

  function cbPreview() {
    var p = byId("cb-preview"), v = byId("cb-job").value.toLowerCase().replace(/[^a-z0-9]/g, "");
    p.textContent = "";
    if (!v) return;
    var hit = state.entries.filter(function (e) { return e.kind === "job" && e.status.state === "live" && e.job.id.toLowerCase().replace(/[^a-z0-9]/g, "") === v; })[0];
    p.textContent = hit ? "Job " + hit.job.id + " was closed on " + hit.job.closed + " by " + techName(hit.job.tech) + ". Any penalty falls on them." : "No current job matches this number yet.";
  }
  byId("cb-job").addEventListener("input", cbPreview);
  byId("cb-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "/api/callback", { jobId: byId("cb-job").value, date: byId("cb-date").value, note: byId("cb-note").value }).then(function (r) {
      var msg = "Callback saved as entry #" + r.entry.seq + ". Whether a penalty applies is shown on the slip for the callback's month.";
      if (r.changed.length) msg += " This changes " + r.changed.join("; ") + ".";
      flash(msg, r.changed.length ? "bad" : "ok");
      byId("cb-form").reset(); byId("cb-preview").textContent = "";
      return load();
    }).catch(fail);
  });

  /* ---------- log ---------- */

  function drawLog() {
    var tb = byId("log-table").querySelector("tbody"); clear(tb);
    byId("log-empty").hidden = state.entries.length > 0;
    state.entries.slice().reverse().forEach(function (e) {
      var what, date, detail, acts = el("span", "acts");
      if (e.kind === "job") {
        var j = e.job;
        what = (e.supersedes ? "Correction of #" + e.supersedes : "Job") + " " + j.id;
        date = j.closed;
        detail = techName(j.tech) + " · " + j.type + (j.noShow ? " · NO-SHOW" : " · " + km(j.km) + " km · parts " + money(j.parts) + " · AMC " + money(j.amc)) + (j.note ? " · " + j.note : "") + (e.reason ? " · reason: " + e.reason : "");
      } else if (e.kind === "callback") {
        what = "Callback on " + e.callback.jobId; date = e.callback.date; detail = e.callback.note || "";
      } else {
        what = "Void of #" + e.voids; date = day(e.recordedAt); detail = "reason: " + e.reason;
      }
      var st = e.kind === "void" ? chip("void", "grey")
        : e.status.state === "live" ? chip("current", "green")
          : chip(e.status.state + " by #" + e.status.by, "amber");
      if (e.status.state === "live" && e.kind !== "void") {
        if (e.kind === "job") { var cb = small("Correct"); cb.type = "button"; cb.addEventListener("click", function () { startCorrection(e); }); acts.appendChild(cb); }
        var vb = small("Void"); vb.type = "button"; vb.className = "small-btn danger";
        vb.addEventListener("click", function () {
          var reason = window.prompt("Why is entry #" + e.seq + " being voided? The reason is kept in the log.");
          if (reason === null) return;
          api("POST", "/api/void", { target: e.seq, reason: reason }).then(function (r) {
            flash("Entry #" + e.seq + " voided by entry #" + r.entry.seq + "." + (r.changed.length ? " This changes " + r.changed.join("; ") + "." : ""), r.changed.length ? "bad" : "ok");
            return load();
          }).catch(fail);
        });
        acts.appendChild(vb);
      }
      row(tb, [{ text: "#" + e.seq }, { text: e.recordedAt.replace("T", " ").slice(0, 16) }, { text: what }, { text: date }, { text: detail }, { node: st }, { node: acts }], e.status.state === "live" ? "" : "gone");
    });
  }

  /* ---------- rules ---------- */

  function describeRules(r) {
    var d = el("div", "rules-card");
    d.appendChild(el("h4", null, "Rules v" + r.version + " · in force from " + r.effectiveFrom + (r.note ? " · " + r.note : "")));
    d.appendChild(el("p", "hint", "Recorded " + r.recordedAt.replace("T", " ").slice(0, 16)));
    var ul = el("ul", "rules-list");
    ul.appendChild(el("li", null, "Visit pay: " + r.rates.map(function (x) { return x.type + " " + money(x.pay); }).join(" · ")));
    var prev = "0";
    ul.appendChild(el("li", null, "Distance: " + (r.slabs.length ? r.slabs.map(function (s) { var t = (prev === "0" ? "0" : "over " + prev) + "–" + km(s.upTo) + " km: " + money(s.pay); prev = km(s.upTo); return t; }).join(" · ") + " · past the top: " + money(r.beyondPerKm) + " per km" : "not paid")));
    ul.appendChild(el("li", null, "Commission: parts " + pct(r.partsBP) + "%, AMC " + pct(r.amcBP) + "%"));
    ul.appendChild(el("li", null, "Penalties: callback " + money(r.callbackPenalty) + " within " + r.callbackWindowDays + " day(s) of closing; no-show " + money(r.noShowPenalty)));
    ul.appendChild(el("li", null, "Base pay: " + (state.technicians.map(function (t) { return t.name + " " + (t.id in r.base ? money(r.base[t.id]) : "none"); }).join(" · ") || "no technicians")));
    d.appendChild(ul);
    return d;
  }

  function drawRules() {
    var cur = byId("rules-current"); clear(cur);
    if (state.currentRules) { cur.appendChild(el("p", "hint", "In force today, " + state.today + ":")); cur.appendChild(describeRules(state.currentRules)); }
    else cur.appendChild(el("p", "empty", state.rules.length ? "No rules are in force today: every version recorded takes effect later." : "No pay rules recorded yet. Fill in the form below; nothing is pre-filled, so every figure is your own."));
    var h = byId("rules-history"); clear(h);
    state.rules.slice().reverse().forEach(function (r) { h.appendChild(describeRules(r)); });
    if (!state.rules.length) h.appendChild(el("p", "empty", "None yet."));
    var base = byId("r-base"), keep = {};
    Array.prototype.forEach.call(base.querySelectorAll("input"), function (i) { keep[i.getAttribute("data-tech")] = i.value; });
    clear(base);
    if (!state.technicians.length) base.appendChild(el("p", "hint", "Add technicians first; their base pay goes here."));
    state.technicians.forEach(function (t) {
      var f = el("div", "field"), id = "r-base-" + t.id;
      var l = el("label", null, t.name + " (" + t.id + ")"); l.htmlFor = id;
      var w = el("div", "inp has-pre"); w.appendChild(el("span", "pre cur", symbol()));
      var i = el("input"); i.type = "text"; i.id = id; i.inputMode = "decimal"; i.setAttribute("data-tech", t.id); i.value = keep[t.id] || "";
      w.appendChild(i); f.appendChild(l); f.appendChild(w); base.appendChild(f);
    });
    if (!byId("r-rates").children.length) { addPair("r-rates", "Job type", "Visit pay", "", ""); }
    if (!byId("r-slabs").children.length) { addPair("r-slabs", "Up to km (inclusive)", "Flat pay", "", ""); }
  }

  var pairCount = 0;
  function addPair(boxId, aLabel, bLabel, a, b) {
    pairCount++;
    var line = el("div", "pair");
    [[aLabel, a, boxId === "r-rates" ? "text" : "decimal"], [bLabel, b, "decimal"]].forEach(function (x, k) {
      var f = el("div", "field"), id = boxId + "-" + pairCount + "-" + k;
      var l = el("label", null, x[0]); l.htmlFor = id;
      var w = el("div", "inp"), i = el("input"); i.type = "text"; i.id = id; i.value = x[1]; i.inputMode = x[2];
      i.className = k ? "pb" : "pa";
      w.appendChild(i); f.appendChild(l); f.appendChild(w); line.appendChild(f);
    });
    var rm = small("Remove"); rm.type = "button"; rm.setAttribute("aria-label", "Remove this " + (boxId === "r-rates" ? "job type" : "slab"));
    rm.addEventListener("click", function () { line.parentNode.removeChild(line); });
    line.appendChild(rm);
    byId(boxId).appendChild(line);
  }
  byId("r-add-rate").addEventListener("click", function () { addPair("r-rates", "Job type", "Visit pay", "", ""); });
  byId("r-add-slab").addEventListener("click", function () { addPair("r-slabs", "Up to km (inclusive)", "Flat pay", "", ""); });
  function pairs(boxId, a, b) {
    return Array.prototype.map.call(byId(boxId).querySelectorAll(".pair"), function (p) {
      var o = {}; o[a] = p.querySelector(".pa").value; o[b] = p.querySelector(".pb").value; return o;
    });
  }
  byId("r-prefill").addEventListener("click", function () {
    var r = state.currentRules;
    if (!r) { flash("No rules are in force today to start from.", "bad"); return; }
    clear(byId("r-rates")); clear(byId("r-slabs"));
    r.rates.forEach(function (x) { addPair("r-rates", "Job type", "Visit pay", x.type, plain(x.pay)); });
    r.slabs.forEach(function (x) { addPair("r-slabs", "Up to km (inclusive)", "Flat pay", km(x.upTo), plain(x.pay)); });
    byId("r-beyond").value = plain(r.beyondPerKm); byId("r-parts").value = pct(r.partsBP); byId("r-amc").value = pct(r.amcBP);
    byId("r-cbpen").value = plain(r.callbackPenalty); byId("r-cbwin").value = r.callbackWindowDays; byId("r-noshow").value = plain(r.noShowPenalty);
    byId("r-from").value = ""; byId("r-note").value = "";
    state.technicians.forEach(function (t) { var i = byId("r-base-" + t.id); if (i) i.value = t.id in r.base ? plain(r.base[t.id]) : ""; });
    flash("Copied rules v" + r.version + " into the form. Change what is changing and choose the date it takes effect.", "ok");
  });
  byId("rules-form").addEventListener("input", function () { rulesConfirm = false; clear(byId("rules-confirm")); });
  byId("rules-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var base = {};
    Array.prototype.forEach.call(byId("r-base").querySelectorAll("input"), function (i) { base[i.getAttribute("data-tech")] = i.value; });
    var body = {
      effectiveFrom: byId("r-from").value, note: byId("r-note").value, base: base,
      rates: pairs("r-rates", "type", "pay"), slabs: pairs("r-slabs", "upTo", "pay"),
      beyondPerKm: byId("r-beyond").value, partsPct: byId("r-parts").value, amcPct: byId("r-amc").value,
      callbackPenalty: byId("r-cbpen").value, callbackWindowDays: byId("r-cbwin").value, noShowPenalty: byId("r-noshow").value,
      confirm: rulesConfirm
    };
    api("POST", "/api/rules", body).then(function (r) {
      rulesConfirm = false; clear(byId("rules-confirm"));
      flash("New rules saved." + (r.changed.length ? " Out of date now: " + r.changed.join("; ") + "." : ""), r.changed.length ? "bad" : "ok");
      return load();
    }).catch(function (err) {
      if (err.status === 409 && err.payload && err.payload.changed) {
        var box = byId("rules-confirm"); clear(box);
        var n = el("div", "note");
        n.appendChild(el("strong", null, "Nothing saved yet. "));
        n.appendChild(document.createTextNode("These rules would change slips already issued: " + err.payload.changed.join("; ") + ". Press Save again to record them anyway; each of those slips will then show the difference."));
        box.appendChild(n);
        rulesConfirm = true;
        flash("Not saved: these rules would change issued slips. See the note above the Save button.", "bad");
        return;
      }
      fail(err);
    });
  });

  /* ---------- technicians & settings ---------- */

  function drawSetup() {
    var ul = byId("tech-list"); clear(ul);
    state.technicians.forEach(function (t) { ul.appendChild(el("li", null, t.name + " · " + t.id + " · added " + day(t.added))); });
    if (!state.technicians.length) ul.appendChild(el("li", "empty", "No technicians yet."));
    byId("s-firm").value = state.settings.firm || "";
    byId("s-cur").value = state.settings.currency;
    byId("s-cur").disabled = state.rules.length > 0;
    byId("s-warn").value = pct(state.settings.warnPenaltyBP);
  }
  byId("tech-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "/api/technician", { name: byId("tech-name").value }).then(function (t) {
      flash("Added " + t.name + " as " + t.id + ". Their base pay comes from the next rules you record.", "ok");
      byId("tech-name").value = "";
      return load();
    }).catch(fail);
  });
  byId("settings-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("PUT", "/api/settings", { firm: byId("s-firm").value, currency: byId("s-cur").value, warnPct: byId("s-warn").value }).then(function () {
      flash("Settings saved.", "ok"); return load();
    }).catch(fail);
  });

  load();
})();
