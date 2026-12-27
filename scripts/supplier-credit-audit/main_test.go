package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	firstID  = strings.Repeat("a", 64)
	secondID = strings.Repeat("b", 64)
	evidence = strings.Repeat("c", 64)
	nearest  = fmt.Sprintf(`{"rounding":"nearest","minimum":1,"evidence_sha256":%q}`, evidence)
)

func statement(rule, rows string) string {
	if rule != "" {
		rule = `,"rule":` + rule
	}
	return `{"supplier":"ZQ","model":"deepseek-flash","unit":"credits", "pricing":{
		"prompt":"0.001","completion":"0.003","input_cache_read":"0.00003","input_cache_write":"0.002","request":"0"}` +
		rule + `,"records":[` + rows + `]}`
}

func bill(id string, quota, input, output, read, write, reasoning int64) string {
	return fmt.Sprintf(`{"downstream_id_hash":%q,"quota":%d,"prompt_tokens":%d,"completion_tokens":%d,
		"cache_read_tokens":%d,"cache_write_tokens":%d,"reasoning_tokens":%d}`, id, quota, input, output, read, write, reasoning)
}

func attempts(rows string) string {
	return `{"supplier":"ZQ","model":"deepseek-flash","records":[` + rows + `]}`
}

func settled(id string, input, output int64) string {
	return fmt.Sprintf(`{"downstream_id_hash":%q,"end":"done","usage_state":"confirmed_final","input":%d,
		"output":%d,"billing":"settled","settlements":1,"charged_micro":7}`, id, input, output)
}

func invoke(t *testing.T, supplier, local string, want int) map[string]any {
	t.Helper()
	dir := t.TempDir()
	args := []string{}
	for i, name := range []string{"statement", "attempts"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte([]string{supplier, local}[i]), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--"+name, path)
	}
	var out, diag bytes.Buffer
	if code := run(args, &out, &diag); code != want {
		t.Fatalf("exit %d, want %d: %s %s", code, want, out.String(), diag.String())
	}
	for _, forbidden := range []string{dir, firstID, secondID, evidence, "raw-secret"} {
		if strings.Contains(out.String()+diag.String(), forbidden) {
			t.Fatal("input data leaked")
		}
	}
	if want == 2 {
		if out.Len() != 0 || diag.Len() == 0 {
			t.Fatal("invalid inputs must return only a redacted diagnostic")
		}
		return nil
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || diag.Len() != 0 {
		t.Fatalf("missing report: %v %q", err, diag.String())
	}
	return result
}

func TestUniqueMatchUsesSourceQuantitiesAndIntegerCredits(t *testing.T) {
	s := statement(nearest, bill(firstID, 1, 110, 9, 10, 90, 5)+","+bill(secondID, 4, 1789, 10, 0, 1789, 1))
	a := attempts(settled(secondID, 1789, 10) + "," + settled(firstID, 110, 9))
	r := invoke(t, s, a, 0)
	rows := r["records"].([]any)
	first := rows[0].(map[string]any)
	total := r["total"].(map[string]any)
	if r["rounding"] != "nearest" || r["minimum"] != "1" || r["half_up_supported"] != false || first["usage_state"] != "confirmed_final" || r["verdict"] != "matched" || r["unit"] != "credits" || len(rows) != 2 ||
		first["linear_quote_credits"] != "0.2173" || first["actual_minus_linear_credits"] != "0.7827" ||
		first["usage_status"] != "match" || first["rule_status"] != "match" ||
		total["recorded_credits"] != "5" || total["linear_quote_credits"] != "3.8253" ||
		total["estimated_credits"] != "5" || total["actual_minus_estimate_credits"] != "0" {
		t.Fatalf("wrong comparison: %+v", r)
	}
}

func TestUncertainEvidenceNeverBecomesConfirmedByMatchingAnAmount(t *testing.T) {
	cancelled := fmt.Sprintf(`{"downstream_id_hash":%q,"end":"client_cancelled","usage_state":"conflicting",
		"input":null,"output":null,"billing":"pending_reconciliation","settlements":0,"charged_micro":null}`, firstID)
	s := statement("", bill(firstID, 1, 43, 21, 4, 30, 11))
	r := invoke(t, s, attempts(cancelled), 1)
	row := r["records"].([]any)[0].(map[string]any)
	if r["rounding"] != "unknown" || r["minimum"] != nil || row["usage_state"] != "conflicting" || r["verdict"] != "hold" || row["cancelled"] != true || row["supplier_debit_without_customer_charge"] != true ||
		row["usage_status"] != "unconfirmed" || row["rule_status"] != "unknown" || row["linear_quote_credits"] != "0.13212" ||
		row["estimated_credits"] != nil || r["total"].(map[string]any)["actual_minus_estimate_credits"] != nil {
		t.Fatal(r)
	}
	s = statement(nearest, bill(firstID, 1, 43, 21, 4, 30, 11))
	invoke(t, s, attempts(cancelled), 1)
	r = invoke(t, s, attempts(settled(firstID, 43, 20)), 1)
	if r["records"].([]any)[0].(map[string]any)["usage_status"] != "mismatch" {
		t.Fatal(r)
	}
	invoke(t, s, attempts(strings.Replace(settled(firstID, 43, 21), "done", "client_cancelled", 1)), 0)
}

func TestAuditQuantitiesRequireConfirmedFinalUsage(t *testing.T) {
	s := statement(nearest, bill(firstID, 1, 10, 2, 0, 0, 0))
	for _, state := range []string{"missing", "conflicting", "provisional", "estimated"} {
		t.Run(state, func(t *testing.T) {
			local := func(input, output string) string {
				return attempts(fmt.Sprintf(`{"downstream_id_hash":%q,"end":"client_cancelled","usage_state":%q,
					"input":%s,"output":%s,"billing":"pending_reconciliation","settlements":0,"charged_micro":null}`, firstID, state, input, output))
			}
			r := invoke(t, s, local("null", "null"), 1)
			row := r["records"].([]any)[0].(map[string]any)
			if row["usage_state"] != state || row["usage_status"] != "unconfirmed" || r["verdict"] != "hold" {
				t.Fatal(r)
			}
			invoke(t, s, local("10", "2"), 2)
			invoke(t, s, local("0", "0"), 2)
			invoke(t, s, local("null", "2"), 2)
			invoke(t, s, local("10", "null"), 2)
		})
	}
	zero := strings.Replace(statement(nearest, bill(firstID, 1, 0, 0, 0, 0, 0)), `"request":"0"`, `"request":"1"`, 1)
	local := attempts(settled(firstID, 0, 0))
	invoke(t, zero, local, 0)
	invoke(t, zero, strings.NewReplacer(`"input":0`, `"input":null`, `"output":0`, `"output":null`).Replace(local), 2)
	invoke(t, zero, attempts(settled(firstID, -1, 0)), 2)
	invoke(t, zero, attempts(settled(firstID, 0, -1)), 2)
}

func TestRoundEachPositiveLineOnlyWithEvidence(t *testing.T) {
	halfUp := strings.TrimSuffix(nearest, "}") + fmt.Sprintf(`,"half_up_evidence_sha256":%q}`, strings.Repeat("d", 64))
	for _, tc := range []struct {
		name, rule    string
		input, actual int64
		exit          int
		status        string
		want          any
	}{
		{"minimum", nearest, 1, 1, 0, "match", "1"},
		{"below_half", nearest, 1499, 1, 0, "match", "1"},
		{"above_half", nearest, 1501, 2, 0, "match", "2"},
		{"mismatch", nearest, 1510, 1, 1, "mismatch", "2"},
		{"no_tie_evidence", nearest, 1500, 2, 1, "tie_unverified", nil},
		{"tie_evidence", halfUp, 1500, 2, 0, "match", "2"},
		{"zero_unknown", halfUp, 0, 0, 1, "zero_unverified", nil},
		{"floor", strings.Replace(nearest, "nearest", "floor", 1), 1999, 1, 0, "match", "1"},
		{"ceil", strings.Replace(nearest, "nearest", "ceil", 1), 1001, 2, 0, "match", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := invoke(t, statement(tc.rule, bill(firstID, tc.actual, tc.input, 0, 0, 0, 0)), attempts(settled(firstID, tc.input, 0)), tc.exit)
			row := r["records"].([]any)[0].(map[string]any)
			if r["half_up_supported"] != (tc.rule == halfUp) || row["rule_status"] != tc.status || row["estimated_credits"] != tc.want {
				t.Fatal(row)
			}
		})
	}
}

func TestNoAggregateMaskingOrOverflow(t *testing.T) {
	a := attempts(settled(firstID, 1000, 0) + "," + settled(secondID, 2000, 0))
	s := statement(nearest, bill(firstID, 2, 1000, 0, 0, 0, 0)+","+bill(secondID, 1, 2000, 0, 0, 0, 0))
	invoke(t, s, a, 1)
	a = attempts(settled(firstID, 1000, 0) + "," + settled(secondID, 1500, 0))
	s = statement(nearest, bill(firstID, 1, 1000, 0, 0, 0, 0)+","+bill(secondID, 2, 1500, 0, 0, 0, 0))
	r := invoke(t, s, a, 1)
	if r["total"].(map[string]any)["estimated_credits"] != nil {
		t.Fatal("partial estimate reported as total")
	}
	const huge = int64(9223372036854775807)
	s = statement(nearest, bill(firstID, huge, huge, 0, 0, 0, 0)+","+bill(secondID, huge, huge, 0, 0, 0, 0))
	s = strings.Replace(s, `"prompt":"0.001"`, `"prompt":"1"`, 1)
	a = attempts(settled(firstID, huge, 0) + "," + settled(secondID, huge, 0))
	r = invoke(t, s, a, 0)
	if r["total"].(map[string]any)["estimated_credits"] != "18446744073709551614" {
		t.Fatal(r)
	}
}

func TestRejectAmbiguousUnsafeOrIncompleteInputs(t *testing.T) {
	b := bill(firstID, 1, 6, 5, 3, 3, 2)
	s := statement(nearest, b)
	row := settled(firstID, 6, 5)
	a := attempts(row)
	for name, pair := range map[string][2]string{
		"missing_bill":             {statement(nearest, ""), a},
		"duplicate_bill":           {statement(nearest, b+","+b), attempts(row + "," + settled(secondID, 6, 5))},
		"duplicate_local":          {statement(nearest, b+","+bill(secondID, 1, 6, 5, 3, 3, 2)), attempts(row + "," + row)},
		"missing_local":            {s, attempts("")},
		"wrong_identifier":         {s, attempts(settled(secondID, 6, 5))},
		"different_model":          {s, strings.Replace(a, "deepseek-flash", "other", 1)},
		"raw_identifier":           {strings.Replace(s, firstID, "raw-secret", 1), strings.Replace(a, firstID, "raw-secret", 1)},
		"secret":                   {s, strings.Replace(a, `"records":`, `"token":"raw-secret","records":`, 1)},
		"invalid_unit":             {strings.Replace(s, "credits", "USD", 1), a},
		"unknown_fee":              {strings.Replace(s, `"request":"0"`, `"request":null`, 1), a},
		"missing_quota":            {strings.Replace(s, `"quota":1,`, "", 1), a},
		"duplicate_quota":          {strings.Replace(s, `"quota":1`, `"quota":1,"quota":1`, 1), a},
		"case_collision":           {strings.Replace(s, `"quota":1`, `"quota":1,"QUOTA":1`, 1), a},
		"negative":                 {strings.Replace(s, `"quota":1`, `"quota":-1`, 1), a},
		"overflow":                 {strings.Replace(s, `"quota":1`, `"quota":9223372036854775808`, 1), a},
		"price_precision":          {strings.Replace(s, "0.001", "0.0000001", 1), a},
		"cache_overlap":            {statement(nearest, bill(firstID, 1, 6, 5, 3, 4, 2)), a},
		"reasoning_exceeds_output": {statement(nearest, bill(firstID, 1, 6, 5, 3, 3, 6)), a},
		"missing_usage":            {s, strings.Replace(a, `"input":6`, `"input":null`, 1)},
		"missing_amount":           {s, strings.Replace(a, `"charged_micro":7`, `"charged_micro":null`, 1)},
		"invalid_settlement":       {s, strings.Replace(a, `"settlements":1`, `"settlements":0`, 1)},
		"no_rule_evidence":         {strings.Replace(s, evidence, "", 1), a},
		"same_tie_evidence":        {strings.Replace(s, `"minimum":1`, fmt.Sprintf(`"minimum":1,"half_up_evidence_sha256":%q`, evidence), 1), a},
		"missing_minimum":          {strings.Replace(s, `"minimum":1,`, "", 1), a},
		"invalid_rounding":         {strings.Replace(s, "nearest", "guess", 1), a},
	} {
		t.Run(name, func(t *testing.T) { invoke(t, pair[0], pair[1], 2) })
	}
}

func TestPrivateInputFilesAndRedactedDiagnostics(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "raw-secret")
	if err := os.WriteFile(file, []byte(statement(nearest, bill(firstID, 1, 6, 5, 3, 3, 2))), 0600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dir, "facts")
	if err := os.WriteFile(local, []byte(attempts(settled(firstID, 6, 5))), 0600); err != nil {
		t.Fatal(err)
	}
	link := file + "-link"
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, file, file + "-missing"} {
		if path == file {
			if err := os.Chmod(file, 0644); err != nil {
				t.Fatal(err)
			}
		}
		var out, diag bytes.Buffer
		if run([]string{"--statement", path, "--attempts", local}, &out, &diag) != 2 || out.Len() != 0 || strings.Contains(diag.String(), "raw-secret") {
			t.Fatal("unsafe file accepted or path leaked")
		}
	}
}

func TestUnknownOrBlankIdentityMustNotBecomeAJoinKey(t *testing.T) {
	for _, bad := range []string{strings.Repeat("0", 64), fmt.Sprintf("%x", sha256.Sum256(nil)), fmt.Sprintf("%x", sha256.Sum256([]byte("unknown"))), fmt.Sprintf("%x", sha256.Sum256([]byte("missing")))} {
		invoke(t, statement(nearest, bill(bad, 1, 1, 1, 0, 0, 0)), attempts(settled(bad, 1, 1)), 2)
	}
	s := strings.Replace(statement(nearest, bill(firstID, 1, 1, 1, 0, 0, 0)), "deepseek-flash", " ", 1)
	a := strings.Replace(attempts(settled(firstID, 1, 1)), "deepseek-flash", " ", 1)
	invoke(t, s, a, 2)
}

func TestKnownZeroDebitAndReleasedChargeRemainDistinct(t *testing.T) {
	s := statement(strings.Replace(nearest, `"minimum":1`, `"minimum":0`, 1), bill(firstID, 0, 1, 0, 0, 0, 0))
	a := strings.Replace(attempts(settled(firstID, 1, 0)), `"charged_micro":7`, `"charged_micro":0`, 1)
	r := invoke(t, s, a, 0)
	row := r["records"].([]any)[0].(map[string]any)
	if row["estimated_credits"] != "0" || row["actual_minus_linear_credits"] != "-0.001" || row["supplier_debit_without_customer_charge"] != false {
		t.Fatal(r)
	}
	a = strings.Replace(a, `"settled"`, `"released"`, 1)
	s = statement(nearest, bill(firstID, 1, 1, 0, 0, 0, 0))
	r = invoke(t, s, a, 1)
	if r["records"].([]any)[0].(map[string]any)["supplier_debit_without_customer_charge"] != true {
		t.Fatal(r)
	}
}

func TestRejectRepeatedFlagsWithoutLeakingValues(t *testing.T) {
	valid := filepath.Join(t.TempDir(), "statement")
	local := filepath.Join(t.TempDir(), "attempts")
	if err := os.WriteFile(valid, []byte(statement(nearest, bill(firstID, 1, 1, 1, 0, 0, 0))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte(attempts(settled(firstID, 1, 1))), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	if run([]string{"--statement=raw-secret", "--statement=" + valid, "--attempts", local}, &out, &diag) != 2 || out.Len() != 0 || strings.Contains(diag.String(), "raw-secret") {
		t.Fatal("repeated flag accepted or leaked")
	}
	if run([]string{"--statement=" + valid, "--attempts=" + local}, &out, &diag) != 0 {
		t.Fatal("valid equals flags rejected")
	}
}

func TestRequestFeeAtMicroCreditBoundary(t *testing.T) {
	for _, tc := range []struct {
		request  string
		paid     int64
		expected string
	}{
		{"0.499999", 1, "1.499999"},
		{"0.500001", 2, "1.500001"},
	} {
		s := strings.Replace(statement(nearest, bill(firstID, tc.paid, 1000, 0, 0, 0, 0)), `"request":"0"`, `"request":"`+tc.request+`"`, 1)
		r := invoke(t, s, attempts(settled(firstID, 1000, 0)), 0)
		if r["total"].(map[string]any)["linear_quote_credits"] != tc.expected {
			t.Fatal(r)
		}
	}
}
