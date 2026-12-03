// Command aram-rankd keeps the original launcher for aram-networkd.
package main

import (
	"log"
	"os"

	"github.com/mirusu400/aram-authd/networkd"
)

func main() {
	if err := networkd.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
