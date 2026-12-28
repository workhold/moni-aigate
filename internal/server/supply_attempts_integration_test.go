package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const supplyPath = "/api/platform/supply-execution/channels"

func readSupplyDetail(t *testing.T, f *gatewayFixture, session, channel string) supplyDetail {
	t.Helper()
	r := authHTTP(t, f.server, http.MethodGet, supplyPath+"/"+channel, session, "", "", nil)
	requireAuthStatus(t, r, 200)
	raw := authData(t, r)
	var detail supplyDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"hidden-downstream-id", "hidden-model", "local-fixture-secret", "127.0.0.1", "base_url", "allowed_cidrs", "secret_ciphertext", "source_event_id"} {
		if strings.Contains(string(raw), marker) {
			t.Errorf("private value or field %q exposed", marker)
		}
	}
	return detail
}

func TestSupplyAttemptsFallback(t *testing.T) {
	reject := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	f := newGatewayFixture(t, []http.HandlerFunc{reject, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	resp := f.request(t, t.Context(), false, false)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	id := resp.Header.Get("X-Request-ID")
	f.assertSettled(t, id, 2)
	session, _ := probeAdmin(t, f)
	var previous string
	for i := 1; i <= 2; i++ {
		var channel, version string
		if err := f.pool.QueryRow(t.Context(), "SELECT channel_id,channel_version_id FROM upstream_attempts WHERE request_id=$1 AND sequence=$2", id, i).Scan(&channel, &version); err != nil {
			t.Fatal(err)
		}
		d := readSupplyDetail(t, f, session, channel)
		if channel == previous || d.Execution24h.Attempts != 1 || len(d.RecentAttempts) != 1 || d.Execution24h.Completed != i-1 || d.Execution24h.Failed != 2-i {
			t.Fatalf("wrong channel after fallback: %+v", d.Execution24h)
		}
		a := d.RecentAttempts[0]
		if a.RequestID != id || a.Sequence != i || a.ChannelVersion != version || a.TenantID != f.tenant || a.EvidencePhases != 2 || a.DownstreamIDRecorded || a.Conflict ||
			a.DrilldownURL != "/platform/request-profit?request_id="+id+"&tenant_id="+f.tenant+"&source=text" {
			t.Fatalf("attempt attribution or phase mismatch: %+v", a)
		}
		previous = channel
	}
	if f.posts.Load() != 2 {
		t.Fatal("workbench reissued a request")
	}
}

func TestSupplyAttemptsUnknownUsage(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, false)}, nil)
	resp := f.request(t, t.Context(), true, true)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	session, _ := probeAdmin(t, f)
	var channel string
	if err := f.pool.QueryRow(t.Context(), "SELECT channel_id FROM upstream_attempts WHERE request_id=$1", resp.Header.Get("X-Request-ID")).Scan(&channel); err != nil {
		t.Fatal(err)
	}
	d := readSupplyDetail(t, f, session, channel)
	if len(d.RecentAttempts) != 1 || d.RecentAttempts[0].UsageStatus != "missing" || d.RecentAttempts[0].CostStatus != "unknown" {
		t.Fatalf("missing usage: %+v", d.RecentAttempts)
	}
	r := authHTTP(t, f.server, http.MethodGet, supplyPath, session, "", "", nil)
	var items []supplyListResponse
	if err := json.Unmarshal(authData(t, r), &items); err != nil || len(items) != 1 || items[0].PendingReconciliation != 1 || items[0].LastExecutionAt == nil || f.posts.Load() != 1 {
		t.Fatalf("pending projection: %+v %v", items, err)
	}
}

func TestSupplyAttemptsEvidenceConflict(t *testing.T) {
	success := gatewaySuccess(t)
	f := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "hidden-downstream-id")
		success(w, r)
	}}, nil)
	publishGatewayProfitOffer(t, f)
	resp := f.request(t, t.Context(), false, false)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	var attempt, channel string
	if err := f.pool.QueryRow(t.Context(), "SELECT id,channel_id FROM upstream_attempts WHERE request_id=$1", resp.Header.Get("X-Request-ID")).Scan(&attempt, &channel); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM execution_evidence WHERE outer_attempt_id=$1", attempt).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing persisted execution and finalization phases")
		}
		time.Sleep(20 * time.Millisecond)
	}
	authExec(t, f.pool, `INSERT INTO execution_evidence_conflicts(id,evidence_id,incoming_digest,incoming_evidence)
 SELECT $1,id,repeat('1',64),'{"actual_model":"hidden-model"}' FROM execution_evidence WHERE outer_attempt_id=$2 AND source_event_id=$2||':finalization'`, uuid.NewString(), attempt)
	session, _ := probeAdmin(t, f)
	procurementMeterApplication(t, f)
	d := readSupplyDetail(t, f, session, channel)
	if len(d.RecentAttempts) != 1 || d.Execution24h.Conflicts != 1 || d.Execution24h.Completed != 1 || d.Execution24h.Attempts != 1 {
		t.Fatalf("conflict must overlap completion: %+v", d.Execution24h)
	}
	a := d.RecentAttempts[0]
	if !a.Conflict || !a.DownstreamIDRecorded || a.EvidencePhases != 2 || a.UsageStatus != "confirmed_final" || a.ProtocolOutcome != "completed" || f.posts.Load() != 1 {
		t.Fatalf("bad evidence summary %+v", a)
	}
}
