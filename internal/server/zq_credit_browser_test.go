//go:build zqbrowser

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/moni-ai/moni-aigate/web"
)

// Supplemental Chrome test. Only the upstream is simulated. Keep the browser
// outside the default Go suite, which also runs on hosts without Chrome.
func TestZQCreditBrowser(t *testing.T) {
	out := os.Getenv("ZQ_BROWSER_OUTPUT")
	if !filepath.IsAbs(out) || os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("set an absolute ZQ_BROWSER_OUTPUT and a dedicated TEST_DATABASE_URL")
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1440, 390} {
		z := newZQCreditFixture(t)
		z.server.Config.Origin = z.http.URL
		z.server.assets = web.FS
		req := z.generate(t, true)
		before := z.state(t, req.id)
		admin, _ := probeAdmin(t, z.gatewayFixture)
		observer := z.session(t, "platform_observer", true)
		params, err := json.Marshal(map[string]any{"base": z.http.URL, "admin": admin, "observer": observer.raw, "tenant": z.tenant, "request": req.id, "width": width})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, "python3", "-B", "../../scripts/zq_credit_browser.py")
		cmd.Stdin = bytes.NewReader(params)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		err = cmd.Run()
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		z.calls(t, 1, 1)
		z.assertStored(t, req, 1)
		if before != z.state(t, req.id) {
			t.Fatal("supplier statement changed a cancelled customer's hold")
		}
		t.Logf("width=%d one attempt, one price/debit read, one statement, unchanged customer hold", width)
	}
}
