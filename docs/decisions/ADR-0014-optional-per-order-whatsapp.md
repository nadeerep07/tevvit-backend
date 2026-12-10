# ADR-0014: Optional Per-Order WhatsApp Automation (No Chat Inbox)

- **Decision ID**: ADR-0014
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Shops want automated customer updates and structured repair approvals via WhatsApp, but not all shops or customers use WhatsApp, and price negotiation occurs by phone or in person.

## Options Considered
1. **Optional automated Meta Cloud API template notifications + structured quick-reply buttons (no chat inbox)**
2. Full bidirectional WhatsApp CRM chat inbox & conversational bot

## Selected Decision
Implement **optional automated template notifications and strictly validated quick-reply Approve/Reject buttons** governed by a 4-level configuration hierarchy (Platform -> Org -> Work Order -> Consent).

## Justification
- Solves the core operational bottleneck (forgotten calls & untracked approvals) without Meta conversational inbox complexity, privacy liability of storing arbitrary customer chats, or accidental free-text approvals.

## Consequences
- Every operational workflow must function completely with WhatsApp disabled.

## Risks
- Customers replying with free text instead of tapping buttons; mitigated by clear template copy instructing customers to tap a button or call the shop.

## Follow-Up Requirements
- Implement webhook signature verification, deduplication, and 11-point validation checklist in `backend/`.
