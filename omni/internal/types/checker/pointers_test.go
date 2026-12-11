package checker_test

import (
	"strings"
	"testing"
)

func TestPointers(t *testing.T) {
	prefix := "struct Node {\n  value: int\n  next: *Node\n}\nvar g: long = 0\nlet k: int = 1\nvar n0: Node = Node{value: 0, next: (*Node)0}\n"
	wrap := func(body string) string {
		return prefix + "func f(p: *int, n: *Node, pp: **Node, x: int): int {\n  " + body + "\n  return 0\n}\n"
	}
	ok := []string{
		"let a: int = *p",
		"*p = 3",
		"*p = *p * 2",
		"p[2] = p[1] + 1",
		"let q: *int = p + 1\n  let r: *int = q - (long)1",
		"let q: *int = p + x",
		"n.value = n.value + 1",
		"n.next = n",
		"let v: int = n.next.value",
		"let m: *Node = *pp\n  *pp = m",
		"let c: *long = &g",
		"let e: *int = &p[3]",
		"let f: *int = &n.value",
		"let h: *int = &n.next.value",
		"let b: bool = p == (*int)0 || n != n.next",
		"let a: long = (long)p + sizeof(Node) + sizeof(*int) + sizeof(byte)",
		"let raw: *byte = (*byte)p",
		"let at: *int = (*int)0x1000",
		"let at: *Node = (*Node)(g + (long)16)",
	}
	for _, body := range ok {
		if err := checkSource(t, wrap(body)); err != nil {
			t.Errorf("%q: unexpected error: %v", body, err)
		}
	}
	bad := map[string]string{
		"let a: int = *x":                    "cannot dereference int",
		"let q: *int = &x":                   `cannot take the address of local variable "x"`,
		"var y: int = 1\n  let q: *int = &y": `cannot take the address of local variable "y"`,
		"let q: *int = &k":                   `cannot take the address of immutable global "k"`,
		"let q: *int = &(x + 1)":             "cannot take the address of this expression",
		"let q: *int = p + p":                "operator + is not defined on *int and *int",
		"let q: *int = p * 2":                "operator * is not defined on pointers",
		"let b: bool = p < p":                "operator < is not defined on pointers",
		"let b: bool = p == n":               "cannot compare *int with *Node",
		"*p = true":                          "cannot store bool through *int",
		"let a: int = p[true]":               "pointer index must be int or long",
		"let a: int = (int)p":                "cannot cast",
		"let a: long = sizeof(x)":            `sizeof(x) is not supported`,
		"let a: long = sizeof(1)":            "sizeof expects a type",
		"let m: int = n.missing":             "missing",
		"let a: int = *n":                    "cannot assign Node to int",
	}
	for body, want := range bad {
		err := checkSource(t, wrap(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want error containing %q", body, err, want)
		}
	}
}
