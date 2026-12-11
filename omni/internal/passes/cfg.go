package passes

import "github.com/omni-lang/omni/internal/mir"

// cfg is a read-only view of a function's control-flow graph. Block indices
// refer to positions in fn.Blocks; the entry block is always index 0.
type cfg struct {
	fn    *mir.Function
	index map[string]int // block name -> index
	succs [][]int
	preds [][]int
	rpo   []int // reverse post-order of blocks reachable from entry
	order []int // block index -> position in rpo, -1 if unreachable
	idom  []int // immediate dominator (entry's idom is itself), -1 if unreachable
}

// successorNames returns the branch targets of a terminator in operand order.
func successorNames(term mir.Terminator) []string {
	switch term.Op {
	case "br":
		if len(term.Operands) == 1 {
			return []string{term.Operands[0].Literal}
		}
	case "cbr":
		if len(term.Operands) == 3 {
			return []string{term.Operands[1].Literal, term.Operands[2].Literal}
		}
	}
	return nil
}

// buildCFG computes successors, predecessors, reverse post-order and
// immediate dominators. It assumes block names are unique and branch targets
// exist (the verifier checks both before calling it). A cbr whose two targets
// are the same block contributes a single edge.
func buildCFG(fn *mir.Function) *cfg {
	n := len(fn.Blocks)
	g := &cfg{
		fn:    fn,
		index: make(map[string]int, n),
		succs: make([][]int, n),
		preds: make([][]int, n),
		order: make([]int, n),
		idom:  make([]int, n),
	}
	for i, b := range fn.Blocks {
		g.index[b.Name] = i
	}
	for i, b := range fn.Blocks {
		names := successorNames(b.Terminator)
		// A try.push makes its handler reachable from this block; for
		// dominance the handler behaves like a successor of the push.
		for _, inst := range b.Instructions {
			if inst.Op == "try.push" && len(inst.Operands) == 1 {
				names = append(names, inst.Operands[0].Literal)
			}
		}
		for _, name := range names {
			j, ok := g.index[name]
			if !ok || containsInt(g.succs[i], j) {
				continue
			}
			g.succs[i] = append(g.succs[i], j)
			g.preds[j] = append(g.preds[j], i)
		}
	}
	for i := range g.order {
		g.order[i] = -1
		g.idom[i] = -1
	}
	if n == 0 {
		return g
	}

	// Iterative DFS post-order from the entry block.
	visited := make([]bool, n)
	var post []int
	type frame struct{ block, next int }
	stack := []frame{{0, 0}}
	visited[0] = true
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next < len(g.succs[top.block]) {
			s := g.succs[top.block][top.next]
			top.next++
			if !visited[s] {
				visited[s] = true
				stack = append(stack, frame{s, 0})
			}
			continue
		}
		post = append(post, top.block)
		stack = stack[:len(stack)-1]
	}
	for i := len(post) - 1; i >= 0; i-- {
		g.order[post[i]] = len(g.rpo)
		g.rpo = append(g.rpo, post[i])
	}

	// Cooper, Harvey & Kennedy, "A Simple, Fast Dominance Algorithm" (2001).
	g.idom[0] = 0
	for changed := true; changed; {
		changed = false
		for _, b := range g.rpo[1:] {
			newIdom := -1
			for _, p := range g.preds[b] {
				if g.idom[p] == -1 {
					continue // unreachable or not yet processed
				}
				if newIdom == -1 {
					newIdom = p
				} else {
					newIdom = g.intersect(p, newIdom)
				}
			}
			if newIdom != g.idom[b] {
				g.idom[b] = newIdom
				changed = true
			}
		}
	}
	return g
}

func (g *cfg) intersect(a, b int) int {
	for a != b {
		for g.order[a] > g.order[b] {
			a = g.idom[a]
		}
		for g.order[b] > g.order[a] {
			b = g.idom[b]
		}
	}
	return a
}

func (g *cfg) reachable(b int) bool { return g.order[b] >= 0 }

// dominates reports whether block a dominates block b (reflexive). Both must
// be reachable.
func (g *cfg) dominates(a, b int) bool {
	if !g.reachable(a) || !g.reachable(b) {
		return false
	}
	for {
		if a == b {
			return true
		}
		if b == 0 {
			return false
		}
		b = g.idom[b]
	}
}

func containsInt(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
