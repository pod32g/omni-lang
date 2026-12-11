package main

import "fmt"

func mix(a, b int32) int32 { return (a*31 + b*17) % 1009 }

func main() {
	var acc int32
	for i := int32(0); i < 3000; i++ {
		for j := int32(0); j < 3000; j++ {
			acc = (acc + mix(i, j)) % 1000003
		}
	}
	fmt.Println(acc)
}
