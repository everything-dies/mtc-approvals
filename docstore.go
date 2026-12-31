package approvals

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
)

const (
	docPolicyTable = "approval_policies"
	docChainTable  = "approval_chains"
)

// DocumentStore persists approval policies and multi-stage chains directly inside
// mtc's tenant-scoped platform.Tx (env.Tx) with optimistic concurrency control.
type DocumentStore struct{}

// SavePolicy validates and saves a tenant-scoped approval policy inside tx.
func (DocumentStore) SavePolicy(tx platform.Tx, p Policy) error {
	if p.ID == "" {
		return fmt.Errorf("policy ID required")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := tx.Put(docPolicyTable, p.ID, p, platform.Any)
	return err
}

// ListPolicies returns all policies for the active tenant sorted deterministically by (Priority, ID).
func (DocumentStore) ListPolicies(tx platform.ReadTx) ([]Policy, error) {
	var policies []Policy
	err := tx.Scan(docPolicyTable, "", func(_ string, raw json.RawMessage) bool {
		var p Policy
		if unmarshalErr := json.Unmarshal(raw, &p); unmarshalErr == nil {
			policies = append(policies, p)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(policies, func(i, j int) bool {
		if policies[i].Priority != policies[j].Priority {
			return policies[i].Priority < policies[j].Priority
		}
		return policies[i].ID < policies[j].ID
	})
	return policies, nil
}

// OpenChain persists a newly opened approval chain with platform.Absent so duplicate run IDs fail closed.
func (DocumentStore) OpenChain(tx platform.Tx, state ChainState) error {
	if state.RunID == "" || state.Status != "pending" || state.CurrentStage != 0 || len(state.Votes) != 0 {
		return fmt.Errorf("invalid new chain")
	}
	if err := state.Spec.Validate(); err != nil {
		return err
	}
	_, err := tx.Put(docChainTable, state.RunID, state, platform.Absent)
	return err
}

// GetChain reads the current approval chain state from tx.
func (DocumentStore) GetChain(tx platform.ReadTx, runID string) (ChainState, error) {
	var state ChainState
	if _, err := tx.Get(docChainTable, runID, &state); err != nil {
		return ChainState{}, err
	}
	return state, nil
}

// RecordVote evaluates voter's decision against the current chain state and commits
// using optimistic concurrency (expected version) inside tx.
func (DocumentStore) RecordVote(tx platform.Tx, runID string, voter platform.Identity, payloadHash, decision, comment string, at time.Time) (ChainState, bool, error) {
	var current ChainState
	version, err := tx.Get(docChainTable, runID, &current)
	if err != nil {
		return ChainState{}, false, err
	}
	next, completed, err := EvaluateVote(current, voter, payloadHash, decision, comment, at)
	if err != nil {
		return ChainState{}, false, err
	}
	if _, err = tx.Put(docChainTable, runID, next, version); err != nil {
		return ChainState{}, false, err
	}
	return next, completed, nil
}
