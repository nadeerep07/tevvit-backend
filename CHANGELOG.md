# Changelog

All notable changes to the Tevvit Platform will be documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Initial monorepo structure (`tevvit-platform`) across Go backend, Shop Web/Owner Admin (Next.js), Tevvit Super Admin (Next.js), Flutter mobile app, shared packages, OpenAPI v1 contract, and local Docker infrastructure.
- Persistent project knowledge base: `AGENTS.md`, `PROJECT_CONTEXT.md`, `PROJECT_STATUS.md`, Product docs, Architecture docs, 16 initial ADRs, Engineering/Security/Operations standards, 10-day roadmap, and multi-agent work breakdown.
- Antigravity multi-agent setup: 15 specialized agent definitions (`.agents/agents/`), 10 persistent rules (`.agents/rules/`), and 14 reusable skills (`.agents/skills/`).
- Initial Go backend scaffolding (`cmd/api`, `cmd/worker`, `cmd/migrate`), health/readiness endpoints, tenant-scoped DB helper scaffold, mock WhatsApp/Email/Storage interfaces, and initial SQL migrations.
- Initial Next.js scaffolding for `apps/shop-web` (with PWA manifest) and `apps/super-admin`, plus shared `@tevvit/design-tokens`, `@tevvit/ui`, and `@tevvit/api-client` packages.
- Initial Flutter mobile app scaffolding (`apps/mobile`) using `flutter_bloc`, `responsive_sizer`, and `dirham_symbol`.
- GitHub Actions CI workflows for Backend, Web, Flutter, OpenAPI, and secret scanning.
