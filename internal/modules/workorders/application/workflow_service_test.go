package application

import (
	"context"
	"errors"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

func TestWorkflowInspectionQuotationAndHandover(t *testing.T) {
	ctx := context.Background()
	svc := NewService(NewInMemoryServiceCategoryRepository(), NewInMemoryWorkOrderRepository())

	cat, err := svc.CreateServiceCategory(ctx, "org-1", CreateServiceCategoryInput{
		Name: "Home Appliances",
		Code: "APPLIANCE",
	})
	if err != nil {
		t.Fatalf("CreateServiceCategory error: %v", err)
	}

	wo, err := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
		CustomerID:    "cust-1",
		CategoryID:    cat.ID,
		ItemName:      "Dyson Vacuum V15",
		ReportedIssue: "No suction power",
		ActorUserID:   "staff-1",
	})
	if err != nil {
		t.Fatalf("CreateWorkOrder error: %v", err)
	}

	// 1. Inspection advances RECEIVED -> UNDER_INSPECTION and assigns technician
	ins, err := svc.CreateInspection(ctx, "org-1", wo.ID, CreateInspectionInput{
		PhysicalCondition:    "Minor scratches",
		Findings:             "Motor assembly burnt out",
		DiagnosticNotes:      "Requires replacement motor",
		RepairFeasible:       true,
		AssignedTechnicianID: "tech-9",
		ActorUserID:          "tech-9",
	})
	if err != nil {
		t.Fatalf("CreateInspection error: %v", err)
	}
	if !ins.RepairFeasible {
		t.Fatal("expected RepairFeasible=true")
	}

	afterIns, _ := svc.GetWorkOrder(ctx, "org-1", wo.ID)
	if afterIns.Status != domain.StatusUnderInspection || afterIns.AssignedTechnicianID != "tech-9" {
		t.Fatalf("after inspection status=%q tech=%q, want UNDER_INSPECTION tech-9", afterIns.Status, afterIns.AssignedTechnicianID)
	}

	// 2. Quotation v1 -> Quotation v2 auto-supersedes v1
	q1, err := svc.CreateQuotation(ctx, "org-1", wo.ID, CreateQuotationInput{
		ServiceChargeMinor: 15000,
		PartsChargeMinor:   20000,
		CurrencyCode:       "AED",
		Diagnosis:          "Initial estimate",
		ActorUserID:        "staff-1",
		IdempotencyKey:     "q-v1",
	})
	if err != nil || q1.Version != 1 || q1.TotalMinor != 35000 {
		t.Fatalf("CreateQuotation v1 got=%+v err=%v", q1, err)
	}

	q2, err := svc.CreateQuotation(ctx, "org-1", wo.ID, CreateQuotationInput{
		ServiceChargeMinor: 15000,
		PartsChargeMinor:   27000,
		CurrencyCode:       "AED",
		Diagnosis:          "Revised with genuine OEM motor",
		ActorUserID:        "staff-1",
		IdempotencyKey:     "q-v2",
	})
	if err != nil || q2.Version != 2 || q2.TotalMinor != 42000 {
		t.Fatalf("CreateQuotation v2 got=%+v err=%v", q2, err)
	}

	// Approving superseded v1 MUST fail with ErrQuotationNotDecidable
	if _, err := svc.RecordQuotationResponse(ctx, "org-1", q1.ID, RecordQuotationResponseInput{
		Decision:       "APPROVE",
		Source:         domain.DecisionSourceManualStaff,
		ActorUserID:    "staff-1",
		IdempotencyKey: "resp-v1-stale",
	}); !errors.Is(err, domain.ErrQuotationNotDecidable) {
		t.Fatalf("expected ErrQuotationNotDecidable for superseded v1, got %v", err)
	}

	// Approving v2 succeeds and sets AgreedAmountMinor = 42000
	if _, err := svc.RecordQuotationResponse(ctx, "org-1", q2.ID, RecordQuotationResponseInput{
		Decision:       "APPROVE",
		Source:         domain.DecisionSourceManualStaff,
		ActorUserID:    "staff-1",
		IdempotencyKey: "resp-v2",
	}); err != nil {
		t.Fatalf("RecordQuotationResponse v2 error: %v", err)
	}

	afterApprove, _ := svc.GetWorkOrder(ctx, "org-1", wo.ID)
	if afterApprove.Status != domain.StatusApprovedWaitingForService || afterApprove.AgreedAmountMinor != 42000 {
		t.Fatalf("after approve status=%q agreed=%d", afterApprove.Status, afterApprove.AgreedAmountMinor)
	}

	// 3. Handover rejected while not READY_FOR_COLLECTION
	if _, err := svc.RecordHandover(ctx, "org-1", wo.ID, RecordHandoverInput{
		HandoverType:  domain.HandoverTypeDelivered,
		RecipientName: "Fatima Al Mansoori",
		ActorUserID:   "staff-1",
	}); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition for premature handover, got %v", err)
	}

	// 4. Infeasible inspection on a second work order transitions to SERVICE_NOT_POSSIBLE
	wo2, _ := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
		CustomerID:    "cust-1",
		CategoryID:    cat.ID,
		ItemName:      "Water-damaged Laptop",
		ReportedIssue: "Does not power on",
		ActorUserID:   "staff-1",
	})
	if _, err := svc.CreateInspection(ctx, "org-1", wo2.ID, CreateInspectionInput{
		Findings:       "Motherboard corroded beyond repair",
		RepairFeasible: false,
		Reason:         "Parts unavailable",
		ActorUserID:    "tech-9",
	}); err != nil {
		t.Fatalf("infeasible inspection error: %v", err)
	}
	afterInfeasible, _ := svc.GetWorkOrder(ctx, "org-1", wo2.ID)
	if afterInfeasible.Status != domain.StatusServiceNotPossible {
		t.Fatalf("infeasible status = %q, want SERVICE_NOT_POSSIBLE", afterInfeasible.Status)
	}
}
