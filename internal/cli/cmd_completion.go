package cli

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// brench completion bash|zsh|fish|powershell prints a shell completion
// script. The flags come from each command's help text, so a flag that is
// documented is completed and the two cannot drift apart.

const completionHelp = `Usage:
  brench completion bash|zsh|fish|powershell

Prints a script that completes brench commands and flags in your shell.

Setup:
  bash        echo 'source <(brench completion bash)' >> ~/.bashrc
  zsh         echo 'source <(brench completion zsh)' >> ~/.zshrc
  fish        brench completion fish > ~/.config/fish/completions/brench.fish
  powershell  brench completion powershell | Out-String | Invoke-Expression
              (add that line to $PROFILE to keep it)

Examples:
  brench completion bash > /etc/bash_completion.d/brench
  brench completion zsh > "${fpath[1]}/_brench"
`

func (a *App) completion(args []string) int {
	if len(args) != 1 || isHelpArg(args[0]) {
		if len(args) == 1 {
			a.showHelp(completionHelp)
			return ExitOK
		}
		fmt.Fprint(a.stderr, "brench completion: name one shell: bash, zsh, fish or powershell\n\n"+completionHelp)
		return ExitUsage
	}
	cmds := completionCommands()
	switch strings.ToLower(args[0]) {
	case "bash":
		fmt.Fprint(a.stdout, bashCompletion(cmds))
	case "zsh":
		fmt.Fprint(a.stdout, "#compdef brench\nautoload -U +X bashcompinit && bashcompinit\n"+bashCompletion(cmds))
	case "fish":
		fmt.Fprint(a.stdout, fishCompletion(cmds))
	case "powershell", "pwsh":
		fmt.Fprint(a.stdout, powershellCompletion(cmds))
	default:
		fmt.Fprintf(a.stderr, "brench completion: unknown shell %q (bash, zsh, fish or powershell)\n", args[0])
		return ExitUsage
	}
	return ExitOK
}

// commandHelp is every command's help text, the source of its flags.
func commandHelp() map[string]string {
	return map[string]string{
		"run": runHelp + distRunHelp, "agent": agentHelp, "serve": serveHelp, "mcp": mcpHelp,
		"gate": gateHelp + runHelp, "find": findHelp + runHelp, "llm": llmHelp, "report": reportHelp, "history": historyHelp, "share": shareHelp,
		"share-server": shareServerHelp, "vs": vsHelp + runHelp, "doctor": doctorHelp, "curl": curlHelp + runHelp,
		"import": importHelpText(), "ws": wsHelp + runHelp + distRunHelp, "grpc": grpcHelp + runHelp + distRunHelp,
		"init": initHelp, "validate": validateHelp, "schema": schemaHelp, "probe": probeHelp + runHelp, "quickstart": quickstartHelp, "demo": quickstartHelp,
		"last": lastHelp, "again": againHelp + runHelp, "diff": diffHelp, "ls": lsHelp,
		"completion": completionHelp, "version": versionHelp, "help": "",
	}
}

var helpFlagRE = regexp.MustCompile(`(?m)^\s{2,}((?:-[A-Za-z], )*(?:-[A-Za-z]|--[a-z0-9][a-z0-9.-]*)(?:(?:, | / )--[a-z0-9][a-z0-9.-]*)*)`)
var flagWordRE = regexp.MustCompile(`--?[A-Za-z0-9][A-Za-z0-9.-]*`)

// helpFlags lists the flags a help text documents, sorted, long ones first.
func helpFlags(help string) []string {
	seen := map[string]bool{}
	for _, m := range helpFlagRE.FindAllStringSubmatch(help, -1) {
		for _, f := range flagWordRE.FindAllString(m[1], -1) {
			seen[f] = true
		}
	}
	seen["--help"] = true
	out := make([]string, 0, len(seen))
	for f := range seen {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		li, lj := strings.HasPrefix(out[i], "--"), strings.HasPrefix(out[j], "--")
		if li != lj {
			return li
		}
		return out[i] < out[j]
	})
	return out
}

type completionCmd struct {
	name  string
	flags []string
}

func completionCommands() []completionCmd {
	help := commandHelp()
	var out []completionCmd
	refused := func(list []string, short ...string) map[string]bool {
		m := map[string]bool{}
		for _, f := range short {
			m[f] = true
		}
		for _, f := range list {
			for _, n := range flagAliases(f) { // --once refused drops --debug too
				if len([]rune(n)) == 1 {
					m["-"+n] = true
				} else {
					m["--"+n] = true
				}
			}
		}
		return m
	}
	drops := map[string]map[string]bool{"gate": refused(append(append([]string{}, gateRefusedFlags...), loopFlagNames...), "-n", "-o"),
		"vs":   refused(append(append([]string{}, vsRefusedFlags...), "watch", "no-save"), "-n"),
		"find": refused(append(append([]string{}, findRefusedFlags...), loopFlagNames...), "-n", "-d", "-r")}
	for _, f := range gateFlagNames() {
		delete(drops["gate"], "--"+f) // gate's own --baseline and --save-baseline are not run's
	}
	for _, n := range commandNames {
		flags := helpFlags(help[n])
		if drop, ok := drops[n]; ok {
			// run-only flags these commands refuse
			kept := flags[:0]
			for _, f := range flags {
				if !drop[f] {
					kept = append(kept, f)
				}
			}
			flags = kept
		}
		out = append(out, completionCmd{n, flags})
	}
	return out
}

// subWords are second words some commands take.
var subWords = map[string][]string{
	"import":     {"har", "openapi", "http", "postman", "bruno", "mcp"},
	"history":    {"list", "show", "rm", "trend"},
	"completion": {"bash", "zsh", "fish", "powershell"},
	"help":       {"glossary", "stages", "slo", "checks", "data", "metrics", "baseline", "trends", "tracing"}, // and the command names
}

func bashCompletion(cmds []completionCmd) string {
	var b strings.Builder
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.name
	}
	b.WriteString("# bash completion for brench (brench completion bash)\n_brench() {\n")
	b.WriteString("  local cur prev cmd\n  cur=\"${COMP_WORDS[COMP_CWORD]}\"\n  prev=\"${COMP_WORDS[COMP_CWORD-1]}\"\n  cmd=\"${COMP_WORDS[1]}\"\n")
	fmt.Fprintf(&b, "  if [ \"$COMP_CWORD\" -eq 1 ]; then\n    COMPREPLY=( $(compgen -W %q -- \"$cur\") )\n    return\n  fi\n", strings.Join(names, " "))
	b.WriteString("  case \"$prev\" in\n    -f|--config|--body-file|--header-file|--cacert|--cert|--key|--json|--junit|--md|--html|--csv|--share-dir|--proto|--protoset|--data-file|--message-file|--prompt-file|--baseline|--current|--save-baseline|--args)\n      COMPREPLY=( $(compgen -f -- \"$cur\") ); return ;;\n")
	b.WriteString("    -o|--output) COMPREPLY=( $(compgen -W \"json md junit html csv csv:steps text quiet\" -f -- \"$cur\") ); return ;;\n")
	b.WriteString("    --executor) COMPREPLY=( $(compgen -W \"closed constant-rate\" -- \"$cur\") ); return ;;\n")
	b.WriteString("    --arrival) COMPREPLY=( $(compgen -W \"uniform poisson burst burst:10\" -- \"$cur\") ); return ;;\n")
	b.WriteString("    --tls-min) COMPREPLY=( $(compgen -W \"1.0 1.1 1.2 1.3\" -- \"$cur\") ); return ;;\n")
	b.WriteString("    --mode) COMPREPLY=( $(compgen -W \"echo connect subscribe\" -- \"$cur\") ); return ;;\n  esac\n")
	b.WriteString("  case \"$cmd\" in\n")
	for _, c := range cmds {
		words := c.flags
		if c.name == "help" {
			words = append(append([]string{}, names...), subWords["help"]...)
		} else if w, ok := subWords[c.name]; ok {
			words = append(append([]string{}, w...), words...)
		}
		if c.name == "run" {
			// and the named benchmarks of ./brench.yaml
			fmt.Fprintf(&b, "    %s) COMPREPLY=( $(compgen -W \"%s $(brench ls --names 2>/dev/null)\" -- \"$cur\") ) ;;\n", c.name, strings.Join(words, " "))
			continue
		}
		fmt.Fprintf(&b, "    %s) COMPREPLY=( $(compgen -W %q -- \"$cur\") ) ;;\n", c.name, strings.Join(words, " "))
	}
	// brench URL --flags: complete run flags.
	fmt.Fprintf(&b, "    *) COMPREPLY=( $(compgen -W %q -- \"$cur\") ) ;;\n", strings.Join(cmds[0].flags, " "))
	b.WriteString("  esac\n}\ncomplete -o default -F _brench brench\n")
	return b.String()
}

func fishCompletion(cmds []completionCmd) string {
	var b strings.Builder
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.name
	}
	b.WriteString("# fish completion for brench (brench completion fish)\ncomplete -c brench -f\n")
	b.WriteString("complete -c brench -n '__fish_seen_subcommand_from run' -a '(brench ls --names 2>/dev/null)'\n")
	fmt.Fprintf(&b, "complete -c brench -n '__fish_use_subcommand' -a '%s'\n", strings.Join(names, " "))
	for _, c := range cmds {
		if w, ok := subWords[c.name]; ok && len(w) > 0 {
			if c.name == "help" {
				w = append(append([]string{}, names...), w...)
			}
			fmt.Fprintf(&b, "complete -c brench -n '__fish_seen_subcommand_from %s' -a '%s'\n", c.name, strings.Join(w, " "))
		}
		for _, f := range c.flags {
			if strings.HasPrefix(f, "--") {
				fmt.Fprintf(&b, "complete -c brench -n '__fish_seen_subcommand_from %s' -l %s\n", c.name, strings.TrimPrefix(f, "--"))
			} else {
				fmt.Fprintf(&b, "complete -c brench -n '__fish_seen_subcommand_from %s' -s %s\n", c.name, strings.TrimPrefix(f, "-"))
			}
		}
	}
	return b.String()
}

func powershellCompletion(cmds []completionCmd) string {
	var b strings.Builder
	b.WriteString("# PowerShell completion for brench (brench completion powershell)\n$brenchFlags = @{\n")
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = "'" + c.name + "'"
		words := c.flags
		if w, ok := subWords[c.name]; ok {
			words = append(append([]string{}, w...), words...)
		}
		q := make([]string, len(words))
		for j, w := range words {
			q[j] = "'" + w + "'"
		}
		fmt.Fprintf(&b, "  '%s' = @(%s)\n", c.name, strings.Join(q, ", "))
	}
	b.WriteString("}\n")
	fmt.Fprintf(&b, "$brenchCommands = @(%s)\n", strings.Join(names, ", "))
	b.WriteString(`Register-ArgumentCompleter -Native -CommandName brench, brench.exe -ScriptBlock {
  param($wordToComplete, $commandAst, $cursorPosition)
  $words = @($commandAst.CommandElements | ForEach-Object { $_.ToString() })
  if ($words.Count -le 1 -or ($words.Count -eq 2 -and $wordToComplete -ne '')) {
    $list = $brenchCommands
  } elseif ($brenchFlags.ContainsKey($words[1])) {
    $list = $brenchFlags[$words[1]]
    if ($words[1] -eq 'help') { $list = $brenchCommands + $brenchFlags['help'] }
  } else {
    $list = $brenchFlags['run']
  }
  $list | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
  }
}
`)
	return b.String()
}
