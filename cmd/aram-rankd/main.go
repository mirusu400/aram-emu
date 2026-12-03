// Command aram-rankd keeps the original launcher for aram-server.
package main

import (
	"log"
	"os"

	"github.com/mirusu400/aram-networkd/server"
)

func main() {
	if err := server.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
