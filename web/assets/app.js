/* Narcotics & Dangerous Drugs Register — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file reads the answers
 * and draws them; it works nothing out for itself, so there is no second copy
 * of the balance arithmetic or the chain check to drift out of step with the one
 * that is tested.
 *
 * Quantities arrive and leave as strings. A JSON number would be read back here
 * as a 64-bit float, and a quantity in this register is the thing that turns a
 * clerical slip into a criminal matter, so it never touches one.
 *
 * Everything is built with createElement and textContent rather than innerHTML:
 * a patient name or a note is whatever the keeper typed, and it goes into the
 * page as text and never as markup. */
(function () {
  "use strict";

  /* ---------- small helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) {
    while (node.firstChild) node.removeChild(node.firstChild);
  }

  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) box.scrollIntoView({ block: "nearest" });
  }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (key) {
      var value = params[key];
      if (value === undefined || value === null || value === "") return;
      parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(value));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body, raw) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = raw ? "text/csv" : "application/json";
      options.body = raw ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function stamp(iso) {
    if (!iso) return "—";
    return String(iso).replace("T", " ").replace("Z", "");
  }

  function shortHash(hash) {
    if (!hash) return "—";
    return String(hash).slice(0, 12);
  }

  /* ---------- state the page keeps ---------- */

  var state = null;    // the last /api/state payload
  var stockBy = {};    // short code -> stock row
  var lastLedger = null;

  function drugFor(id) {
    var row = stockBy[id];
    return row ? row.drug : null;
  }

  function unitOf(id) {
    var drug = drugFor(id);
    return drug ? drug.unit : "";
  }

  function describe(drug) {
    if (!drug) return "";
    var parts = [drug.name];
    if (drug.strength) parts.push(drug.strength);
    if (drug.form) parts.push(drug.form);
    return parts.join(" ");
  }

  /* ---------- tabs ---------- */

  function show(name) {
    var buttons = document.querySelectorAll("[data-tab]");
    for (var i = 0; i < buttons.length; i++) {
      var active = buttons[i].getAttribute("data-tab") === name;
      buttons[i].setAttribute("aria-pressed", active ? "true" : "false");
      var panel = byId("panel-" + buttons[i].getAttribute("data-tab"));
      if (panel) panel.hidden = !active;
    }
    flash("");
    if (name === "ledger") loadLedger();
    if (name === "verify") runVerify();
  }

  var tabButtons = document.querySelectorAll("[data-tab]");
  for (var t = 0; t < tabButtons.length; t++) {
    (function (button) {
      button.addEventListener("click", function () { show(button.getAttribute("data-tab")); });
    })(tabButtons[t]);
  }

  /* ---------- the chain banner ---------- */

  function drawChain(verify) {
    var line = byId("chainline");
    clear(line);
    line.className = "chainline " + (verify.ok ? "intact" : "broken");
    if (verify.ok) {
      line.appendChild(el("span", "state", "Chain intact"));
      line.appendChild(el("span", null, verify.entries + (verify.entries === 1 ? " entry" : " entries") + ", every one linked to the one before it."));
    } else {
      line.appendChild(el("span", "state", "CHAIN BROKEN at entry " + verify.breakAtSeq));
      line.appendChild(el("span", null, verify.reason));
    }
    line.appendChild(el("span", "hash", "head " + verify.headHash));
  }

  /* ---------- balances ---------- */

  function drawCounts(totals) {
    var box = byId("stock-counts");
    clear(box);
    [
      { n: totals.drugs, l: "drugs on your list", cls: "" },
      { n: totals.entries, l: "entries recorded", cls: "accent" },
      { n: totals.corrections, l: "corrections", cls: totals.corrections ? "warn" : "" },
      { n: totals.zero, l: "at nought", cls: "" },
      { n: totals.noMovement, l: "never moved", cls: "" }
    ].forEach(function (item) {
      var card = el("div", "c " + item.cls);
      card.appendChild(el("div", "n", item.n));
      card.appendChild(el("div", "l", item.l));
      box.appendChild(card);
    });
  }

  function drawStock() {
    var body = byId("stock-table").querySelector("tbody");
    clear(body);
    var rows = state.stock || [];
    byId("stock-empty").hidden = rows.length > 0;
    byId("stock-table").parentNode.hidden = rows.length === 0;

    rows.forEach(function (row) {
      var tr = el("tr");
      if (row.balance === "0") tr.classList.add("zero");
      if (row.drug.retired) tr.classList.add("retired");

      var name = el("td");
      name.appendChild(el("strong", null, row.drug.name));
      var sub = el("span", "sub2", [row.drug.strength, row.drug.form, row.drug.id].filter(Boolean).join(" · "));
      name.appendChild(sub);
      if (row.drug.retired) name.appendChild(el("span", "flag", "retired"));
      tr.appendChild(name);

      tr.appendChild(el("td", null, row.drug.schedule || "—"));
      tr.appendChild(el("td", "num", row.received));
      tr.appendChild(el("td", "num", row.issued));
      tr.appendChild(el("td", "num bal", row.balance));
      tr.appendChild(el("td", null, row.drug.unit));
      // Received less issued will not equal the balance where something has
      // been corrected, so say so on the row rather than leaving a reader to
      // wonder whether the arithmetic is wrong.
      var count = el("td", "num", row.entries);
      if (row.corrections) {
        count.appendChild(el("span", "flag", row.corrections === 1 ? "1 corrected" : row.corrections + " corrected"));
      }
      tr.appendChild(count);
      tr.appendChild(el("td", "mono", row.entries ? stamp(row.lastMove) : "never"));

      var acts = el("td", "acts");
      var open = el("button", null, "Register");
      open.type = "button";
      open.addEventListener("click", function () {
        byId("l-drug").value = row.drug.id;
        show("ledger");
      });
      acts.appendChild(open);
      tr.appendChild(acts);
      body.appendChild(tr);
    });
  }

  byId("check-run").addEventListener("click", function () {
    var drug = byId("check-drug").value;
    var counted = byId("check-counted").value;
    api("GET", "/api/check" + query({ drug: drug, counted: counted })).then(function (result) {
      var box = byId("check-result");
      clear(box);
      var panel = el("div", "verdict " + (result.agrees ? "good" : "bad"));
      panel.appendChild(el("h3", null, result.agrees ? "The count agrees with the register" : "The count does not agree with the register"));
      panel.appendChild(el("p", null, result.verdict));
      var dl = el("dl");
      [
        ["Register derives", result.derived + " " + result.unit],
        ["Counted", result.counted + " " + result.unit],
        ["Difference", result.difference + " " + result.unit]
      ].forEach(function (pair) {
        var wrap = el("div");
        wrap.appendChild(el("dt", null, pair[0]));
        wrap.appendChild(el("dd", "bignum", pair[1]));
        dl.appendChild(wrap);
      });
      panel.appendChild(dl);
      panel.appendChild(el("p", null, "Nothing has been recorded by this comparison. A physical count is not a movement."));
      box.appendChild(panel);
      flash("");
    }).catch(fail);
  });

  /* ---------- recording ---------- */

  function showBalanceHint() {
    var id = byId("i-drug").value;
    var row = stockBy[id];
    byId("i-unit").textContent = unitOf(id) ? "in " + unitOf(id) : "";
    byId("i-balance").textContent = row
      ? "The register holds " + row.balance + " " + row.drug.unit + ". An issue larger than that is refused."
      : "";
  }

  byId("i-drug").addEventListener("change", showBalanceHint);
  byId("r-drug").addEventListener("change", function () {
    var unit = unitOf(byId("r-drug").value);
    byId("r-unit").textContent = unit ? "in " + unit : "";
  });

  byId("receive-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("POST", "/api/entry", {
      kind: "receipt",
      drugId: byId("r-drug").value,
      quantity: byId("r-qty").value,
      assertedDate: byId("r-date").value,
      supplier: byId("r-supplier").value,
      invoiceRef: byId("r-invoice").value,
      recordedBy: byId("r-by").value,
      witness: byId("r-witness").value,
      note: byId("r-note").value
    }).then(function (result) {
      flash("Entry " + result.entry.seq + " appended. " + describe(drugFor(result.entry.drugId)) +
        " now derives a balance of " + result.balance + " " + result.entry.unit + ".", "ok");
      byId("r-qty").value = "";
      byId("r-invoice").value = "";
      byId("r-note").value = "";
      return refresh();
    }).catch(fail);
  });

  byId("issue-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("POST", "/api/entry", {
      kind: "issue",
      drugId: byId("i-drug").value,
      quantity: byId("i-qty").value,
      assertedDate: byId("i-date").value,
      prescriber: byId("i-prescriber").value,
      prescriberRegNo: byId("i-reg").value,
      patient: byId("i-patient").value,
      patientRef: byId("i-patientref").value,
      prescriptionRef: byId("i-rx").value,
      recordedBy: byId("i-by").value,
      witness: byId("i-witness").value,
      note: byId("i-note").value
    }).then(function (result) {
      flash("Entry " + result.entry.seq + " appended. " + describe(drugFor(result.entry.drugId)) +
        " now derives a balance of " + result.balance + " " + result.entry.unit + ".", "ok");
      byId("i-qty").value = "";
      byId("i-patient").value = "";
      byId("i-patientref").value = "";
      byId("i-rx").value = "";
      byId("i-note").value = "";
      return refresh();
    }).catch(fail);
  });

  /* ---------- the register for one drug ---------- */

  function entryLabel(row) {
    if (row.entry.kind === "receipt") return "Received";
    if (row.entry.kind === "issue") return "Issued";
    var what = row.reversesKind === "receipt" ? "receipt" : "issue";
    return "Correction — cancels " + what + " " + row.entry.reversesSeq;
  }

  function counterparty(entry) {
    if (entry.kind === "receipt") {
      return [entry.supplier, entry.invoiceRef].filter(Boolean).join(" · ") || "—";
    }
    if (entry.kind === "issue") {
      var who = [entry.patient, entry.patientRef].filter(Boolean).join(" · ");
      var rx = [entry.prescriber, entry.prescriberRegNo, entry.prescriptionRef].filter(Boolean).join(" · ");
      return [who, rx].filter(Boolean).join(" — ") || "—";
    }
    return entry.reason || "—";
  }

  function drawLedger(payload) {
    lastLedger = payload;
    var head = byId("ledger-head");
    clear(head);
    var box = el("div", "ledger-head");
    var left = el("div");
    left.appendChild(el("div", "l", "Derived balance"));
    left.appendChild(el("div", "big", payload.balance + " " + (payload.drug.unit || "")));
    box.appendChild(left);
    var meta = el("div", "meta");
    meta.appendChild(el("div", null, describe(payload.drug) || payload.drugId));
    if (payload.drug.schedule) {
      meta.appendChild(el("div", null, "Schedule as you recorded it: " + payload.drug.schedule +
        (payload.drug.scheduleSource ? " (from " + payload.drug.scheduleSource + ")" : " — no source recorded")));
    }
    meta.appendChild(el("div", null, payload.rows.length + (payload.rows.length === 1 ? " entry" : " entries") + ", replayed in recording order"));
    box.appendChild(meta);
    head.appendChild(box);

    var body = byId("ledger-table").querySelector("tbody");
    clear(body);
    byId("ledger-empty").hidden = payload.rows.length > 0;
    byId("ledger-table").parentNode.hidden = payload.rows.length === 0;

    payload.rows.forEach(function (row) {
      var tr = el("tr");
      if (row.reversedBySeq) tr.classList.add("reversed");
      if (row.entry.kind === "reversal") tr.classList.add("correction");

      tr.appendChild(el("td", "num", row.entry.seq));
      tr.appendChild(el("td", "mono", stamp(row.entry.recordedAt)));

      var kind = el("td", "kind");
      kind.appendChild(el("span", null, entryLabel(row)));
      if (row.reversedBySeq) kind.appendChild(el("span", "flag", "cancelled by " + row.reversedBySeq));
      if (row.entry.note) kind.appendChild(el("span", "sub2", row.entry.note));
      tr.appendChild(kind);

      var movesIn = row.entry.kind === "receipt" || (row.entry.kind === "reversal" && row.reversesKind === "issue");
      tr.appendChild(el("td", "num", movesIn ? row.entry.quantity : ""));
      tr.appendChild(el("td", "num", movesIn ? "" : row.entry.quantity));
      tr.appendChild(el("td", "num bal", row.balance));

      var date = el("td", "mono");
      date.appendChild(el("span", null, row.entry.assertedDate || "not stated"));
      if (row.assertedOutOfOrder) date.appendChild(el("span", "flag", "earlier than the row above"));
      tr.appendChild(date);

      tr.appendChild(el("td", null, counterparty(row.entry)));
      tr.appendChild(el("td", null, [row.entry.recordedBy, row.entry.witness].filter(Boolean).join(" / ") || "—"));
      tr.appendChild(el("td", "mono", shortHash(row.entry.hash)));
      body.appendChild(tr);
    });
  }

  function loadLedger() {
    var drug = byId("l-drug").value;
    if (!drug) {
      clear(byId("ledger-head"));
      byId("ledger-empty").hidden = false;
      return Promise.resolve();
    }
    return api("GET", "/api/ledger" + query({ drug: drug })).then(drawLedger).catch(fail);
  }

  byId("l-drug").addEventListener("change", loadLedger);
  byId("ledger-print").addEventListener("click", function () { window.print(); });

  /* ---------- corrections ---------- */

  function drawCorrectPreview() {
    var box = byId("correct-preview");
    clear(box);
    var seq = parseInt(byId("c-seq").value, 10);
    if (!seq || !lastLedger) return;
    var found = null;
    lastLedger.rows.forEach(function (row) { if (row.entry.seq === seq) found = row; });
    if (!found) return;
    var panel = el("div", "preview");
    panel.appendChild(el("div", "l", "Entry " + seq + ", as recorded"));
    panel.appendChild(el("div", null, entryLabel(found) + " · " + found.entry.quantity + " " + found.entry.unit +
      " of " + found.entry.drugName + " · recorded " + stamp(found.entry.recordedAt) + " by " + found.entry.recordedBy));
    panel.appendChild(el("div", null, counterparty(found.entry)));
    box.appendChild(panel);
  }

  byId("c-seq").addEventListener("input", drawCorrectPreview);

  byId("correct-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("POST", "/api/correction", {
      seq: parseInt(byId("c-seq").value, 10),
      reason: byId("c-reason").value,
      recordedBy: byId("c-by").value
    }).then(function (result) {
      flash("Correction appended as entry " + result.entry.seq + ", cancelling entry " + result.entry.reversesSeq +
        ". The balance is now " + result.balance + " " + result.entry.unit + ". The original entry is still in the register.", "ok");
      byId("c-seq").value = "";
      byId("c-reason").value = "";
      clear(byId("correct-preview"));
      return refresh().then(loadLedger);
    }).catch(fail);
  });

  /* ---------- verification ---------- */

  function drawVerify(result) {
    var box = byId("verify-result");
    clear(box);
    var panel = el("div", "verdict " + (result.ok ? "good" : "bad"));
    if (result.ok) {
      panel.appendChild(el("h3", null, "The chain holds"));
      panel.appendChild(el("p", null, "All " + result.entries + (result.entries === 1 ? " entry" : " entries") +
        " re-hash to the value stored with them, and each links to the one before it. Nothing has been altered, removed from the middle, reordered or back-dated since it was recorded."));
      if (result.headChecked) {
        panel.appendChild(el("p", null, result.headMatches
          ? "The register also ends where you recorded it ending, so nothing has been removed from the end either."
          : "The head hash you gave does not match."));
      } else {
        panel.appendChild(el("p", null, "Entries removed from the end of the file cannot be caught this way. Record the head hash below and give it back here next time."));
      }
    } else {
      panel.appendChild(el("h3", null, result.breakAtSeq
        ? "Broken at entry " + result.breakAtSeq + " (position " + (result.breakAtIndex + 1) + " in the file)"
        : "Broken"));
      panel.appendChild(el("p", null, result.reason));
      panel.appendChild(el("p", null, "Do not record anything further until this is resolved. Keep a copy of the data file as it stands — it is the evidence."));
    }
    box.appendChild(panel);
    byId("head-hash").textContent = result.headHash;
  }

  function runVerify() {
    return api("GET", "/api/verify" + query({ head: byId("v-head").value })).then(function (result) {
      drawVerify(result);
      drawChain(result);
    }).catch(fail);
  }

  byId("verify-run").addEventListener("click", function () { runVerify(); });

  /* ---------- the drug list ---------- */

  function drawDrugs() {
    var body = byId("drug-table").querySelector("tbody");
    clear(body);
    var rows = state.stock || [];
    byId("drug-empty").hidden = rows.length > 0;
    byId("drug-table").parentNode.hidden = rows.length === 0;

    rows.forEach(function (row) {
      var tr = el("tr");
      if (row.drug.retired) tr.classList.add("retired");
      tr.appendChild(el("td", "mono", row.drug.id));
      var name = el("td");
      name.appendChild(el("span", null, describe(row.drug)));
      if (row.drug.notes) name.appendChild(el("span", "sub2", row.drug.notes));
      tr.appendChild(name);
      tr.appendChild(el("td", null, row.drug.unit));
      tr.appendChild(el("td", null, row.drug.schedule || "—"));
      var source = el("td", null, row.drug.scheduleSource || (row.drug.schedule ? "" : "—"));
      if (row.drug.schedule && !row.drug.scheduleSource) source.appendChild(el("span", "flag", "no source"));
      tr.appendChild(source);
      tr.appendChild(el("td", "num", row.entries));

      var acts = el("td", "acts");
      var edit = el("button", null, "Edit");
      edit.type = "button";
      edit.addEventListener("click", function () { loadDrugIntoForm(row.drug); });
      acts.appendChild(edit);

      var retire = el("button", null, row.drug.retired ? "Un-retire" : "Retire");
      retire.type = "button";
      retire.addEventListener("click", function () {
        api("POST", "/api/drug/retire" + query({ drug: row.drug.id, retired: row.drug.retired ? "no" : "yes" }))
          .then(function () { flash(""); return refresh(); }).catch(fail);
      });
      acts.appendChild(retire);

      if (row.entries === 0) {
        var remove = el("button", "danger", "Delete");
        remove.type = "button";
        remove.addEventListener("click", function () {
          api("DELETE", "/api/drug" + query({ drug: row.drug.id }))
            .then(function () { flash("Removed " + row.drug.name + " from the list.", "ok"); return refresh(); })
            .catch(fail);
        });
        acts.appendChild(remove);
      }
      tr.appendChild(acts);
      body.appendChild(tr);
    });
  }

  function loadDrugIntoForm(drug) {
    byId("d-id").value = drug.id;
    byId("d-name").value = drug.name;
    byId("d-unit").value = drug.unit;
    byId("d-strength").value = drug.strength || "";
    byId("d-form").value = drug.form || "";
    byId("d-schedule").value = drug.schedule || "";
    byId("d-source").value = drug.scheduleSource || "";
    byId("d-notes").value = drug.notes || "";
    show("drugs");
    byId("d-name").focus();
  }

  byId("drug-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("PUT", "/api/drug", {
      id: byId("d-id").value,
      name: byId("d-name").value,
      unit: byId("d-unit").value,
      strength: byId("d-strength").value,
      form: byId("d-form").value,
      schedule: byId("d-schedule").value,
      scheduleSource: byId("d-source").value,
      notes: byId("d-notes").value,
      retired: false
    }).then(function (result) {
      var message = "Saved " + result.drug.name + ".";
      if (result.warnings && result.warnings.length) message += " " + result.warnings.join(" ");
      flash(message, result.warnings && result.warnings.length ? null : "ok");
      byId("drug-form").reset();
      return refresh();
    }).catch(fail);
  });

  byId("drug-import-run").addEventListener("click", function () {
    var body = byId("drug-import").value;
    if (!body.trim()) { flash("Paste a CSV first.", "bad"); return; }
    api("POST", "/api/drugs.csv", body, true).then(function (result) {
      var box = byId("import-report");
      clear(box);
      var panel = el("div", "preview");
      panel.appendChild(el("div", "l", "Imported"));
      panel.appendChild(el("div", null, "Your drug list now holds " + result.drugs + (result.drugs === 1 ? " drug." : " drugs.")));
      if (result.warnings && result.warnings.length) {
        var list = el("ul", "warn-list");
        result.warnings.forEach(function (warning) { list.appendChild(el("li", null, warning)); });
        panel.appendChild(list);
      }
      box.appendChild(panel);
      byId("drug-import").value = "";
      flash("");
      return refresh();
    }).catch(fail);
  });

  /* ---------- export & settings ---------- */

  byId("export-run").addEventListener("click", function () {
    var params = {
      drug: byId("x-drug").value,
      from: byId("x-from").value,
      to: byId("x-to").value,
      identify: byId("x-identify").checked ? "yes" : "no"
    };
    window.location.href = "/api/register.csv" + query(params);
  });

  byId("facility-save").addEventListener("click", function () {
    api("PUT", "/api/facility", {
      name: byId("f-name").value,
      licenceNo: byId("f-licence").value,
      address: byId("f-address").value,
      personInCharge: byId("f-person").value,
      market: byId("f-market").value
    }).then(function (fresh) {
      applyState(fresh);
      flash("Saved.", "ok");
    }).catch(fail);
  });

  function drawFacility() {
    var f = state.facility || {};
    byId("f-name").value = f.name || "";
    byId("f-licence").value = f.licenceNo || "";
    byId("f-address").value = f.address || "";
    byId("f-person").value = f.personInCharge || "";
    byId("f-market").value = f.market || "";
  }

  /* ---------- drug selects ---------- */

  function fillSelect(select, rows, includeBlank) {
    var keep = select.value;
    clear(select);
    if (includeBlank) {
      // The value has to be set explicitly: an <option> without one falls back
      // to its own text, which would export a filter on a drug called
      // "Every drug" and quietly produce an empty file.
      var all = el("option", null, "Every drug");
      all.value = "";
      select.appendChild(all);
    }
    rows.forEach(function (row) {
      if (row.drug.retired) return;
      var option = el("option", null, describe(row.drug) + " · " + row.balance + " " + row.drug.unit);
      option.value = row.drug.id;
      select.appendChild(option);
    });
    if (keep) {
      for (var i = 0; i < select.options.length; i++) {
        if (select.options[i].value === keep) { select.value = keep; return; }
      }
    }
  }

  function drawSelects() {
    var rows = state.stock || [];
    ["r-drug", "i-drug", "l-drug", "check-drug"].forEach(function (id) {
      fillSelect(byId(id), rows, false);
    });
    fillSelect(byId("x-drug"), rows, true);
    showBalanceHint();
    byId("r-unit").textContent = unitOf(byId("r-drug").value) ? "in " + unitOf(byId("r-drug").value) : "";
  }

  /* ---------- load ---------- */

  function applyState(fresh) {
    state = fresh;
    stockBy = {};
    (state.stock || []).forEach(function (row) { stockBy[row.drug.id] = row; });

    byId("data-file").textContent = state.dataFile;
    byId("data-file-full").textContent = state.dataFile;
    byId("export-notice").textContent = state.exportNotice;
    if (!byId("r-date").value) byId("r-date").value = state.today;
    if (!byId("i-date").value) byId("i-date").value = state.today;

    drawChain(state.verify);
    drawCounts(state.totals);
    drawStock();
    drawDrugs();
    drawSelects();
    drawFacility();
    byId("head-hash").textContent = state.verify.headHash;

    if (!state.verify.ok) {
      flash("The chain does not verify: " + state.verify.reason, "bad");
    }
  }

  function refresh() {
    return api("GET", "/api/state").then(applyState).catch(fail);
  }

  refresh();
})();
