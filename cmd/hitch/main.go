// Command hitch connects the programs of one computer with an Evener board.
package main

import (
	"os"

	"github.com/imranbru99/multica-alternative-source-code/internal/hitch"
)

func main() { os.Exit(hitch.Main(os.Args[1:], os.Stdout, os.Stderr)) }
