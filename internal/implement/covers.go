package implement

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// movedCovers finds `covers:` lines that the group moves out of another
// feature's tests (a removed line, written by a commit of that feature, and
// an added line with the same unqualified IDs). Unqualified, the moved line
// would count for this feature, whose IDs share the numbers: the IDs must be
// qualified with the feature they belong to.
func (s *Session) movedCovers(ctx context.Context, wt *workspace.Worktree, base string) ([]string, error) {
	diff, err := wt.Diff(ctx, base)
	if err != nil {
		return nil, err
	}
	type line struct {
		file string
		n    int
		ids  string
	}
	var removed, added []line
	var oldFile, newFile string
	var oldN, newN int
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "--- "):
			oldFile = strings.TrimPrefix(strings.TrimPrefix(l, "--- "), "a/")
		case strings.HasPrefix(l, "+++ "):
			newFile = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "@@ "):
			// @@ -old[,n] +new[,n] @@
			f := strings.Fields(l)
			if len(f) >= 3 {
				oldN = hunkStart(f[1])
				newN = hunkStart(f[2])
			}
		case strings.HasPrefix(l, "-"):
			if ids := unqualifiedCovers(l); ids != "" {
				removed = append(removed, line{oldFile, oldN, ids})
			}
			oldN++
		case strings.HasPrefix(l, "+"):
			if ids := unqualifiedCovers(l); ids != "" {
				added = append(added, line{newFile, newN, ids})
			}
			newN++
		case strings.HasPrefix(l, " "):
			oldN++
			newN++
		}
	}
	if len(removed) == 0 || len(added) == 0 {
		return nil, nil
	}
	git := workspace.Git{Dir: wt.Dir}
	owners := map[string]string{} // commit → feature
	from := map[string]line{}     // IDs → the removed line of another feature
	owner := map[string]string{}
	for _, r := range removed {
		if _, ok := from[r.ids]; ok {
			continue
		}
		out, err := git.Run(ctx, "blame", "--porcelain", "-L", fmt.Sprintf("%d,%d", r.n, r.n), base, "--", r.file)
		if err != nil {
			continue
		}
		sha, _, _ := strings.Cut(out, " ")
		name, ok := owners[sha]
		if !ok {
			name, _ = git.Run(ctx, "log", "-1", "--format=%(trailers:key=SDD-Feature,valueonly,separator=)", sha)
			name = strings.TrimSpace(name)
			owners[sha] = name
		}
		if name != "" && name != s.F.Name {
			from[r.ids], owner[r.ids] = r, name
		}
	}
	var probs []string
	for _, a := range added {
		r, ok := from[a.ids]
		if !ok {
			continue
		}
		o := owner[a.ids]
		var q []string
		for _, id := range strings.Split(a.ids, ", ") {
			q = append(q, o+"/"+id)
		}
		probs = append(probs, fmt.Sprintf("%s:%d: `covers: %s` comes from %s's tests (%s:%d): qualify the IDs as `covers: %s`, or they count for %s",
			a.file, a.n, a.ids, o, r.file, r.n, strings.Join(q, ", "), s.F.Name))
	}
	return probs, nil
}

// unqualifiedCovers returns the unqualified IDs of a diff line's `covers:`
// reference, sorted and joined, or "" when it has none.
func unqualifiedCovers(l string) string {
	m := coversLine.FindStringSubmatch(l[1:])
	if m == nil {
		return ""
	}
	var ids []string
	for _, id := range anyID.FindAllStringSubmatch(m[1], -1) {
		if id[1] == "" && !slices.Contains(ids, id[2]) {
			ids = append(ids, id[2])
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, ", ")
}

func hunkStart(r string) int {
	r = strings.TrimLeft(r, "-+")
	start, _, _ := strings.Cut(r, ",")
	n, _ := strconv.Atoi(start)
	return n
}
