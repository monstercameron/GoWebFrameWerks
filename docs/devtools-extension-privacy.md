# Privacy Policy: GoWebFrameWerks DevTools Extension

This policy covers the Chrome extension **GoWebFrameWerks DevTools**.

**The extension collects no data and sends no data anywhere.** It has no server, no analytics and no account. Its content security policy sets `connect-src 'none'`, so Chrome blocks network requests from its pages.

**What it reads.** When you open its panel in Chrome DevTools, it reads the state that a GoWebFrameWerks development build publishes on the page you are inspecting: component names, source file names and lines, signal names and values, recent events, breaks and probe records. A value can hold anything your app puts in it. The panel shows this data on your screen, in DevTools, and drops it when the panel closes. On a page without such a build it finds nothing to read. It reads nothing until you open the panel. After that it reads the page once a second while DevTools stays open, unless you choose **Pause**.

**What it changes.** It changes the page only when you ask it to: when you edit a signal, or switch a break point, a probe or the Performance tracks. Pointing at a component in the panel draws a temporary outline around it.

**What it stores.** One setting: the editor link template you type in the panel. Chrome keeps it in the extension's local storage on your computer. Removing the extension deletes it.

**Recordings.** When you export a recording from Chrome's Recorder panel, the extension converts it on your computer and gives it to Chrome, which saves it where you choose. The file holds the paths you visited and the values you typed during the recording.

**Links.** A source link opens the file in the editor on your computer, through that editor's own link scheme.

**Sharing.** Nothing is sold, transferred or shared, because nothing leaves your computer.

**Changes and questions.** Changes to this policy are commits to this file. Ask questions at <https://github.com/monstercameron/GoWebFrameWerks/issues>.

Last changed: 2026-12-22
