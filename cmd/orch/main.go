package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/Olsh4u/symphony-local-orchestrator/internal/orchestrator"
)

func main() {
	syscall.Umask(0077)
	if err := orchestrator.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
