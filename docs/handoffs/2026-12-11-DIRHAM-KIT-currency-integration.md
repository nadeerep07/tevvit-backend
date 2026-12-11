# Handoff: DIRHAM-KIT — Currency Toolkit Integration (`dirham-kit@0.1.0` & Flutter `dirham_symbol` Parity)

- **Date**: 2026-12-11
- **Agent Roles**: `design-system-engineer`, `flutter-engineer`, `architect`
- **Branches**:
  - `tevvit-web`: `feature/wave-2-design-system`
  - `tevvit-mobile`: `feature/wave-2-auth-theme`
  - `tevvit-backend`: `feature/wave-2-foundation` (docs only)

## 1. Summary
Installed and inspected the actual published npm package `dirham-kit@0.1.0` (MIT) in `tevvit-web/packages/ui`, implemented centralized SSR/RSC-safe `TevvitMoney` and `TevvitMoneyInput` components backed by `dirham-kit` for `AED` and `Intl.NumberFormat` for all other ISO 4217 currencies, upgraded `MoneyDisplay` & `WorkOrderCard`, aligned Flutter `TevvitMoneyText` (`dirham_symbol: ^0.5.3`) for full cross-platform parity, verified all three Next.js 15.5.29 production builds and 45/45 Flutter tests, and persisted currency engineering rules.

## 2. Installed Package & Repositories Updated
- **Installed Package**: `dirham-kit@0.1.0` (exact pin in `tevvit-web/packages/ui/package.json`, MIT license, zero runtime dependencies, React >= 18/19 & Next.js App Router compatible). No competing Dirham symbol packages existed in `tevvit-web`.
- **Repositories Updated**:
  - `tevvit-web`: `packages/ui` (shared by `apps/shop-web`, `apps/owner-admin`, `apps/super-admin`) + `tevvit-web/AGENTS.md` + `pnpm-lock.yaml`.
  - `tevvit-mobile`: `lib/core/widgets/tevvit_money_text.dart` + `test/tevvit_money_text_test.dart`.
  - `tevvit-backend`: canonical docs (`docs/workspace/WORKSPACE_AGENTS.md`, `docs/engineering/DESIGN_SYSTEM.md`, `PROJECT_STATUS.md`, handoff).
- **Not Present in Workspace (Blocker for Website)**: `tevvit-website` is not located inside `/Users/nadeerep/my_projects/tevvit` (workspace contains `tevvit-backend`, `tevvit-web`, `tevvit-mobile`). Once `tevvit-website` is opened in a workspace, install `dirham-kit@0.1.0` (`pnpm add --save-exact dirham-kit@0.1.0`) and reuse `DirhamPrice` / `AnimatedDirhamPrice` / `DirhamInput` in its interactive demo.

## 3. Components Integrated
- `TevvitMoney` (`tevvit-web/packages/ui/src/components/tevvit-money.tsx`): SSR/RSC-safe using `DirhamPrice` from `dirham-kit/react/server` for `AED` (official SVG symbol, no duplicate `"AED"` prefix, accessible `aria-label`) and `Intl.NumberFormat` for dynamic non-AED currencies (`INR`, `USD`, `KWD` 3 decimals, `JPY` 0 decimals, etc.), supporting `amountMinor` (preferred) or `amount`, compact notation, RTL/Arabic, independent symbol/amount styling.
- `MoneyDisplay` (`money-display.tsx`): Backward-compatible wrapper delegating to `TevvitMoney` (automatically upgrading `WorkOrderCard`); `formatMinorUnits` / `formatPlainTextMoney` retained strictly for plain-text WhatsApp/logs/CSV.
- `TevvitMoneyInput` (`tevvit-money-input.tsx`, `'use client'`): Uses `DirhamInput` (`dirham-kit/react`) with `filsToDirham` and `onFilsChange` for `AED`, and a precision-aware generic numeric input converting via `majorToMinor` for non-AED currencies.
- `TevvitMoneyText` (`tevvit-mobile/lib/core/widgets/tevvit_money_text.dart`): Aligned `dirham_symbol: ^0.5.3` with ISO 4217 minor-unit exponents, `-` before symbol for negative AED, compact notation, `FontFeature.tabularFigures()`, `Semantics` labels, and `formatPlainText`.

## 4. `dirham-kit@0.1.0` Real-Consumer Compatibility & Feedback Report
No blocking defects prevented integration; four minor DX/SSR improvements were identified for future `dirham-kit` releases (do not modify `node_modules` directly):
1. **`DirhamInput` uses `React.useLayoutEffect` directly (`dirham-kit@0.1.0`, `dirham-kit/react`)**:
   - *Actual*: Emits React's `useLayoutEffect does nothing on the server` warning if `DirhamInput` is rendered during SSR.
   - *Suggested Fix*: Use an isomorphic `useIsomorphicLayoutEffect = typeof window !== 'undefined' ? useLayoutEffect : useEffect` helper inside `DirhamInput`.
2. **Server component export name (`dirham-kit@0.1.0`, `dirham-kit/react/server`)**:
   - *Actual*: `dist/react/server.d.ts` declares `ServerDirhamPrice`, while the export aliases it as `DirhamPrice`.
   - *Suggested Fix*: Export both `DirhamPrice` and `ServerDirhamPrice` (or align declaration & export name) for clarity.
3. **`DirhamSymbolPosition` type re-export (`dirham-kit@0.1.0`, `dirham-kit/react`)**:
   - *Actual*: `DirhamSymbolPosition` is exported from root `dirham-kit` but not re-exported from `dirham-kit/react` or `dirham-kit/react/server`.
   - *Suggested Fix*: Re-export `type DirhamSymbolPosition` from both React entry points.
4. **No `data-*` attribute passthrough on `DirhamPrice` (`dirham-kit@0.1.0`, `dirham-kit/react/server`)**:
   - *Actual*: `DirhamPrice` does not spread extra HTML/`data-*` attributes onto its root element.
   - *Suggested Fix*: Allow `data-*` / standard `HTMLAttributes` passthrough on `DirhamPrice`.
5. **Controlled `DirhamInput` trailing zero formatting (`dirham-kit@0.1.0`, `dirham-kit/react`)**:
   - *Actual*: Passing numeric `value={1250.5}` displays `"1,250.5"` rather than `"1,250.50"` on initial render (while `onFilsChange` emits exact integer `125050`).
   - *Suggested Fix*: Optional `formatOnBlur` / `padDecimals` prop for accounting/invoice forms.

## 5. Verification & Actual Test Results
- `cd tevvit-web && ./apps/shop-web/node_modules/.bin/tsc -p packages/ui/tsconfig.json --noEmit && ...` (all 3 apps): **PASS (0 errors)**
- `cd tevvit-web/packages/ui && ./node_modules/.bin/vitest run`: **PASS (9/9 test files, 33/33 tests)**
- `cd tevvit-web/apps/shop-web && ./node_modules/.bin/next build`: **PASS** (`First Load JS 124 kB`)
- `cd tevvit-web/apps/owner-admin && ./node_modules/.bin/next build`: **PASS** (`First Load JS 124 kB`)
- `cd tevvit-web/apps/super-admin && ./node_modules/.bin/next build`: **PASS** (`First Load JS 124 kB`)
- `cd tevvit-mobile && flutter analyze && flutter test`: **PASS (0 issues, 45/45 tests)**
