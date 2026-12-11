package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var categoryCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,31}$`)

// Sentinel errors for service categories.
var (
	ErrServiceCategoryNotFound = errors.New("service category not found")
	ErrInvalidServiceCategory  = errors.New("invalid service category")
	ErrDuplicateCategoryCode   = errors.New("service category code already exists in organization")
)

// ServiceCategory defines an organization-scoped category of serviceable items and optional custom intake schema.
type ServiceCategory struct {
	ID                 string
	OrganizationID     string
	Name               string
	Code               string
	Description        string
	CustomFieldsSchema map[string]any
	IsActive           bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Validate enforces domain invariants on a ServiceCategory.
func (c ServiceCategory) Validate() error {
	if strings.TrimSpace(c.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidServiceCategory)
	}
	name := strings.TrimSpace(c.Name)
	if len(name) < 2 || len(name) > 100 {
		return fmt.Errorf("%w: name must be between 2 and 100 characters", ErrInvalidServiceCategory)
	}
	code := strings.ToUpper(strings.TrimSpace(c.Code))
	if !categoryCodePattern.MatchString(code) {
		return fmt.Errorf("%w: code must be 2-32 uppercase alphanumeric characters (underscore/hyphen allowed)", ErrInvalidServiceCategory)
	}
	if len(strings.TrimSpace(c.Description)) > 500 {
		return fmt.Errorf("%w: description must not exceed 500 characters", ErrInvalidServiceCategory)
	}
	return nil
}
