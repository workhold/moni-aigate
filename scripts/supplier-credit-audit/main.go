// Command supplier-credit-audit compares redacted local execution and supplier
// exports. It has no network, database or account access.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

const (
	maxFile = 2 << 20
	maxRows = 5000
)

var (
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	modelPattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./:-]{0,199}$`)
	missingDigests = map[string]bool{
		strings.Repeat("0", 64):                             true,
		fmt.Sprintf("%x", sha256.Sum256(nil)):               true,
		fmt.Sprintf("%x", sha256.Sum256([]byte("missing"))): true,
		fmt.Sprintf("%x", sha256.Sum256([]byte("unknown"))): true,
	}
)

func validDigest(id string) bool {
	// Hashing an absent execution ID or a storage sentinel cannot establish
	// identity. Reject such placeholders before matching a single record.
	return digestPattern.MatchString(id) && !missingDigests[id]
}

type supplierFile struct {
	Supplier string        `json:"supplier"`
	Model    string        `json:"model"`
	Unit     string        `json:"unit"`
	Pricing  prices        `json:"pricing"`
	Rule     *roundingRule `json:"rule,omitempty"`
	Records  []debit       `json:"records"`
}

type debit struct {
	Hash      string `json:"downstream_id_hash"`
	Quota     int64  `json:"quota"`
	Input     int64  `json:"prompt_tokens"`
	Output    int64  `json:"completion_tokens"`
	Read      int64  `json:"cache_read_tokens"`
	Write     int64  `json:"cache_write_tokens"`
	Reasoning int64  `json:"reasoning_tokens"`
}

type attemptFile struct {
	Supplier string      `json:"supplier"`
	Model    string      `json:"model"`
	Records  []execution `json:"records"`
}

type execution struct {
	Hash        string `json:"downstream_id_hash"`
	End         string `json:"end"`
	Usage       string `json:"usage_state"`
	Input       *int64 `json:"input"`
	Output      *int64 `json:"output"`
	Billing     string `json:"billing"`
	Settlements int64  `json:"settlements"`
	Charged     *int64 `json:"charged_micro"`
}

func (d debit) valid() bool {
	return validDigest(d.Hash) && d.Quota >= 0 && d.Input >= 0 && d.Output >= 0 &&
		d.Read >= 0 && d.Write >= 0 && d.Read <= d.Input && d.Write <= d.Input-d.Read &&
		d.Reasoning >= 0 && d.Reasoning <= d.Output
}

func (x execution) valid() bool {
	if !validDigest(x.Hash) ||
		!slices.Contains([]string{"done", "client_cancelled", "eof", "provider_error", "connection_error", "platform_error", "platform_timeout", "unknown"}, x.End) ||
		!slices.Contains([]string{"confirmed_final", "conflicting", "missing", "provisional", "estimated"}, x.Usage) {
		return false
	}
	if x.Usage == "confirmed_final" {
		if x.Input == nil || x.Output == nil || *x.Input < 0 || *x.Output < 0 {
			return false
		}
	} else if x.Input != nil || x.Output != nil {
		return false
	}
	switch x.Billing {
	case "settled":
		return x.Settlements == 1 && x.Charged != nil && *x.Charged >= 0
	case "released":
		return x.Settlements == 1 && x.Charged != nil && *x.Charged == 0
	case "pending_reconciliation":
		return x.Settlements == 0 && x.Charged == nil
	default:
		return false
	}
}

func loadPrivate(path string, target any) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > maxFile {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) || current.Mode().Perm()&0077 != 0 {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return false
	}
	value, err := strictjson.Parse(data, maxFile)
	if err != nil || json.Unmarshal(data, target) != nil {
		return false
	}
	// Compare typed and source trees to reject unknown, case-folded, omitted
	// and null-for-zero fields. The strict parser also rejects duplicate keys.
	canonical, err := json.Marshal(target)
	if err != nil {
		return false
	}
	typed, err := strictjson.Parse(canonical, maxFile)
	return err == nil && reflect.DeepEqual(value, typed)
}

func privatePath(path *string) func(string) error {
	return func(v string) error {
		if *path != "" || v == "" {
			return errors.New("duplicate or empty path")
		}
		*path = v
		return nil
	}
}

func run(args []string, out, diag io.Writer) int {
	flags := flag.NewFlagSet("supplier-credit-audit", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var statementPath, attemptPath string
	flags.Func("statement", "private ZQ debit export", privatePath(&statementPath))
	flags.Func("attempts", "private local execution export", privatePath(&attemptPath))
	if flags.Parse(args) != nil || flags.NArg() != 0 || flags.NFlag() != 2 {
		fmt.Fprintln(diag, "usage: supplier-credit-audit --statement FILE --attempts FILE")
		return 2
	}
	var s supplierFile
	var a attemptFile
	if !loadPrivate(statementPath, &s) || !loadPrivate(attemptPath, &a) {
		fmt.Fprintln(diag, "invalid_private_export")
		return 2
	}
	result, problem := reconcile(s, a)
	if problem != "" {
		fmt.Fprintln(diag, problem)
		return 2
	}
	if json.NewEncoder(out).Encode(result) != nil {
		fmt.Fprintln(diag, "output_failed")
		return 2
	}
	if result.Verdict == "hold" {
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
