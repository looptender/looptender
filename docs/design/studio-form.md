# What form Studio takes: a page, an installable page, or an app (design)

Status: **accepted by the owner on 2026-12-27**, every question as recommended:
Studio stays a page, the panel process prefers one fixed loopback port and falls
back to a free one, and there is no wrapper app. Nothing here is built and no rule
changes. The page was written before
[#1571](https://github.com/looptender/looptender/pull/1571) and
[#1579](https://github.com/looptender/looptender/pull/1579) started
[Studio on Windows](../windows.md#studio-on-windows), so what it says about Windows
describes the program before them. It answers the owner's question of 2026-12-25: which direction Studio takes, and
whether it becomes an app. Already decided and not reopened: Studio is
Looptender's [own interface](own-interface.md), a web page served by the local
Looptender process, reached remotely through the [relay](relay.md); nothing is
signed or notarized, and this page plans around no date for that.

## Questions for the owner

"As recommended" answers all three.

1. **Which form is Studio?**
   Recommended: Studio stays a page. Installing it as its own window is an
   optional extra for people who want one, not a second product. No wrapper app
   is designed or built until you hold your own Apple developer account.
2. **May the panel process prefer one fixed loopback port?**
   Recommended: yes, one per user, falling back to a free port when it is
   taken. Today the port changes at every start, which is the one thing that
   makes an installed window useless ([below](#b-an-installable-page)).
3. **In what order?**
   Recommended: the Studio usability work ([roadmap](../roadmap.md#looptender-studio-replacing-the-panel-planned)) stays ahead of all of
   this. Then the fixed port, then a ten-minute check by a person at a screen,
   and a manifest and icons only if that check passes.

## Studio today

Read in this repository:

- **How it opens.** `looptender studio` (or `panel`) runs `runPanelCommand`
  (`cmd/looptender/panel.go`). `panelEnsure` starts the background panel process
  when none is running; `panelRequestOpening` asks it over a private socket for
  an opening; the browser is sent to `http://127.0.0.1:PORT/open/<code>`, a code
  that works once within 30 seconds, and from there to
  `/s/<segment>/studio/` with a session cookie.
- **Address and port.** Always `127.0.0.1`. The port changes: `runPanelServer`
  (`panel_server.go`) calls `dockListen(0)` (`dock.go`), so the operating system
  picks a free one at each start. The running port is in the private
  `panel.json` record (`panelRecord.Port`).
- **What survives a restart.** Nothing of the address. The port, the random
  path segment and every session are made in memory by `newPanelState` and
  `newSessionFor`, and the process stops 30 minutes after the last page stops
  reading (`panelDefaultIdle`, `--idle`). A bookmark or an open tab from before
  gets the expired-link page (`panelHandler.expired`). Saved settings and loop
  records are files and are not affected.
- **What the menu app adds** ([its README](../../integrations/macos/README.md)):
  macOS 13 or newer, built from source, signed ad hoc. It is the only way to
  open Studio without a terminal (**Open Studio**), and it adds a menu-bar
  count, a row per loop, pause, stop and resume with a native confirmation, and
  macOS notifications. It does not start at login.
- **Windows.** Studio does not run there; `panelSupported` refuses, and Windows
  keeps the read-only `dock` until v0.7.0.

Read in the Studio module at the version this repository pins (`go.mod`), not in
the Studio repository's branches, issues or pull requests: the page already
links a favicon and an Apple touch icon (`studio/templates/page.html`); it has
no web app manifest and no service worker; its content security policy
(`studio/handler.go`) has `default-src 'none'` and no `manifest-src`, so a
manifest would be blocked until that is added; and Settings offers browser
notifications that `studio.js` shows with `new Notification`, which works only
while a page is open.

### What the panel process does against a hostile web page

Facts from the source, for the local page (the remote path was not read):

| Question | Answer | Where |
| --- | --- | --- |
| Bound to loopback only? | Yes, `tcp4` on `127.0.0.1` | `dockListen`, `dock.go` |
| `Host` checked? | Yes: only `127.0.0.1:PORT` or `localhost:PORT` for reads; exactly `127.0.0.1:PORT` for changes | `dockGuard.allow`, `dock.go`; `panelAllowPostLimit`, `panel_changes.go` |
| `Origin` checked? | Yes: reads refuse a foreign `Origin` and cross-site fetch metadata; changes require `Origin` to equal the page's own and same-origin fetch metadata | same two functions; `panelHandler.allowOpening` for the opening address |
| Session needed for the page? | Yes: one valid session cookie, scoped to the random path segment; otherwise only the opening address and two static files with nothing private are served | `panelState.authorize`, `panelHandler.ServeHTTP`, `panel_server.go` |
| Session needed for changes? | Yes: every `POST` passes `panelAllowPostLimit` and then `panelState.authorize`, and must carry the form header | `panelHandler.ServeHTTP`; `panelAllowPostLimit` |
| Content type on changes? | Only `application/json`, with a stated length under a cap | `panelAllowPostLimit` |

All six were found. Every response also carries `dockSecurityHeaders` (`dock.go`).

## The three forms

| | (a) The page, as today | (b) Installable page | (c) Wrapper app around the page |
| --- | --- | --- | --- |
| Own window, Dock or taskbar icon | No | Yes, while Studio is running | Yes |
| Starts Studio when clicked | No (terminal or menu app) | **No**: a page cannot start a process | Yes |
| Notifications | While a tab is open; the menu app on macOS | While its window is open; closed-window push unverified | Native |
| Opens at login | No | No | Possible |
| Cost to build and keep | None | Small in code; a security review of a fixed port | A second toolchain, a build per operating system, a release pipeline |
| Signing | None | None | Needed on macOS and Windows to avoid warnings |
| Updates | With the Looptender binary | With the Looptender binary | Its own channel and its own signing key |
| One codebase for Mac, Linux, Windows and phone | Kept | Kept | The page is kept; the shell is per system |

### (b) An installable page

- **Safari on macOS 14 or newer** adds any page to the Dock, with or without a
  manifest. The web app shares no cookies with Safari, so it needs its own
  opening.
- **Chrome and Edge** need a manifest with a name, 192 and 512 pixel icons, a
  start address and a standalone display. MDN says loopback qualifies, with or
  without a port; Chrome's own criteria page says only "Be served over HTTPS".
  No service worker is needed to install.
- **A changing port breaks it.** An installed page is tied to its address. No
  source says this of ports in so many words; it follows from the manifest
  identity rule and is an inference. The fixed port in question 2 removes it.
- **Getting back in after a restart is unverified.** The installed window holds
  a dead session, and an opening is delivered to the default browser. macOS 15
  opens a matching link in the web app instead; whether that works for a
  loopback page that starts from a local launch file, and what Chrome and Edge
  do, needs a person at a screen. If it fails, (b) is not worth shipping.
- **Does not work:** starting Studio from the icon; notifications with the
  window closed (push needs a service worker and the browser vendor's push
  service, and no source read says a loopback page can subscribe); anything on
  Windows before Studio runs there.
- **On a phone** the address is already stable and HTTPS (the tailnet path, and
  later the relay client, whose home-screen install is
  [decided](relay.md#the-decisions-as-the-owner-read-them)). A manifest pays off
  there first.

### (c) A wrapper app

Tauri or similar shows the same page in the system's web view on macOS, Linux
and Windows, and can start the process, sit in the Dock and notify natively.

- **macOS, unsigned or ad hoc:** a downloaded app is blocked until the person
  opens System Settings, Privacy & Security, and clicks Open Anyway; the
  Control-click shortcut is gone since macOS 15. Notarizing needs the paid
  Apple Developer Program, which an individual can join.
- **Windows, unsigned:** it runs if the person clicks through the SmartScreen
  warning; Smart App Control blocks it outright. A certificate does not remove
  the warning at once. Microsoft's signing service takes individual developers
  in two countries only.
- **Updates:** Tauri's updater needs its own signing key, which cannot be
  turned off. Phone builds need the paid Apple programme too.
- **Already half there on macOS:** the menu app is a source-built native shell.
  If a wrapper is ever wanted on macOS alone, showing Studio in a window of the
  menu app adds no toolchain. Not proposed now.

## Recommendation and order

The coordinator expected: (b) first because it needs no signing, (c) only after
the owner's own Apple account, usability before either. Tested against the
above:

- **Usability first: holds.** No form fixes a page that is hard to use, and
  (b) and (c) both show the same page.
- **(c) after signing: holds**, and more strongly than expected: unsigned, it
  is worse for a person than the page is today, on both systems.
- **(b) first because it is free: holds in part.** It needs no signing, but it
  is not free: it needs a fixed port, and the icon cannot start Studio, so its
  gain is a separate window and a Dock icon while Studio runs. Whether it
  survives a restart is unknown.

Order:

1. Studio usability work, as already planned.
2. A fixed preferred port (the pull request below). Useful by itself: it is the
   precondition for any installed window, and it makes the address predictable
   for a person.
3. A person adds Studio to the Dock in Safari and installs it in Chrome and
   Edge by hand, restarts Studio, and records whether the window comes back. No
   code.
4. Only if step 3 passes: a manifest, 192 and 512 pixel icons and
   `manifest-src 'self'` in the Studio repository, then a pin in this one.
5. A wrapper app: a new design, after the owner has their own Apple account.

## The first pull request

In this repository, after the v0.6.0 tag. `runPanelServer` asks `dockListen`
for a preferred port derived from the user, as `routerDefaultPort`
(`router_service.go`) already does for the router, and falls back to
`dockListen(0)` when it is taken. Everything else follows the port actually
bound, as now. Nothing in the guard, the opening or the session changes.

Tests, each shown failing without the change:

- a free preferred port is the one bound and the one in the panel record;
- a taken preferred port falls back to a free one, and the record, the guard's
  hosts and the opening address all name the fallback;
- two users' preferred ports differ;
- the existing refusals (`go test ./cmd/looptender -run 'Dock|Panel'`) pass
  unchanged.

Its review must weigh one cost: a predictable port can be taken first by
another program on the same computer, so an installed window could show that
program's page instead of Studio. The fallback keeps Studio itself working.
[The panel's access notes](../dock.md#access-through-keepgoing-panel) would gain
a paragraph on it.

## Sources

Read on 2026-12-25 through a page-reading tool that returns extracted text, not
in a browser. "Quoted" means the words below came back as the page's own text.

| Claim | Source | How read |
| --- | --- | --- |
| Loopback is a secure context | [MDN, Secure contexts](https://developer.mozilla.org/en-US/docs/Web/Security/Secure_Contexts): "delivered from a loopback (local) address"; hosts `127.0.0.0/8`, `localhost` | Quoted |
| Install from loopback | [MDN, Making PWAs installable](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Guides/Making_PWAs_installable): "using `localhost` or `127.0.0.1` — with or without a port number" | Quoted |
| Chrome's manifest criteria | [web.dev, install criteria](https://web.dev/articles/install-criteria): "must include a 192px and a 512px icon"; "Be served over HTTPS." No loopback sentence; page date not returned | Quoted |
| No service worker to install | Same MDN guide: "not a requirement for a PWA to be installable"; [Chrome](https://developer.chrome.com/blog/update-install-criteria): removed "since version 108 on mobile and 112 on Desktop" (date not returned); [Edge](https://learn.microsoft.com/en-us/microsoft-edge/progressive-web-apps/how-to/): "doesn't need to have a service worker" | Quoted |
| Identity follows the start address | [MDN, manifest `id`](https://developer.mozilla.org/en-US/docs/Web/Progressive_web_apps/Manifest/Reference/id): "resolved using the origin of `start_url`" | Quoted; the port conclusion is an inference |
| Safari adds any page, macOS 14 | [Apple, Safari web apps](https://support.apple.com/en-us/104996): "Requires macOS Sonoma 14 or later"; "shares no browsing history, cookies, website data, or settings with Safari". [WebKit](https://webkit.org/blog/14445/web-apps-on-macos-sonoma/): "any website", "even if the site does not have a manifest file" | Quoted. Which manifest members Safari reads: summary only |
| Links open in the web app | [WebKit, Safari 18.0](https://webkit.org/blog/15865/webkit-features-in-safari-18-0/): "if it matches the `scope` of a web app, that link will open in the web app" | Quoted. Loopback not mentioned |
| Notifications and push | [MDN, Notification](https://developer.mozilla.org/en-US/docs/Web/API/Notification/Notification): the constructor "throws a TypeError when called in nearly all mobile browsers"; [MDN, Push API](https://developer.mozilla.org/en-US/docs/Web/API/Push_API): "it has to have an active service worker" | Quoted. Push from a loopback page: not confirmed by any page read |
| macOS, Open Anyway | [Apple, Safely open apps](https://support.apple.com/en-us/102445): "click the Open Anyway button"; [Apple news, 2024-08-06](https://developer.apple.com/news/?id=saqachfa): "no longer be able to Control-click to override Gatekeeper" | Quoted |
| Apple programme | [Apple, enrol](https://developer.apple.com/programs/enroll/): "99 USD per membership year"; "you can enroll as an individual" | Quoted. That notarizing needs it: from [Tauri](https://v2.tauri.app/distribute/sign/macos/), "you will not be able to notarize"; Apple's own page did not load |
| Windows, unsigned | [Tauri, Windows signing](https://v2.tauri.app/distribute/sign/windows/): "not required to execute your application"; Smart App Control "blocks unknown unsigned apps"; [Microsoft, SmartScreen](https://learn.microsoft.com/en-us/windows/security/operating-system-security/virus-and-threat-protection/microsoft-defender-smartscreen/): "shows a warning, advising caution" | Quoted. The warning's wording and steps: not confirmed |
| Windows signing service | [Microsoft, quickstart](https://learn.microsoft.com/en-us/azure/artifact-signing/quickstart), updated 2026-11-20: "Individual developers must be located in the United States or Canada." | Quoted. Price: the pricing page returned no figure, so none is given |
| Tauri updater and platforms | [Tauri, updater](https://v2.tauri.app/plugin/updater/): "This cannot be disabled."; [iOS signing](https://v2.tauri.app/distribute/sign/ios/): "requires enrolling to the Apple Developer program" | Quoted |

Not checked: Firefox; installing in Chrome without a manifest; Linux desktop
behaviour; any of this on a real screen. Studio was not started for this page.
