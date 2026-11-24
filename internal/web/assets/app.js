(() => {
  "use strict";

  const state = {
    health: null,
    profile: null,
    stats: null,
    clients: [],
    invoices: [],
    plugins: [],
    activeTab: "overview",
    filterStatus: "",
    filterQuery: "",
    lineItems: [
      { description: "", qty: "1", rate: "150.00" }
    ]
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  // ---------- Theme ----------
  function initTheme() {
    const saved = localStorage.getItem("billzero-theme");
    const preferred =
      saved ||
      (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches
        ? "dark"
        : "light");
    applyTheme(preferred);
  }

  function applyTheme(theme) {
    document.documentElement.setAttribute("data-theme", theme);
    localStorage.setItem("billzero-theme", theme);
    const btn = $("#theme-toggle");
    if (btn) btn.textContent = theme === "dark" ? "Light" : "Dark";
  }

  // ---------- Integer-Cent Money Math (Zero Floating Point Bugs) ----------
  function parseCents(raw) {
    const s = String(raw ?? "").trim().replace(/[$,\s]/g, "");
    if (!s) return 0;
    const m = /^(\d*)(?:\.(\d{0,2}))?$/.exec(s);
    if (!m) return 0;
    const whole = parseInt(m[1] || "0", 10);
    const fracStr = (m[2] || "").padEnd(2, "0");
    const frac = parseInt(fracStr, 10);
    return whole * 100 + frac;
  }

  function parseQuantityMilli(raw) {
    const s = String(raw ?? "").trim().replace(/,/g, "");
    if (!s) return 0;
    const m = /^(\d*)(?:\.(\d{0,3}))?$/.exec(s);
    if (!m) return 0;
    const whole = parseInt(m[1] || "0", 10);
    const fracStr = (m[2] || "").padEnd(3, "0");
    const frac = parseInt(fracStr, 10);
    return whole * 1000 + frac;
  }

  function parsePercentToBps(raw) {
    const s = String(raw ?? "").trim().replace(/%/g, "");
    if (!s) return 0;
    const cents = parseCents(s);
    return Math.min(10000, Math.max(0, cents));
  }

  function calcLineTotalCents(qtyMilli, unitCents) {
    return Math.floor((qtyMilli * unitCents + 500) / 1000);
  }

  function calcTaxCents(taxableCents, taxBps) {
    if (taxableCents <= 0 || taxBps <= 0) return 0;
    return Math.floor((taxableCents * taxBps + 5000) / 10000);
  }

  function formatCents(cents, currency) {
    const cur = (currency || "USD").toUpperCase();
    const neg = cents < 0;
    const abs = Math.abs(Math.trunc(cents || 0));
    const dollars = Math.floor(abs / 100);
    const rem = String(abs % 100).padStart(2, "0");
    const formatted = dollars.toLocaleString("en-US") + "." + rem;
    let prefix = cur + " ";
    if (cur === "USD") prefix = "$";
    else if (cur === "CAD") prefix = "CA$";
    else if (cur === "AUD") prefix = "A$";
    return (neg ? "-" : "") + prefix + formatted;
  }

  function formatBps(bps) {
    const n = Math.trunc(bps || 0);
    const whole = Math.floor(n / 100);
    const rem = n % 100;
    if (rem === 0) return `${whole}%`;
    return `${whole}.${String(rem).padStart(2, "0").replace(/0+$/, "")}%`;
  }

  function formatCentsInput(cents) {
    const abs = Math.abs(Math.trunc(cents || 0));
    return `${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
  }

  function formatQtyInput(milli) {
    const whole = Math.floor(milli / 1000);
    const rem = milli % 1000;
    if (rem === 0) return String(whole);
    return `${whole}.${String(rem).padStart(3, "0").replace(/0+$/, "")}`;
  }

  function esc(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function todayISO(offsetDays = 0) {
    const d = new Date();
    d.setDate(d.getDate() + offsetDays);
    return d.toISOString().slice(0, 10);
  }

  let toastTimer = null;
  function showToast(htmlMessage, durationMs = 4500) {
    const el = $("#toast");
    if (!el) return;
    el.innerHTML = htmlMessage;
    el.classList.add("visible");
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove("visible"), durationMs);
  }

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
      ...opts
    });
    const text = await res.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      data = { error: text };
    }
    if (!res.ok) {
      throw new Error((data && data.error) || `HTTP ${res.status}`);
    }
    return data;
  }

  // ---------- Navigation ----------
  function switchTab(tab) {
    state.activeTab = tab;
    $$(".nav-tab").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.tab === tab);
    });
    $$(".view").forEach((v) => {
      v.classList.toggle("active", v.id === `view-${tab}`);
    });
    if (tab === "builder") {
      populateClientSelect();
      renderLineItems();
      recalcBuilder();
      checkEUVATHint();
    }
  }

  // ---------- Data Load ----------
  async function loadAll() {
    try {
      const [health, profile, stats, clients, invoices, pluginsResp] = await Promise.all([
        api("/api/health"),
        api("/api/profile"),
        api("/api/stats"),
        api("/api/clients"),
        api("/api/invoices"),
        api("/api/plugins")
      ]);
      state.health = health;
      state.profile = profile;
      state.stats = stats;
      state.clients = clients || [];
      state.invoices = invoices || [];
      state.plugins = (pluginsResp && pluginsResp.plugins) || [];

      renderHeaderMode();
      renderOverview();
      renderInvoicesTable();
      renderClientsTable();
      populateClientSelect();
      renderPlugins();
      renderProfileForm();
    } catch (err) {
      showToast(`Failed to load data: ${esc(err.message)}`);
    }
  }

  async function refreshInvoicesAndStats() {
    const params = new URLSearchParams();
    if (state.filterStatus) params.set("status", state.filterStatus);
    if (state.filterQuery) params.set("q", state.filterQuery);
    const qs = params.toString() ? `?${params.toString()}` : "";

    const [stats, invoices] = await Promise.all([
      api("/api/stats"),
      api(`/api/invoices${qs}`)
    ]);
    state.stats = stats;
    state.invoices = invoices || [];
    renderOverview();
    renderInvoicesTable();
  }

  function renderHeaderMode() {
    const mode = state.health && state.health.payment_mode;
    const pill = $("#payment-mode-pill");
    const box = $("#stripe-status-box");
    if (mode === "stripe") {
      if (pill) pill.textContent = "Stripe API Active | $0 Markup";
      if (box) {
        box.textContent =
          "Mode: LIVE STRIPE API\nEndpoint: POST /v1/prices + POST /v1/payment_links\nPlatform Fee: $0.00 (Direct Stripe settlement)";
      }
    } else {
      if (pill) pill.textContent = "Offline Simulator | $0 Fees";
      if (box) {
        box.textContent =
          "Mode: OFFLINE TEST-MODE SIMULATOR\nCheckout URL: http://127.0.0.1:8080/pay/<signed-token>\nTo enable live Stripe Payment Links:\n  export STRIPE_API_KEY=<your_stripe_secret_key>\n  billzero serve";
      }
    }
  }

  // ---------- Overview & Cashflow SVG Chart ----------
  function renderOverview() {
    const s = state.stats;
    if (!s) return;
    const cur = s.currency || "USD";
    $("#kpi-paid").textContent = formatCents(s.paid_revenue_cents, cur);
    $("#kpi-paid-meta").textContent = `${s.paid_count} paid invoice${s.paid_count === 1 ? "" : "s"}`;
    $("#kpi-outstanding").textContent = formatCents(s.outstanding_balance_cents, cur);
    $("#kpi-outstanding-meta").textContent = `${s.sent_count} sent, ${s.overdue_count} overdue`;
    $("#kpi-total").textContent = formatCents(s.total_invoiced_cents, cur);
    $("#kpi-total-meta").textContent = `${s.client_count} client${s.client_count === 1 ? "" : "s"} on file`;
    $("#kpi-overdue").textContent = String(s.overdue_count);
    $("#kpi-overdue-meta").textContent = `${s.draft_count} draft${s.draft_count === 1 ? "" : "s"} (${formatCents(s.draft_cents, cur)})`;

    renderCashflowChart(s.monthly_cashflow || [], cur);
    renderInvoiceTableInto($("#recent-invoices-table"), state.invoices.slice(0, 6));
  }

  function renderCashflowChart(series, cur) {
    const el = $("#cashflow-chart");
    if (!el) return;
    const w = 780;
    const h = 190;
    const padL = 72;
    const padR = 16;
    const padT = 16;
    const padB = 30;
    const plotW = w - padL - padR;
    const plotH = h - padT - padB;

    let maxVal = 10000;
    for (const pt of series) {
      if (pt.invoiced_cents > maxVal) maxVal = pt.invoiced_cents;
      if (pt.paid_cents > maxVal) maxVal = pt.paid_cents;
    }

    const gridLines = [0, 0.5, 1].map((ratio) => {
      const y = padT + plotH - ratio * plotH;
      const val = Math.round(maxVal * ratio);
      return `
        <line x1="${padL}" y1="${y.toFixed(1)}" x2="${w - padR}" y2="${y.toFixed(1)}" stroke="var(--border)" stroke-width="1" />
        <text x="${padL - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end" font-family="var(--font-mono)" font-size="10" fill="var(--text-muted)">${esc(formatCents(val, cur))}</text>
      `;
    });

    const n = Math.max(1, series.length);
    const groupW = plotW / n;
    const barW = Math.min(28, groupW * 0.28);

    const bars = series.map((pt, idx) => {
      const cx = padL + idx * groupW + groupW / 2;
      const invH = (pt.invoiced_cents / maxVal) * plotH;
      const paidH = (pt.paid_cents / maxVal) * plotH;
      const invY = padT + plotH - invH;
      const paidY = padT + plotH - paidH;
      return `
        <rect x="${(cx - barW - 2).toFixed(1)}" y="${invY.toFixed(1)}" width="${barW.toFixed(1)}" height="${Math.max(1, invH).toFixed(1)}" rx="3" fill="var(--chart-invoiced)">
          <title>${esc(pt.month)} Invoiced: ${esc(formatCents(pt.invoiced_cents, cur))}</title>
        </rect>
        <rect x="${(cx + 2).toFixed(1)}" y="${paidY.toFixed(1)}" width="${barW.toFixed(1)}" height="${Math.max(1, paidH).toFixed(1)}" rx="3" fill="var(--chart-paid)">
          <title>${esc(pt.month)} Paid: ${esc(formatCents(pt.paid_cents, cur))}</title>
        </rect>
        <text x="${cx.toFixed(1)}" y="${h - 8}" text-anchor="middle" font-family="var(--font-mono)" font-size="11" fill="var(--text-secondary)">${esc(pt.month)}</text>
      `;
    });

    el.innerHTML = `
      <svg viewBox="0 0 ${w} ${h}" width="100%" height="${h}" role="img" aria-label="Monthly cashflow chart">
        ${gridLines.join("")}
        ${bars.join("")}
      </svg>
    `;
  }

  // ---------- Invoices Table ----------
  function renderInvoicesTable() {
    renderInvoiceTableInto($("#invoices-table"), state.invoices);
  }

  function renderInvoiceTableInto(container, list) {
    if (!container) return;
    if (!list || list.length === 0) {
      container.innerHTML = `<div class="empty-state">No invoices match your filter. Create your first invoice to generate a native PDF.</div>`;
      return;
    }

    const rows = list.map((inv) => {
      const badgeClass = `badge badge-${esc(inv.status)}`;
      const payCell = inv.payment_link_url
        ? `<a class="btn btn-sm" href="${esc(inv.payment_link_url)}" target="_blank" rel="noopener">Checkout</a>`
        : `<button class="btn btn-sm" data-action="paylink" data-id="${inv.id}">Pay Link</button>`;

      const markPaidBtn =
        inv.status !== "paid" && inv.status !== "void"
          ? `<button class="btn btn-sm" data-action="mark-paid" data-id="${inv.id}">Mark Paid</button>`
          : "";

      return `
        <tr>
          <td class="mono" style="font-weight:600;">${esc(inv.invoice_number)}</td>
          <td>
            <div style="font-weight:500;">${esc(inv.client_name)}</div>
            <div style="font-size:12px;color:var(--text-muted);">${esc(inv.client_company || inv.client_email)}</div>
          </td>
          <td class="mono" style="font-size:12px;color:var(--text-secondary);">${esc(inv.issue_date)}</td>
          <td class="mono" style="font-size:12px;color:var(--text-secondary);">${esc(inv.due_date)}</td>
          <td><span class="${badgeClass}">${esc(inv.status)}</span></td>
          <td class="num" style="font-weight:600;">${esc(formatCents(inv.total_cents, inv.currency))}</td>
          <td>
            <div class="actions-cell">
              <a class="btn btn-sm" href="/api/invoices/${inv.id}/pdf" download="${esc(inv.invoice_number)}.pdf">PDF</a>
              ${payCell}
              ${markPaidBtn}
              <button class="btn btn-sm btn-danger" data-action="delete-invoice" data-id="${inv.id}">Delete</button>
            </div>
          </td>
        </tr>
      `;
    });

    container.innerHTML = `
      <table>
        <thead>
          <tr>
            <th>Invoice #</th>
            <th>Client</th>
            <th>Issued</th>
            <th>Due</th>
            <th>Status</th>
            <th style="text-align:right;">Total</th>
            <th style="text-align:right;">Actions</th>
          </tr>
        </thead>
        <tbody>${rows.join("")}</tbody>
      </table>
    `;
  }

  async function handleInvoiceAction(e) {
    const btn = e.target.closest("[data-action]");
    if (!btn) return;
    const action = btn.dataset.action;
    const id = btn.dataset.id;

    try {
      if (action === "paylink") {
        const res = await api(`/api/invoices/${id}/payment-link`, { method: "POST" });
        await refreshInvoicesAndStats();
        const url = res.payment_link && res.payment_link.url;
        const mode = res.payment_link && res.payment_link.mode;
        if (navigator.clipboard && url) {
          navigator.clipboard.writeText(url).catch(() => {});
        }
        showToast(
          `<strong>Payment link ready (${esc(mode)})</strong><br><a href="${esc(url)}" target="_blank" rel="noopener">${esc(url)}</a>`,
          7000
        );
      } else if (action === "mark-paid") {
        await api(`/api/invoices/${id}/mark-paid`, { method: "POST" });
        await refreshInvoicesAndStats();
        showToast("Invoice marked as paid.");
      } else if (action === "delete-invoice") {
        await api(`/api/invoices/${id}`, { method: "DELETE" });
        await refreshInvoicesAndStats();
        showToast("Invoice deleted.");
      }
    } catch (err) {
      showToast(`Action failed: ${esc(err.message)}`);
    }
  }

  // ---------- Invoice Builder ----------
  function populateClientSelect() {
    const sel = $("#inv-client");
    if (!sel) return;
    const prev = sel.value;
    if (state.clients.length === 0) {
      sel.innerHTML = `<option value="">No clients yet - add one in Clients tab</option>`;
      return;
    }
    sel.innerHTML = state.clients
      .map(
        (c) =>
          `<option value="${c.id}">${esc(c.name)}${c.company ? ` (${esc(c.company)})` : ""}</option>`
      )
      .join("");
    if (prev && state.clients.some((c) => String(c.id) === prev)) {
      sel.value = prev;
    }
  }

  function renderLineItems() {
    const box = $("#line-items-container");
    if (!box) return;
    const cur = $("#inv-currency").value || "USD";

    box.innerHTML = state.lineItems
      .map((item, idx) => {
        const total = calcLineTotalCents(parseQuantityMilli(item.qty), parseCents(item.rate));
        return `
          <div class="line-item-row" data-idx="${idx}">
            <input type="text" data-field="description" value="${esc(item.description)}" placeholder="Service or deliverable description" required>
            <input type="text" class="mono" data-field="qty" value="${esc(item.qty)}" inputmode="decimal" placeholder="1">
            <input type="text" class="mono" data-field="rate" value="${esc(item.rate)}" inputmode="decimal" placeholder="150.00">
            <div class="line-total-cell" data-line-total="${idx}">${esc(formatCents(total, cur))}</div>
            <button type="button" class="btn btn-sm btn-danger" data-remove-line="${idx}" title="Remove line">&times;</button>
          </div>
        `;
      })
      .join("");
  }

  function recalcBuilder() {
    const cur = $("#inv-currency").value || "USD";
    let subtotal = 0;
    state.lineItems.forEach((item, idx) => {
      const lineTotal = calcLineTotalCents(parseQuantityMilli(item.qty), parseCents(item.rate));
      subtotal += lineTotal;
      const cell = document.querySelector(`[data-line-total="${idx}"]`);
      if (cell) cell.textContent = formatCents(lineTotal, cur);
    });

    const discountRaw = parseCents($("#inv-discount").value);
    const discount = Math.min(subtotal, Math.max(0, discountRaw));
    const taxBps = parsePercentToBps($("#inv-tax-rate").value);
    const taxable = Math.max(0, subtotal - discount);
    const tax = calcTaxCents(taxable, taxBps);
    const grand = taxable + tax;

    $("#sum-subtotal").textContent = formatCents(subtotal, cur);
    $("#sum-discount").textContent = `-${formatCents(discount, cur)}`;
    $("#sum-tax-label").textContent = `Tax (${formatBps(taxBps)})`;
    $("#sum-tax").textContent = formatCents(tax, cur);
    $("#sum-total").textContent = formatCents(grand, cur);
  }

  function checkEUVATHint() {
    const hint = $("#eu-vat-hint");
    if (!hint) return;
    const clientID = parseInt($("#inv-client").value || "0", 10);
    const client = state.clients.find((c) => c.id === clientID);
    const euPlugin = state.plugins.find((p) => p.id === "eu-vat-reverse-charge");
    if (!client || !euPlugin || !client.tax_id) {
      hint.style.display = "none";
      return;
    }
    const prefixes = (euPlugin.config && euPlugin.config.eu_vat_prefixes) || [];
    const cPref = client.tax_id.trim().toUpperCase().slice(0, 2);
    const sPref = ((state.profile && state.profile.tax_id) || "").trim().toUpperCase().slice(0, 2);
    if (prefixes.includes(cPref) && cPref !== sPref) {
      hint.style.display = "flex";
    } else {
      hint.style.display = "none";
    }
  }

  async function submitInvoice(status) {
    const clientId = parseInt($("#inv-client").value || "0", 10);
    if (!clientId) {
      showToast("Please add and select a client first.");
      switchTab("clients");
      return;
    }
    const items = state.lineItems
      .filter((it) => it.description.trim() !== "")
      .map((it) => ({
        description: it.description.trim(),
        quantity_milli: parseQuantityMilli(it.qty),
        unit_price_cents: parseCents(it.rate)
      }));
    if (items.length === 0) {
      showToast("Add at least one line item with a description.");
      return;
    }

    const payload = {
      client_id: clientId,
      status,
      issue_date: $("#inv-issue-date").value,
      due_date: $("#inv-due-date").value,
      currency: $("#inv-currency").value,
      tax_bps: parsePercentToBps($("#inv-tax-rate").value),
      discount_cents: parseCents($("#inv-discount").value),
      notes: $("#inv-notes").value,
      items
    };

    try {
      const created = await api("/api/invoices", {
        method: "POST",
        body: JSON.stringify(payload)
      });
      state.lineItems = [{ description: "", qty: "1", rate: "150.00" }];
      $("#inv-notes").value = "";
      $("#inv-discount").value = "0.00";
      await refreshInvoicesAndStats();
      switchTab("invoices");
      showToast(
        `Created <strong>${esc(created.invoice_number)}</strong> (${esc(formatCents(created.total_cents, created.currency))}). ` +
          `<a href="/api/invoices/${created.id}/pdf" download="${esc(created.invoice_number)}.pdf">Download PDF</a>`,
        6500
      );
    } catch (err) {
      showToast(`Could not save invoice: ${esc(err.message)}`);
    }
  }

  // ---------- Clients ----------
  function renderClientsTable() {
    const el = $("#clients-table");
    if (!el) return;
    if (state.clients.length === 0) {
      el.innerHTML = `<div class="empty-state">No clients added yet. Create your first client on the left.</div>`;
      return;
    }
    const rows = state.clients.map(
      (c) => `
      <tr>
        <td>
          <div style="font-weight:500;">${esc(c.name)}</div>
          <div style="font-size:12px;color:var(--text-muted);">${esc(c.company || "-")}</div>
        </td>
        <td style="font-size:13px;">${esc(c.email)}</td>
        <td class="mono" style="font-size:12px;">${esc(c.tax_id || "-")}</td>
        <td class="mono" style="font-size:12px;">${esc(c.currency)}</td>
        <td>
          <div class="actions-cell">
            <button class="btn btn-sm" data-client-edit="${c.id}">Edit</button>
            <button class="btn btn-sm btn-danger" data-client-del="${c.id}">Delete</button>
          </div>
        </td>
      </tr>
    `
    );
    el.innerHTML = `
      <table>
        <thead>
          <tr>
            <th>Client</th>
            <th>Email</th>
            <th>Tax ID</th>
            <th>Currency</th>
            <th style="text-align:right;">Actions</th>
          </tr>
        </thead>
        <tbody>${rows.join("")}</tbody>
      </table>
    `;
  }

  function resetClientForm() {
    $("#client-id").value = "";
    $("#client-form-title").textContent = "Add Client";
    $("#client-form").reset();
    $("#client-currency").value = (state.profile && state.profile.default_currency) || "USD";
    $("#client-cancel-btn").style.display = "none";
  }

  // ---------- Plugins ----------
  function renderPlugins() {
    const grid = $("#plugins-grid");
    if (!grid) return;
    if (!state.plugins.length) {
      grid.innerHTML = `<div class="empty-state">No plugins loaded.</div>`;
      return;
    }
    grid.innerHTML = state.plugins
      .map(
        (p) => `
      <div class="card">
        <div class="section-header" style="margin-bottom:8px;">
          <div>
            <div style="font-weight:600;font-size:15px;">${esc(p.name)}</div>
            <div class="mono" style="font-size:11px;color:var(--text-muted);">${esc(p.id)} @ v${esc(p.version)}</div>
          </div>
          <span class="badge badge-paid">${esc(p.category)}</span>
        </div>
        <p style="margin:0;color:var(--text-secondary);font-size:13px;">${esc(p.description)}</p>
        <div class="plugin-meta">
          ${(p.permissions || []).map((perm) => `<span class="chip">${esc(perm)}</span>`).join("")}
        </div>
        <div class="code-block">${esc(JSON.stringify(p.config, null, 2))}</div>
      </div>
    `
      )
      .join("");
  }

  // ---------- Profile ----------
  function renderProfileForm() {
    const p = state.profile;
    if (!p) return;
    $("#prof-company").value = p.company_name || "";
    $("#prof-email").value = p.email || "";
    $("#prof-address").value = p.address || "";
    $("#prof-tax-id").value = p.tax_id || "";
    $("#prof-currency").value = p.default_currency || "USD";
    $("#prof-tax-rate").value = formatBps(p.default_tax_bps || 0).replace("%", "");
    $("#prof-prefix").value = p.invoice_prefix || "INV";
    $("#prof-seq").value = p.next_seq || 1;
    $("#prof-instructions").value = p.payment_instructions || "";

    $("#inv-currency").value = p.default_currency || "USD";
    $("#inv-tax-rate").value = formatBps(p.default_tax_bps || 0).replace("%", "");
  }

  // ---------- Event Wiring ----------
  function bindEvents() {
    $("#theme-toggle").addEventListener("click", () => {
      const cur = document.documentElement.getAttribute("data-theme");
      applyTheme(cur === "dark" ? "light" : "dark");
    });

    $$(".nav-tab").forEach((btn) => {
      btn.addEventListener("click", () => switchTab(btn.dataset.tab));
    });
    $("#quick-new-invoice").addEventListener("click", () => switchTab("builder"));
    document.addEventListener("click", (e) => {
      const goto = e.target.closest("[data-goto]");
      if (goto) switchTab(goto.dataset.goto);
    });

    $("#recent-invoices-table").addEventListener("click", handleInvoiceAction);
    $("#invoices-table").addEventListener("click", handleInvoiceAction);

    // Status filter pills & search
    $("#status-filters").addEventListener("click", (e) => {
      const pill = e.target.closest(".pill");
      if (!pill) return;
      $$("#status-filters .pill").forEach((p) => p.classList.remove("active"));
      pill.classList.add("active");
      state.filterStatus = pill.dataset.status || "";
      refreshInvoicesAndStats();
    });

    let searchTimer = null;
    $("#invoice-search").addEventListener("input", (e) => {
      state.filterQuery = e.target.value;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(refreshInvoicesAndStats, 180);
    });

    // Builder dates default
    $("#inv-issue-date").value = todayISO(0);
    $("#inv-due-date").value = todayISO(30);

    $("#inv-client").addEventListener("change", () => {
      const cid = parseInt($("#inv-client").value || "0", 10);
      const client = state.clients.find((c) => c.id === cid);
      if (client && client.currency) {
        $("#inv-currency").value = client.currency;
      }
      checkEUVATHint();
      recalcBuilder();
    });

    ["#inv-currency", "#inv-tax-rate", "#inv-discount"].forEach((sel) => {
      $(sel).addEventListener("input", recalcBuilder);
      $(sel).addEventListener("change", recalcBuilder);
    });

    $("#btn-add-line").addEventListener("click", () => {
      state.lineItems.push({ description: "", qty: "1", rate: "0.00" });
      renderLineItems();
      recalcBuilder();
    });

    $("#line-items-container").addEventListener("input", (e) => {
      const row = e.target.closest(".line-item-row");
      if (!row) return;
      const idx = parseInt(row.dataset.idx, 10);
      const field = e.target.dataset.field;
      if (field && state.lineItems[idx]) {
        state.lineItems[idx][field] = e.target.value;
        recalcBuilder();
      }
    });

    $("#line-items-container").addEventListener("click", (e) => {
      const rem = e.target.closest("[data-remove-line]");
      if (!rem) return;
      const idx = parseInt(rem.dataset.removeLine, 10);
      if (state.lineItems.length > 1) {
        state.lineItems.splice(idx, 1);
        renderLineItems();
        recalcBuilder();
      }
    });

    // Plugin preset buttons
    $("#btn-apply-retainer").addEventListener("click", () => {
      const plugin = state.plugins.find((p) => p.id === "recurring-retainer-template");
      if (!plugin || !plugin.config) return;
      const items = plugin.config.template_items || [];
      if (items.length > 0) {
        state.lineItems = items.map((it) => ({
          description: it.description,
          qty: formatQtyInput(it.quantity_milli),
          rate: formatCentsInput(it.unit_price_cents)
        }));
      }
      const dueDays = plugin.config.default_due_days || 15;
      $("#inv-due-date").value = todayISO(dueDays);
      $("#inv-notes").value = plugin.config.default_notes || "";
      renderLineItems();
      recalcBuilder();
      showToast("Applied Recurring Retainer Template plugin preset.");
    });

    $("#btn-apply-net30").addEventListener("click", () => {
      const plugin = state.plugins.find((p) => p.id === "net30-late-fee-policy");
      if (!plugin || !plugin.config) return;
      $("#inv-due-date").value = todayISO(plugin.config.payment_terms_days || 30);
      const note = plugin.config.append_note || "";
      const cur = $("#inv-notes").value.trim();
      if (note && !cur.includes(note)) {
        $("#inv-notes").value = cur ? `${cur}\n${note}` : note;
      }
      showToast("Applied Net-30 Late Fee Policy.");
    });

    $("#btn-apply-euvat").addEventListener("click", () => {
      const plugin = state.plugins.find((p) => p.id === "eu-vat-reverse-charge");
      if (!plugin || !plugin.config) return;
      $("#inv-tax-rate").value = "0";
      const note = plugin.config.legal_footnote || "";
      const cur = $("#inv-notes").value.trim();
      if (note && !cur.includes(note)) {
        $("#inv-notes").value = cur ? `${cur}\n${note}` : note;
      }
      recalcBuilder();
      showToast("Applied 0% EU VAT Reverse Charge notice.");
    });

    $("#invoice-form").addEventListener("submit", (e) => {
      e.preventDefault();
      submitInvoice("draft");
    });
    $("#btn-save-sent").addEventListener("click", () => submitInvoice("sent"));

    // Client CRUD
    $("#client-form").addEventListener("submit", async (e) => {
      e.preventDefault();
      const id = $("#client-id").value;
      const payload = {
        name: $("#client-name").value,
        email: $("#client-email").value,
        company: $("#client-company").value,
        address: $("#client-address").value,
        tax_id: $("#client-tax-id").value,
        currency: $("#client-currency").value
      };
      try {
        if (id) {
          await api(`/api/clients/${id}`, { method: "PUT", body: JSON.stringify(payload) });
          showToast("Client updated.");
        } else {
          await api("/api/clients", { method: "POST", body: JSON.stringify(payload) });
          showToast("Client added.");
        }
        resetClientForm();
        await loadAll();
      } catch (err) {
        showToast(`Client save failed: ${esc(err.message)}`);
      }
    });

    $("#client-cancel-btn").addEventListener("click", resetClientForm);

    $("#clients-table").addEventListener("click", async (e) => {
      const editBtn = e.target.closest("[data-client-edit]");
      if (editBtn) {
        const c = state.clients.find((x) => String(x.id) === editBtn.dataset.clientEdit);
        if (!c) return;
        $("#client-id").value = c.id;
        $("#client-form-title").textContent = "Edit Client";
        $("#client-name").value = c.name;
        $("#client-email").value = c.email;
        $("#client-company").value = c.company || "";
        $("#client-address").value = c.address || "";
        $("#client-tax-id").value = c.tax_id || "";
        $("#client-currency").value = c.currency || "USD";
        $("#client-cancel-btn").style.display = "inline-flex";
        return;
      }
      const delBtn = e.target.closest("[data-client-del]");
      if (delBtn) {
        try {
          await api(`/api/clients/${delBtn.dataset.clientDel}`, { method: "DELETE" });
          showToast("Client deleted.");
          await loadAll();
        } catch (err) {
          showToast(`Cannot delete client: ${esc(err.message)}`);
        }
      }
    });

    // Profile Save
    $("#profile-form").addEventListener("submit", async (e) => {
      e.preventDefault();
      const payload = {
        company_name: $("#prof-company").value,
        email: $("#prof-email").value,
        address: $("#prof-address").value,
        tax_id: $("#prof-tax-id").value,
        default_currency: $("#prof-currency").value,
        default_tax_bps: parsePercentToBps($("#prof-tax-rate").value),
        invoice_prefix: $("#prof-prefix").value,
        next_seq: parseInt($("#prof-seq").value || "1", 10),
        payment_instructions: $("#prof-instructions").value
      };
      try {
        state.profile = await api("/api/profile", {
          method: "PUT",
          body: JSON.stringify(payload)
        });
        showToast("Business profile saved.");
        renderProfileForm();
      } catch (err) {
        showToast(`Save profile failed: ${esc(err.message)}`);
      }
    });
  }

  initTheme();
  bindEvents();
  loadAll();
})();
