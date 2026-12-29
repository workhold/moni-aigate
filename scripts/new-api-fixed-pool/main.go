// Command new-api-fixed-pool audits a redacted, test-only New API pool
// observation. It never configures New API or treats a relay response as proof
// of an inner account dispatch.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

const maxFile = 2 << 20

var (
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	idPattern      = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	modelPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:-]{0,199}$`)
	aliasPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	requestPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,127}$`)
)

type Manifest struct {
	SchemaVersion   int      `json:"schema_version"`
	ChannelKind     string   `json:"channel_kind"`
	IntegrationMode string   `json:"integration_mode"`
	PoolVersion     string   `json:"pool_version"`
	PoolDigest      string   `json:"pool_digest"`
	ExpectedModel   string   `json:"expected_model"`
	RetryGeneration string   `json:"retry_generation"`
	Members         []Member `json:"members"`
}

type Member struct {
	ChannelID string            `json:"channel_id"`
	Model     string            `json:"model"`
	Mapping   map[string]string `json:"mapping"`
}

type Dispatch struct {
	OuterRequestID  string `json:"outer_request_id"`
	InnerRequestID  string `json:"inner_request_id"`
	ChannelID       string `json:"channel_id"`
	ActualModel     string `json:"actual_model"`
	AccountAlias    string `json:"account_alias"`
	PoolVersion     string `json:"pool_version"`
	PoolDigest      string `json:"pool_digest"`
	RetryGeneration string `json:"retry_generation"`
	Terminal        bool   `json:"terminal"`
}

type Observation struct {
	Channels []provider.NewAPIChannel `json:"channels"`
}

type Result struct {
	Status             string   `json:"status"`
	CommercialEligible bool     `json:"commercial_eligible"`
	PoolStatus         string   `json:"pool_status"`
	DispatchStatus     string   `json:"dispatch_status"`
	Members            int      `json:"members"`
	ObservedChannels   int      `json:"observed_channels"`
	ObservedDispatches int      `json:"observed_dispatches"`
	ReasonCodes        []string `json:"reason_codes"`
	ManifestDigest     string   `json:"manifest_digest"`
}

func readStrict(path string, target any) error {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > maxFile {
		return errors.New("invalid evidence file")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("invalid evidence file")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(raw) > maxFile {
		return errors.New("invalid evidence file")
	}
	value, err := strictjson.Parse(raw, maxFile)
	if err != nil {
		return errors.New("invalid evidence file")
	}
	if err = json.Unmarshal(raw, target); err != nil {
		return errors.New("invalid evidence file")
	}
	canonical, err := json.Marshal(target)
	if err != nil {
		return errors.New("invalid evidence file")
	}
	typed, err := strictjson.Parse(canonical, maxFile)
	if err != nil || !reflect.DeepEqual(value, typed) {
		return errors.New("invalid evidence file")
	}
	return nil
}

func validDigest(v string) bool  { return digestPattern.MatchString(v) }
func validModel(v string) bool   { return modelPattern.MatchString(v) }
func validRequest(v string) bool { return requestPattern.MatchString(v) }

func canonicalManifest(m Manifest) ([]byte, error) {
	type canonicalMember struct {
		ChannelID string            `json:"channel_id"`
		Model     string            `json:"model"`
		Mapping   map[string]string `json:"mapping"`
	}
	members := make([]canonicalMember, len(m.Members))
	for i, x := range m.Members {
		keys := make([]string, 0, len(x.Mapping))
		for k := range x.Mapping {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		mapping := make(map[string]string, len(keys))
		for _, k := range keys {
			mapping[k] = x.Mapping[k]
		}
		members[i] = canonicalMember{ChannelID: x.ChannelID, Model: x.Model, Mapping: mapping}
	}
	return json.Marshal(struct {
		SchemaVersion   int               `json:"schema_version"`
		ChannelKind     string            `json:"channel_kind"`
		IntegrationMode string            `json:"integration_mode"`
		PoolVersion     string            `json:"pool_version"`
		ExpectedModel   string            `json:"expected_model"`
		RetryGeneration string            `json:"retry_generation"`
		Members         []canonicalMember `json:"members"`
	}{m.SchemaVersion, m.ChannelKind, m.IntegrationMode, m.PoolVersion, m.ExpectedModel, m.RetryGeneration, members})
}

func validateManifest(m Manifest) error {
	if m.SchemaVersion != 1 || m.ChannelKind != "new_api" || m.IntegrationMode != "external_relay" || strings.TrimSpace(m.PoolVersion) == "" || !validDigest(m.PoolDigest) || !validModel(m.ExpectedModel) || strings.TrimSpace(m.RetryGeneration) == "" || len(m.Members) == 0 || len(m.Members) > 32 {
		return errors.New("invalid fixed pool manifest")
	}
	seen := map[string]bool{}
	for _, member := range m.Members {
		if !idPattern.MatchString(member.ChannelID) || !validModel(member.Model) || member.Model != m.ExpectedModel || seen[member.ChannelID] {
			return errors.New("invalid fixed pool member")
		}
		seen[member.ChannelID] = true
		for k, v := range member.Mapping {
			if !validModel(k) || !validModel(v) {
				return errors.New("invalid fixed pool mapping")
			}
		}
	}
	canonical, err := canonicalManifest(m)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(canonical)
	if hex.EncodeToString(sum[:]) != m.PoolDigest {
		return errors.New("fixed pool digest mismatch")
	}
	return nil
}

func findChannel(channels []provider.NewAPIChannel, id string) (provider.NewAPIChannel, bool) {
	for _, c := range channels {
		if c.ID == id {
			return c, true
		}
	}
	return provider.NewAPIChannel{}, false
}

func validatePool(m Manifest, o Observation) (string, []string) {
	reasons := []string{}
	if len(o.Channels) == 0 {
		return "missing", []string{"new_api_channel_observation_missing"}
	}
	seenObserved := map[string]bool{}
	for _, channel := range o.Channels {
		if !idPattern.MatchString(channel.ID) || seenObserved[channel.ID] {
			reasons = append(reasons, "duplicate_or_invalid_observed_channel")
		}
		seenObserved[channel.ID] = true
	}
	for _, member := range m.Members {
		channel, ok := findChannel(o.Channels, member.ChannelID)
		if !ok {
			reasons = append(reasons, "pool_member_missing:"+member.ChannelID)
			continue
		}
		if channel.Status != 1 {
			reasons = append(reasons, "pool_member_inactive:"+member.ChannelID)
		}
		if !slices.Contains(channel.Models, member.Model) {
			reasons = append(reasons, "pool_model_missing:"+member.ChannelID)
		}
		for k, v := range member.Mapping {
			if channel.Mapping[k] != v {
				reasons = append(reasons, "pool_mapping_mismatch:"+member.ChannelID+":"+k)
			}
		}
		if len(channel.Mapping) != len(member.Mapping) {
			reasons = append(reasons, "pool_mapping_set_mismatch:"+member.ChannelID)
		}
	}
	if len(reasons) > 0 {
		return "mismatch", reasons
	}
	return "match", reasons
}

func validateDispatch(m Manifest, d []Dispatch) (string, []string) {
	if len(d) == 0 {
		return "missing", []string{"inner_dispatch_evidence_missing"}
	}
	reasons := []string{}
	members := map[string]bool{}
	for _, member := range m.Members {
		members[member.ChannelID] = true
	}
	seenOuter := map[string]bool{}
	seenInner := map[string]bool{}
	for _, x := range d {
		placeholder := func(v string) bool {
			v = strings.ToLower(strings.TrimSpace(v))
			return v == "" || v == "unknown" || v == "missing" || v == "unavailable" || v == "anonymous" || v == "anon" || v == "none" || v == "null" || v == "n/a" || v == "na"
		}
		if !validRequest(x.OuterRequestID) || !validRequest(x.InnerRequestID) || !idPattern.MatchString(x.ChannelID) || !members[x.ChannelID] || !validModel(x.ActualModel) || !aliasPattern.MatchString(x.AccountAlias) || placeholder(x.AccountAlias) || x.PoolVersion != m.PoolVersion || x.PoolDigest != m.PoolDigest || x.RetryGeneration != m.RetryGeneration || !x.Terminal {
			reasons = append(reasons, "inner_dispatch_evidence_invalid")
			continue
		}
		if x.ActualModel != m.ExpectedModel {
			reasons = append(reasons, "inner_actual_model_mismatch")
		}
		if seenOuter[x.OuterRequestID] {
			reasons = append(reasons, "multiple_inner_dispatches_for_outer_request")
		}
		if seenInner[x.InnerRequestID] {
			reasons = append(reasons, "duplicate_inner_request_id")
		}
		seenOuter[x.OuterRequestID] = true
		seenInner[x.InnerRequestID] = true
	}
	if len(reasons) > 0 {
		return "mismatch", reasons
	}
	return "match", reasons
}

func audit(m Manifest, o Observation, d []Dispatch) Result {
	poolStatus, poolReasons := validatePool(m, o)
	dispatchStatus, dispatchReasons := validateDispatch(m, d)
	reasons := append(poolReasons, dispatchReasons...)
	status := "proven"
	commercial := true
	if poolStatus != "match" || dispatchStatus != "match" {
		status = "unproven"
		commercial = false
	}
	return Result{Status: status, CommercialEligible: commercial, PoolStatus: poolStatus, DispatchStatus: dispatchStatus, Members: len(m.Members), ObservedChannels: len(o.Channels), ObservedDispatches: len(d), ReasonCodes: reasons, ManifestDigest: m.PoolDigest}
}

func run(args []string, out, diag io.Writer) int {
	fs := flag.NewFlagSet("new-api-fixed-pool", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var manifestPath, channelsPath, dispatchPath string
	fs.StringVar(&manifestPath, "manifest", "", "redacted fixed pool manifest JSON")
	fs.StringVar(&channelsPath, "channels", "", "redacted New API /api/channel observation JSON")
	fs.StringVar(&dispatchPath, "dispatch", "", "redacted inner dispatch evidence JSON array")
	if fs.Parse(args) != nil || fs.NArg() != 0 || manifestPath == "" || channelsPath == "" {
		fmt.Fprintln(diag, "usage: new-api-fixed-pool --manifest FILE --channels FILE [--dispatch FILE]")
		return 2
	}
	var manifest Manifest
	var observation Observation
	if err := readStrict(manifestPath, &manifest); err != nil || readStrict(channelsPath, &observation) != nil || validateManifest(manifest) != nil {
		fmt.Fprintln(diag, "invalid_fixed_pool_input")
		return 2
	}
	dispatch := []Dispatch{}
	if dispatchPath != "" {
		if err := readStrict(dispatchPath, &dispatch); err != nil {
			fmt.Fprintln(diag, "invalid_fixed_pool_input")
			return 2
		}
	}
	result := audit(manifest, observation, dispatch)
	if err := json.NewEncoder(out).Encode(result); err != nil {
		fmt.Fprintln(diag, "output_failed")
		return 2
	}
	if result.Status != "proven" {
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
