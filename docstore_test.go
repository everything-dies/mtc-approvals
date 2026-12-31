package approvals

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
)

type memDoc struct {
	version int64
	raw     json.RawMessage
}

type memTx struct {
	rows map[string]map[string]memDoc
}

func newMemTx() *memTx { return &memTx{rows: map[string]map[string]memDoc{}} }

func (m *memTx) Get(table, key string, value any) (int64, error) {
	doc, ok := m.rows[table][key]
	if !ok {
		return 0, platform.ErrNotFound
	}
	return doc.version, json.Unmarshal(doc.raw, value)
}

func (m *memTx) Scan(table, prefix string, each func(key string, raw json.RawMessage) bool) error {
	keys := make([]string, 0, len(m.rows[table]))
	for k := range m.rows[table] {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !each(k, m.rows[table][k].raw) {
			break
		}
	}
	return nil
}

func (m *memTx) Put(table, key string, value any, expected int64) (int64, error) {
	if m.rows[table] == nil {
		m.rows[table] = map[string]memDoc{}
	}
	cur, exists := m.rows[table][key]
	switch expected {
	case platform.Any:
	case platform.Absent:
		if exists {
			return 0, platform.ErrConflict
		}
	default:
		if !exists || cur.version != expected {
			return 0, platform.ErrConflict
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	next := cur.version + 1
	m.rows[table][key] = memDoc{version: next, raw: raw}
	return next, nil
}

func (m *memTx) Delete(table, key string) error {
	delete(m.rows[table], key)
	return nil
}

func (m *memTx) Lock(string, string) error { return nil }

func (m *memTx) Publish(string, platform.Message) error { return nil }

func TestDocumentStoreInsidePlatformTx(t *testing.T) {
	tx := newMemTx()
	docs := DocumentStore{}
	now := time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)

	spendPolicy := Policy{
		ID:       "spend-high",
		Name:     "High-Value Spend",
		Version:  1,
		Priority: 1,
		Enabled:  true,
		When: []Condition{
			{Field: "amount_cents", Op: ">=", Value: 5000000},
			{Field: "currency", Op: "==", Value: "EUR"},
		},
		Chain: ChainSpec{
			DistinctFromInitiator: true,
			DenyAgents:            true,
			DenyDelegated:         true,
			Stages: []StageSpec{
				{Name: "accounting", Required: 2, AllowedRoles: []string{"accountant"}},
				{Name: "management", Required: 1, AllowedRoles: []string{"manager"}},
			},
		},
	}

	payloadHash, err := CanonicalPayloadHash(map[string]any{"amount_cents": 7500000, "currency": "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	initiator := platform.Identity{UserID: "alice", Tenant: "acme", Roles: []string{"accountant"}}
	acc1 := platform.Identity{UserID: "bob", Tenant: "acme", Roles: []string{"accountant"}}
	acc2 := platform.Identity{UserID: "carol", Tenant: "acme", Roles: []string{"accountant"}}
	mgr := platform.Identity{UserID: "dave", Tenant: "acme", Roles: []string{"manager"}}

	if err = docs.SavePolicy(tx, spendPolicy); err != nil {
		t.Fatal(err)
	}
	policies, err := docs.ListPolicies(tx)
	if err != nil {
		t.Fatal(err)
	}
	match, ok, err := Resolve(policies, map[string]any{"amount_cents": 7500000, "currency": "EUR"})
	if err != nil || !ok {
		t.Fatalf("resolve: ok=%v err=%v", ok, err)
	}
	chain, err := Open("run-1", match, payloadHash, initiator)
	if err != nil {
		t.Fatal(err)
	}
	if err = docs.OpenChain(tx, chain); err != nil {
		t.Fatal(err)
	}
	if _, _, voteErr := docs.RecordVote(tx, "run-1", initiator, payloadHash, "approve", "", now); !errors.Is(voteErr, ErrSelfApproval) {
		t.Fatalf("expected ErrSelfApproval, got %v", voteErr)
	}
	if _, done, voteErr := docs.RecordVote(tx, "run-1", acc1, payloadHash, "approve", "ok", now); voteErr != nil || done {
		t.Fatalf("acc1 vote: done=%v err=%v", done, voteErr)
	}
	if _, _, voteErr := docs.RecordVote(tx, "run-1", acc1, payloadHash, "approve", "dup", now); !errors.Is(voteErr, ErrDuplicateVoter) {
		t.Fatalf("expected ErrDuplicateVoter, got %v", voteErr)
	}
	if _, done, voteErr := docs.RecordVote(tx, "run-1", acc2, payloadHash, "approve", "ok", now); voteErr != nil || done {
		t.Fatalf("acc2 vote: done=%v err=%v", done, voteErr)
	}
	final, done, voteErr := docs.RecordVote(tx, "run-1", mgr, payloadHash, "approve", "ship", now)
	if voteErr != nil || !done || final.Status != "approved" {
		t.Fatalf("mgr vote: done=%v status=%s err=%v", done, final.Status, voteErr)
	}
	got, err := docs.GetChain(tx, "run-1")
	if err != nil || got.Status != "approved" || len(got.Votes) != 3 {
		t.Fatalf("get chain: %+v err=%v", got, err)
	}
}

func TestDocumentStoreRejectsProgressedChain(t *testing.T) {
	store := DocumentStore{}
	initial := quorumChain(t, "run")
	for _, mutate := range []func(*ChainState){
		func(s *ChainState) { s.Status = "approved" },
		func(s *ChainState) { s.CurrentStage = 1 },
		func(s *ChainState) { s.Votes = []Vote{{ActorPrincipal: "a"}} },
	} {
		state := initial
		mutate(&state)
		if err := store.OpenChain(newMemTx(), state); err == nil {
			t.Fatalf("accepted progressed chain: %+v", state)
		}
	}
}
