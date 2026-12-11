package domain

import "testing"

func TestRBACPermissionsMatrix(t *testing.T) {
	// Owner has org management permissions, never commercial subscription editing.
	if !HasPermission(RoleOwner, PermBrandingManage) {
		t.Error("OWNER should have branding:manage")
	}
	if !HasPermission(RoleOwner, PermStaffInvite) {
		t.Error("OWNER should have staff:invite")
	}
	if HasPermission(RoleOwner, PermSubscriptionEditCommercialTerms) {
		t.Error("OWNER must NOT have subscription:edit_commercial_terms")
	}
	if HasPermission(RoleOwner, PermPlatformOrganizationsManage) {
		t.Error("OWNER must NOT have platform:organizations_manage")
	}

	// Manager cannot manage staff or branding.
	if !HasPermission(RoleManager, PermWorkOrdersCancel) {
		t.Error("MANAGER should have work_orders:cancel")
	}
	if HasPermission(RoleManager, PermStaffInvite) {
		t.Error("MANAGER must NOT have staff:invite")
	}
	if HasPermission(RoleManager, PermBrandingManage) {
		t.Error("MANAGER must NOT have branding:manage")
	}

	// Receptionist can record payments & confirm handovers, cannot inspect or cancel.
	if !HasPermission(RoleReceptionist, PermPaymentsRecord) {
		t.Error("RECEPTIONIST should have payments:record")
	}
	if !HasPermission(RoleReceptionist, PermHandoversConfirm) {
		t.Error("RECEPTIONIST should have handovers:confirm")
	}
	if HasPermission(RoleReceptionist, PermWorkOrdersInspect) {
		t.Error("RECEPTIONIST must NOT have work_orders:inspect")
	}
	if HasPermission(RoleReceptionist, PermWorkOrdersCancel) {
		t.Error("RECEPTIONIST must NOT have work_orders:cancel")
	}

	// Technician can inspect & create quotations, cannot record payments or create work orders.
	if !HasPermission(RoleTechnician, PermWorkOrdersInspect) {
		t.Error("TECHNICIAN should have work_orders:inspect")
	}
	if !HasPermission(RoleTechnician, PermQuotationsCreate) {
		t.Error("TECHNICIAN should have quotations:create")
	}
	if HasPermission(RoleTechnician, PermPaymentsRecord) {
		t.Error("TECHNICIAN must NOT have payments:record")
	}
	if HasPermission(RoleTechnician, PermWorkOrdersCreate) {
		t.Error("TECHNICIAN must NOT have work_orders:create")
	}

	// Platform Admin has platform permissions and commercial subscription editing.
	if !HasPermission(RolePlatformAdmin, PermPlatformOrganizationsManage) {
		t.Error("PLATFORM_ADMIN should have platform:organizations_manage")
	}
	if !HasPermission(RolePlatformAdmin, PermSubscriptionEditCommercialTerms) {
		t.Error("PLATFORM_ADMIN should have subscription:edit_commercial_terms")
	}
}
