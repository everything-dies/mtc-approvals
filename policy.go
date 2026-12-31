package approvals

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"sort"
)

type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}
type StageSpec struct {
	Name         string   `json:"name"`
	Required     int      `json:"required"`
	AllowedRoles []string `json:"allowedRoles"`
}
type ChainSpec struct {
	DistinctFromInitiator bool        `json:"distinctFromInitiator"`
	DenyAgents            bool        `json:"denyAgents"`
	DenyDelegated         bool        `json:"denyDelegated"`
	Stages                []StageSpec `json:"stages"`
}
type Policy struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Version  int         `json:"version"`
	Priority int         `json:"priority"`
	Enabled  bool        `json:"enabled"`
	When     []Condition `json:"when"`
	Chain    ChainSpec   `json:"chain"`
}
type Match struct {
	PolicyID      string    `json:"policyId"`
	PolicyName    string    `json:"policyName"`
	PolicyVersion int       `json:"policyVersion"`
	Chain         ChainSpec `json:"chain"`
}
type PolicyEvaluation struct {
	PolicyID string `json:"policyId"`
	Matched  bool   `json:"matched"`
	Reason   string `json:"reason"`
}
type SimulationResult struct {
	Match       *Match             `json:"match,omitempty"`
	Evaluations []PolicyEvaluation `json:"evaluations"`
}

func (c Condition) Validate() error {
	if c.Field == "" {
		return fmt.Errorf("empty field")
	}
	switch c.Op {
	case "==", "!=", ">", ">=", "<", "<=", "in":
		return nil
	}
	return fmt.Errorf("invalid operator %q", c.Op)
}
func (s StageSpec) Validate() error {
	if s.Name == "" || s.Required < 1 || len(s.AllowedRoles) == 0 {
		return fmt.Errorf("invalid stage %q", s.Name)
	}
	for _, r := range s.AllowedRoles {
		if r == "" {
			return fmt.Errorf("empty role in stage %q", s.Name)
		}
	}
	return nil
}
func (c ChainSpec) Validate() error {
	if len(c.Stages) == 0 {
		return fmt.Errorf("empty stages")
	}
	seen := map[string]bool{}
	for _, s := range c.Stages {
		if err := s.Validate(); err != nil {
			return err
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate stage %q", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}
func (p Policy) Validate() error {
	for _, c := range p.When {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	return p.Chain.Validate()
}
func number(v any) (*big.Rat, bool) {
	var s string
	switch n := v.(type) {
	case int:
		s = fmt.Sprint(n)
	case int64:
		s = fmt.Sprint(n)
	case float64:
		s = fmt.Sprint(n)
	case json.Number:
		s = string(n)
	default:
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}
func compare(a, b any) (int, bool) {
	if x, ok := number(a); ok {
		y, ok := number(b)
		if !ok {
			return 0, false
		}
		return x.Cmp(y), true
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		if !ok {
			return 0, false
		}
		if x < y {
			return -1, true
		}
		if x > y {
			return 1, true
		}
		return 0, true
	case bool:
		y, ok := b.(bool)
		if !ok {
			return 0, false
		}
		if x == y {
			return 0, true
		}
		return 1, true
	}
	return 0, false
}
func evaluate(c Condition, facts map[string]any) (bool, string, error) {
	a, ok := facts[c.Field]
	if !ok {
		return false, fmt.Sprintf("field %q missing", c.Field), nil
	}
	if c.Op == "in" {
		v := reflect.ValueOf(c.Value)
		if !v.IsValid() || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) {
			return false, "", fmt.Errorf("field %q: in requires a slice", c.Field)
		}
		for i := 0; i < v.Len(); i++ {
			if n, ok := compare(a, v.Index(i).Interface()); ok && n == 0 {
				return true, "matched", nil
			}
		}
		return false, fmt.Sprintf("field %q not in values", c.Field), nil
	}
	n, ok := compare(a, c.Value)
	if !ok {
		return false, fmt.Sprintf("field %q has incompatible type", c.Field), nil
	}
	if c.Op != "==" && c.Op != "!=" {
		if _, ok := number(a); !ok {
			return false, fmt.Sprintf("field %q is not numeric", c.Field), nil
		}
	}
	var matched bool
	switch c.Op {
	case "==":
		matched = n == 0
	case "!=":
		matched = n != 0
	case ">":
		matched = n > 0
	case ">=":
		matched = n >= 0
	case "<":
		matched = n < 0
	case "<=":
		matched = n <= 0
	}
	if matched {
		return true, "matched", nil
	}
	return false, fmt.Sprintf("condition on %q did not match", c.Field), nil
}
func Simulate(policies []Policy, facts map[string]any) (SimulationResult, error) {
	p := append([]Policy(nil), policies...)
	sort.SliceStable(p, func(i, j int) bool {
		if p[i].Priority != p[j].Priority {
			return p[i].Priority < p[j].Priority
		}
		return p[i].ID < p[j].ID
	})
	result := SimulationResult{Evaluations: []PolicyEvaluation{}}
	for _, policy := range p {
		if !policy.Enabled {
			continue
		}
		if err := policy.Validate(); err != nil {
			return SimulationResult{}, fmt.Errorf("policy %q: %w", policy.ID, err)
		}
		matched, reason := true, "all conditions matched"
		for _, c := range policy.When {
			ok, why, err := evaluate(c, facts)
			if err != nil {
				return SimulationResult{}, err
			}
			if !ok {
				matched = false
				reason = why
				break
			}
		}
		result.Evaluations = append(result.Evaluations, PolicyEvaluation{policy.ID, matched, reason})
		if matched && result.Match == nil {
			result.Match = &Match{policy.ID, policy.Name, policy.Version, cloneSpec(policy.Chain)}
		}
	}
	return result, nil
}
func Resolve(policies []Policy, facts map[string]any) (Match, bool, error) {
	p := append([]Policy(nil), policies...)
	sort.SliceStable(p, func(i, j int) bool {
		if p[i].Priority != p[j].Priority {
			return p[i].Priority < p[j].Priority
		}
		return p[i].ID < p[j].ID
	})
	for _, policy := range p {
		if !policy.Enabled {
			continue
		}
		if err := policy.Validate(); err != nil {
			return Match{}, false, fmt.Errorf("policy %q: %w", policy.ID, err)
		}
		matched := true
		for _, c := range policy.When {
			ok, _, err := evaluate(c, facts)
			if err != nil {
				return Match{}, false, err
			}
			if !ok {
				matched = false
				break
			}
		}
		if matched {
			return Match{policy.ID, policy.Name, policy.Version, cloneSpec(policy.Chain)}, true, nil
		}
	}
	return Match{}, false, nil
}
