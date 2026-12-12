# Roles and Permissions Matrix

Authorization is strictly enforced by the Go backend on every request. Platform roles and Organization roles are completely separate namespaces and token scopes.

## 1. Authorization Check Pipeline (Every Protected Request)

1. Valid authenticated identity (JWT access token verified).
2. Active, non-revoked server-side session.
3. Valid organization membership (for tenant routes) or platform admin identity (for Super Admin routes).
4. Active/permitted organization status and subscription entitlement check.
5. Granular permission check (`module:action`).
6. Object-level ownership / scope check (preventing IDOR).

## 2. Organization Roles (Tenant-Scoped)

| Capability / Permission | Owner | Manager | Receptionist | Technician |
| :--- | :---: | :---: | :---: | :---: |
| `dashboard:view_operational` | Yes | Yes | Yes | Own assigned |
| `dashboard:view_financial` | Yes | Optional | No | No |
| `customers:read` / `customers:create` / `customers:update` | Yes | Yes | Yes | Read only |
| `work_orders:create` | Yes | Yes | Yes | No |
| `work_orders:read_all` | Yes | Yes | Yes | Assigned / Shop view* |
| `work_orders:assign_technician` | Yes | Yes | Yes | Self-claim only |
| `work_orders:inspect` | Yes | Yes | No | Yes |
| `work_orders:update_service_progress` | Yes | Yes | No | Yes |
| `work_orders:cancel` | Yes | Yes | No | No |
| `quotations:create` / `quotations:revise` | Yes | Yes | No | Yes |
| `quotations:record_manual_decision` | Yes | Yes | Yes | No |
| `payments:record` / `payments:read` | Yes | Yes | Yes | No |
| `payments:adjust_or_refund` | Yes | Yes | No | No |
| `handovers:confirm` | Yes | Yes | Yes | No |
| `notifications:send_manual_whatsapp` | Yes | Yes | Yes | No |
| `categories:manage` | Yes | Yes | No | No |
| `staff:invite` / `staff:manage_roles` / `staff:deactivate` | Yes | No | No | No |
| `branding:manage` | Yes | No | No | No |
| `settings:whatsapp_manage` | Yes | No | No | No |
| `subscription:view` | Yes | No | No | No |
| `subscription:edit_commercial_terms` | **NO** | **NO** | **NO** | **NO** |
| `audit_logs:read` / `reports:export` | Yes | Operational only | No | No |

*\*Technician visibility defaults to shop-wide read of non-financial work order details or assigned-only depending on organization setting; financial dashboards remain restricted.*

## 3. Platform Roles (Tevvit Super Admin — Separate App & Token Scope)

| Role | Capabilities |
| :--- | :--- |
| `PLATFORM_SUPER_ADMIN` | Full platform administration: onboard/provision organizations, manage custom subscriptions, entitlements, usage limits, branding, WhatsApp configs, mobile version policies, suspend/restore/archive tenants, manage platform admins. |
| `PLATFORM_BILLING_ADMIN` | Manage subscription agreements, manual invoices, payment recordings, renewals, grace periods. |
| `PLATFORM_SUPPORT_OPERATOR` | View organization health, provisioning status, WhatsApp delivery metadata, and audit logs. **No unrestricted access to tenant customer/work-order PII by default.** |

**UI Display Labels (`TEVVIT_ROLE_LABELS`)**: Backend canonical keys remain `owner`, `manager`, `receptionist`, `technician`, and `platform_admin`. UI surfaces present centralized display labels: `Business Admin` (`owner`), `Account Owner` (designated org billing/ownership context), `Manager` (`manager`), `Front Desk` (`receptionist`), `Technician` (`technician`), and `Platform Administrator` (`platform_admin`).

**Staff Credential Reset & Mandatory Change Enforcement**:
- `POST /api/v1/organization/staff/{user_id}/reset-password` permits authorized `owner` / `manager` users to issue a one-time temporary password (Managers cannot reset Owners; existing staff sessions are immediately revoked and `must_change_password = true` is set).
- Users with `must_change_password = true` are blocked by backend `RequirePasswordChanged` middleware (`403 PASSWORD_CHANGE_REQUIRED`) from all protected operational routes until completing `POST /api/v1/auth/change-password`.

**Security Mandate**: Super Admin accounts require **MFA before production access**, have **no public self-registration endpoint**, and use separate token audiences from shop applications.
