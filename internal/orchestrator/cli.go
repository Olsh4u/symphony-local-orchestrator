package orchestrator

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/Olsh4u/symphony-local-orchestrator/internal/vault"
)

const usage = "Orchestra - a local agent workflow over Symphony\n" +
	"\nUsage: orch [--instance <name>] <command> [arguments]\n" +
	"       orch <name> <command> [arguments]\n" +
	"\nInstances:\n" +
	"  instances list                       List registered instance names and paths\n" +
	"  instances add <name> <root> [data]   Register an existing configured installation\n" +
	"\nTasks:\n" +
	"  add <repo> <description> [base-ref] [--profile auto|quick|standard|deep] [--title <name>]   Queue plan, execution, and review\n" +
	"  plan <repo> <description> [base-ref] [--profile auto|quick|standard|deep] [--title <name>]  Queue a read-only plan\n" +
	"  execute <id>                         Promote a completed plan\n" +
	"  rework <id>                          Authorize one extra round after changes_required\n" +
	"  pause|resume <id>                    Pause or resume a task\n" +
	"  show|diff <id>                       Inspect an isolated task\n" +
	"\nQueue:\n" +
	"  list                                 List tasks\n" +
	"  board                                Open interactive terminal board\n" +
	"  start|stop                           Start or stop local worker\n" +
	"  doctor                               Check configured repositories and tools\n" +
	"  --help                               Print this help\n" +
	"  --version                            Print build version\n"

var releaseVersion string // Set by the release packager at link time.

func version() string {
	if releaseVersion != "" {
		return releaseVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "(devel)"
}

// Run dispatches a command. Help and version do not require local configuration.
func Run(args []string) error {
	name, args, e := splitInstance(args)
	if e != nil {
		return e
	}
	explicit := name != ""
	if len(args) > 0 && args[0] == "instances" {
		if explicit {
			return errors.New("instances management is global; omit --instance")
		}
		return manageInstances(args[1:])
	}
	if name == "" && !(len(args) > 0 && args[0] == "vault-mcp") {
		name = os.Getenv("ORCHESTRA_INSTANCE")
	}
	var owned Instance
	var config Config
	if name != "" {
		path, e := registryPath()
		if e != nil {
			return e
		}
		owned, config, e = registeredInstance(path, name)
		if e != nil {
			return e
		}
		if !explicit {
			// Detached workers inherit the exact selected paths and name. If
			// the registration changed in between, do not silently switch.
			for _, pair := range [][2]string{{os.Getenv("ORCHESTRATOR_ROOT"), owned.Root}, {os.Getenv("ORCHESTRATOR_DATA"), owned.Data}} {
				if pair[0] != "" {
					p, e := canonicalDir(pair[0], true)
					if e != nil || p != pair[1] {
						return errors.New("inherited instance path no longer matches registration")
					}
				}
			}
		}
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Println("orch", version())
		return nil
	}
	if args[0] == "vault-mcp" {
		if explicit {
			return errors.New("vault-mcp receives an explicit vault root from its scoped role")
		}
		// This process is launched by Codex over stdio and must not load the
		// task queue or print normal CLI output.
		if len(args) < 2 || len(args) > 4 {
			return errors.New("vault-mcp <root> [mapping.json] [--allow-write]")
		}
		mapping := ""
		allowWrite := false
		for _, arg := range args[2:] {
			if arg == "--allow-write" {
				if allowWrite {
					return errors.New("duplicate --allow-write")
				}
				allowWrite = true
			} else if mapping == "" && !strings.HasPrefix(arg, "-") {
				mapping = arg
			} else {
				return errors.New("invalid vault-mcp argument")
			}
		}
		v, e := vault.Open(args[1], mapping, allowWrite)
		if e != nil {
			return e
		}
		defer v.Close()
		return v.Serve(os.Stdin, os.Stdout)
	}
	var k Kit
	if name != "" {
		k, e = initializeKit(Kit{Root: owned.Root, Data: owned.Data, Config: config, Instance: name})
	} else {
		k, e = loadKit()
	}
	if e != nil {
		return e
	}
	return run(k, args)
}

func run(k Kit, a []string) error {
	if len(a) == 0 {
		return errors.New("usage: orchestrator add|plan <repo> <task> [base], list, board, show|diff|pause|resume|execute|rework <id>, start, stop, doctor")
	}
	switch a[0] {
	case "add", "plan":
		if len(a) < 3 {
			return errors.New("add|plan <repo> <description> [base-ref] [--profile auto|quick|standard|deep] [--title <name>]")
		}
		ref, profile, title, e := parseSubmission(a[3:])
		if e != nil {
			return e
		}
		mode := "auto"
		if a[0] == "plan" {
			mode = "plan"
		}
		id, e := k.enqueue(a[1], a[2], ref, mode, profile, title)
		if e != nil {
			return e
		}
		fmt.Println(id, "queued", profile)
		return k.start()
	case "start":
		return k.start()
	case "stop":
		return os.WriteFile(filepath.Join(k.Data, "STOP"), nil, 0600)
	case "worker":
		return k.worker()
	case "prepare":
		cwd, e := os.Getwd()
		if e != nil {
			return e
		}
		id := filepath.Base(cwd)
		if cwd != k.work(id) {
			return errors.New("outside task workspace")
		}
		return k.prepare(id)
	case "app-server":
		return k.appServer()
	case "list":
		return k.board(false)
	case "board":
		return k.board(true)
	case "doctor":
		if k.Instance != "" {
			fmt.Println("Instance:", k.Instance)
		}
		for track := range k.Config.Repositories {
			p, e := k.repo(track)
			if e != nil {
				return e
			}
			fmt.Println(track, p)
		}
		for _, cmd := range []string{"git", k.Config.Mise, k.Config.Codex} {
			if _, e := exec.LookPath(cmd); e != nil {
				return e
			}
		}
		if !exists(filepath.Join(k.Root, "upstream/elixir/bin/symphony")) {
			return errors.New("bootstrap Symphony with setup.sh")
		}
		fmt.Println("Configured local prerequisites present.")
		return nil
	}
	if len(a) != 2 {
		return errors.New("expected task id")
	}
	id := a[1]
	t, e := k.task(id)
	if e != nil {
		return e
	}
	switch a[0] {
	case "pause":
		return k.pause(id)
	case "resume":
		if e = k.resume(id); e != nil {
			return e
		}
		return k.start()
	case "execute":
		if e = k.promote(id); e != nil {
			return e
		}
		return k.start()
	case "rework":
		if e = k.rework(id); e != nil {
			return e
		}
		fmt.Println(id, "one additional local rework round authorized")
		return k.start()
	case "diff":
		return k.diff(id)
	case "show":
		fmt.Printf("%s %s\nTitle: %s\nDescription: %s\nBase: %s (%s)\nWorkspace: %s\n", id, k.visibleState(id), taskTitle(t), t.Description, t.Base, t.Ref, k.work(id))
		fmt.Println("Profile:", k.profileLabel(id, t))
		var plan Report
		if readJSON(filepath.Join(k.hist(id), "plan-0.json"), &plan) == nil && plan.ComplexityReason != "" {
			fmt.Println("Plan complexity evidence:", clean(plan.ComplexityReason))
		}
		for _, phase := range phases {
			if model, timeout, _, err := k.phasePreset(t, id, phase); err == nil {
				fmt.Printf("%s: %s / %s / %ds\n", phase, model.Model, model.Effort, timeout)
			}
		}
		if r, ok := k.currentResult(id); ok {
			if r.Status == "approved" {
				fmt.Println("Approved for human LOCAL review only; not release or delivery.")
			}
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Println(string(b))
		}
		for _, gate := range k.outstandingGates(id) {
			fmt.Println("UNVERIFIED RELEASE GATE:", clean(gate))
		}
		return nil
	}
	return errors.New("unknown command")
}
