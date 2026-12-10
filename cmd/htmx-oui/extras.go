package main

import (
	"fmt"

	"github.com/mambocab/htmx-oui/extras"
)

// cmdExtras lists the extra prompts, or prints one (ADR 0013).
func cmdExtras(args []string) error {
	fs, err := parseCommand("extras", args, 0, 1)
	if err != nil {
		return err
	}
	if fs.NArg() == 1 {
		p, err := extras.Get(fs.Arg(0))
		if err != nil {
			return fmt.Errorf("%w; htmx-oui extras lists them", err)
		}
		fmt.Print(p.Body)
		return nil
	}
	ps, err := extras.List()
	if err != nil {
		return err
	}
	width := 0
	for _, p := range ps {
		width = max(width, len(p.Name))
	}
	for _, p := range ps {
		fmt.Printf("%-*s  %s\n", width, p.Name, p.Summary)
	}
	return nil
}
