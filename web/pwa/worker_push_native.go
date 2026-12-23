//go:build !js || !wasm

package pwa

// workerPushJS is the part of the service worker that shows push messages,
// opens the address of a pressed notification and passes sync events to pages.
const workerPushJS = `self.addEventListener("push", (event) => {
  let payload = {};
  if (event.data) {
    try {
      payload = event.data.json() || {};
    } catch (_) {
      try {
        payload = { body: event.data.text() };
      } catch (_) {
        payload = {};
      }
    }
  }
  const title = (typeof payload.title === "string" && payload.title) ? payload.title : "Notification";
  const options = {
    body: typeof payload.body === "string" ? payload.body : "",
    data: {
      url: fwAppURL(payload.url) ? payload.url : "",
      data: payload.data !== undefined ? payload.data : ""
    }
  };
  if (typeof payload.icon === "string" && payload.icon) {
    options.icon = payload.icon;
  }
  if (typeof payload.badge === "string" && payload.badge) {
    options.badge = payload.badge;
  }
  if (typeof payload.tag === "string" && payload.tag) {
    options.tag = payload.tag;
  }
  event.waitUntil(self.registration.showNotification(title, options));
});

// FW_ANSWER_MS is how long a page may take to say that its router opens an
// address. Firefox forgets the press after a second, and openWindow needs it.
const FW_ANSWER_MS = 700;

// fwAppURL returns the absolute address of raw in this app, or "" when raw is
// not an address of this origin. A push payload is not trusted, and the data of
// a notification can come from one. A root-relative path outside the worker's
// scope is taken as a path under it, so "/inbox" works under a base path.
function fwAppURL(raw) {
  if (typeof raw !== "string" || !raw) {
    return "";
  }
  try {
    const scope = self.registration.scope;
    const parsed = new URL(raw, scope);
    // A blob: address reports the origin that made it, so check the scheme too.
    if (!(parsed.origin === self.location.origin && parsed.protocol === self.location.protocol)) {
      return "";
    }
    const base = new URL("./", scope).pathname;
    let path = parsed.pathname;
    if (raw[0] === "/" && !(path + "/").startsWith(base)) {
      path = base + path.slice(1);
    }
    return parsed.origin + path + parsed.search + parsed.hash;
  } catch (_) {
    return "";
  }
}

// fwAskPage asks a page to open url in its router. It resolves to false when the
// page declines or does not answer, as a page of an older version does not.
function fwAskPage(client, url) {
  return new Promise((resolve) => {
    const channel = new MessageChannel();
    const done = (ok) => {
      clearTimeout(timer);
      channel.port1.close();
      resolve(ok);
    };
    const timer = setTimeout(() => done(false), FW_ANSWER_MS);
    channel.port1.onmessage = (event) => done(!!(event.data && event.data.ok));
    client.postMessage({ type: "fw-navigate", url: url }, [channel.port2]);
  });
}

// fwFocus brings a window to the front. A browser may refuse, which must not
// keep the address from opening.
function fwFocus(client) {
  return client.focus().catch(() => undefined);
}

// fwOpen shows target in an open window of the app, or in a new one when there
// is none. Without a target it focuses the open window where it is.
async function fwOpen(target) {
  const scope = self.registration.scope;
  const inApp = (client) => client.frameType !== "nested" && client.url.startsWith(scope);
  const windows = (await self.clients.matchAll({ type: "window", includeUncontrolled: true })).filter(inApp);
  const client = windows.find((c) => c.url === target) ||
    windows.find((c) => c.focused) ||
    windows.find((c) => c.visibilityState === "visible") ||
    windows[0];
  if (!client) {
    return self.clients.openWindow(target || scope);
  }
  if (!target) {
    return fwFocus(client);
  }
  const controlled = (await self.clients.matchAll({ type: "window" })).some((c) => c.id === client.id);
  if (!controlled) {
    // navigate() works only on a controlled window, and focus() uses up the
    // press that openWindow() needs. So ask first, then do one of the two.
    return (await fwAskPage(client, target)) ? fwFocus(client) : self.clients.openWindow(target);
  }
  const focused = fwFocus(client);
  if (!(await fwAskPage(client, target)) && client.url !== target) {
    await client.navigate(target);
  }
  return focused;
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // Data is {url, data} from a push or from device.NotificationOptions.URL, and
  // a plain string from a page that set only Data.
  const data = event.notification.data;
  event.waitUntil(fwOpen(fwAppURL(data && data.url)));
});

self.addEventListener("sync", (event) => {
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (let i = 0; i < windowClients.length; i++) {
        windowClients[i].postMessage({ type: "fw-bg-sync", tag: event.tag });
      }
    })
  );
});

self.addEventListener("periodicsync", (event) => {
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (let i = 0; i < windowClients.length; i++) {
        windowClients[i].postMessage({ type: "fw-periodic-sync", tag: event.tag });
      }
    })
  );
});
`
