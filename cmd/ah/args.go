package main

import "flag"

// parseInterspersed parses fs's flags wherever they appear among the
// positional arguments (`ah wait <id> --task T`, `ah handoff --task T <id>`),
// which the standard flag package doesn't: it stops at the first positional.
// "--" ends flag parsing; everything after it is positional.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		// fs.Parse stops after a bare "--" and drops it: everything left is positional.
		if len(args) > 0 && len(rest) < len(args) && args[len(args)-len(rest)-1] == "--" {
			return append(positional, rest...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}
