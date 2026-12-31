package approvals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everything-dies/mechanization-takes-command/platform"
)

var (
	ErrPayloadTampered = errors.New("payload tampered")
	ErrChainClosed     = errors.New("chain closed")
	ErrSelfApproval    = errors.New("self approval")
	ErrAgentDenied     = errors.New("agent denied")
	ErrDelegatedDenied = errors.New("delegated caller denied")
	ErrRoleNotEligible = errors.New("role not eligible")
	ErrDuplicateVoter  = errors.New("duplicate voter")
	ErrInvalidDecision = errors.New("invalid decision")
)

type Vote struct {
	Stage          string    `json:"stage"`
	ActorPrincipal string    `json:"actorPrincipal"`
	ActorUserID    string    `json:"actorUserId"`
	ActorOwnerID   string    `json:"actorOwnerId"`
	Decision       string    `json:"decision"`
	Comment        string    `json:"comment"`
	At             time.Time `json:"at"`
}
type ChainState struct {
	RunID              string    `json:"runId"`
	PolicyID           string    `json:"policyId"`
	PolicyVersion      int       `json:"policyVersion"`
	PayloadHash        string    `json:"payloadHash"`
	InitiatorPrincipal string    `json:"initiatorPrincipal"`
	InitiatorOwnerID   string    `json:"initiatorOwnerId"`
	Spec               ChainSpec `json:"spec"`
	CurrentStage       int       `json:"currentStage"`
	Status             string    `json:"status"`
	Votes              []Vote    `json:"votes"`
}

func CanonicalPayloadHash(payload any) (string, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
func cloneSpec(s ChainSpec) ChainSpec {
	s.Stages = append([]StageSpec(nil), s.Stages...)
	for i := range s.Stages {
		s.Stages[i].AllowedRoles = append([]string(nil), s.Stages[i].AllowedRoles...)
	}
	return s
}
func Open(runID string, match Match, payloadHash string, initiator platform.Identity) (ChainState, error) {
	if err := match.Chain.Validate(); err != nil {
		return ChainState{}, err
	}
	if runID == "" || payloadHash == "" || initiator.Principal() == "" {
		return ChainState{}, fmt.Errorf("run ID, payload hash and initiator are required")
	}
	return ChainState{RunID: runID, PolicyID: match.PolicyID, PolicyVersion: match.PolicyVersion, PayloadHash: payloadHash, InitiatorPrincipal: initiator.Principal(), InitiatorOwnerID: initiator.OwnerID, Spec: cloneSpec(match.Chain), Status: "pending"}, nil
}
func EvaluateVote(state ChainState, voter platform.Identity, payloadHash, decision, comment string, at time.Time) (ChainState, bool, error) {
	if state.Status != "pending" {
		return state, false, ErrChainClosed
	}
	if payloadHash != state.PayloadHash {
		return state, false, ErrPayloadTampered
	}
	if decision != "approve" && decision != "reject" {
		return state, false, ErrInvalidDecision
	}
	if state.Spec.DenyDelegated && voter.IsDelegated() {
		return state, false, ErrDelegatedDenied
	}
	if state.Spec.DenyAgents && voter.IsAgent() {
		return state, false, ErrAgentDenied
	}
	principal := voter.Principal()
	if principal == "" {
		return state, false, fmt.Errorf("empty voter principal")
	}
	if state.Spec.DistinctFromInitiator && (principal == state.InitiatorPrincipal || (voter.IsAgent() && voter.OwnerID != "" && (voter.OwnerID == state.InitiatorPrincipal || voter.OwnerID == state.InitiatorOwnerID)) || (voter.IsDelegated() && (voter.Delegation.ImpersonatorID == state.InitiatorPrincipal || voter.UserID == state.InitiatorPrincipal))) {
		return state, false, ErrSelfApproval
	}
	for _, v := range state.Votes {
		if v.ActorPrincipal == principal || (voter.UserID != "" && v.ActorUserID == voter.UserID) {
			return state, false, ErrDuplicateVoter
		}
	}
	if state.CurrentStage < 0 || state.CurrentStage >= len(state.Spec.Stages) {
		return state, false, fmt.Errorf("invalid current stage")
	}
	stage := state.Spec.Stages[state.CurrentStage]
	eligible := false
	for _, role := range stage.AllowedRoles {
		if voter.Has(role) {
			eligible = true
			break
		}
	}
	if !eligible {
		return state, false, ErrRoleNotEligible
	}
	state.Votes = append(append([]Vote(nil), state.Votes...), Vote{stage.Name, principal, voter.UserID, voter.OwnerID, decision, comment, at})
	if decision == "reject" {
		state.Status = "rejected"
		return state, true, nil
	}
	count := 0
	for _, v := range state.Votes {
		if v.Stage == stage.Name && v.Decision == "approve" {
			count++
		}
	}
	if count >= stage.Required {
		state.CurrentStage++
		if state.CurrentStage == len(state.Spec.Stages) {
			state.Status = "approved"
			return state, true, nil
		}
	}
	return state, false, nil
}
