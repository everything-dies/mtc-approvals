package approvals

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
	"github.com/everything-dies/mechanization-takes-command/platform/storetest"
	"github.com/jackc/pgx/v5"
)

// A vote is zero when absent, otherwise stage and decision encoded as 1..4.
type quorumState struct {
	stage  uint8
	status uint8
	votes  [3]uint8
}
type quorumEvent struct {
	actor  uint8
	reject bool
}
type quorumStep struct {
	event quorumEvent
	state quorumState
}

func quorumNext(s quorumState) []quorumStep {
	var out []quorumStep
	if s.status != 0 {
		return out
	}
	for a := uint8(0); a < 3; a++ {
		if s.votes[a] != 0 {
			continue
		}
		for _, reject := range []bool{false, true} {
			n := s
			n.votes[a] = 1 + 2*s.stage
			if reject {
				n.votes[a]++
				n.status = 2
			} else {
				count := 0
				for _, v := range n.votes {
					if v == 1+2*s.stage {
						count++
					}
				}
				required := 2
				if s.stage == 1 {
					required = 1
				}
				if count >= required {
					n.stage++
					if n.stage == 2 {
						n.status = 1
					}
				}
			}
			out = append(out, quorumStep{quorumEvent{a, reject}, n})
		}
	}
	return out
}
func quorumInvariant(s quorumState) error {
	if s.stage > 2 || s.status > 2 {
		return fmt.Errorf("invalid state: %+v", s)
	}
	var counts [2]int
	rejected := 0
	for _, v := range s.votes {
		if v > 4 {
			return fmt.Errorf("invalid vote: %+v", s)
		}
		if v > 0 {
			if v%2 == 1 {
				counts[(v-1)/2]++
			} else {
				rejected++
			}
		}
	}
	if s.stage > 0 && counts[0] < 2 || s.stage == 2 && counts[1] < 1 || s.status == 1 && s.stage != 2 || s.status == 2 && rejected != 1 || s.status != 2 && rejected != 0 || s.status == 0 && s.stage == 2 {
		return fmt.Errorf("invalid quorum: %+v", s)
	}
	return nil
}
func TestApprovalQuorumExhaustiveModel(t *testing.T) {
	initial := quorumState{}
	seen := map[quorumState]bool{initial: true}
	queue := []quorumState{initial}
	transitions := 0
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		if err := quorumInvariant(s); err != nil {
			t.Fatal(err)
		}
		chain := quorumChain(t, "model")
		chain.CurrentStage = int(s.stage)
		if s.status == 1 {
			chain.Status = "approved"
		} else if s.status == 2 {
			chain.Status = "rejected"
		}
		for i, v := range s.votes {
			if v == 0 {
				continue
			}
			name := "first"
			if v > 2 {
				name = "second"
			}
			decision := "approve"
			if v%2 == 0 {
				decision = "reject"
			}
			actor := string(rune('a' + i))
			chain.Votes = append(chain.Votes, Vote{Stage: name, ActorPrincipal: actor, ActorUserID: actor, Decision: decision})
		}
		for actor := uint8(0); actor < 3; actor++ {
			for _, reject := range []bool{false, true} {
				decision := "approve"
				if reject {
					decision = "reject"
				}
				next, _, err := EvaluateVote(chain, quorumVoter(string(rune('a'+actor))), "hash", decision, "", time.Time{})
				var expected *quorumState
				for _, step := range quorumNext(s) {
					if step.event == (quorumEvent{actor, reject}) {
						state := step.state
						expected = &state
					}
				}
				if expected == nil {
					if err == nil {
						t.Fatalf("unexpected vote: %+v actor %d decision %s", s, actor, decision)
					}
					continue
				}
				if err != nil {
					t.Fatalf("vote rejected: %+v actor %d decision %s: %v", s, actor, decision, err)
				}
				got, err := quorumFromChain(next)
				if err != nil || got != *expected {
					t.Fatalf("engine differs: %+v -> %+v, want %+v (%v)", s, got, *expected, err)
				}
			}
		}
		for _, step := range quorumNext(s) {
			transitions++
			n := step.state
			if n.stage < s.stage || n.stage > s.stage+1 {
				t.Fatalf("invalid stage: %+v -> %+v", s, n)
			}
			for i, v := range s.votes {
				if v != 0 && n.votes[i] != v {
					t.Fatalf("vote changed: %+v -> %+v", s, n)
				}
			}
			if err := quorumInvariant(n); err != nil {
				t.Fatal(err)
			}
			if !seen[n] {
				seen[n] = true
				queue = append(queue, n)
			}
		}
	}
	if len(seen) != 22 || transitions != 24 {
		t.Fatalf("unexpected model size: %d states, %d transitions", len(seen), transitions)
	}
	t.Logf("reachable states: %d; transitions: %d", len(seen), transitions)
}

func quorumReachable(from, target quorumState, remaining int) bool {
	if from == target {
		return true
	}
	if remaining == 0 {
		return false
	}
	for _, step := range quorumNext(from) {
		if quorumReachable(step.state, target, remaining-1) {
			return true
		}
	}
	return false
}
func quorumFromChain(s ChainState) (quorumState, error) {
	var q quorumState
	q.stage = uint8(s.CurrentStage)
	switch s.Status {
	case "pending":
	case "approved":
		q.status = 1
	case "rejected":
		q.status = 2
	default:
		return q, fmt.Errorf("invalid status %q", s.Status)
	}
	for _, v := range s.Votes {
		if len(v.ActorPrincipal) != 1 || v.ActorPrincipal[0] < 'a' || v.ActorPrincipal[0] > 'c' {
			return q, fmt.Errorf("invalid actor %q", v.ActorPrincipal)
		}
		i := v.ActorPrincipal[0] - 'a'
		if q.votes[i] != 0 {
			return q, fmt.Errorf("duplicate voter")
		}
		switch v.Stage {
		case "first":
			q.votes[i] = 1
		case "second":
			q.votes[i] = 3
		default:
			return q, fmt.Errorf("invalid stage")
		}
		switch v.Decision {
		case "approve":
		case "reject":
			q.votes[i]++
		default:
			return q, fmt.Errorf("invalid decision")
		}
	}
	return q, quorumInvariant(q)
}
func assertQuorumTrace(t *testing.T, before, after ChainState) {
	t.Helper()
	a, err := quorumFromChain(before)
	if err != nil {
		t.Fatal(err)
	}
	b, err := quorumFromChain(after)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		return
	}
	for _, step := range quorumNext(a) {
		if step.state == b {
			return
		}
	}
	t.Fatalf("invalid model transition: %+v -> %+v", a, b)
}
func quorumChain(t *testing.T, id string) ChainState {
	t.Helper()
	s, err := Open(id, Match{Chain: ChainSpec{DistinctFromInitiator: true, Stages: []StageSpec{stage("first", "r", 2), stage("second", "r", 1)}}}, "hash", platform.Identity{UserID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func quorumVoter(a string) platform.Identity {
	return platform.Identity{UserID: a, Roles: []string{"r"}}
}
func TestApprovalQuorumDocumentTrace(t *testing.T) {
	tx := newMemTx()
	store := DocumentStore{}
	s := quorumChain(t, "trace")
	if err := store.OpenChain(tx, s); err != nil {
		t.Fatal(err)
	}
	for _, voter := range []platform.Identity{
		quorumVoter("owner"),
		{AgentID: "owner-agent", OwnerID: "owner", Roles: []string{"r"}},
		{AgentID: "owner-agent", OwnerID: "owner", UserID: "other", Delegation: &platform.Delegation{ImpersonatorID: "owner"}, Roles: []string{"r"}},
		{UserID: "other", Delegation: &platform.Delegation{ImpersonatorID: "owner"}, Roles: []string{"r"}},
	} {
		if _, _, err := store.RecordVote(tx, s.RunID, voter, "hash", "approve", "", time.Now()); !errors.Is(err, ErrSelfApproval) {
			t.Fatalf("self approval: %v", err)
		}
		got, err := store.GetChain(tx, s.RunID)
		if err != nil {
			t.Fatal(err)
		}
		assertQuorumTrace(t, s, got)
	}
	for _, a := range []string{"a", "b", "c"} {
		n, _, err := store.RecordVote(tx, s.RunID, quorumVoter(a), "hash", "approve", "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		assertQuorumTrace(t, s, n)
		s = n
	}
	got, err := store.GetChain(tx, s.RunID)
	if err != nil {
		t.Fatal(err)
	}
	assertQuorumTrace(t, s, got)
	if _, _, err := store.RecordVote(tx, s.RunID, quorumVoter("a"), "hash", "reject", "", time.Now()); !errors.Is(err, ErrChainClosed) {
		t.Fatalf("terminal vote: %v", err)
	}
	got, err = store.GetChain(tx, s.RunID)
	if err != nil {
		t.Fatal(err)
	}
	assertQuorumTrace(t, s, got)
}

type lockedMemTx struct {
	*memTx
	mu sync.Mutex
}

func (tx *lockedMemTx) Get(table, key string, value any) (int64, error) {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	return tx.memTx.Get(table, key, value)
}
func (tx *lockedMemTx) Put(table, key string, value any, expected int64) (int64, error) {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	return tx.memTx.Put(table, key, value, expected)
}
func TestApprovalQuorumDocumentRace(t *testing.T) {
	for _, tc := range []struct {
		actors    [2]string
		decisions [2]string
	}{
		{[2]string{"a", "b"}, [2]string{"approve", "approve"}},
		{[2]string{"a", "b"}, [2]string{"approve", "reject"}},
		{[2]string{"a", "a"}, [2]string{"approve", "approve"}},
	} {
		tx := &lockedMemTx{memTx: newMemTx()}
		store := DocumentStore{}
		s := quorumChain(t, "race")
		if err := store.OpenChain(tx, s); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		for i := range tc.actors {
			go func(i int) {
				<-start
				_, _, err := store.RecordVote(tx, s.RunID, quorumVoter(tc.actors[i]), "hash", tc.decisions[i], "", time.Now())
				results <- err
			}(i)
		}
		close(start)
		successes := 0
		for i := 0; i < 2; i++ {
			err := <-results
			if err == nil {
				successes++
			} else if !errors.Is(err, platform.ErrConflict) && !errors.Is(err, ErrDuplicateVoter) && !errors.Is(err, ErrChainClosed) {
				t.Fatal(err)
			}
		}
		got, err := store.GetChain(tx, s.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if successes != len(got.Votes) {
			t.Fatalf("committed votes: %d, successes: %d", len(got.Votes), successes)
		}
		target, err := quorumFromChain(got)
		if err != nil {
			t.Fatal(err)
		}
		matched := false
		for _, a := range quorumNext(quorumState{}) {
			if successes == 1 && a.state == target {
				matched = true
			}
			for _, b := range quorumNext(a.state) {
				if successes == 2 && b.state == target {
					matched = true
				}
			}
		}
		if !matched {
			t.Fatalf("unmodeled document race: %+v", got)
		}
	}
}
func TestApprovalQuorumPostgresTrace(t *testing.T) {
	if os.Getenv("STORETEST_DATABASE_URL") == "" {
		t.Skip("STORETEST_DATABASE_URL is unset")
	}
	pool := storetest.New(t)
	ctx := context.Background()
	store := Store{}
	tenant := fmt.Sprintf("model-%d", time.Now().UnixNano())
	run := func(fn func(pgx.Tx) error) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant',$1,true)`, tenant); err != nil {
				return err
			}
			return fn(tx)
		})
	}
	for caseIndex, decisions := range [][2]string{{"approve", "approve"}, {"approve", "reject"}, {"approve", "approve"}} {
		id := fmt.Sprintf("run-%d-%d", time.Now().UnixNano(), len(decisions))
		s := quorumChain(t, id)
		if err := run(func(tx pgx.Tx) error { return store.OpenChain(ctx, tx, s) }); err != nil {
			t.Fatal(err)
		}
		for _, voter := range []platform.Identity{
			quorumVoter("owner"),
			{AgentID: "owner-agent", OwnerID: "owner", Roles: []string{"r"}},
			{AgentID: "owner-agent", OwnerID: "owner", UserID: "other", Delegation: &platform.Delegation{ImpersonatorID: "owner"}, Roles: []string{"r"}},
			{UserID: "other", Delegation: &platform.Delegation{ImpersonatorID: "owner"}, Roles: []string{"r"}},
		} {
			err := run(func(tx pgx.Tx) error {
				_, _, err := store.RecordVote(ctx, tx, id, voter, "hash", "approve", "", time.Now())
				return err
			})
			if !errors.Is(err, ErrSelfApproval) {
				t.Fatalf("self approval: %v", err)
			}
		}
		var wg sync.WaitGroup
		type result struct {
			state ChainState
			err   error
		}
		errs := make(chan result, 2)
		start := make(chan struct{})
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				actor := string(rune('a' + i))
				if caseIndex == 2 {
					actor = "a"
				}
				var state ChainState
				err := run(func(tx pgx.Tx) error {
					var err error
					state, _, err = store.RecordVote(ctx, tx, id, quorumVoter(actor), "hash", decisions[i], "", time.Now())
					return err
				})
				errs <- result{state, err}
			}(i)
		}
		close(start)
		wg.Wait()
		close(errs)
		successes := 0
		var observed []quorumState
		for result := range errs {
			err := result.err
			if err == nil {
				successes++
			}
			if err != nil && !errors.Is(err, ErrChainClosed) && !(caseIndex == 2 && errors.Is(err, ErrDuplicateVoter)) {
				t.Fatal(err)
			}
			state, err := quorumFromChain(result.state)
			if err != nil {
				t.Fatal(err)
			}
			observed = append(observed, state)
		}
		var got ChainState
		if err := run(func(tx pgx.Tx) error { var err error; got, err = store.GetChain(ctx, tx, id); return err }); err != nil {
			t.Fatal(err)
		}
		if successes != len(got.Votes) {
			t.Fatalf("committed votes: %d, successes: %d", len(got.Votes), successes)
		}
		target, err := quorumFromChain(got)
		if err != nil {
			t.Fatal(err)
		}
		possible := false
		for _, a := range quorumNext(quorumState{}) {
			if a.state == target {
				possible = true
			}
			for _, b := range quorumNext(a.state) {
				if b.state == target {
					possible = true
				}
			}
		}
		if !possible {
			t.Fatalf("unmodeled race outcome: %+v", got)
		}
		for _, state := range observed {
			if !quorumReachable(quorumState{}, state, 2) || !quorumReachable(state, target, 2) {
				t.Fatalf("unmodeled observed state: %+v -> %+v", state, target)
			}
		}
		for _, actor := range []string{"a", "b", "c"} {
			if got.Status != "pending" {
				break
			}
			voted := false
			for _, vote := range got.Votes {
				if vote.ActorPrincipal == actor {
					voted = true
				}
			}
			if voted {
				continue
			}
			before := got
			err := run(func(tx pgx.Tx) error {
				var err error
				got, _, err = store.RecordVote(ctx, tx, id, quorumVoter(actor), "hash", "approve", "", time.Now())
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			assertQuorumTrace(t, before, got)
		}
		before := got
		err = run(func(tx pgx.Tx) error {
			_, _, err := store.RecordVote(ctx, tx, id, quorumVoter("c"), "hash", "reject", "", time.Now())
			return err
		})
		if !errors.Is(err, ErrChainClosed) {
			t.Fatalf("terminal vote: %v", err)
		}
		if err = run(func(tx pgx.Tx) error { var err error; got, err = store.GetChain(ctx, tx, id); return err }); err != nil {
			t.Fatal(err)
		}
		assertQuorumTrace(t, before, got)
	}
}
