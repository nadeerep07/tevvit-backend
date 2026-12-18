// Command whatsapp-templates shows, submits and checks Tevvit's WhatsApp message templates.
//
//	whatsapp-templates                       # print every template with an example (no network)
//	whatsapp-templates -status -waba <id>    # approval status of each template at Meta
//	whatsapp-templates -create -waba <id>    # submit templates Meta does not have yet
//
// -status and -create read the access token from WHATSAPP_ACCESS_TOKEN; it is never printed.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
)

func main() {
	var (
		waba    = flag.String("waba", "", "WhatsApp Business Account ID")
		create  = flag.Bool("create", false, "submit missing templates to Meta")
		status  = flag.Bool("status", false, "show Meta's approval status")
		version = flag.String("api-version", whatsapp.DefaultAPIVersion, "Graph API version")
	)
	flag.Parse()

	if !*create && !*status {
		for _, t := range whatsapp.MessageTemplates() {
			fmt.Printf("── %s (%s, %s)\n%s\n", t.Name, t.Language, t.Style, t.Example())
			var buttons []string
			for _, b := range t.Buttons {
				buttons = append(buttons, "["+b.Text+"]")
			}
			fmt.Printf("%s\n\n", strings.Join(buttons, " "))
		}
		return
	}
	token := strings.TrimSpace(os.Getenv("WHATSAPP_ACCESS_TOKEN"))
	if *waba == "" || token == "" {
		fmt.Fprintln(os.Stderr, "-waba and WHATSAPP_ACCESS_TOKEN are required")
		os.Exit(2)
	}
	g := graph{base: "https://graph.facebook.com/" + *version + "/", token: token, http: &http.Client{Timeout: 30 * time.Second}}
	ctx := context.Background()

	existing, err := g.templates(ctx, *waba)
	if err != nil {
		fmt.Fprintln(os.Stderr, "list templates:", err)
		os.Exit(1)
	}
	failed := false
	for _, t := range whatsapp.MessageTemplates() {
		key := t.Name + "/" + t.Language
		if st, ok := existing[key]; ok {
			fmt.Printf("%-36s %-3s %s\n", t.Name, t.Language, st)
			continue
		}
		if !*create {
			fmt.Printf("%-36s %-3s NOT SUBMITTED\n", t.Name, t.Language)
			continue
		}
		res, err := g.post(ctx, *waba+"/message_templates", t.CreateRequest())
		if err != nil {
			failed = true
			fmt.Printf("%-36s %-3s FAILED: %v\n", t.Name, t.Language, err)
			continue
		}
		fmt.Printf("%-36s %-3s SUBMITTED (%v)\n", t.Name, t.Language, res["status"])
	}
	if failed {
		os.Exit(1)
	}
}

type graph struct {
	base, token string
	http        *http.Client
}

func (g graph) do(ctx context.Context, method, path string, body any) (map[string]any, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		if e, ok := out["error"].(map[string]any); ok {
			msg := fmt.Sprint(e["message"])
			if u, ok := e["error_user_msg"]; ok {
				msg += " — " + fmt.Sprint(u)
			}
			return nil, fmt.Errorf("http %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return out, nil
}

func (g graph) post(ctx context.Context, path string, body any) (map[string]any, error) {
	return g.do(ctx, http.MethodPost, path, body)
}

// templates returns name/language → status for every template on the account.
func (g graph) templates(ctx context.Context, waba string) (map[string]string, error) {
	out := map[string]string{}
	path := waba + "/message_templates?fields=name,language,status&limit=200"
	for path != "" {
		res, err := g.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		data, _ := res["data"].([]any)
		for _, d := range data {
			m, _ := d.(map[string]any)
			out[fmt.Sprint(m["name"])+"/"+fmt.Sprint(m["language"])] = fmt.Sprint(m["status"])
		}
		path = ""
		if paging, ok := res["paging"].(map[string]any); ok {
			if next, ok := paging["next"].(string); ok && next != "" {
				path = strings.TrimPrefix(next, g.base)
			}
		}
	}
	return out, nil
}
