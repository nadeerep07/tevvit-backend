package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// SetPromisedDate changes or clears (empty) the day the item was promised to be ready.
func (s *Service) SetPromisedDate(ctx context.Context, organizationID, workOrderID, promisedOn string, expectedVersion int) (domain.WorkOrder, error) {
	orgID := strings.TrimSpace(organizationID)
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.WorkOrder{}, err
	}
	if expectedVersion < 1 {
		return domain.WorkOrder{}, fmt.Errorf("%w: expected_version must be >= 1", domain.ErrInvalidWorkOrder)
	}
	now := s.now().UTC()
	day, err := domain.NormalizePromisedDate(promisedOn, now)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	wo, err := s.GetWorkOrder(ctx, orgID, workOrderID)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	if wo.Version != expectedVersion {
		return domain.WorkOrder{}, domain.ErrVersionConflict
	}
	if !wo.Status.WorkStillOpen() {
		return domain.WorkOrder{}, domain.ErrPromisedDateLocked
	}
	wo.PromisedOn = day
	wo.UpdatedAt = now
	wo.Version = expectedVersion + 1
	if err := s.workOrders.UpdateWithVersion(ctx, orgID, wo, expectedVersion); err != nil {
		return domain.WorkOrder{}, err
	}
	return wo, nil
}
