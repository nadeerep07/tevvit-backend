# Role-Based Product Tour & Guided Feature Walkthrough Requirements

## 1. Purpose
Provide an interactive, post-login **Coach Marks & Spotlight Walkthrough** system inside the live workspace for Shop Web/PWA, Shop Owner Admin, Flutter Mobile (Phase 1 priority), and Tevvit Super Admin (post-Phase 1). This is **not** a pre-login onboarding carousel.

## 2. First-Login & Replay Rules
- **Startup Order**: Native Splash → Animated Tevvit Splash (`1650ms`) → Version Check → Auth/Session Restore → Org & Permission Load → Dashboard Rendered (never during skeleton loaders) → Product Tour Eligibility Check → show an in-app intro choice card when eligible. Never launch the walkthrough automatically.
- **First-Login Choice**: The intro card offers **Start tour**, **Mark as done**, and **Maybe later**. Starting opens the walkthrough. Marking done persists `COMPLETED`, so the intro offer does not return. Maybe later dismisses the card for the current browser session (page reloads included) without changing progress; users can decide from Help later.
- **Zero Friction**: Active walkthroughs can be skipped immediately (`Skip tour` or `Escape` / back button); skipping never restricts functionality and completed/skipped tours never auto-offer unless a new feature tour version becomes eligible. Help always lets users start/replay a tour or mark it done.
- **Help & Support Centre**: Permanent entry offering **Start/Replay Product Tour**, an explicit **Mark as done** action, individual feature guides (Work Order, Customers, Payments/Collection, WhatsApp where enabled), and Contact Support.

## 3. Permission- & Entitlement-Driven Filtering
Tours filter steps dynamically using actual user permissions and organization entitlements (never hardcoded role names alone, and never exposing restricted or disabled features):
- **Receptionist**: Dashboard, Create Work Order, Customer search/registration, Work order list & status tracking, Communication preferences, Payments, Collection/handover.
- **Technician**: Assigned work orders, Details, Inspection/diagnosis, Feasibility, Quotation prep, Approval status, Service progress, Complete service.
- **Manager**: Operational dashboard, Monitoring, Technician assignment, Pending approvals, Overdue orders, Customers, Payment overview, Operational reports.
- **Shop Owner**: Business overview, Revenue analytics, Staff, Roles/permissions, Categories, Branding, WhatsApp automation (if entitled), Notification defaults, Reports, Subscription view.
- **Super Admin (Post-Phase 1)**: Platform dashboard, Organizations, Onboarding wizard, Custom subscriptions, Entitlements, Usage limits, WhatsApp integrations, App version management.

## 4. Phase 1 Safety Invariant
Phase 1 walkthroughs are **explanatory only** — they must never auto-create real work orders, send WhatsApp messages, record payments, approve quotations, modify subscriptions, or delete records.
