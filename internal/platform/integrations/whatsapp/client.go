package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxGraphAPIResponseBytes = 1 << 20 // 1 MiB

// SendResult captures the provider message ID returned by Meta WhatsApp Cloud API.
type SendResult struct {
	MessageID     string
	RecipientWAID string
	StatusCode    int
}

// APIError represents a structured error response returned by Meta Graph API.
type APIError struct {
	StatusCode int
	Code       int
	Subcode    int
	Type       string
	Message    string
	FBTraceID  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("meta whatsapp api error (http=%d code=%d subcode=%d type=%s fbtrace_id=%s): %s",
		e.StatusCode, e.Code, e.Subcode, e.Type, e.FBTraceID, e.Message)
}

// QuotationQuickReplyRequest defines a structured quotation approval message with
// Approve and Decline quick-reply buttons bound to versioned payloads.
type QuotationQuickReplyRequest struct {
	OrganizationID   string
	QuotationID      string
	QuotationVersion int
	WorkOrderRef     string
	RecipientE164    string
	CustomerName     string
	AmountFormatted  string
	Summary          string
	// TemplateName, when set, dispatches an approved Meta Utility template with
	// quick-reply buttons. When empty, dispatches an interactive button message
	// (valid inside an open 24-hour customer service window or Meta test sandbox).
	TemplateName string
	// LanguageCode defaults to "en" when TemplateName is set.
	LanguageCode string
}

// CloudAPIClient calls the official Meta WhatsApp Cloud API over HTTPS.
type CloudAPIClient struct {
	cfg        Config
	httpClient *http.Client
}

// NewCloudAPIClient validates outbound config and returns a ready-to-use CloudAPIClient.
func NewCloudAPIClient(cfg Config, httpClient *http.Client) (*CloudAPIClient, error) {
	if strings.TrimSpace(cfg.APIVersion) == "" {
		cfg.APIVersion = DefaultAPIVersion
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = DefaultHTTPTimeout
	}
	if err := cfg.ValidateOutbound(); err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.HTTPTimeout}
	}
	return &CloudAPIClient{
		cfg:        cfg,
		httpClient: httpClient,
	}, nil
}

// SendTextTestMessage sends a simple text message via the official Meta Cloud API.
// Intended strictly for initial Meta test phone number verification.
func (c *CloudAPIClient) SendTextTestMessage(ctx context.Context, recipientE164, body string) (SendResult, error) {
	toDigits, err := NormalizeE164Digits(recipientE164)
	if err != nil {
		return SendResult{}, fmt.Errorf("invalid recipient: %w", err)
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return SendResult{}, errors.New("message body must not be empty")
	}

	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                toDigits,
		"type":              "text",
		"text": map[string]any{
			"preview_url": false,
			"body":        body,
		},
	}
	return c.postMessage(ctx, payload)
}

// SendTemplateMessage sends a named template, including Meta's hello_world test template.
func (c *CloudAPIClient) SendTemplateMessage(ctx context.Context, recipientE164, name, language string) (SendResult, error) {
	toDigits, err := NormalizeE164Digits(recipientE164)
	if err != nil {
		return SendResult{}, fmt.Errorf("invalid recipient: %w", err)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return SendResult{}, errors.New("template name must not be empty")
	}
	language = strings.TrimSpace(language)
	if language == "" {
		language = "en_US"
	}
	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                toDigits,
		"type":              "template",
		"template": map[string]any{
			"name":     name,
			"language": map[string]any{"code": language},
		},
	}
	return c.postMessage(ctx, payload)
}

// SendQuotationQuickReply sends a quotation message with structured Approve and Decline buttons
// bound to:
//   - quote_approve:<org_id>:<quote_id>:v<version>
//   - quote_decline:<org_id>:<quote_id>:v<version>
func (c *CloudAPIClient) SendQuotationQuickReply(ctx context.Context, req QuotationQuickReplyRequest) (SendResult, error) {
	toDigits, err := NormalizeE164Digits(req.RecipientE164)
	if err != nil {
		return SendResult{}, fmt.Errorf("invalid recipient: %w", err)
	}
	approvePayload, err := EncodeButtonPayload(ActionQuoteApprove, req.OrganizationID, req.QuotationID, req.QuotationVersion)
	if err != nil {
		return SendResult{}, fmt.Errorf("approve payload: %w", err)
	}
	declinePayload, err := EncodeButtonPayload(ActionQuoteDecline, req.OrganizationID, req.QuotationID, req.QuotationVersion)
	if err != nil {
		return SendResult{}, fmt.Errorf("decline payload: %w", err)
	}

	if tplName := strings.TrimSpace(req.TemplateName); tplName != "" {
		return c.sendQuotationTemplate(ctx, toDigits, tplName, req, approvePayload, declinePayload)
	}
	return c.sendQuotationInteractive(ctx, toDigits, req, approvePayload, declinePayload)
}

func (c *CloudAPIClient) sendQuotationTemplate(
	ctx context.Context,
	toDigits string,
	templateName string,
	req QuotationQuickReplyRequest,
	approvePayload string,
	declinePayload string,
) (SendResult, error) {
	lang := strings.TrimSpace(req.LanguageCode)
	if lang == "" {
		lang = "en"
	}

	bodyParams := make([]map[string]any, 0, 3)
	if v := strings.TrimSpace(req.WorkOrderRef); v != "" {
		bodyParams = append(bodyParams, map[string]any{"type": "text", "text": v})
	}
	if v := strings.TrimSpace(req.QuotationID); v != "" {
		bodyParams = append(bodyParams, map[string]any{"type": "text", "text": fmt.Sprintf("%s (v%d)", v, req.QuotationVersion)})
	}
	if v := strings.TrimSpace(req.AmountFormatted); v != "" {
		bodyParams = append(bodyParams, map[string]any{"type": "text", "text": v})
	}

	components := make([]map[string]any, 0, 3)
	if len(bodyParams) > 0 {
		components = append(components, map[string]any{
			"type":       "body",
			"parameters": bodyParams,
		})
	}
	components = append(components,
		map[string]any{
			"type":     "button",
			"sub_type": "quick_reply",
			"index":    "0",
			"parameters": []map[string]any{
				{"type": "payload", "payload": approvePayload},
			},
		},
		map[string]any{
			"type":     "button",
			"sub_type": "quick_reply",
			"index":    "1",
			"parameters": []map[string]any{
				{"type": "payload", "payload": declinePayload},
			},
		},
	)

	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                toDigits,
		"type":              "template",
		"template": map[string]any{
			"name": templateName,
			"language": map[string]any{
				"code": lang,
			},
			"components": components,
		},
	}
	return c.postMessage(ctx, payload)
}

func (c *CloudAPIClient) sendQuotationInteractive(
	ctx context.Context,
	toDigits string,
	req QuotationQuickReplyRequest,
	approvePayload string,
	declinePayload string,
) (SendResult, error) {
	bodyText := buildQuotationInteractiveBody(req)
	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                toDigits,
		"type":              "interactive",
		"interactive": map[string]any{
			"type": "button",
			"body": map[string]any{
				"text": bodyText,
			},
			"footer": map[string]any{
				"text": "Tap a button below or call the shop for changes.",
			},
			"action": map[string]any{
				"buttons": []map[string]any{
					{
						"type": "reply",
						"reply": map[string]any{
							"id":    approvePayload,
							"title": "Approve",
						},
					},
					{
						"type": "reply",
						"reply": map[string]any{
							"id":    declinePayload,
							"title": "Decline",
						},
					},
				},
			},
		},
	}
	return c.postMessage(ctx, payload)
}

func buildQuotationInteractiveBody(req QuotationQuickReplyRequest) string {
	var lines []string
	if name := strings.TrimSpace(req.CustomerName); name != "" {
		lines = append(lines, fmt.Sprintf("Hello %s,", name))
	}
	header := fmt.Sprintf("Quotation %s (v%d) is ready for your approval.", req.QuotationID, req.QuotationVersion)
	if ref := strings.TrimSpace(req.WorkOrderRef); ref != "" {
		header = fmt.Sprintf("Quotation %s (v%d) for Work Order %s is ready for your approval.", req.QuotationID, req.QuotationVersion, ref)
	}
	lines = append(lines, header)
	if amt := strings.TrimSpace(req.AmountFormatted); amt != "" {
		lines = append(lines, "Total Amount: "+amt)
	}
	if summary := strings.TrimSpace(req.Summary); summary != "" {
		lines = append(lines, summary)
	}
	return strings.Join(lines, "\n")
}

func (c *CloudAPIClient) messagesEndpoint() string {
	return fmt.Sprintf("%s/%s/%s/messages", c.cfg.BaseURL, c.cfg.APIVersion, c.cfg.PhoneNumberID)
}

func (c *CloudAPIClient) postMessage(ctx context.Context, bodyPayload map[string]any) (SendResult, error) {
	encoded, err := json.Marshal(bodyPayload)
	if err != nil {
		return SendResult{}, fmt.Errorf("marshal whatsapp request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.messagesEndpoint(), bytes.NewReader(encoded))
	if err != nil {
		return SendResult{}, fmt.Errorf("build whatsapp request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return SendResult{}, fmt.Errorf("send whatsapp request: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxGraphAPIResponseBytes))
	if err != nil {
		return SendResult{}, fmt.Errorf("read whatsapp response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SendResult{}, parseGraphAPIError(resp.StatusCode, respBytes)
	}

	var parsed struct {
		Contacts []struct {
			WAID string `json:"wa_id"`
		} `json:"contacts"`
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return SendResult{}, fmt.Errorf("decode whatsapp response: %w", err)
	}
	if len(parsed.Messages) == 0 || strings.TrimSpace(parsed.Messages[0].ID) == "" {
		return SendResult{}, errors.New("meta whatsapp api returned success without a message id")
	}

	result := SendResult{
		MessageID:  parsed.Messages[0].ID,
		StatusCode: resp.StatusCode,
	}
	if len(parsed.Contacts) > 0 {
		result.RecipientWAID = parsed.Contacts[0].WAID
	}
	return result, nil
}

func parseGraphAPIError(statusCode int, body []byte) error {
	var envelope struct {
		Error struct {
			Message      string `json:"message"`
			Type         string `json:"type"`
			Code         int    `json:"code"`
			ErrorSubcode int    `json:"error_subcode"`
			FBTraceID    string `json:"fbtrace_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && envelope.Error.Message != "" {
		return &APIError{
			StatusCode: statusCode,
			Code:       envelope.Error.Code,
			Subcode:    envelope.Error.ErrorSubcode,
			Type:       envelope.Error.Type,
			Message:    envelope.Error.Message,
			FBTraceID:  envelope.Error.FBTraceID,
		}
	}
	return &APIError{
		StatusCode: statusCode,
		Message:    strings.TrimSpace(string(body)),
	}
}

// TemplateSend is one message built from the template catalogue.
type TemplateSend struct {
	RecipientE164 string
	Template      MessageTemplate
	Vars          map[string]string
	// ButtonPayloads holds the payload for each quick-reply button, keyed by kind.
	ButtonPayloads map[ButtonKind]string
	// TrackingToken is appended to TrackingURLPrefix for the link button.
	TrackingToken string
}

// SendCatalogueTemplate sends an approved catalogue template with its values and buttons.
func (c *CloudAPIClient) SendCatalogueTemplate(ctx context.Context, in TemplateSend) (SendResult, error) {
	toDigits, err := NormalizeE164Digits(in.RecipientE164)
	if err != nil {
		return SendResult{}, fmt.Errorf("invalid recipient: %w", err)
	}
	payload, err := buildCatalogueTemplatePayload(toDigits, in)
	if err != nil {
		return SendResult{}, err
	}
	return c.postMessage(ctx, payload)
}

func buildCatalogueTemplatePayload(toDigits string, in TemplateSend) (map[string]any, error) {
	t := in.Template
	params := make([]map[string]any, 0, len(t.Vars))
	for _, v := range t.Values(in.Vars) {
		params = append(params, map[string]any{"type": "text", "text": v})
	}
	components := []map[string]any{{"type": "body", "parameters": params}}
	for i, b := range t.Buttons {
		if b.Kind == ButtonTrack {
			token := strings.TrimSpace(in.TrackingToken)
			if token == "" {
				return nil, fmt.Errorf("template %s needs a tracking link", t.Name)
			}
			components = append(components, map[string]any{
				"type": "button", "sub_type": "url", "index": fmt.Sprint(i),
				"parameters": []map[string]any{{"type": "text", "text": token}},
			})
			continue
		}
		p := strings.TrimSpace(in.ButtonPayloads[b.Kind])
		if p == "" {
			return nil, fmt.Errorf("template %s: no payload for %s button", t.Name, b.Kind)
		}
		components = append(components, map[string]any{
			"type": "button", "sub_type": "quick_reply", "index": fmt.Sprint(i),
			"parameters": []map[string]any{{"type": "payload", "payload": p}},
		})
	}
	return map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                toDigits,
		"type":              "template",
		"template": map[string]any{
			"name":       t.Name,
			"language":   map[string]any{"code": t.Language},
			"components": components,
		},
	}, nil
}

// SendReply sends free text. Only valid inside the 24-hour window that opens when the customer
// writes or taps a button, which is exactly when Tevvit replies.
func (c *CloudAPIClient) SendReply(ctx context.Context, recipientE164, body string) (SendResult, error) {
	return c.SendTextTestMessage(ctx, recipientE164, body)
}
