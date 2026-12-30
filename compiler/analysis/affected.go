package analysis

import "github.com/dshills/kern/compiler/ir"

// AffectedTests returns names of tests whose bodies or file hooks can
// reach changed in a validated debug module. A nil result means run everything.
//
// Each test and its hooks start in a fresh interpreter with only scalar
// inputs. Every nonempty callback they can invoke originates at a FuncRef
// or MakeClosure in their own reach. Following both creations as edges
// covers forwarding, storage, spawning and even branches the last run
// missed. Linking shared dispatchers to every compatible target would
// incorrectly pull in callers that supply a different callback. Keep
// callers of foreign code conservatively.
func AffectedTests(m *ir.Module, changed ...string) map[string]bool {
	return AffectedWithReasons(m, nil, changed...)
}

// TestReason gives one shortest dependency path from a test or its hook.
// It describes static reachability, not the last interpreter trace.
type TestReason struct {
	Reason string   `json:"reason"`
	Path   []string `json:"path,omitempty"`
	Hook   string   `json:"hook,omitempty"`
}

func affectedName(f *ir.Func) string {
	if i := f.Instance; i != nil && i.Decl != nil && (i.Decl.Receiver != nil || len(i.Decl.TypeParams) > 0) {
		return i.Decl.SourceName()
	}
	return f.Name
}

// AffectedWithReasons computes the same selection and optionally records
// witnesses in why. A nil result means the caller must run the full suite.
func AffectedWithReasons(m *ir.Module, why map[string]TestReason, changed ...string) map[string]bool {
	if len(changed) == 0 || len(m.Tests) != len(m.TestSetup) || len(m.Tests) != len(m.TestTeardown) {
		return nil
	}
	parents := map[*ir.Func][]*ir.Func{}
	// Each discovered caller points toward the seed of the reverse BFS.
	next := map[*ir.Func]*ir.Func{}
	var queue []*ir.Func
	// One source edit can cover several concrete receiver and function
	// types. Only instances reachable from a test contribute callers.
	targets := make(map[string]bool, len(changed))
	for _, name := range changed {
		targets[name] = false
	}
	seen := map[*ir.Func]bool{}
	var visit func(*ir.Func)
	visit = func(f *ir.Func) {
		if seen[f] {
			return
		}
		seen[f] = true
		name := affectedName(f)
		_, wanted := targets[name]
		if wanted {
			targets[name] = true
		}
		if f.Instance != nil {
			for value := range f.Instance.Values {
				if _, edited := targets[value]; edited {
					targets[value], wanted = true, true
				}
			}
		}
		if wanted || f.Extern != "" {
			next[f] = nil
			queue = append(queue, f)
		}
		for _, callee := range edgesOf(m, f, nil).to {
			parents[callee] = append(parents[callee], f)
			visit(callee)
		}
	}
	for i, name := range m.Tests {
		for _, root := range []string{name, m.TestSetup[i], m.TestTeardown[i]} {
			if root != "" {
				f := m.Func(root)
				if f == nil {
					return nil
				}
				visit(f)
			}
		}
	}
	for _, found := range targets {
		if !found {
			return nil
		} // no known caller for part of the batch
	}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		for _, parent := range parents[f] {
			if _, found := next[parent]; !found {
				next[parent] = f
				queue = append(queue, parent)
			}
		}
	}
	out := map[string]bool{}
	for i, name := range m.Tests {
		for j, root := range []string{name, m.TestSetup[i], m.TestTeardown[i]} {
			f := m.Func(root)
			if _, ok := next[f]; !ok {
				continue
			}
			out[name] = true
			if why != nil {
				reason := TestReason{Reason: "changed", Hook: [3]string{"", "setup", "teardown"}[j]}
				for ; f != nil; f = next[f] {
					reason.Path = append(reason.Path, affectedName(f))
					if next[f] == nil && f.Instance != nil {
						// Prefer the function itself when both changed. Use
						// request order for stable paths through several values.
						if _, direct := targets[affectedName(f)]; !direct {
							for _, name := range changed {
								if f.Instance.Values[name] {
									reason.Path = append(reason.Path, name)
									break
								}
							}
						}
					}
					if f.Extern != "" {
						reason.Reason = "foreign"
					}
				}
				why[name] = reason
			}
			break
		}
	}
	return out
}
