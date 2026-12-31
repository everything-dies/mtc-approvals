-------------------------- MODULE ApprovalQuorum --------------------------
EXTENDS Naturals, FiniteSets, TLC

\* A bounded chain with two stages and three eligible voters. The initiator,
\* their agent and their delegate are included as denied identities.
Actors == {"a", "b", "c", "initiator", "agent", "delegate", "wrongRole"}
Initiator == "initiator"
Principal(a) == IF a = "agent" THEN "agent:owner-agent"
                ELSE IF a = "delegate" THEN "delegate:initiator as other" ELSE a
User(a) == IF a = "delegate" THEN "other" ELSE a
Owner(a) == IF a = "agent" THEN Initiator ELSE ""
Delegator(a) == IF a = "delegate" THEN Initiator ELSE ""
Roles(a) == IF a = "wrongRole" THEN {} ELSE {"reviewer"}
AllowedRoles(s) == {"reviewer"}
Eligible(a, s) == /\ Principal(a) # Initiator /\ Owner(a) # Initiator
                  /\ Delegator(a) # Initiator /\ User(a) # Initiator
                  /\ Roles(a) \cap AllowedRoles(s) # {}
Stages == 0..1
Required(s) == IF s = 0 THEN 2 ELSE 1
VARIABLES currentStage, status, votes
vars == <<currentStage, status, votes>>

Init == /\ currentStage = 0 /\ status = "pending" /\ votes = {}

Vote(a, decision) ==
  /\ status = "pending" /\ Eligible(a, currentStage)
  /\ ~\E v \in votes: v.actor = a
  /\ decision \in {"approve", "reject"}
  /\ votes' = votes \cup {[actor |-> a, stage |-> currentStage, decision |-> decision]}
  /\ IF decision = "reject"
        THEN /\ status' = "rejected" /\ UNCHANGED currentStage
     ELSE IF Cardinality({v \in votes': v.stage = currentStage /\ v.decision = "approve"}) >= Required(currentStage)
        THEN /\ currentStage' = currentStage + 1
             /\ status' = IF currentStage' = 2 THEN "approved" ELSE "pending"
        ELSE UNCHANGED <<currentStage, status>>

Next == \E a \in Actors, decision \in {"approve", "reject"}: Vote(a, decision)
TypeOK == /\ currentStage \in 0..2 /\ status \in {"pending", "approved", "rejected"}
          /\ votes \subseteq [actor: Actors, stage: Stages, decision: {"approve", "reject"}]
NoSelfApproval == \A v \in votes: Eligible(v.actor, v.stage)
NoDuplicateActorVotePerStage == \A v, w \in votes: v.actor = w.actor => v = w
ApprovedRequiresAllStagesMet == status = "approved" =>
  \A s \in Stages: Cardinality({v \in votes: v.stage = s /\ v.decision = "approve"}) >= Required(s)
QuorumMonotonicity == votes \subseteq votes'
StageNeverRegressesOrSkips == currentStage' \in {currentStage, currentStage + 1}
TerminalImmutability == status # "pending" => UNCHANGED vars
RejectedOrCanceledStopsProgress == status = "rejected" => UNCHANGED vars
QuorumMonotonicityProperty == [][QuorumMonotonicity]_vars
StageNeverRegressesOrSkipsProperty == [][StageNeverRegressesOrSkips]_vars
TerminalImmutabilityProperty == [][TerminalImmutability]_vars
RejectedOrCanceledStopsProgressProperty == [][RejectedOrCanceledStopsProgress]_vars
Spec == Init /\ [][Next]_vars
=============================================================================
