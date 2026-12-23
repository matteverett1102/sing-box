(() => {
  const state = {
    secret: localStorage.getItem("sb_webui_secret") || "",
    nodes: [],
    selectors: [],
    primarySelector: "",
    activeSelector: "",
    protocols: [],
    delays: {},
    editingTag: "",
    logsTimer: null,
  };

  const $ = (id) => document.getElementById(id);

  function toast(msg, kind = "ok") {
    const el = document.createElement("div");
    el.className = `toast ${kind}`;
    el.textContent = msg;
    $("toast-container").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(path, options = {}) {
    const headers = Object.assign({ "Content-Type": "application/json" }, options.headers || {});
    if (state.secret) {
      headers["Authorization"] = "Bearer " + state.secret;
    }
    const resp = await fetch("/api" + path, { ...options, headers });
    const data = await resp.json().catch(() => ({}));
    if (resp.status === 401) {
      $("auth-modal").classList.remove("hidden");
      throw new Error(data.error || "Unauthorized");
    }
    if (!resp.ok) {
      throw new Error(data.error || `HTTP ${resp.status}`);
    }
    return data;
  }

  function formatUptime(sec) {
    if (!sec || sec < 0) return "—";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    if (d > 0) return `${d}d ${h}h ${m}m`;
    if (h > 0) return `${h}h ${m}m`;
    if (m > 0) return `${m}m ${s}s`;
    return `${s}s`;
  }

  async function loadStatus() {
    const s = await api("/status");
    const pill = $("core-status-pill");
    if (s.no_core) {
      pill.textContent = "Config-Only Mode";
      pill.className = "status-pill ok";
    } else if (s.core_running) {
      pill.textContent = "Core Running";
      pill.className = "status-pill ok";
    } else {
      pill.textContent = "Core Stopped";
      pill.className = "status-pill err";
    }
    $("status-subtitle").textContent = `${s.os}/${s.arch} • Listening on ${s.listen}`;
    $("uptime-value").textContent = s.core_running ? formatUptime(s.uptime_sec) : "Stopped";
    $("version-meta").textContent = `sing-box ${s.version || "dev"} (${s.go_version})`;
    $("config-path-meta").textContent = s.config_path;

    const errBanner = $("core-error-banner");
    if (s.last_error) {
      errBanner.textContent = "Core error: " + s.last_error;
      errBanner.classList.remove("hidden");
    } else {
      errBanner.classList.add("hidden");
    }
  }

  async function loadProtocols() {
    const data = await api("/protocols");
    state.protocols = data.protocols || [];
    const sel = $("field-protocol");
    sel.innerHTML = "";
    const groups = {
      outbound: "Proxy Outbounds",
      endpoint: "VPN / Tunnel Endpoints",
      group: "Groups",
      builtin: "Built-in",
    };
    Object.entries(groups).forEach(([cat, label]) => {
      const items = state.protocols.filter((p) => p.category === cat);
      if (!items.length) return;
      const optgroup = document.createElement("optgroup");
      optgroup.label = label;
      items.forEach((p) => {
        const opt = document.createElement("option");
        opt.value = p.type;
        opt.textContent = `${p.display_name} (${p.type})`;
        optgroup.appendChild(opt);
      });
      sel.appendChild(optgroup);
    });
  }

  async function loadNodes() {
    const data = await api("/nodes");
    state.nodes = data.nodes || [];
    state.selectors = data.selectors || [];
    state.primarySelector = data.primary_selector || "";
    if (!state.activeSelector || !state.selectors.some((s) => s.tag === state.activeSelector)) {
      state.activeSelector = state.primarySelector || (state.selectors[0]?.tag || "");
    }
    renderSelectorPicker();
    renderNodes();
  }

  function currentSelectorObj() {
    return state.selectors.find((s) => s.tag === state.activeSelector) || state.selectors[0] || null;
  }

  function renderSelectorPicker() {
    const picker = $("selector-picker");
    picker.innerHTML = "";
    if (!state.selectors.length) {
      const opt = document.createElement("option");
      opt.value = "";
      opt.textContent = "No selector group";
      picker.appendChild(opt);
      $("active-node-name").textContent = "No selector";
      $("active-selector-meta").textContent = "Add a selector outbound to enable 1-click switching";
      return;
    }
    state.selectors.forEach((sel) => {
      const opt = document.createElement("option");
      opt.value = sel.tag;
      opt.textContent = `Group: ${sel.tag}`;
      if (sel.tag === state.activeSelector) opt.selected = true;
      picker.appendChild(opt);
    });
    const cur = currentSelectorObj();
    $("active-node-name").textContent = cur?.current || cur?.default || "—";
    $("active-selector-meta").textContent = `Selector: ${cur?.tag || "—"} (${(cur?.outbounds || []).length} members)`;
  }

  function renderNodes() {
    const query = ($("node-search").value || "").trim().toLowerCase();
    const curSel = currentSelectorObj();
    const activeTag = curSel?.current || curSel?.default || "";

    const proxyNodes = state.nodes.filter((n) => !n.is_group && !n.is_builtin);
    const otherNodes = state.nodes.filter((n) => n.is_group || n.is_builtin);

    $("node-count").textContent = String(proxyNodes.length);
    $("builtin-count").textContent = String(otherNodes.length);

    const filterFn = (n) => {
      if (!query) return true;
      return (
        (n.tag || "").toLowerCase().includes(query) ||
        (n.type || "").toLowerCase().includes(query) ||
        (n.server || "").toLowerCase().includes(query)
      );
    };

    renderGrid($("nodes-grid"), proxyNodes.filter(filterFn), activeTag, true);
    renderGrid($("groups-grid"), otherNodes.filter(filterFn), activeTag, false);
  }

  function renderGrid(container, items, activeTag, isProxyGrid) {
    container.innerHTML = "";
    if (!items.length) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = isProxyGrid
        ? 'No proxy nodes found. Click "+ Add Node" or open "Import / Subscription" to add your first node.'
        : "No groups or built-in outbounds.";
      container.appendChild(empty);
      return;
    }

    items.forEach((node) => {
      const isSelected = activeTag && node.tag === activeTag;
      const card = document.createElement("div");
      card.className = "node-card" + (isSelected ? " selected" : "");

      const delayInfo = state.delays[node.tag];
      let delayBadge = "";
      if (delayInfo) {
        if (delayInfo.error) {
          delayBadge = `<span class="badge badge-delay-bad" title="${escapeHtml(delayInfo.error)}">Timeout</span>`;
        } else {
          const cls = delayInfo.delay_ms < 150 ? "badge-delay-good" : delayInfo.delay_ms < 400 ? "badge-delay-mid" : "badge-delay-bad";
          delayBadge = `<span class="badge ${cls}">${delayInfo.delay_ms} ms</span>`;
        }
      }

      const serverLine = node.server
        ? `${node.server}${node.server_port ? ":" + node.server_port : ""}`
        : node.is_group
        ? `Members: ${(node.members || []).length}`
        : node.kind === "endpoint"
        ? "Endpoint"
        : "Built-in outbound";

      card.innerHTML = `
        <div class="node-top">
          <div class="node-tag">${escapeHtml(node.tag)}</div>
          <div class="badges">
            ${isSelected ? '<span class="badge badge-active">Active</span>' : ""}
            <span class="badge badge-proto">${escapeHtml(node.type)}</span>
            ${delayBadge}
          </div>
        </div>
        <div class="node-server" title="${escapeHtml(serverLine)}">${escapeHtml(serverLine)}</div>
        <div class="node-actions">
          ${
            !node.is_group && state.selectors.length
              ? `<button class="btn btn-sm ${isSelected ? "btn-secondary" : "btn-primary"}" data-action="switch">${
                  isSelected ? "Active" : "Use Node"
                }</button>`
              : ""
          }
          ${!node.is_group && !node.is_builtin ? `<button class="btn btn-sm btn-secondary" data-action="test">Ping</button>` : ""}
          <span class="spacer"></span>
          <button class="btn btn-sm btn-secondary" data-action="edit">Edit</button>
          <button class="btn btn-sm btn-danger" data-action="delete">Delete</button>
        </div>
      `;

      const swBtn = card.querySelector('[data-action="switch"]');
      if (swBtn) swBtn.addEventListener("click", () => switchNode(node.tag));
      const testBtn = card.querySelector('[data-action="test"]');
      if (testBtn) testBtn.addEventListener("click", () => testLatency([node.tag]));
      card.querySelector('[data-action="edit"]').addEventListener("click", () => openNodeModal(node));
      card.querySelector('[data-action="delete"]').addEventListener("click", () => deleteNode(node.tag));

      container.appendChild(card);
    });
  }

  async function switchNode(tag) {
    try {
      const res = await api("/switch", {
        method: "POST",
        body: JSON.stringify({ selector: state.activeSelector, tag }),
      });
      toast(`Switched ${res.selector} → ${res.selected}${res.switched_live ? " (live)" : ""}`, "ok");
      await loadNodes();
    } catch (err) {
      toast("Switch failed: " + err.message, "err");
    }
  }

  async function testLatency(tags) {
    try {
      toast(tags.length ? `Testing ${tags[0]}...` : "Testing all nodes...", "ok");
      const res = await api("/test", {
        method: "POST",
        body: JSON.stringify({ tags }),
      });
      Object.assign(state.delays, res.results || {});
      renderNodes();
    } catch (err) {
      toast("Latency test failed: " + err.message, "err");
    }
  }

  async function deleteNode(tag) {
    if (!confirm(`Delete node "${tag}" and reload sing-box?`)) return;
    try {
      await api("/nodes/" + encodeURIComponent(tag), { method: "DELETE" });
      delete state.delays[tag];
      toast(`Deleted "${tag}"`, "ok");
      await Promise.all([loadNodes(), loadStatus()]);
    } catch (err) {
      toast("Delete failed: " + err.message, "err");
    }
  }

  // --- Add / Edit Node Modal ---
  function openNodeModal(existingNode = null) {
    state.editingTag = existingNode ? existingNode.tag : "";
    $("node-modal-title").textContent = existingNode ? `Edit Node: ${existingNode.tag}` : "Add Node";
    $("node-modal-error").classList.add("hidden");
    $("add-to-selector-row").classList.toggle("hidden", !!existingNode);

    if (existingNode) {
      const raw = existingNode.raw || {};
      setSelectValue($("field-protocol"), existingNode.type);
      $("field-tag").value = existingNode.tag || "";
      $("field-server").value = existingNode.server || "";
      $("field-port").value = existingNode.server_port || "";
      $("field-json").value = JSON.stringify(raw, null, 2);
    } else {
      const defaultProto = state.protocols[0];
      if (defaultProto) {
        $("field-protocol").value = defaultProto.type;
        applyProtocolTemplate(defaultProto.type);
      }
      $("field-add-to-selector").checked = true;
    }
    $("node-modal").classList.remove("hidden");
  }

  function closeNodeModal() {
    $("node-modal").classList.add("hidden");
  }

  function setSelectValue(selectEl, value) {
    const exists = Array.from(selectEl.options).some((o) => o.value === value);
    if (!exists && value) {
      const opt = document.createElement("option");
      opt.value = value;
      opt.textContent = value;
      selectEl.appendChild(opt);
    }
    selectEl.value = value;
  }

  function applyProtocolTemplate(protoType) {
    const info = state.protocols.find((p) => p.type === protoType);
    if (!info) return;
    const tpl = JSON.parse(JSON.stringify(info.template));
    $("field-tag").value = tpl.tag || "";
    $("field-server").value = tpl.server || (tpl.peers?.[0]?.address || "");
    $("field-port").value = tpl.server_port || (tpl.peers?.[0]?.port || "");
    $("field-json").value = JSON.stringify(tpl, null, 2);
  }

  function syncQuickFieldsToJSON() {
    let obj;
    try {
      obj = JSON.parse($("field-json").value);
    } catch {
      return;
    }
    const tag = $("field-tag").value.trim();
    const server = $("field-server").value.trim();
    const port = parseInt($("field-port").value, 10);
    if (tag) obj.tag = tag;
    if (obj.type === "wireguard" && Array.isArray(obj.peers) && obj.peers.length > 0) {
      if (server) obj.peers[0].address = server;
      if (port > 0) obj.peers[0].port = port;
    } else {
      if (server) obj.server = server;
      if (port > 0) obj.server_port = port;
    }
    $("field-json").value = JSON.stringify(obj, null, 2);
  }

  async function saveNodeFromModal() {
    const errEl = $("node-modal-error");
    errEl.classList.add("hidden");
    let nodeObj;
    try {
      nodeObj = JSON.parse($("field-json").value);
    } catch (err) {
      errEl.textContent = "Invalid JSON: " + err.message;
      errEl.classList.remove("hidden");
      return;
    }
    const btn = $("btn-save-node");
    btn.disabled = true;
    try {
      if (state.editingTag) {
        await api("/nodes/" + encodeURIComponent(state.editingTag), {
          method: "PUT",
          body: JSON.stringify({ node: nodeObj }),
        });
        toast(`Updated "${nodeObj.tag}" and reloaded core`, "ok");
      } else {
        await api("/nodes", {
          method: "POST",
          body: JSON.stringify({
            node: nodeObj,
            add_to_selector: $("field-add-to-selector").checked,
            selector: state.activeSelector,
          }),
        });
        toast(`Added "${nodeObj.tag}" and reloaded core`, "ok");
      }
      closeNodeModal();
      await Promise.all([loadNodes(), loadStatus()]);
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      btn.disabled = false;
    }
  }

  // --- Import Links / Subscription ---
  async function importLinks(save) {
    const input = $("import-links-input").value.trim();
    if (!input) return toast("Paste at least one link first", "err");
    try {
      const res = await api("/import/links", {
        method: "POST",
        body: JSON.stringify({
          input,
          save,
          add_to_selector: $("import-links-selector").checked,
          selector: state.activeSelector,
        }),
      });
      showImportPreview(res, save);
      if (save) {
        toast(`Imported ${(res.added || []).length} node(s)`, "ok");
        await Promise.all([loadNodes(), loadStatus()]);
      }
    } catch (err) {
      toast("Import failed: " + err.message, "err");
    }
  }

  async function importSubscription(save) {
    const url = $("import-sub-url").value.trim();
    if (!url) return toast("Enter a subscription URL first", "err");
    try {
      const res = await api("/import/subscription", {
        method: "POST",
        body: JSON.stringify({
          url,
          save,
          add_to_selector: $("import-links-selector").checked,
          selector: state.activeSelector,
        }),
      });
      showImportPreview(res, save);
      if (save) {
        toast(`Imported ${(res.added || []).length} node(s) from subscription`, "ok");
        await Promise.all([loadNodes(), loadStatus()]);
      }
    } catch (err) {
      toast("Subscription failed: " + err.message, "err");
    }
  }

  function showImportPreview(res, saved) {
    const card = $("import-preview-card");
    card.classList.remove("hidden");
    const list = saved ? res.added || [] : res.nodes || [];
    $("import-preview-count").textContent = String(list.length);
    $("import-preview-json").textContent = JSON.stringify(list, null, 2);
    const warn = $("import-warnings");
    if (res.warnings && res.warnings.length) {
      warn.textContent = "Warnings: " + res.warnings.join(" | ");
      warn.classList.remove("hidden");
    } else {
      warn.classList.add("hidden");
    }
  }

  // --- Raw Config ---
  async function loadRawConfig() {
    try {
      const data = await api("/config");
      $("raw-config-path").textContent = data.path;
      $("raw-config-editor").value = data.content;
      $("config-feedback").classList.add("hidden");
    } catch (err) {
      toast("Load config failed: " + err.message, "err");
    }
  }

  async function validateRawConfig() {
    const fb = $("config-feedback");
    try {
      await api("/config/validate", {
        method: "POST",
        body: JSON.stringify({ content: $("raw-config-editor").value }),
      });
      fb.className = "alert alert-ok";
      fb.textContent = "Configuration is valid!";
    } catch (err) {
      fb.className = "alert alert-error";
      fb.textContent = err.message;
    }
  }

  async function saveRawConfig() {
    const fb = $("config-feedback");
    try {
      await api("/config", {
        method: "PUT",
        body: JSON.stringify({ content: $("raw-config-editor").value }),
      });
      fb.className = "alert alert-ok";
      fb.textContent = "Saved and reloaded sing-box successfully.";
      toast("Config saved and core reloaded", "ok");
      await Promise.all([loadNodes(), loadStatus()]);
    } catch (err) {
      fb.className = "alert alert-error";
      fb.textContent = err.message;
    }
  }

  // --- Logs ---
  async function loadLogs() {
    try {
      const data = await api("/logs");
      const box = $("logs-container");
      const atBottom = box.scrollHeight - box.scrollTop - box.clientHeight < 40;
      box.innerHTML = "";
      (data.logs || []).forEach((entry) => {
        const div = document.createElement("div");
        div.className = "log-line";
        div.innerHTML = `<span class="log-time">${escapeHtml(entry.timestamp)}</span><span class="log-level log-level-${escapeHtml(entry.level)}">${escapeHtml(entry.level)}</span><span>${escapeHtml(entry.message)}</span>`;
        box.appendChild(div);
      });
      if (atBottom) box.scrollTop = box.scrollHeight;
    } catch {
      // ignore transient polling errors
    }
  }

  function escapeHtml(str) {
    return String(str ?? "")
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;");
  }

  // --- Event Listeners ---
  document.querySelectorAll(".tab").forEach((btn) => {
    btn.addEventListener("click", () => {
      document.querySelectorAll(".tab").forEach((b) => b.classList.remove("active"));
      document.querySelectorAll(".tab-panel").forEach((p) => p.classList.remove("active"));
      btn.classList.add("active");
      $("panel-" + btn.dataset.tab).classList.add("active");
      if (btn.dataset.tab === "config") loadRawConfig();
      if (btn.dataset.tab === "logs") loadLogs();
    });
  });

  $("btn-theme").addEventListener("click", () => {
    document.body.classList.toggle("light");
    localStorage.setItem("sb_webui_theme", document.body.classList.contains("light") ? "light" : "dark");
  });
  if (localStorage.getItem("sb_webui_theme") === "light") {
    document.body.classList.add("light");
  }

  $("btn-reload").addEventListener("click", async () => {
    try {
      await api("/core/reload", { method: "POST" });
      toast("sing-box core reloaded", "ok");
      await Promise.all([loadStatus(), loadNodes()]);
    } catch (err) {
      toast("Reload failed: " + err.message, "err");
    }
  });

  $("selector-picker").addEventListener("change", (e) => {
    state.activeSelector = e.target.value;
    renderSelectorPicker();
    renderNodes();
  });
  $("node-search").addEventListener("input", renderNodes);
  $("btn-test-all").addEventListener("click", () => testLatency([]));
  $("btn-add-node").addEventListener("click", () => openNodeModal(null));
  $("btn-close-modal").addEventListener("click", closeNodeModal);
  $("btn-cancel-modal").addEventListener("click", closeNodeModal);
  $("node-modal-backdrop").addEventListener("click", closeNodeModal);

  $("field-protocol").addEventListener("change", (e) => {
    if (!state.editingTag) applyProtocolTemplate(e.target.value);
  });
  ["field-tag", "field-server", "field-port"].forEach((id) => {
    $(id).addEventListener("input", syncQuickFieldsToJSON);
  });
  $("btn-format-node-json").addEventListener("click", () => {
    try {
      $("field-json").value = JSON.stringify(JSON.parse($("field-json").value), null, 2);
    } catch (err) {
      toast("Invalid JSON: " + err.message, "err");
    }
  });
  $("btn-save-node").addEventListener("click", saveNodeFromModal);

  $("btn-preview-links").addEventListener("click", () => importLinks(false));
  $("btn-save-links").addEventListener("click", () => importLinks(true));
  $("btn-preview-sub").addEventListener("click", () => importSubscription(false));
  $("btn-save-sub").addEventListener("click", () => importSubscription(true));

  $("btn-config-reload").addEventListener("click", loadRawConfig);
  $("btn-config-format").addEventListener("click", () => {
    try {
      $("raw-config-editor").value = JSON.stringify(JSON.parse($("raw-config-editor").value), null, 2);
    } catch (err) {
      toast("Invalid JSON: " + err.message, "err");
    }
  });
  $("btn-config-validate").addEventListener("click", validateRawConfig);
  $("btn-config-save").addEventListener("click", saveRawConfig);

  $("btn-logs-refresh").addEventListener("click", loadLogs);
  $("btn-logs-clear").addEventListener("click", async () => {
    await api("/logs", { method: "DELETE" });
    loadLogs();
  });

  $("btn-auth-submit").addEventListener("click", async () => {
    state.secret = $("auth-secret-input").value;
    localStorage.setItem("sb_webui_secret", state.secret);
    $("auth-error").classList.add("hidden");
    try {
      await bootstrap();
      $("auth-modal").classList.add("hidden");
    } catch (err) {
      $("auth-error").textContent = "Invalid secret";
      $("auth-error").classList.remove("hidden");
    }
  });

  async function bootstrap() {
    await Promise.all([loadStatus(), loadProtocols(), loadNodes()]);
    if (!state.logsTimer) {
      state.logsTimer = setInterval(() => {
        loadStatus().catch(() => {});
        if ($("panel-logs").classList.contains("active") && $("logs-autorefresh").checked) {
          loadLogs();
        }
      }, 3000);
    }
  }

  bootstrap().catch(() => {});
})();
