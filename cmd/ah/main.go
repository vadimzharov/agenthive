package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// globalFlagNames defines the known global flag names.
var globalFlagNames = map[string]bool{
	"url":      true,
	"key-file": true,
	"ca-file":  true,
	"json":     true,
}

// globalFlagSet holds the parsed global flags so callers can access them.
type globalFlagSet struct {
	url     string
	keyFile string
	caFile  string
	asJSON  bool
}

// extractGlobalFlags pulls global flags from anywhere in the arg list and returns
// the remaining args and the parsed global flag values.
func extractGlobalFlags(args []string) ([]string, globalFlagSet, error) {
	fs := flag.NewFlagSet("ah", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	url := fs.String("url", "", "")
	kf := fs.String("key-file", "", "")
	js := fs.Bool("json", false, "")
	ca := fs.String("ca-file", "", "")

	// Collect global flags (--url X, --url=X, -url X; --json) wherever they
	// are, and leave everything else for the command.
	var globalArgs []string
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name := strings.TrimLeft(a, "-")
		if !strings.HasPrefix(a, "-") || name == "" {
			rest = append(rest, a)
			continue
		}
		hasValue := false
		if idx := findEquals(name); idx >= 0 {
			name, hasValue = name[:idx], true
		}
		if !globalFlagNames[name] {
			rest = append(rest, a)
			continue
		}
		globalArgs = append(globalArgs, a)
		if name != "json" && !hasValue {
			if i+1 >= len(args) {
				return nil, globalFlagSet{}, fmt.Errorf("flag needs an argument: --%s", name)
			}
			i++
			globalArgs = append(globalArgs, args[i])
		}
	}

	if err := fs.Parse(globalArgs); err != nil {
		return nil, globalFlagSet{}, err
	}
	return rest, globalFlagSet{
		url:     *url,
		keyFile: *kf,
		caFile:  *ca,
		asJSON:  *js,
	}, nil
}

func findEquals(s string) int {
	for i, c := range s {
		if c == '=' {
			return i
		}
	}
	return -1
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" {
		printUsage()
		return 0
	}

	// Extract global flags from anywhere in the arg list
	rest, gf, err := extractGlobalFlags(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah help'", err), 2)
	}

	// Find the command (first non-flag arg)
	cmd := ""
	cmdIdx := -1
	for i, a := range rest {
		if !isFlag(a) {
			cmd = a
			cmdIdx = i
			break
		}
	}

	if cmd == "" {
		printUsage()
		return 2
	}

	subArgs := rest[cmdIdx+1:]

	// install copies this binary into a directory (the ah-install init
	// container in agent pods); it needs no server or key.
	if cmd == "install" {
		return install(subArgs, os.Stdout)
	}

	// proxy-connect is used by OpenSSH ProxyCommand and needs no AgentHive config.
	if cmd == "proxy-connect" {
		return cmdProxyConnect(subArgs, os.Stdin, os.Stdout, os.Stderr)
	}

	// version can run without auth
	if cmd == "version" {
		return runVersion(gf.asJSON, gf.url, gf.keyFile, gf.caFile)
	}

	if cmd == "help" {
		printUsage()
		return 0
	}

	cfg, err := resolveConfig(gf.url, gf.keyFile, gf.caFile)
	if err != nil {
		return fail(err, 2)
	}
	c, err := newAPIClient(cfg)
	if err != nil {
		return fail(err, 2)
	}

	switch cmd {
	case "me":
		return cmdMe(c, gf.asJSON)
	case "limits":
		return cmdLimits(c, gf.asJSON)
	case "attachable":
		return cmdAttachable(c, subArgs, gf.asJSON)
	case "templates":
		return cmdTemplates(c, gf.asJSON)
	case "get":
		return cmdGet(c, subArgs, gf.asJSON)
	case "create":
		return cmdCreate(c, subArgs, gf.asJSON)
	case "wait":
		return cmdWait(c, subArgs, gf.asJSON)
	case "handoff":
		return cmdHandoff(c, subArgs, gf.asJSON)
	case "logs":
		return cmdLogs(c, subArgs, gf.asJSON)
	case "task":
		return cmdTask(c, subArgs, gf.asJSON)
	case "run":
		return cmdRun(c, subArgs, gf.asJSON)
	case "ask":
		return cmdAsk(c, subArgs, gf.asJSON)
	case "peers":
		return cmdPeers(c, subArgs, gf.asJSON)
	case "answer":
		return cmdAnswer(c, subArgs, gf.asJSON)
	case "tell":
		return cmdTell(c, subArgs, gf.asJSON)
	case "tasks":
		return cmdTasks(c, subArgs, gf.asJSON)
	case "delete":
		return cmdDelete(c, subArgs, gf.asJSON)
	default:
		return fail(fmt.Errorf("unknown command: %s; run 'ah %s -h'", cmd, cmd), 2)
	}
}

func isFlag(s string) bool {
	return len(s) >= 2 && s[0] == '-'
}

func printUsage() {
	fmt.Println("usage: ah [--url URL] [--key-file FILE] [--ca-file FILE] [--json] COMMAND [ARGS]")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  me                        Show caller identity")
	fmt.Println("  limits                    Show child limit and current children count")
	fmt.Println("  attachable [kind]         List attachable resources")
	fmt.Println("  templates                 List templates")
	fmt.Println("  get <id>                  Show instance summary")
	fmt.Println("  create -f FILE            Create instance from JSON file (- for stdin)")
	fmt.Println("  create --template ID --param k=v  Create from template")
	fmt.Println("  wait <id>...              Wait for instances to finish")
	fmt.Println("  handoff <id>              Show handoff state and body")
	fmt.Println("  logs <id>                 Show instance or task logs")
	fmt.Println("  task <id> -f FILE         Start a task on a persistent agent")
	fmt.Println("  run ended <id>            Report that a task run ended")
	fmt.Println("  tasks <id>                List tasks for a persistent agent")
	fmt.Println("  ask owner <text>          Ask your owner and wait for an answer")
	fmt.Println("  peers                     List your teammates")
	fmt.Println("  ask <role> <text>         Ask a teammate")
	fmt.Println("  answer <number>           Wait for your owner's answer")
	fmt.Println("  tell owner <text>         Send a note to your owner")
	fmt.Println("  delete <id>               Delete an instance")
	fmt.Println("  version                   Show client and server version")
	fmt.Println("  install --to <dir>        Copy this binary into <dir> (used by agent pods)")
	fmt.Println()
	fmt.Println("Global flags:")
	fmt.Println("  --url URL                 AgentHive URL (env: AGENTHIVE_URL)")
	fmt.Println("  --key-file FILE           API key file (env: AGENTHIVE_API_KEY, or in-pod key)")
	fmt.Println("  --ca-file FILE            CA bundle (env: AGENTHIVE_CA_FILE)")
	fmt.Println("  --json                    Print raw JSON response")
}
