# Tevvit Official Brand Motion Design System (`MOTION_DESIGN_SYSTEM.md`)

> **Verification Status**: Reconstructed 4-layer vector geometry verified against official raster [tevvit_brand_symbol.png](../../../assets/brand/tevvit_brand_symbol.png). Duplicate layer groups present in raw Stitch SVG exports (`tevvit-symbol-indigo.svg` / `tevvit-symbol-white.svg`, lines 178–270) were removed in production React and Flutter implementations.

## 1. Four-Layer Symbol Geometry (`viewBox="0 0 240 192"`)

Do **not** redesign or alter the four-layer ribbon geometry:
1. **`tevvit-wing-left`** (`data-tevvit-layer="wing-left"`): Detached upper-left 60° isometric parallelogram wing.
2. **`tevvit-ribbon-top-right`** (`data-tevvit-layer="ribbon-top-right"`): Curved upper-right sweeping ribbon with under-fold crease shading.
3. **`tevvit-ribbon-twist-core`** (`data-tevvit-layer="ribbon-twist-core"`): Central S-curve twisting ribbon core with recessed inner crease.
4. **`tevvit-ribbon-v-base`** (`data-tevvit-layer="ribbon-v-base"`): Continuous lower V-shaped ribbon with bottom apex fold crease and 60° right ascending arm.

## 2. Motion Choreography Tokens

| Mode | Duration | Easing | Usage |
| :--- | :---: | :--- | :--- |
| **Static (`static`)** | `0ms` | — | Headers, sidebars, auth cards, attribution |
| **Splash Reveal (`splash`)** | `1650ms` | `cubic-bezier(0.22, 1, 0.36, 1)` | Pre-auth app startup (executes concurrently with auth restore & version check; **never** add artificial API delays) |
| **Looping Loader (`loader`)** | `2200ms` | `cubic-bezier(0.45, 0.05, 0.55, 0.95)` | Non-rotating breathing ribbon pulse for startup, auth, org switching, and blocking actions |

## 3. Global Loading Standards

- **Use `TevvitLoader` / `LoadingOverlay` / `LoadingButton`**: App startup, authentication, organization switching, and blocking mutations.
- **Use Skeleton Placeholders**: Dashboards, work order lists, customer tables, and detail cards.
- **Use Determinate Progress Bars**: Photo and attachment uploads to S3.
- **Prohibited**: Unnecessary full-screen overlays, artificial delays to showcase animations, duplicate animation code across apps, or per-frame BLoC emissions in Flutter.

## 4. Implementation & Accessibility Requirements

- **Web (`tevvit-web/packages/ui`)**: Single shared `TevvitLogo`, `TevvitSplash`, `TevvitLoader`, `LoadingOverlay`, `LoadingButton`, and `tevvit-motion.css` consumed by `shop-web`, `owner-admin`, and `super-admin`. Unique per-instance SVG `<linearGradient>` & `<filter>` IDs via React `useId()`, scoped `data-tevvit-layer` selectors (zero DOM ID collisions), `@media (prefers-reduced-motion: reduce)`, and `role="status"` / `aria-busy="true"`.
- **Flutter (`tevvit-mobile/lib/core/animation` & `lib/core/widgets/brand`)**: `AnimationController` driven `TevvitSymbolAnimation` with full `onIndigo`, `onLight`, and `onDark` gradient palettes, `MediaQuery.disableAnimationsOf(context)` reduced-motion support, proper controller disposal, and `SplashCubit` running auth/version startup concurrently.
