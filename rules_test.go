package approvals

import (
	"math"
	"testing"
	"time"
)

func RuleInitiatorCannotSelfApprove(user string) bool {
	if user == "" {
		return true
	}
	spec := ChainSpec{DistinctFromInitiator: true, Stages: []StageSpec{{Name: "review", Required: 1, AllowedRoles: []string{"reviewer"}}}}
	state, err := Open("run", Match{Chain: spec}, "hash", ruleIdentity(user))
	if err != nil {
		return false
	}
	next, closed, err := EvaluateVote(state, ruleIdentity(user), "hash", "approve", "", time.Time{})
	return err == ErrSelfApproval && !closed && next.Status == "pending" && len(next.Votes) == 0
}

func RuleStageQuorum(quorum uint8, approvals uint8) bool {
	if quorum == 0 || approvals >= quorum {
		return true
	}
	spec := ChainSpec{Stages: []StageSpec{{Name: "review", Required: int(quorum), AllowedRoles: []string{"reviewer"}}}}
	state, err := Open("run", Match{Chain: spec}, "hash", ruleIdentity("initiator"))
	if err != nil {
		return false
	}
	for i := 0; i < int(approvals); i++ {
		state.Votes = append(state.Votes, Vote{Stage: "review", ActorPrincipal: string(rune(i + 1)), Decision: "approve"})
	}
	if approvals == 0 {
		return state.Status == "pending"
	}
	state.Votes = state.Votes[:len(state.Votes)-1]
	next, closed, err := EvaluateVote(state, ruleIdentity("voter"), "hash", "approve", "", time.Time{})
	return err == nil && !closed && next.Status == "pending" && next.CurrentStage == 0
}

func RulePredicateNumericBoundaries(a, b int64) bool {
	for _, c := range []struct {
		op   string
		want bool
	}{
		{">", a > b}, {">=", a >= b}, {"<", a < b}, {"<=", a <= b}, {"==", a == b}, {"!=", a != b},
	} {
		got, _, err := evaluate(Condition{Field: "n", Op: c.op, Value: b}, map[string]any{"n": a})
		if err != nil || got != c.want {
			return false
		}
	}
	return true
}

func TestRules(t *testing.T) {
	if !RuleInitiatorCannotSelfApprove("initiator") {
		t.Fatal("initiator approved their own run")
	}
	for _, quorum := range []uint8{1, 2, 255} {
		for approvals := uint8(0); approvals < quorum; approvals++ {
			if !RuleStageQuorum(quorum, approvals) {
				t.Fatalf("quorum %d, approvals %d", quorum, approvals)
			}
		}
	}
	for _, a := range []int64{math.MinInt64, -1, 0, 1, math.MaxInt64} {
		for _, b := range []int64{math.MinInt64, -1, 0, 1, math.MaxInt64} {
			if !RulePredicateNumericBoundaries(a, b) {
				t.Fatalf("numeric comparison %d, %d", a, b)
			}
		}
	}
}
