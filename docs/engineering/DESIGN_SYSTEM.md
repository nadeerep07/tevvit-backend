# Tevvit Design System Specification

> **Source Assets**: Official Tevvit logo files (`assets/brand/`) and Google Stitch HTML exports (`references/stitch-designs/`) are awaiting founder upload. Tokens below reflect confirmed brand & Stitch specifications from the Master Brief.

## 1. Official Brand Palette

| Token | Name | Hex | Usage |
| :--- | :--- | :--- | :--- |
| `--tevvit-primary` | Electric Indigo | `#4F46E5` | Primary brand symbol, CTAs, active nav (Tevvit fallback) |
| `--tevvit-secondary` | Periwinkle | `#818CF8` | Secondary highlights, focus rings, dark-mode accent |
| `--tevvit-midnight` | Midnight | `#101828` | Primary wordmark, high-contrast headings, dark surfaces |
| `--tevvit-off-white` | Off White | `#F8FAFC` | Primary canvas background, reverse wordmark/symbol |

- **Primary Lockup**: Off White `#F8FAFC` background + Electric Indigo `#4F46E5` symbol + Midnight `#101828` wordmark.
- **Reverse Lockup**: Electric Indigo `#4F46E5` background + Off White `#F8FAFC` symbol & wordmark.
- **Pre-Auth & Splash**: Always use industry-independent Tevvit branding and neutral illustrations (never appliance/hospital/tool clip art).

## 2. Typography Scale (Stitch Design System)

| Role | Font Family | Usage |
| :--- | :--- | :--- |
| Display / Headings | `Wix Madefor Display` | Page titles, KPI figures, section headers |
| Body / UI Labels | `Instrument Sans` | Forms, tables, navigation, descriptions |
| Monospace / IDs | `Red Hat Mono` | Work order reference IDs (`AME-000001`), phone numbers, monetary tabular columns |

## 3. Dynamic Tenant Branding & Accessibility

- Post-auth, `--brand-primary`, `--brand-secondary`, and `--brand-accent` override primary interactive surfaces.
- Backend validates hex format (`^#[0-9A-Fa-f]{6}$`) and computes WCAG AA (`>= 4.5:1`) foreground contrast (`#FFFFFF` vs `#101828`).
- Semantic status colours (`success #16A34A`, `warning #D97706`, `danger #DC2626`, `info #2563EB`) are **never overridden** by tenant branding.

## 4. Layout Patterns & Brand Motion

- **Desktop (`>= 1024px`)**: Full-colour sidebar with curved active navigation selection, rounded content workspace, sticky top search & notifications bar, filterable tables.
- **Mobile (`390px`–`767px`)**: Native-style bottom navigation bar with safe-area padding, compact work order cards, touch targets `>= 44px`, bottom sheets for quick transitions.
- **Official Brand Motion**: See [`MOTION_DESIGN_SYSTEM.md`](MOTION_DESIGN_SYSTEM.md) for the verified 4-layer vector symbol (`viewBox 0 0 240 192`), 1650ms splash reveal, 2200ms looping loader, and global loading standards.

## 5. Currency Presentation Standards (`dirham-kit` & `dirham_symbol`)

- **Web (`@tevvit/ui`)**: All monetary displays must use `TevvitMoney` (or `MoneyDisplay`) backed by `dirham-kit@0.1.0` (`dirham-kit/react/server`) for `AED` and `Intl.NumberFormat` for all other ISO 4217 currencies. Monetary entry fields must use `TevvitMoneyInput` (`DirhamInput` with `onFilsChange` for `AED`; precision-aware numeric input for other currencies).
- **Flutter (`tevvit-mobile`)**: All monetary displays must use `TevvitMoneyText` backed by `dirham_symbol: ^0.5.3` for `AED` and `intl` for all other currencies, maintaining parity on ISO 4217 minor-unit exponents, negative sign placement (`-` before symbol), compact formatting, tabular figures, and `Semantics` labels.
- **Display Invariants**:
  - Never display `"AED"` text alongside the official UAE Dirham SVG symbol.
  - Always inherit surrounding typography and color (`currentColor`) with tabular numerals (`tabular-nums` / `FontFeature.tabularFigures()`).
  - Always expose an accessible screen-reader label (`aria-label` / `Semantics`, e.g. `AED 1,250.50`).
  - Always store and transport integer minor units (`125050` fils = `1,250.50` AED); never pass floats from backend contracts or use formatted strings in calculations.
  - For plain-text channels (WhatsApp Cloud API templates, manual click-to-chat messages, logs, CSVs), use `formatPlainTextMoney` / `TevvitMoneyText.formatPlainText` (`AED 420.00`) — never visual SVG/widget symbols.
