package builder

import (
	"strings"
	"testing"

	"github.com/omni-lang/omni/internal/mir"
	"github.com/omni-lang/omni/internal/mir/printer"
)

func TestPointerLowering(t *testing.T) {
	m := mustLower(t, `
struct Node {
    value:int
    next:*Node
}
var g:long = 0
func f(p:*int, n:*Node, i:long):int {
    *p = *p + 1
    p[i] = 2
    n.next.value = 3
    let q:*int = &n.next.value
    let c:*long = &g
    *c = sizeof(Node)
    return p[1] + (q - 1)[0]
}
func make():*Node => new Node
`)
	got := printer.Format(&mir.Module{Functions: []*mir.Function{findFunc(m, "f"), findFunc(m, "make")}})
	for _, want := range []string{
		"%3 = ptr.load.int %0",
		"ptr.store.int %0, %5",
		"= ptr.add.*int %0, %2",
		// n.next.value = 3: load n.next through n, then store through it.
		"= ptr.field.**Node %1, next",
		"= ptr.load.*Node %",
		"= ptr.field.*int %",
		"= global.addr.*long @g",
		"= sizeof.long Node",
		// q - 1 negates the offset.
		"= neg.int %",
		// new T allocates sizeof(T) bytes.
		"call.void* omni.malloc, %",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "member.assign") || strings.Contains(got, "index.assign") {
		t.Errorf("stores through pointers must use ptr.store:\n%s", got)
	}
	// Each subexpression of n.next.value = 3 is evaluated once.
	if c := strings.Count(got, "ptr.field.**Node"); c != 2 { // the store and &n.next.value
		t.Errorf("n.next computed %d times, want 2:\n%s", c, got)
	}
}
