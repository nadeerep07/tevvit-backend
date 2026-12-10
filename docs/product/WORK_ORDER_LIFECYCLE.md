# Work Order Lifecycle & State Machines

Tevvit enforces **five independent server-side state machines**. Generic `PATCH /work-orders/{id}` endpoints must **never** allow arbitrary status overwrites; all transitions execute through dedicated command endpoints (e.g., `POST /api/v1/work-orders/{id}/transitions`).

## 1. Work Order State Machine

### Supported Statuses
1. `RECEIVED` — Work order registered at reception.
2. `UNDER_INSPECTION` — Technician is diagnosing the item.
3. `SERVICE_NOT_POSSIBLE` — Inspection determined service/repair cannot be performed.
4. `AWAITING_CUSTOMER_APPROVAL` — Quotation issued; awaiting customer decision.
5. `APPROVED_WAITING_FOR_SERVICE` — Customer approved quotation (or pre-approved at intake); queued for technician work.
6. `SERVICE_IN_PROGRESS` — Active service/repair underway.
7. `READY_FOR_COLLECTION` — Service completed; item ready for customer pickup.
8. `CUSTOMER_REJECTED` — Customer rejected the active quotation.
9. `RETURN_PENDING` — Unrepaired/rejected item queued for customer return.
10. `DELIVERED` — Item physically handed over to customer (repaired or returned).
11. `CLOSED` — Finalized operational state after handover and administrative settlement.
12. `CANCELLED` — Order cancelled prior to service completion (requires reason).

### State Transition Diagram

```mermaid
stateDiagram-v2
    [*] --> RECEIVED
    RECEIVED --> UNDER_INSPECTION : start_inspection
    RECEIVED --> APPROVED_WAITING_FOR_SERVICE : pre_approved_at_intake
    RECEIVED --> CANCELLED : cancel

    UNDER_INSPECTION --> SERVICE_NOT_POSSIBLE : mark_not_possible
    UNDER_INSPECTION --> AWAITING_CUSTOMER_APPROVAL : issue_quotation
    UNDER_INSPECTION --> CANCELLED : cancel

    SERVICE_NOT_POSSIBLE --> RETURN_PENDING : prepare_return

    AWAITING_CUSTOMER_APPROVAL --> APPROVED_WAITING_FOR_SERVICE : approve_quotation
    AWAITING_CUSTOMER_APPROVAL --> CUSTOMER_REJECTED : reject_quotation
    AWAITING_CUSTOMER_APPROVAL --> AWAITING_CUSTOMER_APPROVAL : revise_quotation
    AWAITING_CUSTOMER_APPROVAL --> CANCELLED : cancel

    CUSTOMER_REJECTED --> RETURN_PENDING : prepare_return
    CUSTOMER_REJECTED --> AWAITING_CUSTOMER_APPROVAL : issue_revised_quotation

    APPROVED_WAITING_FOR_SERVICE --> SERVICE_IN_PROGRESS : start_service
    APPROVED_WAITING_FOR_SERVICE --> AWAITING_CUSTOMER_APPROVAL : issue_revised_quotation
    APPROVED_WAITING_FOR_SERVICE --> CANCELLED : cancel

    SERVICE_IN_PROGRESS --> AWAITING_CUSTOMER_APPROVAL : issue_revised_quotation
    SERVICE_IN_PROGRESS --> SERVICE_NOT_POSSIBLE : mark_not_possible
    SERVICE_IN_PROGRESS --> READY_FOR_COLLECTION : complete_service

    READY_FOR_COLLECTION --> DELIVERED : confirm_handover
    RETURN_PENDING --> DELIVERED : confirm_return_handover

    DELIVERED --> CLOSED : close_order
```

### Transition Rules, Actors & Side Effects

| From | Action | To | Permitted Roles | Required Fields | Side Effects |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `RECEIVED` | `start_inspection` | `UNDER_INSPECTION` | Technician, Manager, Owner | `assigned_technician_id` (optional if already set) | Audit log + status history |
| `RECEIVED` | `pre_approved_at_intake` | `APPROVED_WAITING_FOR_SERVICE` | Receptionist, Manager, Owner | Agreed amount, approval source (`IN_PERSON`/`PRE_APPROVED`) | Create v1 approved quotation + status history |
| `UNDER_INSPECTION` | `mark_not_possible` | `SERVICE_NOT_POSSIBLE` | Technician, Manager, Owner | `findings`, `reason` | Enqueue `SERVICE_NOT_POSSIBLE` WhatsApp job if enabled |
| `UNDER_INSPECTION` | `issue_quotation` | `AWAITING_CUSTOMER_APPROVAL` | Technician, Manager, Owner | Diagnosis, line items/amount, optional ETA | Create Quotation v1 (`SENT`), enqueue `QUOTATION` WhatsApp job if enabled |
| `AWAITING_CUSTOMER_APPROVAL` | `approve_quotation` | `APPROVED_WAITING_FOR_SERVICE` | Webhook (validated) OR Receptionist, Manager, Owner | `quotation_id`, `version`, `approval_source` | Mark quotation `APPROVED`, lock agreed estimate, audit log |
| `AWAITING_CUSTOMER_APPROVAL` | `reject_quotation` | `CUSTOMER_REJECTED` | Webhook (validated) OR Receptionist, Manager, Owner | `quotation_id`, `version`, `rejection_source`, optional reason | Mark quotation `REJECTED`, audit log |
| `SERVICE_IN_PROGRESS` / `APPROVED_WAITING_FOR_SERVICE` / `AWAITING_CUSTOMER_APPROVAL` | `issue_revised_quotation` | `AWAITING_CUSTOMER_APPROVAL` | Technician, Manager, Owner | Revised diagnosis/amount, revision reason | Supersede prior active quotation, create `version + 1`, enqueue `REVISED_QUOTATION` job if enabled |
| `APPROVED_WAITING_FOR_SERVICE` | `start_service` | `SERVICE_IN_PROGRESS` | Technician, Manager, Owner | Valid approved active quotation | Record `service_started_at` |
| `SERVICE_IN_PROGRESS` | `complete_service` | `READY_FOR_COLLECTION` | Technician, Manager, Owner | Completion notes | Record `completed_at`, enqueue `READY_FOR_COLLECTION` WhatsApp job if enabled |
| `SERVICE_NOT_POSSIBLE` / `CUSTOMER_REJECTED` | `prepare_return` | `RETURN_PENDING` | Receptionist, Technician, Manager, Owner | Return notes | Status history |
| `READY_FOR_COLLECTION` / `RETURN_PENDING` | `confirm_handover` | `DELIVERED` | Receptionist, Manager, Owner | `handover_notes`, `collected_by_name`, staff actor | Create handover record, set `delivered_at` |
| `DELIVERED` | `close_order` | `CLOSED` | Receptionist, Manager, Owner | Handover exists (outstanding balance allowed only with authorized override note) | Set `closed_at`, finalize audit record |
| Eligible pre-delivery states | `cancel` | `CANCELLED` | Manager, Owner | `cancellation_reason` | Void pending quotations, audit log |

## 2. Independent Auxiliary State Machines

- **Quotation Status**: `DRAFT` -> `SENT` -> (`APPROVED` | `REJECTED` | `SUPERSEDED` | `EXPIRED` | `CANCELLED`).
- **Payment Status**: `UNPAID` -> `PARTIALLY_PAID` -> `PAID` (with `WAIVED` or `REFUNDED` via auditable adjustments).
- **WhatsApp Delivery Status**: `QUEUED` -> `SENT` -> `DELIVERED` -> `READ` (or `FAILED` with bounded retry metadata).
- **Subscription Status**: `TRIAL`, `ACTIVE`, `PAYMENT_DUE`, `GRACE_PERIOD`, `EXPIRED`, `SUSPENDED`, `CANCELLED` (see [`SUBSCRIPTIONS.md`](SUBSCRIPTIONS.md)).
