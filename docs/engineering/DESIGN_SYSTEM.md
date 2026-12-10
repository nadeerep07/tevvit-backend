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
