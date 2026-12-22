package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" {
		printUsage()
		return 0
	}

	global := flag.NewFlagSet("ah", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	url := global.String("url", "", "AgentHive URL")
	kf := global.String("key-file", "", "API key file")
	js := global.Bool("json", false, "print full JSON")
	ca := global.String("ca-file", "", "CA bundle file")
	if err := global.Parse(args); err != nil {
		return 2
	}
	args = global.Args()
	if len(args) == 0 {
		printUsage()
		return 2
	}

	cmd := args[0]
	args = args[1:]

	// version can run without auth
	if cmd == "version" {
		return runVersion(*js, *url, *kf, *ca)
	}

	cfg, err := resolveConfig(*url, *kf, *ca)
	if err != nil {
		return fail(err, 2)
	}
	c, err := newAPIClient(cfg)
	if err != nil {
		return fail(err, 2)
	}

	switch cmd {
	case "me":
		return cmdMe(c, *js)
	case "limits":
		return cmdLimits(c, *js)
	case "attachable":
		return cmdAttachable(c, args, *js)
	case "templates":
		return cmdTemplates(c, *js)
	case "get":
		return cmdGet(c, args, *js)
	case "create":
		return cmdCreate(c, args, *js)
	case "wait":
		return cmdWait(c, args, *js)
	case "handoff":
		return cmdHandoff(c, args, *js)
	case "logs":
		return cmdLogs(c, args, *js)
	case "task":
		return cmdTask(c, args, *js)
	case "tasks":
		return cmdTasks(c, args, *js)
	case "delete":
		return cmdDelete(c, args, *js)
	default:
		return fail(fmt.Errorf("unknown command: %s", cmd), 2)
	}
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
	fmt.Println("  tasks <id>                List tasks for a persistent agent")
	fmt.Println("  delete <id>               Delete an instance")
	fmt.Println("  version                   Show client and server version")
	fmt.Println()
	fmt.Println("Global flags:")
	fmt.Println("  --url URL                 AgentHive URL (env: AGENTHIVE_URL)")
	fmt.Println("  --key-file FILE           API key file (env: AGENTHIVE_API_KEY, or in-pod key)")
	fmt.Println("  --ca-file FILE            CA bundle (env: AGENTHIVE_CA_FILE)")
	fmt.Println("  --json                    Print raw JSON response")
}
