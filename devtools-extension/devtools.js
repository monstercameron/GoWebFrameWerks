// Registers the GoWebFrameWerks panel and the Recorder export plugin. Runs once per
// DevTools window, in the extension's devtools page.
import { REPLAY_MEDIA_TYPE, convertRecording, stringifyRecording } from "./lib/recorder.js";

chrome.devtools.panels.create("GoWebFrameWerks", "", "panel.html");

// The Recorder plugin writes the .fwreplay.json export. Replaying in DevTools is not
// offered: the replay runs through `fw replay run` or fw_replay_run, which check the
// divergence hashes, so the plugin says so instead of pretending to play.
chrome.devtools.recorder.registerRecorderExtensionPlugin(
  {
    stringify(recording) {
      return Promise.resolve(stringifyRecording(recording));
    },
    stringifyStep(step) {
      const { session } = convertRecording({ steps: [step] });
      const converted = session.steps[0];
      return Promise.resolve(converted ? JSON.stringify(converted, null, 2) : "");
    },
    stringifySection(section) {
      return Promise.resolve(String((section && section.title) || ""));
    },
    replay() {
      return Promise.reject(new Error("Replay with `fw replay run <file>.fwreplay.json` (or fw_replay_run)."));
    }
  },
  "GoWebFrameWerks replay",
  REPLAY_MEDIA_TYPE
);
