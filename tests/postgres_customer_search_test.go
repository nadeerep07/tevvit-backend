//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// Staff find customers, and their orders, by the number typed any way, or by its last four digits.
func TestPGCustomerSearch_ByPhoneOrLastFourDigits(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "custsearch")

	create := func(name, phone string) string {
		t.Helper()
		code, raw := shop.do(http.MethodPost, "/api/v1/customers", fmt.Sprintf(`{"full_name":%q,"phone":%q,"whatsapp_consent":true}`, name, phone))
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d (%s)", name, code, raw)
		}
		var c struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &c)
		return c.ID
	}
	aisha := create("Aisha Khan", "+971501234567")
	bilal := create("Bilal Rahman", "+971554567000") // has 4567 in the middle, not at the end

	findCustomers := func(q string) []string {
		t.Helper()
		code, raw := shop.do(http.MethodGet, "/api/v1/customers?q="+url.QueryEscape(q), "")
		if code != http.StatusOK {
			t.Fatalf("search %q = %d (%s)", q, code, raw)
		}
		var res struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &res)
		ids := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			ids = append(ids, it.ID)
		}
		return ids
	}
	expectOnly := func(q string, got []string, want string) {
		t.Helper()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("search %q = %v, want only %s", q, got, want)
		}
	}

	for _, q := range []string{"4567", "567", "+971501234567", "971501234567", "0501234567", "050 123 4567", "050-123-4567", "00971 50 123 4567", "Aisha"} {
		expectOnly(q, findCustomers(q), aisha)
	}
	for _, q := range []string{"7000", "+971 55 456 7000", "055 456 7000", "bilal"} {
		expectOnly(q, findCustomers(q), bilal)
	}
	if got := findCustomers("0509999999"); len(got) != 0 {
		t.Fatalf("unknown number matched %v", got)
	}

	aishaOrder, _ := shop.workOrder(aisha)
	shop.workOrder(bilal)
	findOrders := func(q string) []struct {
		ID            string `json:"id"`
		CustomerPhone string `json:"customer_phone"`
	} {
		t.Helper()
		code, raw := shop.do(http.MethodGet, "/api/v1/work-orders?q="+url.QueryEscape(q), "")
		if code != http.StatusOK {
			t.Fatalf("order search %q = %d (%s)", q, code, raw)
		}
		var res struct {
			Items []struct {
				ID            string `json:"id"`
				CustomerPhone string `json:"customer_phone"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &res)
		return res.Items
	}
	for _, q := range []string{"4567", "050 123 4567", "aisha"} {
		got := findOrders(q)
		if len(got) != 1 || got[0].ID != aishaOrder {
			t.Fatalf("order search %q = %+v, want only %s", q, got, aishaOrder)
		}
		if got[0].CustomerPhone != "+971501234567" {
			t.Fatalf("order list customer_phone = %q", got[0].CustomerPhone)
		}
	}
	if got := findOrders("iPhone"); len(got) != 2 {
		t.Fatalf("item search still works: got %d orders, want 2", len(got))
	}
}
