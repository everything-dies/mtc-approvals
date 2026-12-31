package approvals

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
	"github.com/everything-dies/mechanization-takes-command/platform/fake"
)

func TestDocumentStoreInsidePlatformTx(t *testing.T) {
	store := fake.NewStore()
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

	err = store.Transaction(context.Background(), platform.TxOptions{Tenant: "acme"}, func(tx platform.Tx) error {
		if saveErr := docs.SavePolicy(tx, spendPolicy); saveErr != nil {
			return saveErr
		}
		policies, listErr := docs.ListPolicies(tx)
		if listErr != nil {
			return listErr
		}
		match, ok, resolveErr := Resolve(policies, map[string]any{"amount_cents": 7500000, "currency": "EUR"})
		if resolveErr != nil || !ok {
			t.Fatalf("resolve: ok=%v err=%v", ok, resolveErr)
		}
		chain, openErr := Open("run-1", match, payloadHash, initiator)
		if openErr != nil {
			return openErr
		}
		if err = docs.OpenChain(tx, chain); err != nil {
			return err
		}
		// Self-approval blocked.
		if _, _, voteErr := docs.RecordVote(tx, "run-1", initiator, payloadHash, "approve", "", now); !errors.Is(voteErr, ErrSelfApproval) {
			t.Fatalf("expected ErrSelfApproval, got %v", voteErr)
		}
		// Stage 1: 2 accountants in parallel.
		if _, done, voteErr := docs.RecordVote(tx, "run-1", acc1, payloadHash, "approve", "ok", now); voteErr != nil || done {
			t.Fatalf("acc1 vote: done=%v err=%v", done, voteErr)
		}
		if _, _, voteErr := docs.RecordVote(tx, "run-1", acc1, payloadHash, "approve", "dup", now); !errors.Is(voteErr, ErrDuplicateVoter) {
			t.Fatalf("expected ErrDuplicateVoter, got %v", voteErr)
		}
		if _, done, voteErr := docs.RecordVote(tx, "run-1", acc2, payloadHash, "approve", "ok", now); voteErr != nil || done {
			t.Fatalf("acc2 vote: done=%v err=%v", done, voteErr)
		}
		// Stage 2: manager closes chain.
		final, done, voteErr := docs.RecordVote(tx, "run-1", mgr, payloadHash, "approve", "ship", now)
		if voteErr != nil || !done || final.Status != "approved" {
			t.Fatalf("mgr vote: done=%v status=%s err=%v", done, final.Status, voteErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
