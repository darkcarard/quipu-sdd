package decision

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/state"
)

// State is .sdd/decisions/state.json: the approval of each accepted ADR.
type State struct {
	Approvals map[string]Approval `json:"approvals"`
}

// Approval is a person's acceptance of an ADR, with the hash of the file as
// accepted (restamped by an erratum or when a later ADR supersedes it).
type Approval struct {
	Hash   string    `json:"hash"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Errata int       `json:"errata,omitempty"`
}

func loadState(l state.Layout) (*State, error) {
	st := &State{Approvals: map[string]Approval{}}
	b, err := os.ReadFile(StateFile(l))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("%s: %w", StateFile(l), err)
	}
	if st.Approvals == nil {
		st.Approvals = map[string]Approval{}
	}
	return st, nil
}

// SaveState writes the approvals.
func (s *Set) SaveState() error {
	b, err := json.MarshalIndent(s.State, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(RecordsDir(s.Layout), 0o755); err != nil {
		return err
	}
	return state.WriteFileAtomic(StateFile(s.Layout), append(b, '\n'), 0o644)
}
