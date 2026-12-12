# Tevvit Mobile Web Design Guidelines (`apps/shop-web` & Mobile Views)

> **Purpose**: Codifies architectural and visual standards so mobile Tevvit pages behave like an intentional mobile-first application — never a compressed desktop dashboard.

## 1. Responsive Architecture: Compose Differently Per Viewport Tier

- **Single Next.js App, Shared Logic**: All viewports share API clients (`@tevvit/api-client`), `createSessionCoordinator`, validation, optimistic concurrency handling, and permission helpers.
- **Separate Layout Compositions When Layouts Diverge**:
  - **Mobile (`< 768px`, priority targets: `360px`, `390px`, `412px`, `430px`)**: Use dedicated mobile components (branded curved indigo header, 2×2 compact KPI grid, Stitch mobile work order cards, 5-destination bottom navigation with center elevated `+ New Order` FAB, full-screen contextual forms/details with sticky `arrow_back` header + sticky bottom primary action bar).
  - **Tablet (`768px`–`1023px`)**: Uses mobile bottom nav or compact rail with 2-column grids and clean `min-height: 44px` touch targets.
  - **Desktop (`>= 1024px`)**: Uses `CurvedSidebar` (`248px` expanded / `80px` collapsed), sticky `TopBar`, multi-column analytical grids, filterable tables, and slide-over drawers/2-column workspaces.

## 2. Mobile Navigation & Touch Target Standards

- **5-Destination Mobile Bottom Nav (Tevvit Workspace)**:
  1. `Home` — Branded Dashboard & Operational Queues
  2. `Orders` — Work Orders & Filters
  3. `New Order` — Elevated `48×48px` circular primary FAB launching Product Intake directly
  4. `Customers` — Customer Directory & Quick History
  5. `More` — Operational & Account Hub (Collections, Notifications, Communications, Profile & Account, Help & Guides, Install App, Sign Out)
- **Touch Targets**: All interactive mobile buttons, icon actions, chips, and list rows MUST have at least **`44×44px`** hit area (never expose raw `32px` buttons as primary mobile touch targets).
- **Safe Areas**: Include `env(safe-area-inset-top)` and `env(safe-area-inset-bottom)` in `viewport-fit=cover`, sticky headers, bottom navigation bars, and sticky modal/detail footers.

## 3. Typography & Monetary Hierarchy on Mobile

- **Fonts**: `Wix Madefor Display` (section headers & KPI counts), `Instrument Sans` (UI copy, cards, prices, buttons), `Red Hat Mono` **strictly for reference IDs (`NID-000001`), phone numbers, and serial numbers** — never for customer currency cards.
- **Currency (`TevvitMoney` / `dirham-kit@0.1.2`)**: Inherit UI font family with `tabular-nums`, balanced weights (`500`–`600`, max `600` in KPI subtitles/headers), `0.88em` Dirham symbol vertically centered, and zero redundant `"AED"` prefix next to the SVG symbol.

## 4. Visual Hygiene Rules

- **No Generic Desktop Sign Out in Mobile Dashboard Header**: Expose `Sign Out` inside the `Profile / Account` or `More` menu on mobile so the header displays org identity, date, notification bell, and user avatar cleanly.
- **No Unapproved Placeholder Data**: Never hardcode Stitch's sample metrics, customer names, or fake failure warnings; hide warning banners unless real backend events exist, and show a clean photo placeholder icon when no Cloudinary image has been attached.
- **Accessibility & Reduced Motion**: Keyboard focus rings, `aria-label` on icon buttons, `prefers-reduced-motion` respected on all transitions, and no `backdrop-blur` on standard surfaces/cards.
