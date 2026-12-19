package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	// DefaultTrackBaseURL is the canonical customer tracking portal base URL.
	DefaultTrackBaseURL = "https://track.tevvit.com/t/"
	// ShareChannelManualWhatsApp records manual click-to-chat WhatsApp link preparation.
	ShareChannelManualWhatsApp = "WHATSAPP_MANUAL_SHARE"
	// ShareStatusManualPrepared strictly records link preparation without claiming automated delivery.
	ShareStatusManualPrepared = "MANUAL_PREPARED"
)

// Sentinel errors for the customer tracking portal domain.
var (
	ErrTokenNotFound     = errors.New("tracking token not found")
	ErrWorkOrderNotFound = errors.New("work order not found")
	ErrInvalidDecision   = errors.New("invalid quotation decision request")
	ErrQuotationConflict = errors.New("quotation is no longer open for decision")
)

// TrackingToken represents a hashed opaque access token scoped to a single (organization, work order).
// Raw tokens are NEVER persisted; only SHA-256 hex digests are stored.
type TrackingToken struct {
	ID             string
	OrganizationID string
	WorkOrderID    string
	TokenHash      string
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	CreatedBy      string
	CreatedAt      time.Time
}

// IsActive reports whether the tracking token has not been revoked or expired at now.
func (t TrackingToken) IsActive(now time.Time) bool {
	return t.RevokedAt == nil && now.Before(t.ExpiresAt)
}

// ManualShareLog records that staff prepared a manual WhatsApp click-to-chat share link.
type ManualShareLog struct {
	ID             string
	OrganizationID string
	WorkOrderID    string
	Channel        string
	Status         string
	PreparedBy     string
	PreparedAt     time.Time
}

// TrackingLinkResult is returned to authenticated shop staff when creating or rotating a tracking link.
type TrackingLinkResult struct {
	TokenID          string
	TrackURL         string
	WhatsAppShareURL string
	ShareChannel     string
	ShareStatus      string
	ExpiresAt        time.Time
}

// PublicOrgBranding exposes only customer-safe organization branding and public contact details.
type PublicOrgBranding struct {
	BusinessName   string
	PrimaryColor   string
	SecondaryColor string
	AccentColor    string
	LogoURL        string
	ContactPhone   string
	Address        string
}

// PublicMilestone represents a customer-safe progress timeline entry (no internal notes or staff IDs).
type PublicMilestone struct {
	Status     string
	Label      string
	OccurredAt time.Time
}

// PriceLine is one part of a quoted price, in the quotation's currency.
type PriceLine struct {
	Description string
	Quantity    int
	TotalMinor  int64
}

// PublicQuotation exposes the active quotation and its version-bound approval nonce.
type PublicQuotation struct {
	ID           string
	Version      int
	Status       string
	TotalMinor   int64
	CurrencyCode string
	Diagnosis    string
	// Notes is the staff's note for the customer. Lines, discount and tax add up to TotalMinor;
	// they are empty when there is no breakdown.
	Notes         string
	Lines         []PriceLine
	DiscountMinor int64
	TaxMinor      int64
	ExpiresAt     *time.Time
	ApprovalNonce string
	CanDecide     bool
}

// PublicPaymentSummary exposes the customer-safe payment summary for a single work order.
type PublicPaymentSummary struct {
	PaymentStatus   string
	AgreedMinor     int64
	PaidMinor       int64
	BalanceDueMinor int64
	CurrencyCode    string
}

// PublicTrackingView is the strictly customer-safe projection served by GET /api/v1/public/track/{token}.
// It NEVER contains customer phone, email, address, internal staff notes, or internal user IDs.
type PublicTrackingView struct {
	Organization    PublicOrgBranding
	ReferenceID     string
	ItemName        string
	Brand           string
	Model           string
	Status          string
	CollectionReady bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Timeline        []PublicMilestone
	ActiveQuotation *PublicQuotation
	PaymentSummary  PublicPaymentSummary
}

// HashToken returns the lowercase SHA-256 hex digest of an opaque tracking token.
func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// ComputeApprovalNonce derives a deterministic, version-bound approval confirmation nonce
// using HMAC-SHA256 keyed by the token hash and bound to (quotationID, version).
func ComputeApprovalNonce(tokenHash, quotationID string, version int) string {
	mac := hmac.New(sha256.New, []byte(tokenHash))
	_, _ = fmt.Fprintf(mac, "tevvit-quote-decision:%s:v%d", quotationID, version)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyApprovalNonce performs a constant-time check of a client-submitted approval nonce.
func VerifyApprovalNonce(tokenHash, quotationID string, version int, provided string) bool {
	if strings.TrimSpace(provided) == "" || version < 1 {
		return false
	}
	expected := ComputeApprovalNonce(tokenHash, quotationID, version)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(strings.TrimSpace(provided))) == 1
}

// BuildWhatsAppShareURL constructs an official WhatsApp click-to-chat URL (https://wa.me/...).
func BuildWhatsAppShareURL(phoneE164, message string) string {
	var digits strings.Builder
	for _, r := range phoneE164 {
		if unicode.IsDigit(r) {
			digits.WriteRune(r)
		}
	}
	encodedText := url.QueryEscape(message)
	if digits.Len() == 0 {
		return "https://wa.me/?text=" + encodedText
	}
	return "https://wa.me/" + digits.String() + "?text=" + encodedText
}

// CustomerSafeStatusLabel maps an internal WorkOrderStatus string to a customer-friendly milestone label.
func CustomerSafeStatusLabel(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "RECEIVED":
		return "Item Received"
	case "UNDER_INSPECTION":
		return "Under Inspection"
	case "SERVICE_NOT_POSSIBLE":
		return "Service Not Possible"
	case "AWAITING_CUSTOMER_APPROVAL":
		return "Quotation Ready for Approval"
	case "APPROVED_WAITING_FOR_SERVICE":
		return "Approved & Queued for Service"
	case "SERVICE_IN_PROGRESS":
		return "Service In Progress"
	case "READY_FOR_COLLECTION":
		return "Ready for Collection"
	case "CUSTOMER_REJECTED":
		return "Quotation Declined"
	case "RETURN_PENDING":
		return "Ready for Unrepaired Return"
	case "DELIVERED":
		return "Handed Over"
	case "CLOSED":
		return "Completed"
	case "CANCELLED":
		return "Cancelled"
	default:
		return "In Progress"
	}
}
