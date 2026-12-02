package feature

import (
	"context"

	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// textHashes returns a short hash of the text of every FR, NFR and AC.
func textHashes(fn *spec.Functional) map[string]string {
	if fn == nil {
		return nil
	}
	out := map[string]string{}
	for id, text := range fn.Texts() {
		out[id] = workflow.Hash([]byte(text))[7:19]
	}
	return out
}

// changedIDs returns, in document order, the IDs of fn defined in before
// whose text is different.
func changedIDs(before map[string]string, fn *spec.Functional) []string {
	if before == nil || fn == nil {
		return nil
	}
	now := textHashes(fn)
	var out []string
	for _, id := range fn.IDs() {
		if b, ok := before[id]; ok && now[id] != "" && b != now[id] {
			out = append(out, id)
		}
	}
	return out
}

// approvedFunctional returns the approved version of the functional spec:
// the file itself when it is unchanged, else the last committed version when
// it is the approved one (approvals commit the specs), else nil.
func (f *Feature) approvedFunctional() *spec.Functional {
	appr, ok := f.State.Approvals[workflow.Functional]
	if !ok || f.Functional == nil {
		return nil
	}
	if f.Files[workflow.Functional].Hash == appr.Hash {
		return f.Functional
	}
	out, err := workspace.Git{Dir: f.Layout.Root}.Run(context.Background(), "show", "HEAD:"+f.Files[workflow.Functional].Rel)
	if err != nil || (workflow.Hash([]byte(out)) != appr.Hash && workflow.Hash([]byte(out+"\n")) != appr.Hash) {
		return nil
	}
	fn, _ := spec.ParseFunctional([]byte(out + "\n"))
	return fn
}

// approvedTexts returns the text hashes of the approved functional spec: the
// ones recorded with its approval or, for approvals made before they were
// recorded, those of the approved version (see approvedFunctional).
func (f *Feature) approvedTexts() map[string]string {
	if appr := f.State.Approvals[workflow.Functional]; appr.Texts != nil {
		return appr.Texts
	}
	return textHashes(f.approvedFunctional())
}

// EditedIDs returns the IDs whose text the current functional spec changes
// with respect to the approved one.
func (f *Feature) EditedIDs() []string {
	return changedIDs(f.approvedTexts(), f.Functional)
}
