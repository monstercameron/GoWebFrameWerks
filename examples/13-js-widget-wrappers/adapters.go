package jswidgetwrappers

import (
	"crypto/sha512"
	"encoding/base64"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// DemoWidgetScripts maps same-origin adapter paths served by the example 13
// server to their Strict-CSP ES module adapter sources.
var DemoWidgetScripts = map[string]string{
	"/static/widgets/chart-adapter.js": `const mount = (hostEl) => {
  hostEl.textContent = "";
  const heading = document.createElement("h3");
  const summary = document.createElement("p");
  summary.dataset.fwWidgetSummary = "chart";
  hostEl.appendChild(heading);
  hostEl.appendChild(summary);
  return {
    update(props) {
      heading.textContent = props.title + " (" + props.kind + ")";
      const pairs = props.labels.map((lbl, i) => lbl + ": " + props.values[i]);
      summary.textContent = pairs.join(", ");
    },
    destroy() {
      hostEl.textContent = "";
    }
  };
};
window.__FW_CHART_WIDGET__ = { mount };
`,
	"/static/widgets/code-editor-adapter.js": `const mount = (hostEl) => {
  hostEl.textContent = "";
  const area = document.createElement("textarea");
  area.rows = 4;
  area.setAttribute("aria-label", "Code editor input");
  area.addEventListener("change", () => {
    hostEl.value = area.value;
    hostEl.dispatchEvent(new Event("change", { bubbles: true }));
  });
  hostEl.appendChild(area);
  return {
    update(props) {
      area.dataset.language = props.language;
      area.dataset.theme = props.theme;
      area.readOnly = Boolean(props.readOnly);
      if (area.value !== props.value) area.value = props.value;
    },
    destroy() {
      hostEl.textContent = "";
    }
  };
};
window.__FW_CODE_EDITOR_WIDGET__ = { mount };
`,
	"/static/widgets/map-adapter.js": `const mount = (hostEl) => {
  hostEl.textContent = "";
  const status = document.createElement("p");
  status.setAttribute("role", "status");
  status.dataset.fwWidgetSummary = "map";
  hostEl.appendChild(status);
  return {
    update(props) {
      status.textContent = props.markerLabel + " - " + props.lat.toFixed(4) + ", " + props.lng.toFixed(4) + " (zoom " + props.zoom + ")";
    },
    destroy() {
      hostEl.textContent = "";
    }
  };
};
window.__FW_MAP_WIDGET__ = { mount };
`,
	"/static/widgets/data-grid-adapter.js": `const mount = (hostEl) => {
  hostEl.textContent = "";
  const status = document.createElement("p");
  status.setAttribute("role", "status");
  status.dataset.fwWidgetSummary = "data-grid";
  hostEl.appendChild(status);
  return {
    update(props) {
      status.textContent = "Columns: " + props.columns.join(", ") + " | Rows: " + props.rowCount + " | Filter: " + (props.filter || "none");
    },
    destroy() {
      hostEl.textContent = "";
    }
  };
};
window.__FW_DATA_GRID_WIDGET__ = { mount };
`,
}

func demoScriptPolicy(src string) interop.ScriptPolicy {
	sum := sha512.Sum384([]byte(DemoWidgetScripts[src]))
	return interop.ScriptPolicy{
		Src:       src,
		Module:    true,
		Integrity: "sha384-" + base64.StdEncoding.EncodeToString(sum[:]),
	}
}
