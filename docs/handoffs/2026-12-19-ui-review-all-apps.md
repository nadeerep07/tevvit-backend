# Handoff: UI review of Workspace, Business and HQ (2026-12-19)

Status: `Tested`.

Every page was opened at 360, 390, 820 and 1280 px with test data, measured (font, text size, overflow, cut-off text, tap size) and looked at.

## Fixed
- Buttons and fields fell back to Arial in many places; all controls now inherit the app font (`tevvit-ui.css`).
- No text under 12 px; small body text is 13 px.
- `DataTable` shows one card per row below 1024 px instead of scrolling sideways. Sorting by column is available from 1024 px up.
- Buttons, filters, tabs and fields are at least 44 px high on touch widths (the currency clear button is 36 px).
- Workspace phone home: greeting first, then notices with margins. "+ New Order" appears once per screen. Empty status filters are hidden; a "Late" filter is new.
- Workspace dashboards show late orders instead of money totals, which were inaccurate and visible to every role.
- Install card, account header, Subscription page, HQ shop cards and status labels tidied. Business navigation says "Orders" and "Sales".

## Evidence
Web typecheck, unit tests and production builds; 98 Chromium click-through checks at 1280 and 390 px. Not run: Playwright e2e suite, Safari, real phones.
