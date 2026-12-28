(() => {
  const api = () => window.go && window.go.main && window.go.main.App;
  const eventsOn = (name, fn) => {
    if (window.runtime && window.runtime.EventsOn) {
      window.runtime.EventsOn(name, fn);
    }
  };

  let lifetimes = [5, 7, 14, 30, 60, 100, 150];
  let selectedLifetime = 150;
  let multiMode = "matomete";
  let running = false;
  let historyEntries = [];
  let lastResultUrls = [];
  let fileRows = [];
  let detectedClipURL = "";

  const $ = (id) => document.getElementById(id);

  let fitPending = false;
  let fitTimer = null;
  let fitting = false;

  async function runFitWindow() {
    if (!api() || !api().AdjustWindowHeight) return;
    if (fitting) {
      fitPending = true;
      return;
    }
    const shell = document.querySelector(".shell");
    if (!shell) return;
    const needed = Math.ceil(shell.getBoundingClientRect().height) + 2;
    const delta = needed - window.innerHeight;
    if (Math.abs(delta) <= 2) {
      return;
    }
    fitting = true;
    try {
      const clamped = await api().AdjustWindowHeight(delta);
      document.documentElement.style.overflowY = clamped ? "auto" : "hidden";
      document.body.style.overflowY = clamped ? "auto" : "hidden";
    } catch (_) {
    } finally {
      fitting = false;
      if (fitPending) {
        fitPending = false;
        requestAnimationFrame(runFitWindow);
      }
    }
  }

  function scheduleFitWindow(immediate = false) {
    if (!api() || !api().AdjustWindowHeight) return;
    if (immediate) {
      if (fitTimer) {
        clearTimeout(fitTimer);
        fitTimer = null;
      }
      requestAnimationFrame(runFitWindow);
      return;
    }
    if (fitTimer) return; // trailing throttle: never starve resize during rapid updates
    fitTimer = setTimeout(() => {
      fitTimer = null;
      runFitWindow();
    }, 30);
  }

  function applyTheme(theme) {
    document.documentElement.setAttribute("data-theme", theme || "system");
  }

  function setLifetimeBadge(values, live) {
    const dot = $("lifeDot");
    const label = $("lifePillLabel");
    if (!values || !values.length) return;
    const min = Math.min(...values);
    const max = Math.max(...values);
    dot.className = live ? "dot live" : "dot";
    label.textContent = live ? `官网实时 ${min}–${max} 天` : `兜底参考 ${min}–${max} 天`;
  }

  function renderLifePills() {
    const container = $("lifePills");
    container.innerHTML = "";
    lifetimes.forEach((d) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "life-pill" + (d === selectedLifetime ? " active" : "");
      btn.textContent = `${d} 天`;
      btn.disabled = running;
      btn.onclick = () => {
        selectedLifetime = d;
        renderLifePills();
      };
      container.appendChild(btn);
    });
  }

  function setMultiMode(mode) {
    multiMode = mode === "separate" ? "separate" : "matomete";
    document.querySelectorAll(".seg-btn").forEach((b) => {
      b.classList.toggle("active", b.dataset.multi === multiMode);
    });
  }

  function setRunning(on) {
    running = on;
    $("startBtn").disabled = on;
    $("startBtn").textContent = on ? "续期进行中..." : "开始续期";
    $("cancelBtn").classList.toggle("hidden", !on);
    $("urlInput").disabled = on;
    $("pasteBtn").disabled = on;
    $("keyInput").disabled = on;
    $("proxyInput").disabled = on;
    $("timeoutInput").disabled = on;
    $("verifyChk").disabled = on;
    $("keepTempChk").disabled = on;
    document.querySelectorAll(".seg-btn").forEach((b) => { b.disabled = on; });
    renderLifePills();
  }

  function appendLog(line) {
    const box = $("logBox");
    box.textContent += (box.textContent ? "\n" : "") + line;
    box.scrollTop = box.scrollHeight;
  }

  function renderFiles() {
    const container = $("fileList");
    container.innerHTML = "";
    fileRows.forEach((f) => {
      const chip = document.createElement("div");
      chip.className = "file-chip";
      const name = document.createElement("span");
      name.className = "file-name mono";
      name.textContent = f.name;
      name.title = f.name;
      const state = document.createElement("span");
      state.className = "file-state " + (f.state || "");
      state.textContent = f.detail || "等待中";
      chip.appendChild(name);
      chip.appendChild(state);
      container.appendChild(chip);
    });
  }

  function showError(msg) {
    $("errorText").textContent = msg;
    $("errorPanel").classList.remove("hidden");
  }

  function hideError() {
    $("errorPanel").classList.add("hidden");
  }

  function copyWithFeedback(text, btn, defaultText) {
    const done = () => {
      btn.textContent = "已复制 ✓";
      setTimeout(() => { btn.textContent = defaultText; }, 1400);
    };
    if (api() && api().CopyText) {
      api().CopyText(text).then(done).catch(() => {});
    } else if (navigator.clipboard) {
      navigator.clipboard.writeText(text).then(done).catch(() => {});
    }
  }

  function renderHistory() {
    const countEl = $("historyCount");
    countEl.textContent = String(historyEntries.length);
    const list = $("historyList");
    const q = ($("historySearch").value || "").trim().toLowerCase();
    const filtered = historyEntries.filter((entry) => {
      if (!q) return true;
      if ((entry.original_url || "").toLowerCase().includes(q)) return true;
      return (entry.items || []).some(
        (it) =>
          (it.name || "").toLowerCase().includes(q) ||
          (it.url || "").toLowerCase().includes(q)
      );
    });

    list.innerHTML = "";
    if (!filtered.length) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = q ? "没有匹配的历史记录" : "暂无续期记录";
      list.appendChild(empty);
      return;
    }

    filtered.forEach((entry) => {
      const items = entry.items || [];
      const first = items[0] || {};
      const urls = items.map((it) => it.url).filter(Boolean).join("\n");
      const card = document.createElement("div");
      card.className = "history-item";

      const info = document.createElement("div");
      info.className = "history-info";

      const title = document.createElement("div");
      title.className = "history-title";
      title.textContent = items.length > 1
        ? `${items.length} 个独立文件 · ${first.name || ""}`
        : (first.name || "已续期文件") + (first.size ? ` (${first.size})` : "");

      const url = document.createElement("div");
      url.className = "history-url mono";
      url.textContent = first.url || "";
      url.title = urls;

      const meta = document.createElement("div");
      meta.className = "history-meta";
      const dk = first.delkey ? ` · 删除码 ${first.delkey}` : "";
      meta.textContent = `${entry.created_at || ""} · ${entry.lifetime || "?"} 天${dk}`;

      info.appendChild(title);
      info.appendChild(url);
      info.appendChild(meta);

      const copyBtn = document.createElement("button");
      copyBtn.type = "button";
      copyBtn.className = "btn secondary sm";
      copyBtn.textContent = "复制";
      copyBtn.onclick = () => copyWithFeedback(urls, copyBtn, "复制");

      card.appendChild(info);
      card.appendChild(copyBtn);
      list.appendChild(card);
    });
  }

  async function refreshLifetimes() {
    if (!api()) return;
    $("lifeDot").className = "dot";
    $("lifePillLabel").textContent = "刷新中...";
    try {
      const res = await api().RefreshLifetimes($("proxyInput").value || "");
      if (res && Array.isArray(res.lifetimes) && res.lifetimes.length) {
        const keep = res.lifetimes.includes(selectedLifetime);
        lifetimes = res.lifetimes;
        selectedLifetime = keep ? selectedLifetime : Math.max(...lifetimes);
        renderLifePills();
        setLifetimeBadge(lifetimes, res.lifetimes_live);
      }
    } catch (_) {
      setLifetimeBadge(lifetimes, false);
    }
  }

  function wireTabs() {
    document.querySelectorAll(".tab-btn").forEach((btn) => {
      btn.onclick = () => {
        const target = btn.dataset.tab;
        document.querySelectorAll(".tab-btn").forEach((b) => {
          b.classList.toggle("active", b === btn);
        });
        ["renew", "history", "settings"].forEach((t) => {
          $(`tab-${t}`).classList.toggle("hidden", t !== target);
        });
        scheduleFitWindow(true);
      };
    });
  }

  function wireControls() {
    document.querySelectorAll(".seg-btn").forEach((btn) => {
      btn.onclick = () => setMultiMode(btn.dataset.multi);
    });

    $("refreshBadge").onclick = refreshLifetimes;

    $("fillClipBtn").onclick = () => {
      if (detectedClipURL) $("urlInput").value = detectedClipURL;
      $("clipBanner").classList.add("hidden");
      scheduleFitWindow(true);
    };
    $("dismissClipBtn").onclick = () => {
      $("clipBanner").classList.add("hidden");
      scheduleFitWindow(true);
    };

    $("pasteBtn").onclick = async () => {
      if (!api()) return;
      const url = await api().GetClipboardURL();
      if (url) {
        $("urlInput").value = url;
        $("clipBanner").classList.add("hidden");
        scheduleFitWindow(true);
      } else {
        showError("剪贴板中未检测到有效的 gigafile 链接");
        scheduleFitWindow(true);
      }
    };

    $("logToggle").onclick = () => {
      const hidden = $("logBox").classList.toggle("hidden");
      $("logArrow").textContent = hidden ? "▸" : "▾";
      scheduleFitWindow(true);
    };

    $("copyAllBtn").onclick = () => {
      copyWithFeedback(lastResultUrls.join("\r\n"), $("copyAllBtn"), "复制新链接");
    };

    $("startBtn").onclick = async () => {
      if (running || !api()) return;
      hideError();
      $("resultPanel").classList.add("hidden");
      $("logBox").textContent = "";
      fileRows = [];
      renderFiles();
      $("progressPanel").classList.remove("hidden");
      $("progBar").style.width = "0%";
      $("progBar").className = "prog-fill";
      $("progDot").className = "dot primary";
      $("progLabel").textContent = "正在启动...";
      $("progMeta").textContent = "0%";
      scheduleFitWindow(true);

      const req = {
        url: ($("urlInput").value || "").trim(),
        key: $("keyInput").value || "",
        lifetime: selectedLifetime,
        multi_mode: multiMode,
        proxy: ($("proxyInput").value || "").trim(),
        timeout: parseInt($("timeoutInput").value, 10) || 30,
        verify: $("verifyChk").checked,
        keep_temp: $("keepTempChk").checked,
        temp_dir: $("setTempDir").dataset.raw || "",
      };

      setRunning(true);
      try {
        await api().StartRenew(req);
      } catch (err) {
        setRunning(false);
        $("progressPanel").classList.add("hidden");
        showError(String(err));
      }
    };

    $("cancelBtn").onclick = () => {
      if (api()) api().CancelRenew();
      $("progLabel").textContent = "正在取消...";
    };

    $("historySearch").oninput = renderHistory;

    $("clearHistoryBtn").onclick = async () => {
      if (!api() || !historyEntries.length) return;
      await api().ClearHistory();
      historyEntries = [];
      renderHistory();
    };

    $("pickTempBtn").onclick = async () => {
      if (!api()) return;
      try {
        const dir = await api().PickTempDir();
        if (dir) {
          $("setTempDir").dataset.raw = dir;
          $("setTempDir").value = dir;
        }
      } catch (_) {}
    };

    $("resetTempBtn").onclick = () => {
      $("setTempDir").dataset.raw = "";
      $("setTempDir").value = "";
    };

    $("setTheme").onchange = () => applyTheme($("setTheme").value);

    $("saveSettingsBtn").onclick = async () => {
      if (!api()) return;
      const remember = $("setRememberProxy").checked;
      const payload = {
        remember_proxy: remember,
        proxy: remember ? ($("proxyInput").value || "").trim() : "",
        auto_clipboard: $("setAutoClip").checked,
        theme: $("setTheme").value || "system",
        default_multi_mode: multiMode,
        timeout: parseInt($("timeoutInput").value, 10) || 30,
        verify: $("verifyChk").checked,
        keep_temp: $("keepTempChk").checked,
        temp_dir: $("setTempDir").dataset.raw || "",
      };
      await api().SaveSettings(payload);
      applyTheme(payload.theme);
      $("settingsSavedTip").classList.remove("hidden");
      setTimeout(() => $("settingsSavedTip").classList.add("hidden"), 1800);
    };
  }

  function wireEvents() {
    eventsOn("renew:log", appendLog);

    eventsOn("renew:lifetimes", (p) => {
      if (!p || !Array.isArray(p.lifetimes) || !p.lifetimes.length) return;
      const keep = p.lifetimes.includes(selectedLifetime);
      lifetimes = p.lifetimes;
      selectedLifetime = keep ? selectedLifetime : Math.max(...lifetimes);
      renderLifePills();
      setLifetimeBadge(lifetimes, p.lifetimes_live);
    });

    eventsOn("renew:files", (rows) => {
      fileRows = Array.isArray(rows) ? rows : [];
      renderFiles();
    });

    eventsOn("renew:file_state", (upd) => {
      if (!upd || typeof upd.index !== "number") return;
      if (fileRows[upd.index]) {
        if (upd.name) fileRows[upd.index].name = upd.name;
        fileRows[upd.index].state = upd.state;
        fileRows[upd.index].detail = upd.detail;
        renderFiles();
      }
    });

    eventsOn("renew:status", (st) => {
      if (!st) return;
      const pct = Math.max(0, Math.min(100, st.percent || 0));
      $("progBar").style.width = `${pct.toFixed(1)}%`;
      $("progLabel").textContent = st.label || "";
      const parts = [`${pct.toFixed(1)}%`];
      if (st.speed) parts.push(st.speed);
      if (st.current && st.total) parts.push(`${st.current} / ${st.total}`);
      $("progMeta").textContent = parts.join(" · ");
    });

    eventsOn("renew:error", (err) => {
      setRunning(false);
      $("progBar").className = "prog-fill error";
      $("progDot").className = "dot error";
      $("progLabel").textContent = err && err.cancelled ? "已取消" : "续期失败";
      if (err && !err.cancelled && err.message) {
        showError(err.message);
      }
    });

    eventsOn("renew:done", (res) => {
      setRunning(false);
      $("progBar").style.width = "100%";
      $("progBar").className = "prog-fill done";
      $("progDot").className = "dot live";
      $("progLabel").textContent = res.verified ? "全部文件上传并校验完成" : "全部文件上传完成";
      $("progMeta").textContent = "100%";

      const items = Array.isArray(res.results) ? res.results : [];
      lastResultUrls = items.map((it) => it.url).filter(Boolean);
      $("resultMeta").textContent = `· 有效期 ${res.lifetime} 天`;

      const container = $("resultItems");
      container.innerHTML = "";
      items.forEach((it) => {
        const row = document.createElement("div");
        row.className = "result-row";

        const wrap = document.createElement("div");
        wrap.className = "result-link-wrap";

        const nm = document.createElement("div");
        nm.className = "result-name";
        nm.textContent = (it.name || "") + (it.size ? ` (${it.size})` : "");

        const link = document.createElement("span");
        link.className = "result-url mono";
        link.textContent = it.url || "";
        link.title = it.url || "";

        wrap.appendChild(nm);
        wrap.appendChild(link);

        const dk = document.createElement("span");
        dk.className = "result-delkey";
        dk.innerHTML = `删除码: <code class="mono">${it.delkey || "-"}</code>`;

        row.appendChild(wrap);
        row.appendChild(dk);
        container.appendChild(row);
      });
      $("resultPanel").classList.remove("hidden");

      if (Array.isArray(res.history)) {
        historyEntries = res.history;
        renderHistory();
      }
    });
  }

  async function init() {
    wireTabs();
    wireControls();
    wireEvents();
    renderLifePills();

    try {
      const shell = document.querySelector(".shell");
      if (shell && typeof ResizeObserver !== "undefined") {
        const ro = new ResizeObserver(() => scheduleFitWindow());
        ro.observe(shell);
      }
    } catch (_) {}

    if (!api()) return;
    try {
      const payload = await api().Init();
      $("versionBadge").textContent = payload.version || "dev";
      const s = payload.settings || {};
      $("setRememberProxy").checked = s.remember_proxy !== false;
      $("setAutoClip").checked = s.auto_clipboard !== false;
      $("setTheme").value = s.theme || "system";
      applyTheme(s.theme || "system");
      $("proxyInput").value = s.proxy || "";
      $("timeoutInput").value = s.timeout || 30;
      $("verifyChk").checked = s.verify !== false;
      $("keepTempChk").checked = !!s.keep_temp;
      $("setTempDir").dataset.raw = s.temp_dir || "";
      $("setTempDir").value = s.temp_dir || "";
      $("setTempDir").placeholder = payload.default_temp_dir || "默认（程序所在目录 / gfile-renew-temp）";
      setMultiMode(s.default_multi_mode || "matomete");

      if (Array.isArray(payload.lifetimes) && payload.lifetimes.length) {
        lifetimes = payload.lifetimes;
        selectedLifetime = Math.max(...lifetimes);
        renderLifePills();
        setLifetimeBadge(lifetimes, !!payload.lifetimes_live);
      }

      historyEntries = Array.isArray(payload.history) ? payload.history : [];
      renderHistory();

      if (payload.clipboard_url) {
        detectedClipURL = payload.clipboard_url;
        $("clipUrlText").textContent = detectedClipURL;
        $("clipBanner").classList.remove("hidden");
      }

      scheduleFitWindow(true);
      refreshLifetimes();
    } catch (err) {
      showError("初始化失败: " + String(err));
    }
  }

  window.addEventListener("DOMContentLoaded", init);
})();
