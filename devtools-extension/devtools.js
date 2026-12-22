// Registers the GoWebFrameWerks panel and the Recorder export plugin. Runs once per
// DevTools window, in the extension's devtools page.
//
// The plugin only exports. It defines no replay() method, so Chrome shows no Replay
// button for it: a replay in DevTools could only fail, and the replay is run with
// `fw replay run` or fw_replay_run, which check every step's DOM hash.
// stringifySection is not part of the Recorder extension API, so it is not defined.
import { REPLAY_MEDIA_TYPE, convertRecording, stringifyRecording } from "./lib/recorder.js";

export const PLUGIN_NAME = "GoWebFrameWerks replay";

chrome.devtools.panels.create("GoWebFrameWerks", "", "panel.html");

chrome.devtools.recorder.registerRecorderExtensionPlugin(
  {
    stringify(recording) {
      return Promise.resolve(stringifyRecording(recording));
    },
    stringifyStep(step) {
      const { session } = convertRecording({ steps: [step] });
      const converted = session.steps[0];
      return Promise.resolve(converted ? JSON.stringify(converted, null, 2) : "");
    }
  },
  PLUGIN_NAME,
  REPLAY_MEDIA_TYPE
);
