# Publishing the DevTools Extension to the Chrome Web Store

The release workflow submits the [DevTools extension](devtools-extension.md) to the Chrome Web Store when five repository secrets exist. Without them the store job is skipped and the release is the same as before. This page has the one-time setup for the owner, then the texts and answers to paste into the store's forms.

## One-time setup

Google's API can update an item but cannot create one, so the first upload is by hand.

1. **Developer account.** Open the [Developer Dashboard](https://chrome.google.com/webstore/devconsole), sign in with the Google account that will own the extension, and pay the one-time registration fee. The account needs 2-step verification.
2. **First upload.** Download `gowebframewerks-devtools-extension.zip` from the latest [release](https://github.com/monstercameron/GoWebFrameWerks/releases). In the dashboard choose **Add new item** and upload it. Use a release that carries the icon and images described below, v1.21.0 or later. <!-- fw:history -->
3. **Listing.** Fill in the **Store listing**, **Privacy** and **Distribution** tabs from the sections below. Submit the item for review and wait until it is published.
4. **IDs.** The **item ID** is the 32-letter ID on the item's **Package** tab. The **publisher ID** is under **Publisher > Settings**.
5. **API access.** In the [Google Cloud Console](https://console.cloud.google.com/) create a project and enable the **Chrome Web Store API**. Set up the OAuth consent screen as **External**, then set its publishing status to **In production**. A refresh token from an app in **Testing** stops working after 7 days.
6. **OAuth client.** Under **Credentials** create an OAuth client ID of type **Web application**, with the redirect URI `https://developers.google.com/oauthplayground`. Keep the client ID and the client secret.
7. **Refresh token.** Open the [OAuth Playground](https://developers.google.com/oauthplayground). In its settings turn on **Use your own OAuth credentials** and enter the client ID and secret. Authorize the scope `https://www.googleapis.com/auth/chromewebstore` with the account from step 1, then exchange the code for tokens. Google may warn that the app is not verified. It is your own app, so continue.
8. **Secrets.** In the GitHub repository open **Settings > Secrets and variables > Actions** and add these repository secrets:

| Secret | Value |
| --- | --- |
| `CWS_PUBLISHER_ID` | The publisher ID from step 4 |
| `CWS_ITEM_ID` | The item ID from step 4 |
| `CWS_CLIENT_ID` | The OAuth client ID from step 6 |
| `CWS_CLIENT_SECRET` | The OAuth client secret from step 6 |
| `CWS_REFRESH_TOKEN` | The refresh token from step 7 |

To stop publishing, delete any one of them.

## What a release does

After the GitHub release is out, the job **Submit the DevTools extension to the Chrome Web Store** in `.github/workflows/release.yml` downloads the released zip, checks its SHA-256 against `SHA256SUMS.txt`, uploads it and submits it for review. Google publishes it to users when the review passes. `devtools-extension/scripts/store-publish.mjs` makes the calls, with the [Chrome Web Store API v2](https://developer.chrome.com/docs/webstore/using-api) and no third-party code. It removes every secret and token from what it prints.

- A store error never fails the release. It shows as a failed job in a workflow run that is still green. Fix the cause and choose **Re-run failed jobs**.
- `invalid_grant` means that the refresh token has expired or was revoked. A token also expires after six months without use. Repeat step 7.
- The store refuses a version that it already has. Each release raises the version, because the manifest must equal `VERSION`.
- The API keeps the item's visibility. After you change the visibility in the dashboard, publish once by hand.
- The API updates only the package. Change the texts and images in the dashboard.

## Store listing

**Title** and **summary** come from `manifest.json`: "GoWebFrameWerks DevTools" and its `description`.

**Category:** Developer Tools. **Language:** English.

**Homepage URL:** `https://github.com/monstercameron/GoWebFrameWerks`

**Support URL:** `https://github.com/monstercameron/GoWebFrameWerks/issues`

**Description:**

```text
See inside a GoWebFrameWerks app from Chrome DevTools.

GoWebFrameWerks is a web framework for Go and WebAssembly. This extension adds a GoWebFrameWerks panel to DevTools for apps built in development mode (fw dev, or go build with -tags fwdev).

- Components: the component tree with names, list keys and Go source lines. Select a component to find its element in Elements, or an element to find its component.
- Signals: every signal with its live value. Edit the ones you named with DevKey and watch the page change.
- Causality: the recent signal writes in order, which you can mirror to the Performance panel.
- Breaks and probes: switch devtools.Break and devtools.Probe points on and off, and read the snapshots, Go stacks and records they collect.
- Source links: open the Go file at the right line in VS Code, Cursor or Zed.
- Recorder export: save a recording from Chrome's Recorder panel as a .fwreplay.json file and replay it with fw replay run.

The extension asks for no permissions, collects no data and makes no network requests. On a page that is not a GoWebFrameWerks development build, the panel says so and does nothing.

Free and open source: https://github.com/monstercameron/GoWebFrameWerks
```

**Images** are in `devtools-extension/store/images/`: five screenshots of 1280x800 and the small promo tile of 440x280. The store icon is in the package. The marquee image is optional, and there is none.

`npm run store-images` in `devtools-extension/` makes all of them again, from the real panel in Chrome's own DevTools on the demo page in `devtools-extension/store/demo`. Run it after a visible change to the panel.

## Privacy tab

**Single purpose:**

```text
Inspect and debug web apps built with the GoWebFrameWerks framework, from a panel in Chrome DevTools.
```

**Permission justifications.** The manifest asks for no permissions and no host permissions, so there is nothing to justify. If the form or a reviewer asks about the DevTools page (`devtools_page`):

```text
The extension is a DevTools panel, so it declares a devtools_page. With chrome.devtools.inspectedWindow.eval it reads the debugging object window.__FW_DEVTOOLS__, which a GoWebFrameWerks development build puts on the page. It writes to that object only when the user edits a signal, flips a switch or points at a component, which outlines it in the page. It uses chrome.devtools.panels to add the panel and to follow the element selected in Elements, chrome.devtools.network.onNavigated to refresh after a navigation, and chrome.devtools.recorder to export a recording. All of this happens only while the user has DevTools open on the page.
```

**Remote code:** choose **No, I am not using remote code**. All scripts are in the package, and its content security policy allows no others. The expressions passed to `inspectedWindow.eval` are fixed in the package. Only numbers and JSON-quoted values are added to them.

**Data usage.** The panel shows data from the inspected page on the user's own screen and sends none of it. Google's [User Data FAQ](https://developer.chrome.com/docs/webstore/program-policies/user-data-faq) asks for a disclosure and a privacy policy even when data stays on the device. The cautious answer is therefore to tick **Website content** and nothing else. Then tick the three certifications: data is not sold, not used for unrelated purposes, and not used for creditworthiness or lending. All three are true.

**Privacy policy URL:** `https://github.com/monstercameron/GoWebFrameWerks/blob/main/docs/devtools-extension-privacy.md`

## Distribution tab

Free, public, all regions.
