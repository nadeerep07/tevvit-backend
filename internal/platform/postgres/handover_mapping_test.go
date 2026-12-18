package postgres

import (
	"testing"

	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

func TestMapHandoverTypeToDBPreservesSpecificOutcome(t *testing.T) {
	tests := []wodomain.HandoverType{
		wodomain.HandoverTypeDelivered,
		wodomain.HandoverTypeDeliveredRepaired,
		wodomain.HandoverTypeReturnedUnrepaired,
		wodomain.HandoverTypeReturnedRejected,
	}
	for _, handoverType := range tests {
		t.Run(string(handoverType), func(t *testing.T) {
			if got := mapHandoverTypeToDB(handoverType); got != string(handoverType) {
				t.Fatalf("mapHandoverTypeToDB(%q) = %q", handoverType, got)
			}
		})
	}
}
