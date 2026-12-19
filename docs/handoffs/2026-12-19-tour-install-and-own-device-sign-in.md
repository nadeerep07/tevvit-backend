# Handoff: Tour offer, home-screen install, own-device sign-in (2026-12-19)

Status: `Deployed` in build 202612191956. Reported by the founder from the live apps.

- **Tour**: the live server had no saved progress, because "Maybe later" was only kept for the browser session. The card is now offered only to a shop without orders, once per person, and is saved as seen the moment it appears (account and device). It stays available in Help.
- **Install**: `beforeinstallprompt` fires right after page load, before our listener existed (it was added after sign-in). `INSTALL_CAPTURE_SCRIPT` in `<head>` of Workspace and Business now catches it. Otherwise `InstallGuideDialog` shows steps for the browser in use (iPhone Safari and others, Android, "Desktop site" mode, Samsung Internet, in-app browsers, computers). Also in the Workspace More page and the Business menu.
- **Own-device sign-in**: `remember_device` on login gives Workspace web the `workspace_device` policy: ends after 7 days without use, 30 days at most (the limits already in `docs/architecture/AUTHENTICATION.md`). On by default on touch devices and installed apps, off on computers. Business, HQ and mobile ignore it. Deactivating a staff member ends it at once. Platform migration `00012` extends the policy check constraint.
- Trade-off: an unlocked lost phone stays signed in. The owner can deactivate the staff member or reset the password in Business.

Evidence: PostgreSQL session tests, unit tests, and 16 Chromium checks emulating an Android phone, an iPhone and a computer. Not run: real phones, Playwright e2e suite.
