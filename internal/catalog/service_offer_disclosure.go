package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
)

// k3DynamicFormat is the frozen disclosure contract for branded_dynamic
// service offers (041-P1 §2). Rule lines are the only public expression of
// the candidate family: every target must be a published candidate, so the
// page can never advertise a model the route cannot serve.
const k3DynamicFormat = "k3_dynamic_rules_v1"

type k3DynamicCandidate struct {
	UpstreamModel string `json:"upstream_model"`
	Label         string `json:"label"`
	Note          string `json:"note,omitempty"`
	Primary       bool   `json:"primary"`
}

type k3DynamicRule struct {
	When   string `json:"when"`
	Target string `json:"target"`
}

type k3DynamicQualityFloor struct {
	SuiteVersion   string `json:"suite_version"`
	Metric         string `json:"metric"`
	Direction      string `json:"direction"`
	ThresholdMicro int64  `json:"threshold_micro"`
}

type k3DynamicDisclosure struct {
	Format           string                `json:"format"`
	Product          string                `json:"product"`
	Statement        string                `json:"statement"`
	Scenario         string                `json:"scenario"`
	Candidates       []k3DynamicCandidate  `json:"candidates"`
	Rules            []k3DynamicRule       `json:"rules"`
	QualityFloor     k3DynamicQualityFloor `json:"quality_floor"`
	Settlement       string                `json:"settlement"`
	Cache            string                `json:"cache"`
	MaxOuterAttempts int64                 `json:"max_outer_attempts"`
	Degradation      string                `json:"degradation"`
	Reasoning        string                `json:"reasoning"`
}

// decodeK3DynamicDisclosure accepts exactly the frozen key set. Unknown keys,
// JSON numbers for strings, or a missing required field fail closed instead of
// publishing a partial public statement.
func decodeK3DynamicDisclosure(raw []byte) (k3DynamicDisclosure, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return k3DynamicDisclosure{}, ErrInvalid
	}
	allowed := []string{"format", "product", "statement", "scenario", "candidates", "rules", "quality_floor", "settlement", "cache", "max_outer_attempts", "degradation", "reasoning"}
	if len(keys) != len(allowed) {
		return k3DynamicDisclosure{}, ErrInvalid
	}
	for _, key := range allowed {
		if _, ok := keys[key]; !ok {
			return k3DynamicDisclosure{}, ErrInvalid
		}
	}
	var d k3DynamicDisclosure
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return k3DynamicDisclosure{}, ErrInvalid
	}
	if dec.More() {
		return k3DynamicDisclosure{}, ErrInvalid
	}
	return d, nil
}

func boundedText(value string, max int) bool {
	return value != "" && len(value) <= max && strings.TrimSpace(value) == value
}

// validateK3DynamicDisclosure checks the stored disclosure document against the
// live route and immutable policies inside the caller's transaction or read
// snapshot. Publication, the public catalog read, and any future consumer share
// one authority; a mismatch anywhere fails closed.
// disclosureQuerier is satisfied by pgx.Tx and *pgxpool.Pool, so publication
// and the public read share one validation body.
type disclosureQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func validateK3DynamicDisclosure(ctx context.Context, q disclosureQuerier, modelID, disclosureID, taskPolicyID, qualityPolicyID, executionPolicyID, routePolicyID string) (k3DynamicDisclosure, error) {
	var body []byte
	if err := q.QueryRow(ctx, `SELECT body FROM service_offer_documents WHERE id=$1 AND kind='disclosure'`, disclosureID).Scan(&body); err != nil {
		return k3DynamicDisclosure{}, err
	}
	d, err := decodeK3DynamicDisclosure(body)
	if err != nil {
		return k3DynamicDisclosure{}, ErrInvalid
	}
	var publicName string
	if err = q.QueryRow(ctx, `SELECT public_name FROM models WHERE id=$1`, modelID).Scan(&publicName); err != nil {
		return k3DynamicDisclosure{}, err
	}
	var defaultClass string
	if err = q.QueryRow(ctx, `SELECT default_task_class FROM task_policy_versions WHERE id=$1 AND logical_model_id=$2`, taskPolicyID, modelID).Scan(&defaultClass); err != nil {
		return k3DynamicDisclosure{}, err
	}
	var suite, metric, direction string
	var threshold int64
	if err = q.QueryRow(ctx, `SELECT suite_version,metric,direction,threshold_micro FROM quality_policy_versions WHERE id=$1 AND logical_model_id=$2`, qualityPolicyID, modelID).Scan(&suite, &metric, &direction, &threshold); err != nil {
		return k3DynamicDisclosure{}, err
	}
	var outerAttempts int64
	var settlement, cacheMode string
	if err = q.QueryRow(ctx, `SELECT max_outer_attempts,settlement_mode,cache_mode FROM execution_policy_versions WHERE id=$1`, executionPolicyID).Scan(&outerAttempts, &settlement, &cacheMode); err != nil {
		return k3DynamicDisclosure{}, err
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT upstream_model FROM model_bindings WHERE route_policy_version_id=$1 ORDER BY upstream_model`, routePolicyID)
	if err != nil {
		return k3DynamicDisclosure{}, err
	}
	defer rows.Close()
	published := map[string]bool{}
	var order []string
	for rows.Next() {
		var upstream string
		if err = rows.Scan(&upstream); err != nil {
			return k3DynamicDisclosure{}, err
		}
		published[upstream] = true
		order = append(order, upstream)
	}
	if err = rows.Err(); err != nil {
		return k3DynamicDisclosure{}, err
	}
	if err := checkK3DynamicDisclosure(d, publicName, defaultClass, suite, metric, direction, threshold, outerAttempts, settlement, cacheMode, published, order); err != nil {
		return k3DynamicDisclosure{}, err
	}
	return d, nil
}

func checkK3DynamicDisclosure(d k3DynamicDisclosure, publicName, defaultClass, suite, metric, direction string, threshold, outerAttempts int64, settlement, cacheMode string, published map[string]bool, order []string) error {
	if d.Format != k3DynamicFormat || d.Product != publicName || !strings.Contains(d.Statement, "并非固定") || !boundedText(d.Statement, 500) {
		return ErrInvalid
	}
	if d.Scenario != defaultClass || d.Settlement != settlement || d.Cache != cacheMode || d.MaxOuterAttempts != outerAttempts || d.Degradation != "none" || d.Reasoning != "rejected" {
		return ErrInvalid
	}
	if d.QualityFloor.SuiteVersion != suite || d.QualityFloor.Metric != metric || d.QualityFloor.Direction != direction || d.QualityFloor.ThresholdMicro != threshold {
		return ErrInvalid
	}
	if len(d.Candidates) < 2 || len(d.Candidates) != len(order) || len(d.Rules) < 1 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	primaries := 0
	for _, candidate := range d.Candidates {
		if !published[candidate.UpstreamModel] || seen[candidate.UpstreamModel] || !boundedText(candidate.UpstreamModel, 200) || !boundedText(candidate.Label, 60) || len(candidate.Note) > 120 {
			return ErrInvalid
		}
		seen[candidate.UpstreamModel] = true
		if candidate.Primary {
			primaries++
		}
	}
	if primaries != 1 {
		return ErrInvalid
	}
	for _, rule := range d.Rules {
		if !boundedText(rule.When, 120) || !seen[rule.Target] {
			return ErrInvalid
		}
	}
	return nil
}
