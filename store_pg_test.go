package approvals

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
	"github.com/everything-dies/mechanization-takes-command/platform/storetest"
	"github.com/everything-dies/mtc-approvals/migrations"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { storetest.Run(m, migrations.Files) }
func TestStorePostgres(t *testing.T) {
	pool := storetest.New(t)
	ctx := context.Background()
	store := Store{}
	tenant := func(name string, work func(pgx.Tx) error) {
		t.Helper()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant',$1,true)`, name); err != nil {
				return err
			}
			return work(tx)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	tenant("*", func(tx pgx.Tx) error {
		if _, err := store.ListPolicies(ctx, tx); err == nil {
			t.Fatal("all-tenant scope accepted")
		}
		return nil
	})
	spec := ChainSpec{DistinctFromInitiator: true, Stages: []StageSpec{stage("accounts", "accountant", 2), stage("manager", "manager", 1), stage("chief", "chief", 1)}}
	p := Policy{ID: "p", Version: 1, Enabled: true, Chain: spec}
	s, err := Open("run", Match{PolicyID: p.ID, PolicyVersion: 1, Chain: spec}, "hash", platform.Identity{UserID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	tenant("one", func(tx pgx.Tx) error {
		if err := store.SavePolicy(ctx, tx, p); err != nil {
			return err
		}
		return store.OpenChain(ctx, tx, s)
	})
	tenant("two", func(tx pgx.Tx) error {
		_, err := store.GetChain(ctx, tx, "run")
		if !errors.Is(err, platform.ErrNotFound) {
			t.Fatalf("cross-tenant read: %v", err)
		}
		policies, err := store.ListPolicies(ctx, tx)
		if err == nil && len(policies) != 0 {
			t.Fatal("cross-tenant policy read")
		}
		return err
	})
	for _, v := range []platform.Identity{{UserID: "a", Roles: []string{"accountant"}}, {UserID: "b", Roles: []string{"accountant"}}, {UserID: "c", Roles: []string{"manager"}}, {UserID: "d", Roles: []string{"chief"}}} {
		tenant("one", func(tx pgx.Tx) error {
			state, _, err := store.RecordVote(ctx, tx, "run", v, "hash", "approve", "", time.Now())
			s = state
			return err
		})
	}
	if s.Status != "approved" || len(s.Votes) != 4 {
		t.Fatalf("chain: %+v", s)
	}
	tenant("one", func(tx pgx.Tx) error {
		var force int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE oid IN ('public.approval_policies'::regclass,'public.approval_chains'::regclass,'public.approval_votes'::regclass) AND relrowsecurity AND relforcerowsecurity`).Scan(&force)
		if err != nil {
			return err
		}
		if force != 3 {
			t.Fatal("RLS not forced")
		}
		return nil
	})
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant','one',true)`); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.approval_votes (run_id,stage,actor_principal,actor_user_id,actor_owner_id,decision,comment,created_at) VALUES ('run','accounts','a','a','','approve','',now())`)
	if err == nil {
		t.Fatal("duplicate principal accepted")
	}
}
