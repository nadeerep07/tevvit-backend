# Handoff: iPhone home screen app (2026-12-19)

Status: `Deployed` in build 202612192318. Reported by the founder from an iPhone with iOS 27.2.

- **Signed out after 2-3 minutes.** Production records show the sequence: sign-in in Chrome, then the home screen app started with a copy of Chrome's cookies and rotated the refresh token, then Chrome used its old copy. Reuse detection revoked both. Now the app sends `separate_session` on its first start (detected by `navigator.standalone`) and gets its own token family with the same time limits; the browser's token stays valid. An outdated copy is refused without touching the browser. Audited as `HOME_SCREEN_APP_SIGNED_IN`. Workspace and Business only.
- **Lost refresh answers.** In Workspace and Business web, an old refresh token is accepted again if nothing issued after it was ever used (`sessions.first_used_at`, platform migration `00013`); the unused sessions are revoked. Once a successor has been used, a replay still revokes the sign-in. HQ and mobile stay strict.
- **Blur in the status bar.** iOS 26 and later blurs page content into the status bar unless a real fixed element with a solid colour touches the top edge. `.tevvit-status-strip` is that element, shown only with `data-ios-app` (set from `navigator.standalone`; `display-mode: standalone` was false on iOS 27). It is re-created when the tenant colour changes, because iOS reads the colour once.
- **App icon.** The old icons and `icon.svg` files were redrawn shapes. All are now crops of `assets/brand/tevvit_brand_symbol.png`, under new file names so old caches are not used. An icon already on a phone only changes after removing and adding it again.
- The install guide matches iOS 27.

Evidence: unit and PostgreSQL tests of the exact production sequence for both apps; XCUITest on an iOS 27.0 simulator (install, open, scroll, forms); 16 Chromium checks. The simulator does not copy browser cookies, so that step is covered by the server tests and production records only. Not run: a real iPhone, Business on the simulator.
