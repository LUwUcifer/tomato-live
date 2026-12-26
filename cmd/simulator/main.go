// Command simulator will drive 200 orders and 100 moving riders
// (option: 300 orders in 2 minutes) and check for double assignment
// and over-capacity.
package main

import (
	"flag"
	"log"
)

func main() {
	orders := flag.Int("orders", 200, "number of orders")
	riders := flag.Int("riders", 100, "number of riders")
	flag.Parse()
	log.Fatalf("simulator not implemented (orders=%d riders=%d)", *orders, *riders)
}
