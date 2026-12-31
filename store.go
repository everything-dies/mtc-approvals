package approvals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
	"github.com/jackc/pgx/v5"
)

// Store operates within a caller-managed, tenant-scoped PostgreSQL transaction.
type Store struct{}

func tenantScope(ctx context.Context, tx pgx.Tx) error {
	var tenant string
	if err := tx.QueryRow(ctx, `SELECT coalesce(current_setting('app.tenant', true), '')`).Scan(&tenant); err != nil {
		return err
	}
	if tenant == "" || tenant == platform.EveryTenant || tenant == platform.RegionalTenant {
		return fmt.Errorf("a single tenant scope is required")
	}
	return nil
}

func (Store) SavePolicy(ctx context.Context, tx pgx.Tx, p Policy) error {
	if err := tenantScope(ctx, tx); err != nil {
		return err
	}
	if p.ID == "" {
		return fmt.Errorf("policy ID required")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.approval_policies(id,version,name,priority,enabled,spec_json) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (tenant,id) DO UPDATE SET version=EXCLUDED.version,name=EXCLUDED.name,priority=EXCLUDED.priority,enabled=EXCLUDED.enabled,spec_json=EXCLUDED.spec_json,updated_at=now()`, p.ID, p.Version, p.Name, p.Priority, p.Enabled, b)
	return err
}
func (Store) ListPolicies(ctx context.Context, tx pgx.Tx) ([]Policy, error) {
	if err := tenantScope(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT spec_json FROM public.approval_policies ORDER BY priority,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Policy
	for rows.Next() {
		var b []byte
		var p Policy
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.UseNumber()
		if err = decoder.Decode(&p); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}
func (Store) OpenChain(ctx context.Context, tx pgx.Tx, s ChainState) error {
	if err := tenantScope(ctx, tx); err != nil {
		return err
	}
	if s.RunID == "" || s.Status != "pending" || s.CurrentStage != 0 || len(s.Votes) != 0 {
		return fmt.Errorf("invalid new chain")
	}
	if err := s.Spec.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(s.Spec)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.approval_chains(run_id,policy_id,policy_version,payload_hash,initiator_principal,initiator_owner_id,spec_json,current_stage,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, s.RunID, s.PolicyID, s.PolicyVersion, s.PayloadHash, s.InitiatorPrincipal, s.InitiatorOwnerID, b, s.CurrentStage, s.Status)
	return err
}
func readChain(ctx context.Context, tx pgx.Tx, runID string, lock bool) (ChainState, error) {
	if err := tenantScope(ctx, tx); err != nil {
		return ChainState{}, err
	}
	var s ChainState
	var b []byte
	query := `SELECT run_id,policy_id,policy_version,payload_hash,initiator_principal,initiator_owner_id,spec_json,current_stage,status FROM public.approval_chains WHERE run_id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := tx.QueryRow(ctx, query, runID).Scan(&s.RunID, &s.PolicyID, &s.PolicyVersion, &s.PayloadHash, &s.InitiatorPrincipal, &s.InitiatorOwnerID, &b, &s.CurrentStage, &s.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, platform.ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(b, &s.Spec); err != nil {
		return s, err
	}
	rows, err := tx.Query(ctx, `SELECT stage,actor_principal,actor_user_id,actor_owner_id,decision,comment,created_at FROM public.approval_votes WHERE run_id=$1 ORDER BY created_at,actor_principal`, runID)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var v Vote
		if err = rows.Scan(&v.Stage, &v.ActorPrincipal, &v.ActorUserID, &v.ActorOwnerID, &v.Decision, &v.Comment, &v.At); err != nil {
			return s, err
		}
		s.Votes = append(s.Votes, v)
	}
	return s, rows.Err()
}
func (Store) GetChain(ctx context.Context, tx pgx.Tx, runID string) (ChainState, error) {
	return readChain(ctx, tx, runID, false)
}
func (Store) RecordVote(ctx context.Context, tx pgx.Tx, runID string, voter platform.Identity, payloadHash, decision, comment string, at time.Time) (ChainState, bool, error) {
	state, err := readChain(ctx, tx, runID, true)
	if err != nil {
		return ChainState{}, false, err
	}
	next, closed, err := EvaluateVote(state, voter, payloadHash, decision, comment, at)
	if err != nil {
		return state, false, err
	}
	v := next.Votes[len(next.Votes)-1]
	_, err = tx.Exec(ctx, `INSERT INTO public.approval_votes(run_id,stage,actor_principal,actor_user_id,actor_owner_id,decision,comment,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, runID, v.Stage, v.ActorPrincipal, v.ActorUserID, v.ActorOwnerID, v.Decision, v.Comment, v.At)
	if err != nil {
		return state, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE public.approval_chains SET current_stage=$2,status=$3,version=version+1,updated_at=now() WHERE run_id=$1`, runID, next.CurrentStage, next.Status)
	if err != nil {
		return state, false, err
	}
	return next, closed, nil
}
