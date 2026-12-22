// Converts a Chrome Recorder recording into a GoWebFrameWerks replay session
// (.fwreplay.json, replay.Session, formatVersion 1). The output is what
// `fw replay run` and fw_replay_run accept. Chrome's recording is a list of steps with
// selector candidates, and not every step has a replay form, so each one is either
// converted or listed in `skipped` with the reason. Nothing is guessed.

export const REPLAY_FORMAT_VERSION = 1;
export const REPLAY_MEDIA_TYPE = "application/vnd.gowebframewerks.fwreplay+json";

// Recorder selector strategies that are not plain CSS. A CSS selector is any candidate
// without one of these prefixes.
const NON_CSS_PREFIX = /^(aria|text|xpath|pierce)\//;

// cssSelector returns the first CSS candidate of a Recorder step, or "" when every
// candidate needs a strategy the replay driver cannot run.
export function cssSelector(selectors) {
  if (!Array.isArray(selectors)) return "";
  for (const candidate of selectors) {
    const first = Array.isArray(candidate) ? candidate[0] : candidate;
    if (typeof first !== "string" || first.length === 0 || first.length > 500) continue;
    if (NON_CSS_PREFIX.test(first)) continue;
    if (/[\u0000-\u001f]/.test(first)) continue;
    return first;
  }
  return "";
}

// pathOf keeps the path, query and hash of a URL. A replay navigates the managed
// browser's own origin, so an absolute URL from the recording is reduced to its path.
export function pathOf(url) {
  if (typeof url !== "string" || url.length === 0) return "";
  try {
    const u = new URL(url);
    return u.pathname + u.search + u.hash;
  } catch {
    return url.startsWith("/") ? url : "";
  }
}

// convertRecording returns {session, skipped}. session is a replay.Session object;
// skipped lists each unconvertible step: {index, type, reason}.
export function convertRecording(recording) {
  const steps = recording && Array.isArray(recording.steps) ? recording.steps : [];
  const out = [];
  const skipped = [];
  let initialURL = "";
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i] || {};
    const type = typeof step.type === "string" ? step.type : "";
    const index = i + 1;
    const seq = out.length + 1;
    const base = { seq, offsetMs: 0 };
    switch (type) {
      case "navigate": {
        const target = pathOf(step.url);
        if (!target) {
          skipped.push({ index, type, reason: "navigate has no same-origin path" });
          break;
        }
        if (!initialURL) initialURL = target;
        out.push({ ...base, kind: "navigate", target });
        break;
      }
      case "click":
      case "doubleClick": {
        const selector = cssSelector(step.selectors);
        if (!selector) {
          skipped.push({ index, type, reason: "no CSS selector candidate" });
          break;
        }
        out.push({ ...base, kind: "click", selector });
        break;
      }
      case "change": {
        const selector = cssSelector(step.selectors);
        if (!selector) {
          skipped.push({ index, type, reason: "no CSS selector candidate" });
          break;
        }
        out.push({ ...base, kind: "input", selector, value: typeof step.value === "string" ? step.value : "" });
        break;
      }
      case "submit": {
        const selector = cssSelector(step.selectors);
        if (!selector) {
          skipped.push({ index, type, reason: "no CSS selector candidate" });
          break;
        }
        out.push({ ...base, kind: "submit", selector });
        break;
      }
      default:
        skipped.push({ index, type, reason: "no replay form for " + (type || "this step") });
    }
  }
  const session = {
    formatVersion: REPLAY_FORMAT_VERSION,
    initialURL: initialURL || "/",
    steps: out.map(toReplayStep)
  };
  return { session, skipped };
}

// toReplayStep maps the converter's internal step to replay.Step field names.
function toReplayStep(st) {
  const s = { seq: st.seq, offsetMs: st.offsetMs, kind: st.kind };
  if (st.kind === "navigate") {
    s.target = st.target;
    return s;
  }
  s.selector = st.selector;
  if (st.kind === "input") s.value = st.value;
  return s;
}

// stringifyRecording is the export Chrome's Recorder saves for the plugin's media type.
export function stringifyRecording(recording) {
  const { session } = convertRecording(recording);
  return JSON.stringify(session, null, 2) + "\n";
}
