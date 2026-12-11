package main

import "fmt"

func steps(n int32) int32 {
	var count int32
	for n != 1 {
		if n%2 == 0 {
			n = n / 2
		} else {
			n = 3*n + 1
		}
		count++
	}
	return count
}

func main() {
	var total int32
	for i := int32(1); i < 100000; i++ {
		total += steps(i)
	}
	fmt.Println(total)
}
