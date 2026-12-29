// Package adminconnector defines the read-only management plane contract for
// downstream gateways. It never executes or persists downstream changes.
package adminconnector

import (
	"context"
	"errors"
	"sort"
	"time"
)

var ErrUnsupportedKind = errors.New("unsupported admin connector kind")

// Target identifies the aigate channel version being inspected. It never
// carries a downstream credential.
type Target struct {
	ChannelID  string   `json:"channel_id"`
	VersionID  string   `json:"version_id"`
	Enabled    bool     `json:"enabled"`
	ServiceURL string   `json:"-"`
	CIDRs      []string `json:"-"`
}

// Connection is a server-side management endpoint. The credential stays in
// process memory and is excluded from every JSON projection.
type Connection struct {
	Name     string `json:"name"`
	AdminURL string `json:"admin_url"`
	Endpoint any    `json:"-"`
}

// Capabilities is the complete, honest declaration of what a connector can do
// for one channel version. Write is always false in this delivery.
type Capabilities struct {
	Kind            string   `json:"kind"`
	ReadSnapshot    bool     `json:"read_snapshot"`
	BuildChangePlan bool     `json:"build_change_plan"`
	Write           bool     `json:"write"`
	BlockedReason   string   `json:"blocked_reason"`
	Connections     []string `json:"connections"`
}

// Field is one whitelisted resource attribute. Values are already normalized
// to safe display strings by the adapter.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Resource is an adapter-neutral projection of one downstream configuration
// entry. Raw provider payloads never reach this type.
type Resource struct {
	Type   string   `json:"type,omitempty"`
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Fields []Field  `json:"fields"`
	Models []string `json:"models"`
}

// Snapshot is one complete, normalized observation.
type Snapshot struct {
	Kind       string     `json:"kind"`
	ObservedAt time.Time  `json:"observed_at"`
	Connection string     `json:"connection"`
	AdminURL   string     `json:"admin_url"`
	Resources  []Resource `json:"resources"`
}

// ChangeKind classifies one planned difference.
type ChangeKind string

const (
	ChangeAdd    ChangeKind = "add"
	ChangeRemove ChangeKind = "remove"
	ChangeModify ChangeKind = "change"
)

// Change is one resource-level difference with field-level detail.
type Change struct {
	Kind   ChangeKind `json:"kind"`
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Before []Field    `json:"before,omitempty"`
	After  []Field    `json:"after,omitempty"`
}

// ChangePlan is a review draft only. It carries no desired revision and is
// never persisted or executed.
type ChangePlan struct {
	Kind    string   `json:"kind"`
	Changes []Change `json:"changes"`
	Summary struct {
		Add    int `json:"add"`
		Remove int `json:"remove"`
		Change int `json:"change"`
	} `json:"summary"`
}

// Connector is implemented per downstream gateway kind.
type Connector interface {
	Kind() string
	Capabilities(ctx context.Context, target Target) (Capabilities, error)
	ReadSnapshot(ctx context.Context, target Target, connection Connection) (Snapshot, error)
}

// Registry holds the connectors wired into one Server instance. It is a value
// type so tests and multiple processes never share mutable global state.
type Registry struct {
	connectors map[string]Connector
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{connectors: map[string]Connector{}} }

// Register makes a connector available by channel kind. Re-registering a kind
// panics so a duplicate wiring cannot silently replace a live adapter.
func (registry *Registry) Register(connector Connector) {
	kind := connector.Kind()
	if kind == "" {
		panic("adminconnector: empty kind")
	}
	if _, exists := registry.connectors[kind]; exists {
		panic("adminconnector: duplicate kind " + kind)
	}
	registry.connectors[kind] = connector
}

// Lookup returns the connector for a channel kind.
func (registry *Registry) Lookup(kind string) (Connector, error) {
	connector, ok := registry.connectors[kind]
	if !ok {
		return nil, ErrUnsupportedKind
	}
	return connector, nil
}

// Kinds lists registered adapters in stable order.
func (registry *Registry) Kinds() []string {
	kinds := make([]string, 0, len(registry.connectors))
	for kind := range registry.connectors {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds
}

// BuildChangePlan compares a desired state with the latest observation. The
// desired state is the previously observed baseline in this delivery; callers
// must not pass operator-authored edits.
func BuildChangePlan(desired, observed Snapshot) (ChangePlan, error) {
	if desired.Kind != observed.Kind {
		return ChangePlan{}, errors.New("adminconnector: kind mismatch")
	}
	plan := ChangePlan{Kind: observed.Kind, Changes: []Change{}}
	before := indexResources(desired.Resources)
	after := indexResources(observed.Resources)
	for _, id := range unionIDs(before, after) {
		old, hadOld := before[id]
		next, hadNext := after[id]
		switch {
		case hadOld && !hadNext:
			plan.Changes = append(plan.Changes, Change{Kind: ChangeRemove, ID: id, Name: old.Name, Before: old.Fields})
			plan.Summary.Remove++
		case !hadOld && hadNext:
			plan.Changes = append(plan.Changes, Change{Kind: ChangeAdd, ID: id, Name: next.Name, After: next.Fields})
			plan.Summary.Add++
		default:
			if !fieldValuesEqual(old.Fields, next.Fields) || !equalModels(old.Models, next.Models) {
				plan.Changes = append(plan.Changes, Change{Kind: ChangeModify, ID: id, Name: next.Name, Before: old.Fields, After: next.Fields})
				plan.Summary.Change++
			}
		}
	}
	return plan, nil
}

func indexResources(resources []Resource) map[string]Resource {
	index := make(map[string]Resource, len(resources))
	for _, resource := range resources {
		index[resource.ID] = resource
	}
	return index
}

func unionIDs(before, after map[string]Resource) []string {
	seen := make(map[string]bool, len(before)+len(after))
	ids := make([]string, 0, len(before)+len(after))
	for id := range before {
		seen[id] = true
		ids = append(ids, id)
	}
	for id := range after {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func fieldValuesEqual(before, after []Field) bool {
	if len(before) != len(after) {
		return false
	}
	old := make(map[string]string, len(before))
	for _, field := range before {
		old[field.Name] = field.Value
	}
	for _, field := range after {
		value, exists := old[field.Name]
		if !exists || value != field.Value {
			return false
		}
	}
	return true
}

func equalModels(before, after []string) bool {
	if len(before) != len(after) {
		return false
	}
	for i := range before {
		if before[i] != after[i] {
			return false
		}
	}
	return true
}
