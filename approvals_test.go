package approvals

import (
	"errors"
	"testing"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
)

func stage(name, role string, n int) StageSpec {
	return StageSpec{Name: name, Required: n, AllowedRoles: []string{role}}
}
func ruleIdentity(user string) platform.Identity {
	return platform.Identity{UserID: user, Roles: []string{"reviewer"}}
}
func TestPolicyResolution(t *testing.T) {
	policies := []Policy{
		{ID: "high", Enabled: true, Priority: 3, When: []Condition{{"amount", ">=", 50000}}, Chain: ChainSpec{Stages: []StageSpec{stage("accounts", "accountant", 2), stage("manager", "manager", 1), stage("chief", "chief", 1)}}},
		{ID: "medium", Enabled: true, Priority: 2, When: []Condition{{"amount", ">=", 5000}, {"amount", "<", 50000}}, Chain: ChainSpec{Stages: []StageSpec{stage("accounts", "accountant", 1), stage("manager", "manager", 1)}}},
		{ID: "low", Enabled: true, Priority: 1, When: []Condition{{"amount", "<", 5000}}, Chain: ChainSpec{Stages: []StageSpec{stage("manager", "manager", 1)}}},
		{ID: "mandate", Enabled: true, Priority: 0, When: []Condition{{"kind", "in", []string{"mandate"}}}, Chain: ChainSpec{Stages: []StageSpec{stage("review", "reviewer", 1), stage("confirm", "approver", 1)}}},
	}
	for _, tt := range []struct {
		facts map[string]any
		want  string
	}{{map[string]any{"amount": 4999}, "low"}, {map[string]any{"amount": int64(5000)}, "medium"}, {map[string]any{"amount": float64(50000)}, "high"}, {map[string]any{"kind": "mandate"}, "mandate"}} {
		m, ok, err := Resolve(policies, tt.facts)
		if err != nil || !ok || m.PolicyID != tt.want {
			t.Fatalf("resolve: %+v %v %v", m, ok, err)
		}
	}
	bad := policies[0]
	bad.Chain.Stages = append(bad.Chain.Stages, bad.Chain.Stages[0])
	if bad.Validate() == nil {
		t.Fatal("duplicate stage accepted")
	}
	if (Condition{Field: "x", Op: "eval"}).Validate() == nil {
		t.Fatal("invalid operator accepted")
	}
}
func TestSimulate(t *testing.T) {
	p := []Policy{{ID: "b", Enabled: true, Priority: 1, When: []Condition{{"x", "==", true}}, Chain: ChainSpec{Stages: []StageSpec{stage("x", "r", 1)}}}, {ID: "a", Enabled: true, Priority: 1, When: []Condition{{"x", "==", false}}, Chain: ChainSpec{Stages: []StageSpec{stage("x", "r", 1)}}}}
	s, err := Simulate(p, map[string]any{"x": true})
	if err != nil || len(s.Evaluations) != 2 || s.Evaluations[0].PolicyID != "a" || s.Evaluations[0].Matched || s.Match == nil || s.Match.PolicyID != "b" {
		t.Fatalf("simulation: %+v %v", s, err)
	}
}
func TestChain(t *testing.T) {
	spec := ChainSpec{DistinctFromInitiator: true, Stages: []StageSpec{stage("first", "a", 2), stage("second", "b", 1)}}
	s, err := Open("run", Match{PolicyID: "p", PolicyVersion: 1, Chain: spec}, "hash", platform.Identity{UserID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	spec.Stages[0].AllowedRoles[0] = "changed"
	if s.Spec.Stages[0].AllowedRoles[0] != "a" {
		t.Fatal("snapshot changed")
	}
	now := time.Now()
	v := platform.Identity{UserID: "v", Roles: []string{"a"}}
	for _, tt := range []struct {
		name           string
		state          ChainState
		voter          platform.Identity
		hash, decision string
		want           error
	}{{"tamper", s, v, "other", "approve", ErrPayloadTampered}, {"self", s, platform.Identity{UserID: "owner"}, "hash", "approve", ErrSelfApproval}, {"agent", s, platform.Identity{AgentID: "x", OwnerID: "owner"}, "hash", "approve", ErrSelfApproval}, {"role", s, platform.Identity{UserID: "x", Roles: []string{"b"}}, "hash", "approve", ErrRoleNotEligible}, {"decision", s, v, "hash", "maybe", ErrInvalidDecision}} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := EvaluateVote(tt.state, tt.voter, tt.hash, tt.decision, "", now)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v want %v", err, tt.want)
			}
		})
	}
	denied := s
	denied.Spec.DenyDelegated = true
	_, _, err = EvaluateVote(denied, platform.Identity{UserID: "x", Delegation: &platform.Delegation{ImpersonatorID: "y"}}, "hash", "approve", "", now)
	if !errors.Is(err, ErrDelegatedDenied) {
		t.Fatal(err)
	}
	s, closed, err := EvaluateVote(s, v, "hash", "approve", "", now)
	if err != nil || closed {
		t.Fatal(err)
	}
	_, _, err = EvaluateVote(s, v, "hash", "approve", "", now)
	if !errors.Is(err, ErrDuplicateVoter) {
		t.Fatal(err)
	}
	s, closed, err = EvaluateVote(s, platform.Identity{UserID: "w", Roles: []string{"a"}}, "hash", "approve", "", now)
	if err != nil || closed || s.CurrentStage != 1 {
		t.Fatal(s, err)
	}
	s, closed, err = EvaluateVote(s, platform.Identity{UserID: "z", Roles: []string{"b"}}, "hash", "reject", "", now)
	if err != nil || !closed || s.Status != "rejected" {
		t.Fatal(s, err)
	}
	_, _, err = EvaluateVote(s, v, "hash", "approve", "", now)
	if !errors.Is(err, ErrChainClosed) {
		t.Fatal(err)
	}
}

func TestEngineDenialsAndApproval(t *testing.T) {
	spec := ChainSpec{DistinctFromInitiator: true, Stages: []StageSpec{stage("one", "r", 1), stage("two", "r", 1)}}
	state, err := Open("r", Match{Chain: spec}, "hash", platform.Identity{UserID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	denied := state
	denied.Spec.DenyAgents = true
	_, _, err = EvaluateVote(denied, platform.Identity{AgentID: "agent", Roles: []string{"r"}}, "hash", "approve", "", time.Now())
	if !errors.Is(err, ErrAgentDenied) {
		t.Fatal(err)
	}
	_, _, err = EvaluateVote(state, platform.Identity{UserID: "other", Delegation: &platform.Delegation{ImpersonatorID: "owner"}, Roles: []string{"r"}}, "hash", "approve", "", time.Now())
	if !errors.Is(err, ErrSelfApproval) {
		t.Fatal(err)
	}
	state, _, err = EvaluateVote(state, platform.Identity{UserID: "a", Roles: []string{"r"}}, "hash", "approve", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	state, closed, err := EvaluateVote(state, platform.Identity{UserID: "b", Roles: []string{"r"}}, "hash", "approve", "", time.Now())
	if err != nil || !closed || state.Status != "approved" {
		t.Fatalf("state: %+v, error: %v", state, err)
	}
}
