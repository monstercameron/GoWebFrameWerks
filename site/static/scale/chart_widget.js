"use strict";

/*
 * GoWebFrameWerks Scale Workbench — Strict-CSP Third-Party Canvas Widget
 * Zero eval, zero new Function, zero inline style attributes.
 * Mounted from Go via h.OnMount + rx.WatchSync + rx.OnCleanup.
 */
(function () {
  function getPalette(theme) {
    if (theme === "light") {
      return {
        bg: "#FFFFFF",
        panelBg: "#F8FAFC",
        border: "rgba(15, 23, 42, 0.12)",
        grid: "rgba(15, 23, 42, 0.08)",
        text: "#0F172A",
        muted: "#475569",
        cyan: "#0284C7",
        cyanFill: "rgba(2, 132, 199, 0.20)",
        barLow: "#0284C7",
        barMid: "#0EA5E9",
        barHigh: "#D97706",
        barCrit: "#E11D48",
        emerald: "#059669",
        emeraldFill: "rgba(5, 150, 105, 0.18)",
        amber: "#D97706",
        rose: "#E11D48"
      };
    }
    return {
      bg: "#0B1120",
      panelBg: "#0F172A",
      border: "rgba(148, 163, 184, 0.16)",
      grid: "rgba(148, 163, 184, 0.10)",
      text: "#F8FAFC",
      muted: "#94A3B8",
      cyan: "#38BDF8",
      cyanFill: "rgba(56, 189, 248, 0.22)",
      barLow: "#00ADD8",
      barMid: "#38BDF8",
      barHigh: "#F59E0B",
      barCrit: "#F43F5E",
      emerald: "#34D399",
      emeraldFill: "rgba(16, 185, 129, 0.20)",
      amber: "#FBBF24",
      rose: "#FB7185"
    };
  }

  function formatCompactInt(n) {
    const v = Number(n) || 0;
    if (v >= 1000000) return (v / 1000000).toFixed(1) + "M";
    if (v >= 1000) return (v / 1000).toFixed(1) + "k";
    return String(Math.round(v));
  }

  function mount(containerEl) {
    if (!containerEl || typeof document === "undefined") {
      return {
        update: function () {},
        destroy: function () {}
      };
    }

    const canvas = document.createElement("canvas");
    canvas.className = "fw-scale-canvas";
    canvas.setAttribute("role", "img");
    canvas.setAttribute(
      "aria-label",
      "Latency histogram from worker-resident dataset and real-time 60fps main-thread frame sparkline"
    );
    canvas.width = 640;
    canvas.height = 240;

    containerEl.textContent = "";
    containerEl.appendChild(canvas);

    let destroyed = false;
    let lastData = {
      theme: "dark",
      buckets: [],
      p95Us: 0,
      avgUs: 0,
      maxUs: 0,
      matched: 0,
      frameDeltas: [],
      fps: 60
    };

    function syncSize() {
      if (destroyed) return { w: 640, h: 240 };
      const rect = containerEl.getBoundingClientRect();
      const cssW = Math.max(300, Math.floor(rect.width || 640));
      const cssH = Math.max(220, Math.floor(rect.height || 240));
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const targetW = Math.floor(cssW * dpr);
      const targetH = Math.floor(cssH * dpr);
      if (canvas.width !== targetW || canvas.height !== targetH) {
        canvas.width = targetW;
        canvas.height = targetH;
      }
      return { w: cssW, h: cssH, dpr: dpr };
    }

    function drawRoundRect(ctx, x, y, w, h, r) {
      const radius = Math.min(r, w / 2, h / 2);
      ctx.beginPath();
      ctx.moveTo(x + radius, y);
      ctx.arcTo(x + w, y, x + w, y + h, radius);
      ctx.arcTo(x + w, y + h, x, y + h, radius);
      ctx.arcTo(x, y + h, x, y, radius);
      ctx.arcTo(x, y, x + w, y, radius);
      ctx.closePath();
    }

    function render() {
      if (destroyed) return;
      const ctx = canvas.getContext("2d");
      if (!ctx) return;

      const dims = syncSize();
      const w = dims.w;
      const h = dims.h;
      const dpr = dims.dpr || 1;
      const pal = getPalette(lastData.theme);

      ctx.save();
      ctx.scale(dpr, dpr);

      // Clear background
      ctx.fillStyle = pal.bg;
      ctx.fillRect(0, 0, w, h);

      const stacked = w < 640;
      const pad = 12;
      const gap = 12;

      const leftRect = stacked
        ? { x: pad, y: pad, w: w - pad * 2, h: Math.floor((h - pad * 2 - gap) * 0.56) }
        : { x: pad, y: pad, w: Math.floor((w - pad * 2 - gap) * 0.58), h: h - pad * 2 };

      const rightRect = stacked
        ? { x: pad, y: leftRect.y + leftRect.h + gap, w: w - pad * 2, h: h - (leftRect.y + leftRect.h + gap) - pad }
        : { x: leftRect.x + leftRect.w + gap, y: pad, w: w - (leftRect.x + leftRect.w + gap) - pad, h: h - pad * 2 };

      drawHistogramPanel(ctx, leftRect, pal, lastData);
      drawSparklinePanel(ctx, rightRect, pal, lastData);

      ctx.restore();
    }

    function drawHistogramPanel(ctx, r, pal, data) {
      drawRoundRect(ctx, r.x, r.y, r.w, r.h, 10);
      ctx.fillStyle = pal.panelBg;
      ctx.fill();
      ctx.strokeStyle = pal.border;
      ctx.lineWidth = 1;
      ctx.stroke();

      const innerPadX = 14;
      const titleFont = "600 12px ui-sans-serif, system-ui, -apple-system, sans-serif";
      const statsFont = "500 11px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      const titleText = "Worker Latency Histogram (24 Buckets)";
      const statsLabel =
        "n=" + formatCompactInt(data.matched) +
        " · avg " + Math.round(data.avgUs || 0) + "us" +
        " · p95 " + Math.round(data.p95Us || 0) + "us";

      ctx.font = titleFont;
      const titleW = ctx.measureText(titleText).width;
      ctx.font = statsFont;
      const statsW = ctx.measureText(statsLabel).width;
      const singleLine = titleW + statsW + innerPadX * 2 + 16 <= r.w;

      let padTop;
      if (singleLine) {
        const headerY = r.y + 20;
        ctx.font = titleFont;
        ctx.fillStyle = pal.text;
        ctx.textAlign = "left";
        ctx.fillText(titleText, r.x + innerPadX, headerY);

        ctx.font = statsFont;
        ctx.fillStyle = pal.muted;
        ctx.textAlign = "right";
        ctx.fillText(statsLabel, r.x + r.w - innerPadX, headerY);
        padTop = 34;
      } else {
        ctx.font = titleFont;
        ctx.fillStyle = pal.text;
        ctx.textAlign = "left";
        ctx.fillText(titleText, r.x + innerPadX, r.y + 15);

        ctx.font = statsFont;
        ctx.fillStyle = pal.muted;
        ctx.textAlign = "left";
        ctx.fillText(statsLabel, r.x + innerPadX, r.y + 31);
        padTop = 44;
      }

      const plotX = r.x + innerPadX;
      const plotY = r.y + padTop;
      const plotW = r.w - innerPadX * 2;
      const plotH = Math.max(40, r.h - padTop - 24);

      // Subtle horizontal grid lines
      ctx.strokeStyle = pal.grid;
      ctx.lineWidth = 1;
      for (let g = 0; g <= 3; g++) {
        const gy = plotY + (plotH * g) / 3;
        ctx.beginPath();
        ctx.moveTo(plotX, gy);
        ctx.lineTo(plotX + plotW, gy);
        ctx.stroke();
      }

      const buckets = Array.isArray(data.buckets) ? data.buckets : [];
      const count = buckets.length > 0 ? buckets.length : 24;
      let maxVal = 1;
      for (let i = 0; i < buckets.length; i++) {
        if (buckets[i] > maxVal) maxVal = buckets[i];
      }

      const barGap = 3;
      const barW = Math.max(2, (plotW - barGap * (count - 1)) / count);

      for (let i = 0; i < count; i++) {
        const v = i < buckets.length ? Number(buckets[i]) || 0 : 0;
        const frac = v / maxVal;
        const bh = Math.max(v > 0 ? 3 : 1, Math.round(frac * (plotH - 6)));
        const bx = plotX + i * (barW + barGap);
        const by = plotY + plotH - bh;

        if (i >= 20) ctx.fillStyle = pal.barCrit;
        else if (i >= 15) ctx.fillStyle = pal.barHigh;
        else if (i >= 8) ctx.fillStyle = pal.barMid;
        else ctx.fillStyle = pal.barLow;

        drawRoundRect(ctx, bx, by, barW, bh, 2);
        ctx.fill();
      }

      // P95 vertical marker line
      if (data.p95Us > 0 && data.maxUs > 0) {
        const p95Ratio = Math.min(0.98, Math.max(0.02, data.p95Us / Math.max(data.maxUs, 1)));
        const px = plotX + p95Ratio * plotW;
        ctx.save();
        ctx.setLineDash([4, 3]);
        ctx.strokeStyle = pal.amber;
        ctx.lineWidth = 1.5;
        ctx.beginPath();
        ctx.moveTo(px, plotY);
        ctx.lineTo(px, plotY + plotH);
        ctx.stroke();
        ctx.restore();

        ctx.font = "600 10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
        ctx.fillStyle = pal.amber;
        ctx.textAlign = px > plotX + plotW - 60 ? "right" : "left";
        ctx.fillText("P95", px + (px > plotX + plotW - 60 ? -4 : 4), plotY + 11);
      }

      // X-axis footer labels
      ctx.font = "500 10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      ctx.fillStyle = pal.muted;
      ctx.textAlign = "left";
      ctx.fillText("0us", plotX, r.y + r.h - 8);
      ctx.textAlign = "center";
      ctx.fillText("Latency Distribution", plotX + plotW / 2, r.y + r.h - 8);
      ctx.textAlign = "right";
      ctx.fillText(Math.round(data.maxUs || 0) + "us", plotX + plotW, r.y + r.h - 8);
    }

    function drawSparklinePanel(ctx, r, pal, data) {
      drawRoundRect(ctx, r.x, r.y, r.w, r.h, 10);
      ctx.fillStyle = pal.panelBg;
      ctx.fill();
      ctx.strokeStyle = pal.border;
      ctx.lineWidth = 1;
      ctx.stroke();

      const innerPadX = 14;
      const titleFont = "600 12px ui-sans-serif, system-ui, -apple-system, sans-serif";
      const fpsFont = "600 11px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      const titleText = "Main-Thread rAF Frame Time";
      const fps = Number(data.fps) || 60;
      const fpsLabel = fps.toFixed(0) + " FPS";
      const fpsColor = fps >= 50 ? pal.emerald : fps >= 35 ? pal.amber : pal.rose;

      ctx.font = titleFont;
      const titleW = ctx.measureText(titleText).width;
      ctx.font = fpsFont;
      const fpsW = ctx.measureText(fpsLabel).width;
      const singleLine = titleW + fpsW + innerPadX * 2 + 16 <= r.w;

      let padTop;
      if (singleLine) {
        const headerY = r.y + 20;
        ctx.font = titleFont;
        ctx.fillStyle = pal.text;
        ctx.textAlign = "left";
        ctx.fillText(titleText, r.x + innerPadX, headerY);

        ctx.font = fpsFont;
        ctx.fillStyle = fpsColor;
        ctx.textAlign = "right";
        ctx.fillText(fpsLabel, r.x + r.w - innerPadX, headerY);
        padTop = 34;
      } else {
        ctx.font = titleFont;
        ctx.fillStyle = pal.text;
        ctx.textAlign = "left";
        ctx.fillText(titleText, r.x + innerPadX, r.y + 15);

        ctx.font = fpsFont;
        ctx.fillStyle = fpsColor;
        ctx.textAlign = "left";
        ctx.fillText(fpsLabel, r.x + innerPadX, r.y + 31);
        padTop = 44;
      }

      const plotX = r.x + innerPadX;
      const plotY = r.y + padTop;
      const plotW = r.w - innerPadX * 2;
      const plotH = Math.max(40, r.h - padTop - 24);

      const samples = Array.isArray(data.frameDeltas) && data.frameDeltas.length > 0
        ? data.frameDeltas
        : [16.6, 16.6];

      let scaleMax = 33.3;
      for (let i = 0; i < samples.length; i++) {
        if (samples[i] > scaleMax) scaleMax = Math.min(100, samples[i] * 1.15);
      }

      // 16.6ms (60fps) reference budget line
      const refY = plotY + plotH - (16.6 / scaleMax) * plotH;
      ctx.save();
      ctx.setLineDash([4, 4]);
      ctx.strokeStyle = pal.grid;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(plotX, refY);
      ctx.lineTo(plotX + plotW, refY);
      ctx.stroke();
      ctx.restore();

      ctx.font = "500 10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      ctx.fillStyle = pal.muted;
      ctx.textAlign = "left";
      ctx.fillText("16.6ms budget", plotX, Math.max(plotY + 10, refY - 4));

      // Area fill + stroke
      const stepX = samples.length > 1 ? plotW / (samples.length - 1) : plotW;
      ctx.beginPath();
      for (let i = 0; i < samples.length; i++) {
        const val = Math.max(0, Math.min(scaleMax, Number(samples[i]) || 0));
        const px = plotX + i * stepX;
        const py = plotY + plotH - (val / scaleMax) * plotH;
        if (i === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      }
      ctx.strokeStyle = pal.emerald;
      ctx.lineWidth = 2;
      ctx.lineJoin = "round";
      ctx.stroke();

      // Close fill underneath
      ctx.lineTo(plotX + (samples.length - 1) * stepX, plotY + plotH);
      ctx.lineTo(plotX, plotY + plotH);
      ctx.closePath();
      ctx.fillStyle = pal.emeraldFill;
      ctx.fill();

      // Latest sample dot
      const lastVal = Math.max(0, Math.min(scaleMax, Number(samples[samples.length - 1]) || 16.6));
      const lastX = plotX + (samples.length - 1) * stepX;
      const lastY = plotY + plotH - (lastVal / scaleMax) * plotH;
      ctx.beginPath();
      ctx.arc(lastX, lastY, 3.5, 0, Math.PI * 2);
      ctx.fillStyle = lastVal <= 22 ? pal.emerald : lastVal <= 36 ? pal.amber : pal.rose;
      ctx.fill();

      ctx.font = "500 10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
      ctx.fillStyle = pal.muted;
      ctx.textAlign = "left";
      ctx.fillText("Last: " + lastVal.toFixed(1) + "ms", plotX, r.y + r.h - 8);
      ctx.textAlign = "right";
      ctx.fillText("Strict-CSP Canvas ('self')", plotX + plotW, r.y + r.h - 8);
    }

    let ro = null;
    if (typeof ResizeObserver === "function") {
      ro = new ResizeObserver(function () {
        if (!destroyed) render();
      });
      ro.observe(containerEl);
    }

    render();

    return {
      update: function (nextData) {
        if (destroyed || !nextData) return;
        lastData = {
          theme: nextData.theme === "light" ? "light" : "dark",
          buckets: Array.isArray(nextData.buckets) ? nextData.buckets : lastData.buckets,
          p95Us: Number(nextData.p95Us) || 0,
          avgUs: Number(nextData.avgUs) || 0,
          maxUs: Number(nextData.maxUs) || 0,
          matched: Number(nextData.matched) || 0,
          frameDeltas: Array.isArray(nextData.frameDeltas) ? nextData.frameDeltas : lastData.frameDeltas,
          fps: Number(nextData.fps) || 60
        };
        render();
      },
      destroy: function () {
        destroyed = true;
        if (ro) {
          ro.disconnect();
          ro = null;
        }
        if (canvas.parentNode === containerEl) {
          containerEl.removeChild(canvas);
        }
      }
    };
  }

  window.__FW_SCALE_CHART__ = {
    mount: mount
  };
})();
